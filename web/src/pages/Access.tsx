import { useEffect, useState } from "react";
import { toast } from "sonner";
import {
  errorMessage,
  getOnboardStatus,
  listTools,
  onboardServe,
  type OnboardStatus,
  setMode,
  setToolTier,
  type GatewayTool,
  type Mode,
  type ToolInfo,
  type ToolTier,
} from "@/lib/api";
import { MODE_DESC, MODE_LABEL, TIER_LABEL, TOOL_DESC, TOOL_LABEL } from "@/lib/format";
import { useStatus } from "@/lib/status";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent } from "@/components/ui/card";
import { Skeleton } from "@/components/ui/skeleton";
import { cn } from "@/lib/utils";
import { PageHeader } from "@/components/page-header";

/* Tool catalog, Claude-style: the gateway tools Muse can call are
 * grouped read vs write, each row carries a plain-language
 * description and a three-tier permission control （始终允许 /
 * 需要批准 / 禁止）. "需要批准" means the call needs a fresh
 * progress report and is highlighted live; approval itself happens
 * in the Muse app. Below, the underlying 1MCP tools are listed
 * read-only, grouped by backend. */
const READ_TOOLS = ["report", "list", "read", "search"];

interface ElevatedRequest {
  id: string; action: string; name: string; port?: number;
  protocol?: string; purpose: string; status: string; result?: string;
}

