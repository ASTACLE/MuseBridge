import { useState } from "react";
import { EASYTIER_TOAST_ID, toast } from "@/lib/toast";
import {
  errorMessage,
  getJson,
  getOnboardStatus,
  listTools,
  type OnboardStatus,
  setMode,
  setToolTier,
  type GatewayTool,
  type Mode,
  type ToolTier,
} from "@/lib/api";
import { MODE_DESC, MODE_LABEL, TIER_LABEL, TOOL_DESC, TOOL_LABEL } from "@/lib/format";
import { useStatus } from "@/lib/status";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent } from "@/components/ui/card";
import { StatusDot } from "@/components/status-dot";
import { useLoad } from "@/lib/use-load";
import { LoadError, LoadSkeleton, StaleBanner } from "@/components/async-state";
import { cn } from "@/lib/utils";
import { useConfirm } from "@/components/confirm-dialog";

/* Tool catalog, Claude-style: the gateway tools Muse can call are
 * grouped read vs write, each row carries a plain-language
 * description and a three-tier permission control （始终允许 /
 * 需要批准 / 禁止）. "需要批准" means the call needs a fresh
 * progress report and is highlighted live; approval itself happens
 * in the Muse app. */
const READ_TOOLS = ["report", "list", "read", "search"];

interface ElevatedRequest {
  id: string; action: string; name: string; port?: number;
  protocol?: string; purpose: string; status: string; result?: string;
  diag_kind?: string; drive?: string; log?: string; count?: number;
  level?: string; state?: string; key?: string;
  requester?: string; created?: string; title?: string;
}


