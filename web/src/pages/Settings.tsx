import { useState } from "react";
import { toast } from "@/lib/toast";
import { useStatus } from "@/lib/status";
import { Button } from "@/components/ui/button";
import { Switch } from "@/components/ui/switch";
import { Input } from "@/components/ui/input";
import { Card, CardContent } from "@/components/ui/card";
import { getJson, postJson } from "@/lib/api";
import { useLoad } from "@/lib/use-load";
import { LoadError, StaleBanner } from "@/components/async-state";

type SettingsData = {
  repo_url?: string;
  osaka_gateway_url?: string;
  auto_continue: boolean;
  link_secret_set?: boolean;
  link_network_name?: string;
  link_peers?: string[];
  sandbox_enabled?: boolean;
  net_allowlist?: string[];
};

type SecurityStats = {
  policy: { allowed: number; asked: number; denied: number; granted: number; approved: number; rejected: number; replayed: number };
  approval_pass_rate: number;
  stall_false_alarm_rate: number;
  stall: { episodes: number; false_alarms: number };
};

/* Settings: real facts only, no fake switches. Mode and tool tiers
 * live on the Access page （接入配置）; theme lives in the header toggle. */
export default function Settings() {
  const { connection, connectionError, refresh } = useStatus();
  const [port, setPort] = useState("");
  // Unknown is not "off"/"empty": switches and inputs stay disabled
  // until the real values load, edits are kept separate from loaded
  // data so a late/stale response cannot flip them back, and saves
  // adopt the server's returned settings as the new truth.
  const settingsLoad = useLoad<SettingsData>(() => getJson<SettingsData>("/local/v1/settings"));
  const autostartLoad = useLoad<{ autostart: boolean }>(() =>
    getJson<{ autostart?: boolean }>("/local/v1/onboard/status").then((d) => ({
      autostart: !!d.autostart,
    })),
  );
  const [linkSecretEdit, setLinkSecretEdit] = useState("");
  const [repoEdit, setRepoEdit] = useState<string | null>(null);
  const [osakaEdit, setOsakaEdit] = useState<string | null>(null);
  const repo = repoEdit ?? settingsLoad.data?.repo_url ?? "";
  const osakaEntry = osakaEdit ?? settingsLoad.data?.osaka_gateway_url ?? "";
  const autoContinue = settingsLoad.data?.auto_continue ?? false;
  const sandboxOn = settingsLoad.data?.sandbox_enabled ?? true;
  const statsLoad = useLoad<SecurityStats>(() => getJson<SecurityStats>("/local/v1/security-stats"));
  const autostart = autostartLoad.data?.autostart ?? false;
  const settingsReady = settingsLoad.ready;
  const saveRepo = async () => {
    if (!settingsReady) return;
    try {
      const saved = await postJson<SettingsData>("/local/v1/settings", { repo_url: repo.trim() });
      settingsLoad.setData(saved);
      setRepoEdit(null);
      toast.success(repo.trim() ? "已保存，添加账号时会让 Muse 读仓库里的接入说明" : "已清空，添加账号时用内置的简短步骤");
    } catch { toast.error("保存失败"); }
  };
  const saveOsakaEntry = async () => {
    if (!settingsReady) return;
    try {
      const saved = await postJson<SettingsData>("/local/v1/settings", { osaka_gateway_url: osakaEntry.trim() });
      settingsLoad.setData(saved);
      setOsakaEdit(null);
      toast.success(osakaEntry.trim() ? "已保存，添加账号时提示词只带大阪网关入口和邀请码" : "已清空，添加账号时用内网地址版提示词");
    } catch { toast.error("保存失败：大阪网关入口要填 https 地址，没上线就留空"); }
  };
  const saveLinkSecret = async (clear: boolean) => {
    if (!settingsReady) return;
    try {
      const saved = await postJson<{ link_secret_set: boolean }>("/local/v1/settings/link-secret", {
        link_secret: clear ? "" : linkSecretEdit,
      });
      if (settingsLoad.data) settingsLoad.setData({ ...settingsLoad.data, link_secret_set: saved.link_secret_set });
      setLinkSecretEdit("");
      toast.success(clear ? "已清空 Link 密码，新账号批准时不会下发组网配置" : "已保存 Link 密码（加密存本机，不会再显示），批准新账号时自动下发组网配置");
    } catch { toast.error("保存失败"); }
  };
  const savePort = async () => {
    const n = Number(port);
    if (!Number.isInteger(n) || n < 1024 || n > 65535) {
      toast.error("端口填 1024–65535 之间的数字");
      return;
    }
    try {
      await postJson("/local/v1/settings/port", { port: n });
      toast.success(`已保存，重启 MuseBridge 后用 ${n} 端口`);
    } catch { toast.error("保存失败"); }
  };

  const unknown = (err: string | null) => (err ? "读取失败" : "加载中…");
  const rows: [string, string][] = [
    ["版本", connection?.version ?? unknown(connectionError)],
    ["接口版本", connection?.api_version ?? unknown(connectionError)],
    ["网关地址", connection?.gateway_addr ?? unknown(connectionError)],
    ["数据目录", connection?.data_dir ?? unknown(connectionError)],
    ["工作区", connection?.roots.join("、") ?? unknown(connectionError)],
  ];

  return (
    <div className="flex flex-col gap-6 pb-8">
      {settingsLoad.status === "error" && (
        <LoadError title="设置" error={settingsLoad.error} onRetry={() => settingsLoad.reload()} />
      )}
      {settingsLoad.status === "stale" && (
        <StaleBanner error={settingsLoad.error} onRetry={() => settingsLoad.reload()} />
      )}
      {autostartLoad.status === "error" && (
        <LoadError title="开机自启状态" error={autostartLoad.error} onRetry={() => autostartLoad.reload()} />
      )}
      {autostartLoad.status === "stale" && (
        <StaleBanner error={autostartLoad.error} onRetry={() => autostartLoad.reload()} />
      )}
      {(!connection && connectionError) && (
        <LoadError title="连接状态" error={connectionError} onRetry={refresh} />
      )}
      <h2 className="text-sm font-semibold">常规</h2>
      <Card>
        <CardContent className="flex flex-col gap-3 text-sm">
          <div className="flex items-center justify-between gap-4">
            <div><div>开机自动启动</div><p className="text-muted-foreground">登录电脑后自动启动 MuseBridge。</p></div>
            <Switch checked={autostart} disabled={!autostartLoad.ready} aria-label="开机自动启动"
              onCheckedChange={async (next) => {
                if (!autostartLoad.ready) return;
                try {
                  await postJson("/local/v1/onboard/autostart", { enabled: next });
                  autostartLoad.setData({ autostart: next });
                  toast.success(next ? "已开启开机自启" : "已关闭开机自启");
                } catch { toast.error("保存失败"); }
              }}
            />
          </div>
          <div className="flex items-center justify-between gap-4">
            <div><div>关闭时最小化到托盘</div><p className="text-muted-foreground">关掉窗口不会退出，托盘还留着，连接不断。点托盘图标看小浮窗，右键可打开大窗口或退出。</p></div>
            <span className="shrink-0 text-muted-foreground">已开启</span>
          </div>
          <div className="flex items-center justify-between gap-4">
            <div>界面语言</div><span className="text-muted-foreground">简体中文</span>
          </div>
        </CardContent>
      </Card>


      <h2 className="text-sm font-semibold">接入</h2>
      <Card>
        <CardContent className="flex flex-col gap-2 text-sm">
          <label htmlFor="mb-setting-port" className="font-medium">网关端口{port.trim() !== "" && <span className="ml-2 text-xs font-normal text-warn-foreground">未保存</span>}</label>
          <p className="text-muted-foreground">
            现在用的是 {connection?.gateway_addr ?? (connectionError ? "（读取失败）" : "（加载中）")}。端口被别的程序占了可以改一个，保存后重启生效；启动时端口被占也会自动往后找空闲的。
          </p>
          <div className="flex gap-2">
            <Input
              id="mb-setting-port"
              aria-label="网关端口"
              value={port}
              onChange={(e) => setPort(e.target.value)}
              placeholder="比如 18081"
              className="w-36"
              inputMode="numeric"
            />
            <Button variant="outline" onClick={savePort}>
              保存端口
            </Button>
          </div>
        </CardContent>
      </Card>


      <Card>
        <CardContent className="flex flex-col gap-2 text-sm">
          <label htmlFor="mb-setting-repo" className="font-medium">接入说明仓库{repoEdit !== null && repoEdit !== (settingsLoad.data?.repo_url ?? "") && <span className="ml-2 text-xs font-normal text-warn-foreground">未保存</span>}</label>
          <p className="text-muted-foreground">
            项目仓库发布后把地址填这里，添加账号时只给 Muse 一句话，让它读仓库里的
            ONBOARDING.md 照着接入。留空则用内置的简短步骤。
          </p>
          <div className="flex gap-2">
            <Input id="mb-setting-repo" aria-label="接入说明仓库地址" value={repo} disabled={!settingsReady} onChange={(e) => setRepoEdit(e.target.value)}
              placeholder={settingsReady ? "比如 https://github.com/ASTACLE/MuseBridge" : "正在加载已保存的地址…"} className="max-w-md" />
            <Button variant="outline" disabled={!settingsReady} onClick={saveRepo}>保存</Button>
          </div>
        </CardContent>
      </Card>


      <Card>
        <CardContent className="flex flex-col gap-2 text-sm">
          <label htmlFor="mb-setting-osaka" className="font-medium">大阪网关入口{osakaEdit !== null && osakaEdit !== (settingsLoad.data?.osaka_gateway_url ?? "") && <span className="ml-2 text-xs font-normal text-warn-foreground">未保存</span>}</label>
          <p className="text-muted-foreground">
            大阪网关公网入口上线后把 https 地址填这里，添加账号时复制的提示词就只带这个入口和邀请码，
            新 Muse 经网关验身份、按账号组网开关自动拿配置进内网。还没上线就留空，
            提示词用内网地址版手动组网，不要填一个打不开的入口。
          </p>
          <div className="flex gap-2">
            <Input id="mb-setting-osaka" aria-label="大阪网关入口地址" value={osakaEntry} disabled={!settingsReady} onChange={(e) => setOsakaEdit(e.target.value)}
              placeholder={settingsReady ? "网关上线后填 https 入口，没上线留空" : "正在加载已保存的入口…"} className="max-w-md" />
            <Button variant="outline" disabled={!settingsReady} onClick={saveOsakaEntry}>保存</Button>
          </div>
        </CardContent>
      </Card>


      <Card>
        <CardContent className="flex flex-col gap-2 text-sm">
          <label htmlFor="mb-setting-link-secret" className="font-medium">
            Link 组网密码
            {settingsReady && (
              <span className="ml-2 text-xs font-normal text-muted-foreground">
                {settingsLoad.data?.link_secret_set ? "已设置" : "未设置（不填就批准不了新账号接入）"}
              </span>
            )}
          </label>
          <p className="text-muted-foreground">
            新 Muse 敲门批准后，MuseBridge 把组网配置（网络名 {settingsLoad.data?.link_network_name ?? "Link"}、
            初始节点 {(settingsLoad.data?.link_peers ?? []).join("、") || "默认大阪节点"} 和这个密码）加密下发给它，
            不用再手动填。密码加密存在这台电脑上，保存后不会再显示出来；改密码时重新填一遍保存即可。
          </p>
          <div className="flex gap-2">
            <Input id="mb-setting-link-secret" aria-label="Link 组网密码" type="password" autoComplete="new-password"
              value={linkSecretEdit} disabled={!settingsReady} onChange={(e) => setLinkSecretEdit(e.target.value)}
              placeholder={settingsReady ? "填 Link 网络的密码" : "正在加载…"} className="max-w-md" />
            <Button variant="outline" disabled={!settingsReady || linkSecretEdit === ""} onClick={() => saveLinkSecret(false)}>保存</Button>
            {settingsLoad.data?.link_secret_set && (
              <Button variant="outline" disabled={!settingsReady} onClick={() => saveLinkSecret(true)}>清空</Button>
            )}
          </div>
        </CardContent>
      </Card>


      <h2 className="text-sm font-semibold">审批</h2>
      <Card>
        <CardContent className="flex flex-col gap-2 text-sm">
          <div className="flex items-center justify-between gap-4">
            <div className="font-medium">自动审批（已授权项目）</div>
            <Switch
              checked={autoContinue}
              disabled={!settingsReady}
              aria-label="自动审批"
              onCheckedChange={async (next) => {
                if (!settingsReady) return;
                try {
                  const saved = await postJson<SettingsData>("/local/v1/settings", { auto_continue: next });
                  settingsLoad.setData(saved);
                  toast.success(next ? "自动审批已开：已授权工作区的等你确认会自动放行" : "自动审批已关：等你确认都要你点头");
                } catch { toast.error("保存失败"); }
              }}
            />
          </div>
          <p className="text-muted-foreground">
            开启后，Muse 在已授权工作区里被安全检查拦住、等你确认时，任务页横幅倒计时 5 秒自动放行并记录日志，不用你点头。
            删除、公开、凭据、付款类永远要人工确认。默认关。
          </p>
        </CardContent>
      </Card>


      <h2 className="text-sm font-semibold">沙箱与安全统计</h2>
      <Card>
        <CardContent className="flex flex-col gap-2 text-sm">
          <div className="flex items-center justify-between gap-4">
            <div className="font-medium">执行沙箱（默认开）</div>
            <Switch
              checked={sandboxOn}
              disabled={!settingsReady}
              aria-label="执行沙箱"
              onCheckedChange={async (next) => {
                if (!settingsReady) return;
                try {
                  const saved = await postJson<SettingsData>("/local/v1/settings", { sandbox_enabled: next });
                  settingsLoad.setData(saved);
                  toast.success(next ? "沙箱已开：命令在受限令牌里跑" : "沙箱已关：命令直接以你的身份跑");
                } catch { toast.error("保存失败"); }
              }}
            />
          </div>
          <p className="text-muted-foreground">
            开启后，Muse 执行的命令跑在受限令牌（全部特权禁用）+ 作业对象（杀进程树、内存/进程数上限、界面隔离）里。
            如实说明降级：写范围和出网白名单目前不是系统强制的——写靠规则表和受保护路径把关，联网命令走审批；
            每条命令的实际沙箱级别会记在执行结果里，降级了会写明原因，不假装生效。
          </p>
          {statsLoad.data?.policy ? (
            <p className="text-muted-foreground">
              规则表：放行 {statsLoad.data.policy.allowed} · 要审批 {statsLoad.data.policy.asked} ·
              作用域授权放行 {statsLoad.data.policy.granted} · 硬拒绝 {statsLoad.data.policy.denied} ·
              审批通过率 {Math.round(statsLoad.data.approval_pass_rate * 100)}%（批 {statsLoad.data.policy.approved} / 拒 {statsLoad.data.policy.rejected}）·
              静默误判率 {Math.round(statsLoad.data.stall_false_alarm_rate * 100)}%（{statsLoad.data.stall.false_alarms}/{statsLoad.data.stall.episodes} 次）·
              审批重放拦截 {statsLoad.data.policy.replayed} 次
            </p>
          ) : (
            <p className="text-muted-foreground">安全统计加载中…</p>
          )}
        </CardContent>
      </Card>

      <Card>
        <CardContent className="flex flex-col gap-2 text-sm">
          <div className="font-medium">关于</div>
          {rows.map(([k, v]) => (
            <div
              key={k}
              className="flex gap-4 border-b py-3 text-sm last:border-0"
            >
              <span className="w-24 shrink-0 text-muted-foreground">{k}</span>
              <span className="min-w-0 font-mono break-all">{v}</span>
            </div>
          ))}
          <p className="text-muted-foreground">
            MuseBridge 把任意一个 Muse 账号连到这台电脑：EasyTier
            （Link 内网）是唯一远程通道，尾网备用已移除；网关是
            唯一的门，1MCP 是本地的手。批准在 Muse
            里完成；网关管账号、工作区、工具档位和强制汇报。
            审批强度在「接入配置」页改，这里不重复显示。
          </p>
          <p className="text-muted-foreground">
            字体：系统字体（Segoe UI / 微软雅黑 / 苹方，等宽用 Consolas），不打包网页字体。
          </p>
        </CardContent>
      </Card>
    </div>
  );
}