export default function Access() {
  const { activity, refresh } = useStatus();
  const [gateway, setGateway] = useState<GatewayTool[] | null>(null);
  const [, setTools] = useState<ToolInfo[]>([]);
  const [error, setError] = useState("");
  const [conn, setConn] = useState<OnboardStatus | null>(null);
  const loadConn = () => getOnboardStatus().then(setConn).catch(() => {});
  const [elev, setElev] = useState<ElevatedRequest[]>([]);
  const [probedAt, setProbedAt] = useState("");
  const loadElev = () => fetch("/local/v1/elevated").then((r) => r.json()).then((d) => setElev(d.requests ?? [])).catch(() => {});
  useEffect(() => {
    loadConn(); loadElev();
    const id = setInterval(() => { loadConn(); loadElev(); }, 5000);
    return () => clearInterval(id);
  }, []);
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
      setConn(fresh);
      setProbedAt(new Date().toLocaleTimeString());
      if (fresh.easytier?.listening) toast.success("EasyTier 主通道正常");
      else toast.error("EasyTier 主通道未监听，Muse 暂时只能走备用通道");
    } catch (e) {
      toast.error(`测试失败，没读到连接状态：${(e as Error).message}`);
    }
  };

  const load = () => {
    listTools()
      .then((r) => {
        setGateway(r.gateway);
        setTools(r.tools);
        setError("");
      })
      .catch((e) => setError(String(e)));
  };
  useEffect(load, []);

  const mode = activity?.mode ?? "standard";
  const changeMode = async (m: Mode) => {
    try {
      await setMode(m);
      refresh();
      toast.success(`已切换到${MODE_LABEL[m]}模式`);
    } catch (e) {
      toast.error(`切换失败：${e}`);
    }
  };
  const changeTier = async (tool: string, tier: ToolTier) => {
    setGateway((prev) =>
      prev?.map((t) => (t.name === tool ? { ...t, tier } : t)) ?? prev,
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

  const ts = conn?.tailscale;
  const et = conn?.easytier;
  const etConnected = !!et?.listening;
  const tsConnected = !!(ts?.running && ts?.serve_gateway);
  const gwUrl = conn?.gateway_url ?? "";
  const etUrl = et?.addr ? `http://${et.addr}` : "";
  return (
    <div className="flex flex-col gap-6">
      <PageHeader title="接入配置" description="主通道与备用通道的连接状态。" />
      <Card>
        <CardContent className="flex flex-col gap-3 pt-4 text-sm">
          <div className="font-medium">EasyTier 主通道</div>
          <div className="text-muted-foreground">
            {!et ? "检查中…" : !et.addr ? "未配置 EasyTier 监听，Muse 只能走备用通道。" : etConnected ? `已入网 Link · 网关监听 ${et.addr}` : "主通道已暂停，Muse 暂时只能走备用通道。"}
          </div>
          <div className="flex flex-wrap items-center gap-2">
            <span className={etConnected ? "font-medium text-ok" : "font-medium text-muted-foreground"}>
              {etConnected ? "● 已连接" : "● 已暂停"}
            </span>
            <span className="text-muted-foreground">连接方式：EasyTier（Link 内网，不暴露公网）· 主通道</span>
          </div>
          {etUrl && (
            <div className="flex flex-wrap items-center gap-2">
              <code className="min-w-0 flex-1 truncate rounded-md border bg-muted/40 px-3 py-2 font-mono text-sm">{etUrl}</code>
              <Button variant="outline" size="sm" onClick={() => copyAddr(etUrl)}>复制</Button>
            </div>
          )}
          <div className="flex flex-wrap gap-2">
            {etConnected ? (
              <Button variant="outline" size="sm" onClick={() => act("/local/v1/easytier/stop", "主通道已暂停，备用通道仍可用")}>暂停连接</Button>
            ) : (
              <Button size="sm" onClick={() => act("/local/v1/easytier/start", "主通道已开启")}>开启连接</Button>
            )}
            <Button variant="outline" size="sm" onClick={testConn}>测试连接</Button>
            {probedAt && <span className="self-center text-muted-foreground">最近探测 {probedAt}</span>}
          </div>
          <div className="font-medium pt-2">尾网备用（Tailscale）</div>
          <div className="text-muted-foreground">
            {!ts ? "检查中…" : !ts.installed ? "没装 Tailscale，备用通道不可用。" : !ts.running ? "Tailscale 没在运行，备用通道不可用。" : `已入网：${ts.dns_name} · 网关映射 ${ts.serve_gateway ? "已挂" : "未挂"} · 1MCP 映射 ${ts.serve_mcp ? "已挂" : "未挂"}`}
          </div>
          <div className="flex flex-wrap items-center gap-2">
            <span className={tsConnected ? "font-medium text-ok" : "font-medium text-muted-foreground"}>
              {tsConnected ? "● 备用可用" : "● 备用已暂停"}
            </span>
            <span className="text-muted-foreground">连接方式：Tailscale Serve · HTTPS 端口 9444</span>
          </div>
          {gwUrl && (
            <div className="flex flex-wrap items-center gap-2">
              <code className="min-w-0 flex-1 truncate rounded-md border bg-muted/40 px-3 py-2 font-mono text-sm">{gwUrl}</code>
              <Button variant="outline" size="sm" onClick={() => copyAddr(gwUrl)}>复制</Button>
            </div>
          )}
          <div className="flex flex-wrap gap-2">
            {tsConnected ? (
              <Button variant="outline" size="sm" onClick={() => act("/local/v1/onboard/serve/stop", "备用通道已暂停")}>暂停备用</Button>
            ) : (
              <Button variant="outline" size="sm" onClick={async () => {
                try { await onboardServe(); toast.success("备用通道已开启"); loadConn(); }
                catch { toast.error("开启失败，确认 Tailscale 已登录"); }
              }}>开启备用</Button>
            )}
          </div>
          <div className="font-medium pt-2">1MCP 接入</div>
          <div className="text-muted-foreground">
            {conn?.mcp.reachable
              ? `已连接，${conn.mcp.tools} 个工具`
              : "未连接，点下面拉起打包的 1MCP"}
            {conn?.mcp.upgrade === "running" && " · 正在升级…"}
            {conn?.mcp.upgrade === "ok" && " · 上次升级完成"}
            {conn?.mcp.upgrade?.startsWith("error") &&
              ` · 升级失败：${conn.mcp.upgrade.slice(7)}`}
          </div>
          <div className="flex gap-2">
            <Button variant="outline" size="sm" onClick={() => act("/local/v1/mcp/restart", "已尝试拉起 1MCP")}>
              拉起 / 重连 1MCP
            </Button>
            <Button variant="outline" size="sm" onClick={() => act("/local/v1/mcp/upgrade", "升级已开始，稍等看状态")}>
              升级 1MCP
            </Button>
          </div>
        </CardContent>
      </Card>



      <Card>
        <CardContent className="flex flex-col gap-3 pt-4 text-sm">
          <div className="font-medium">提权助手</div>
          <div className="text-muted-foreground">需要管理员权限的操作（防火墙、服务）先在这里批准，批准后 Windows 会弹 UAC，再点一次「是」才执行。</div>
          {elev.length === 0 && <div className="text-muted-foreground">暂无提权请求</div>}
          {elev.slice().reverse().map((r) => (
            <div key={r.id} className="flex flex-wrap items-center gap-2 rounded-lg border px-3 py-2">
              <div className="min-w-56 flex-1">
                <div className="font-medium">{r.action} · {r.name}{r.port ? ` · ${r.protocol}/${r.port}` : ""}</div>
                <div className="text-muted-foreground">{r.purpose} · 状态 {r.status}{r.result ? ` · ${r.result}` : ""}</div>
              </div>
              {r.status === "pending" && (<>
                <Button size="sm" onClick={() => decideElev(r, true)}>批准</Button>
                <Button variant="outline" size="sm" onClick={() => decideElev(r, false)}>拒绝</Button>
              </>)}
            </div>
          ))}
        </CardContent>
      </Card>

      <Card>
        <CardContent className="flex flex-wrap items-center gap-3 pt-4">
          <div className="min-w-48 flex-1">
            <div className="font-medium">审批强度</div>
            <div className="text-sm text-muted-foreground">
              {MODE_DESC[mode]}。批准本身在 Muse 里完成，这里管汇报和工具档位。
            </div>
          </div>
          <Segmented
            options={(Object.keys(MODE_LABEL) as Mode[]).map((m) => ({
              value: m,
              label: MODE_LABEL[m],
            }))}
            value={mode}
            onChange={(v) => changeMode(v as Mode)}
          />
        </CardContent>
      </Card>

      {gateway === null && !error && <Skeleton className="h-40 w-full" />}
      {error && (
        <Card>
          <CardContent className="pt-4 text-sm text-bad">
            工具列表加载失败：{error}（1MCP 没连上时这里会空着）
          </CardContent>
        </Card>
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
      <Card className="py-1">
        <CardContent className="flex flex-col px-2 py-1">
          {tools.map((t) => (
            <div
              key={t.name}
              className="flex flex-wrap items-center gap-3 rounded-lg px-2 py-3 transition-colors hover:bg-accent/40"
            >
              <div className="min-w-56 flex-1">
                <div className="flex items-center gap-2 font-medium">
                  {TOOL_LABEL[t.name] ?? t.name}
                  <span className="font-mono text-xs text-muted-foreground">
                    {t.name}
                  </span>
                  {t.locked && <Badge variant="secondary">必须开启</Badge>}
                </div>
                <div className="text-sm text-muted-foreground">
                  {TOOL_DESC[t.name] ?? ""}
                </div>
              </div>
              {t.locked ? (
                <span className="text-sm text-muted-foreground">始终允许</span>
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
}: {
  options: { value: string; label: string }[];
  value: string;
  onChange: (v: string) => void;
}) {
  return (
    <div className="flex rounded-lg border bg-muted/50 p-1">
      {options.map((o) => (
        <button
          key={o.value}
          onClick={() => onChange(o.value)}
          className={cn(
            "rounded-md px-3 py-1 text-sm transition-colors",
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