export default function Access() {
  const confirm = useConfirm();
  const { activity, activityError, refresh } = useStatus();
  const gatewayLoad = useLoad<GatewayTool[]>(() => listTools().then((r) => r.gateway));
  const gateway = gatewayLoad.data;
  const connLoad = useLoad<OnboardStatus>(() => getOnboardStatus(), { pollMs: 5000 });
  const conn = connLoad.data;
  const loadConn = () => connLoad.reload();
  const elevLoad = useLoad<ElevatedRequest[]>(
    () => getJson<{ requests?: ElevatedRequest[] }>("/local/v1/elevated").then((d) => d.requests ?? []),
    { pollMs: 5000 },
  );
  const elev = elevLoad.data ?? [];
  const [probedAt, setProbedAt] = useState("");
  const loadElev = () => elevLoad.reload();
  const act = async (url: string, ok: string) => {
    try {
      const r = await fetch(url, { method: "POST" });
      if (!r.ok) throw new Error(await errorMessage(r));
      toast.success(ok);
    } catch (e) {
      toast.error(`操作失败：${(e as Error).message}`);
    }
    loadConn();
  };
  const decideElev = async (r: ElevatedRequest, approve: boolean) => {
    try {
      const res = await fetch(
        `/local/v1/elevated/${r.id}/${approve ? "approve" : "reject"}`,
        { method: "POST" },
      );
      if (!res.ok) throw new Error(await errorMessage(res));
      toast.success(approve ? "已批准，等 Windows UAC 弹窗点「是」" : "已拒绝这次提权请求");
    } catch (e) {
      toast.error(`${approve ? "批准" : "拒绝"}失败：${(e as Error).message}`);
    }
    loadElev();
  };
  const copyAddr = async (text: string) => {
    try {
      await navigator.clipboard.writeText(text);
      toast.success("地址已复制");
    } catch {
      toast.error("复制失败，地址没复制上，手动选中上面的地址复制");
    }
  };
  // Await a fresh status read, then conclude from that — not from
  // whatever state happened to be on screen before the click.
  const testConn = async () => {
    try {
      const fresh = await getOnboardStatus();
      connLoad.setData(fresh);
      setProbedAt(new Date().toLocaleTimeString());
      if (fresh.easytier?.listening) {
        toast.dismiss(EASYTIER_TOAST_ID);
        toast.success("EasyTier 主通道正常");
      } else toast.stateError(EASYTIER_TOAST_ID, "EasyTier 主通道未监听，Muse 现在连不上这台电脑");
    } catch (e) {
      toast.error(`测试失败，没读到连接状态：${(e as Error).message}`);
    }
  };

  const load = () => gatewayLoad.reload();

  const mode = activity?.mode ?? "standard";
  const changeMode = async (m: Mode) => {
    if (!activity) return; // unknown mode must not be overwritten
    try {
      await setMode(m);
      refresh();
      toast.success(`已切换到${MODE_LABEL[m]}模式`);
    } catch (e) {
      toast.error(`切换失败：${e}`);
    }
  };
  const changeTier = async (tool: string, tier: ToolTier) => {
    gatewayLoad.setData((prev) =>
      prev ? prev.map((t) => (t.name === tool ? { ...t, tier } : t)) : prev,
    );
    try {
      await setToolTier(tool, tier);
      toast.success(`${TOOL_LABEL[tool]}：${TIER_LABEL[tier]}`);
    } catch (e) {
      toast.error(`设置失败：${e}`);
      load();
    }
  };

  const readTools = gateway?.filter((t) => READ_TOOLS.includes(t.name)) ?? [];
  const writeTools =
    gateway?.filter((t) => !READ_TOOLS.includes(t.name)) ?? [];

  const et = conn?.easytier;
  const etConnected = !!et?.listening;
  const etUrl = et?.addr ? `http://${et.addr}` : "";
  // Unknown / unconfigured / paused are three different states;
  // only a configured, non-listening channel may say 已暂停, and
  // actions that cannot work stay disabled instead of erroring.
  const connUnknown = !conn;
  const etLabel = connUnknown
    ? connLoad.status === "error" ? "● 状态读取失败" : "● 检查中"
    : !et?.addr ? "● 未配置"
    : etConnected ? "● 已连接" : "● 已暂停";
  // First screen answers one question only: can Muse connect?
  // Addresses and mechanics live in the detail cards below.
  const verdict = connUnknown
    ? connLoad.status === "error"
      ? { ok: false, title: "还不能判断能不能连", desc: "连接状态没读到，先点重试或测试连接。" }
      : { ok: false, title: "正在检查能不能连…", desc: "读到状态后这里会直接给结论。" }
    : !et?.addr
      ? { ok: false, title: "Muse 还连不上这台电脑", desc: "EasyTier 主通道未配置。尾网备用已移除，现在只有 EasyTier（Link）一条通道。" }
      : !etConnected
        ? { ok: false, title: "Muse 现在连不上这台电脑", desc: "EasyTier 主通道已暂停，开启连接后恢复。没有备用通道。" }
        : !conn.mcp.reachable
          ? { ok: false, title: "能连上网关，但工具还不能用", desc: "EasyTier 主通道正常，1MCP 未连接，文件和工具暂时不可用。" }
          : { ok: true, title: "Muse 能连上这台电脑", desc: "EasyTier 主通道和 1MCP 都正常。" };
  return (
    <div className="flex flex-col gap-4">
      {connLoad.status === "error" && (
        <LoadError title="连接状态" error={connLoad.error} onRetry={loadConn} />
      )}
      {connLoad.status === "stale" && (
        <StaleBanner error={connLoad.error} onRetry={loadConn} />
      )}
      <Card>
        <CardContent className="flex flex-col gap-2 text-sm">
          <div className="flex flex-wrap items-center gap-2">
            <StatusDot tone={verdict.ok ? "ok" : "bad"} size="md" />
            <span className="text-base font-semibold">{verdict.title}</span>
          </div>
          <div className="text-muted-foreground">{verdict.desc}</div>
          <div className="flex flex-wrap items-center gap-2 pt-1">
            <Button variant="outline" size="sm" onClick={testConn}>测试连接</Button>
            {probedAt && <span className="text-muted-foreground">最近探测 {probedAt}</span>}
          </div>
        </CardContent>
      </Card>

      <Card>
        <CardContent className="flex flex-col gap-3 text-sm">
          <div className="flex flex-wrap items-center gap-2">
            <span className="font-medium">EasyTier 主通道</span>
            <span className={etConnected ? "font-medium text-ok-foreground" : "font-medium text-muted-foreground"}>
              {etLabel}
            </span>
          </div>
          <div className="text-muted-foreground">
            {connUnknown
              ? connLoad.status === "error" ? "连接状态没读到，不能判断主通道是否可用。" : "检查中…"
              : !et?.addr ? "未配置 EasyTier 监听，Muse 连不上这台电脑。未配置时开启按钮不可用。"
              : etConnected ? "已入网 Link，Muse 经内网连进来，不暴露公网。" : "主通道已暂停，Muse 现在连不上这台电脑。"}
          </div>
          <div className="flex flex-wrap gap-2">
            {etConnected ? (
              <Button variant="outline" size="sm" disabled={connUnknown} onClick={async () => {
                if (await confirm({ key: "pause-main-channel", title: "暂停 EasyTier 主通道？", description: "这是唯一的远程通道（尾网备用已移除），暂停后 Muse 将连不上这台电脑。随时可以再开启。", confirmLabel: "暂停主通道" }))
                  act("/local/v1/easytier/stop", "主通道已暂停，Muse 现在连不上这台电脑");
              }}>暂停连接</Button>
            ) : (
              <Button size="sm" disabled={connUnknown || !et?.addr} onClick={() => act("/local/v1/easytier/start", "主通道已开启")}>开启连接</Button>
            )}
          </div>
          {etUrl && (
            <details className="text-muted-foreground">
              <summary className="cursor-pointer text-sm">技术详情</summary>
              <div className="flex flex-wrap items-center gap-2 pt-2">
                <code title={etUrl} className="min-w-0 flex-1 truncate rounded-full border bg-muted/40 px-4 py-2 font-mono text-sm">{etUrl}</code>
                <Button variant="outline" size="sm" onClick={() => copyAddr(etUrl)}>复制</Button>
              </div>
              <div className="pt-2">连接方式：EasyTier（Link 内网，不暴露公网）· 网关监听 {et?.addr}</div>
            </details>
          )}
        </CardContent>
      </Card>

      <Card>
        <CardContent className="flex flex-col gap-3 text-sm">
          <div className="font-medium">1MCP 接入</div>
          <div className="text-muted-foreground">
            {connUnknown
              ? connLoad.status === "error" ? "状态没读到，不能判断 1MCP 是否连接。" : "检查中…"
              : conn.mcp.reachable
                ? `已连接，${conn.mcp.tools} 个工具`
                : "未连接，点下面拉起打包的 1MCP"}
            {conn?.mcp.upgrade === "running" && " · 正在升级…"}
            {conn?.mcp.upgrade === "ok" && " · 上次升级完成"}
            {conn?.mcp.upgrade?.startsWith("error") &&
              ` · 升级失败：${conn.mcp.upgrade.slice(7)}`}
          </div>
          <div className="flex gap-2">
            <Button variant="outline" size="sm" disabled={connUnknown} onClick={() => act("/local/v1/mcp/restart", "已尝试拉起 1MCP")}>
              拉起 / 重连 1MCP
            </Button>
            <Button variant="outline" size="sm" disabled={connUnknown} onClick={async () => {
              if (await confirm({ key: "upgrade-1mcp", title: "升级 1MCP？", description: "升级期间工具会短暂不可用，正在跑的工具调用可能失败；升级后自动重连。", confirmLabel: "开始升级" }))
                act("/local/v1/mcp/upgrade", "升级已开始，稍等看状态");
            }}>
              升级 1MCP
            </Button>
          </div>
        </CardContent>
      </Card>

      <Card>
        <CardContent className="flex flex-col gap-3 text-sm">
          <div className="font-medium">提权助手</div>
          <div className="text-muted-foreground">需要管理员权限的操作（防火墙、服务、只读诊断）先在这里批准，批准后 Windows 会弹 UAC，再点一次「是」才执行。</div>
          {elevLoad.status === "loading" && <LoadSkeleton />}
          {elevLoad.status === "error" && (
            <LoadError title="提权请求" error={elevLoad.error} onRetry={loadElev} />
          )}
          {elevLoad.status === "stale" && (
            <StaleBanner error={elevLoad.error} onRetry={loadElev} />
          )}
          {elevLoad.data !== null && elev.length === 0 && <div className="text-muted-foreground">暂无提权请求</div>}
          {elev.slice().reverse().map((r) => (
            <div key={r.id} className="flex flex-wrap items-center gap-2 rounded-xl bg-muted px-4 py-3">
              <div className="min-w-56 flex-1">
                <div className="font-medium">{r.action === "diagnose" ? (r.title ?? "允许 Muse 只读诊断吗") : `${r.action} · ${r.name}${r.port ? ` · ${r.protocol}/${r.port}` : ""}`}</div>
                <div className="text-muted-foreground">为什么读：{r.purpose} · 状态 {r.status}{r.requester ? ` · 申请账号 ${r.requester}` : ""}{r.created ? ` · ${new Date(r.created).toLocaleString()}` : ""}</div>
                {r.action === "diagnose" && <div className="text-muted-foreground">范围：{[r.drive && `${r.drive} 盘`, r.log, r.count && `最近 ${r.count} 条`, r.level === "error-warning" ? "只错误警告" : r.level, r.state, r.key && `注册表 ${r.key}（含子键）`].filter(Boolean).join(" · ") || "固定模板"}</div>}
                {r.action === "diagnose" && <div className="text-muted-foreground">只读：不写文件、不改设置、不启停服务。批准后还要在 Windows UAC 点「是」，结果回传 Muse 并记审计。</div>}
                {r.result && <pre className="max-h-64 overflow-auto whitespace-pre-wrap break-all rounded-lg bg-background p-3 text-xs">{r.result}</pre>}
              </div>
              {r.status === "pending" && (<>
                <Button size="sm" onClick={() => decideElev(r, true)}>批准</Button>
                <Button variant="outline" size="sm" onClick={async () => {
                  if (await confirm({ key: "reject-elevated", title: "拒绝这次提权请求？", description: "拒绝后这个管理员操作不会执行，Muse 会收到被拒绝的结果；需要时它会重新申请。", confirmLabel: "拒绝", destructive: true }))
                    decideElev(r, false);
                }}>拒绝</Button>
              </>)}
            </div>
          ))}
        </CardContent>
      </Card>

      <Card>
        <CardContent className="flex flex-wrap items-center gap-3">
          <div className="min-w-48 flex-1">
            <div className="font-medium">审批强度</div>
            <div className="text-sm text-muted-foreground">
              {activity
                ? `${MODE_DESC[mode]}。批准本身在 Muse 里完成，这里管汇报和工具档位。`
                : activityError
                  ? "当前模式没读到，先重试，读到之前不能改。"
                  : "正在读取当前模式…"}
            </div>
            {!activity && activityError && (
              <Button size="sm" variant="outline" className="mt-2" onClick={refresh}>重试</Button>
            )}
          </div>
          <Segmented
            options={(Object.keys(MODE_LABEL) as Mode[]).map((m) => ({
              value: m,
              label: MODE_LABEL[m],
            }))}
            value={mode}
            disabled={!activity}
            onChange={(v) => changeMode(v as Mode)}
          />
        </CardContent>
      </Card>

      {gatewayLoad.status === "loading" && <LoadSkeleton className="h-40" />}
      {gatewayLoad.status === "error" && (
        <LoadError title="工具列表" error={gatewayLoad.error} onRetry={load} />
      )}
      {gatewayLoad.status === "stale" && (
        <StaleBanner error={gatewayLoad.error} onRetry={load} />
      )}

      {gateway && (
        <>
          <ToolGroup
            title="只读工具"
            tools={readTools}
            onTier={changeTier}
          />
          <ToolGroup
            title="写入与执行工具"
            tools={writeTools}
            onTier={changeTier}
          />
        </>
      )}

    </div>
  );
}

function ToolGroup({
  title,
  tools,
  onTier,
}: {
  title: string;
  tools: GatewayTool[];
  onTier: (tool: string, tier: ToolTier) => void;
}) {
  return (
    <section className="flex flex-col gap-2">
      <h2 className="text-sm font-semibold">{title}</h2>
      <Card variant="list">
        <CardContent className="flex flex-col">
          {tools.map((t) => (
            <div
              key={t.name}
              className="flex flex-wrap items-center gap-3 rounded-full px-3 py-3 transition-colors hover:bg-accent/40"
            >
              <div className="min-w-56 flex-1">
                <div className="flex items-center gap-2 font-medium">
                  <span title={t.name}>{TOOL_LABEL[t.name] ?? t.name}</span>
                  {t.locked && <Badge variant="secondary">必须开启</Badge>}
                </div>
                <div className="text-sm text-muted-foreground">
                  {TOOL_DESC[t.name] ?? ""}
                </div>
              </div>
              {t.locked ? (
                <span className="max-w-56 text-right text-sm text-muted-foreground">
                  始终允许
                  <span className="block text-xs">汇报工具不能关：关了 Muse 就没法报计划，所有写/执行都会被网关拒绝，所以这里没有开关。</span>
                </span>
              ) : (
                <Segmented
                  options={(Object.keys(TIER_LABEL) as ToolTier[]).map(
                    (tier) => ({ value: tier, label: TIER_LABEL[tier] }),
                  )}
                  value={t.tier}
                  onChange={(v) => onTier(t.name, v as ToolTier)}
                />
              )}
            </div>
          ))}
        </CardContent>
      </Card>
    </section>
  );
}

function Segmented({
  options,
  value,
  onChange,
  disabled,
}: {
  options: { value: string; label: string }[];
  value: string;
  onChange: (v: string) => void;
  disabled?: boolean;
}) {
  return (
    <div className={cn("flex rounded-full border bg-muted/50 p-1", disabled && "opacity-50")}>
      {options.map((o) => (
        <button
          key={o.value}
          disabled={disabled}
          onClick={() => onChange(o.value)}
          className={cn(
            "rounded-full px-3 py-1 text-sm transition-colors",
            value === o.value
              ? "bg-background font-medium shadow-sm"
              : "text-muted-foreground hover:text-foreground",
          )}
        >
          {o.label}
        </button>
      ))}
    </div>
  );
}
