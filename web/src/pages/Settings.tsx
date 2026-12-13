import { useEffect, useState } from "react";
import { toast } from "sonner";
import { useStatus } from "@/lib/status";
import { Button } from "@/components/ui/button";
import { Switch } from "@/components/ui/switch";
import { Input } from "@/components/ui/input";
import { MODE_DESC, MODE_LABEL } from "@/lib/format";
import { Card, CardContent } from "@/components/ui/card";
import { PageHeader } from "@/components/page-header";

/* Settings: real facts only, no fake switches. Mode and tool tiers
 * live on the Access page （接入配置）; theme lives in the header toggle. */
export default function Settings() {
  const { connection, activity } = useStatus();
  const [port, setPort] = useState("");
  const [repo, setRepo] = useState("");
  const [osakaEntry, setOsakaEntry] = useState("");
  const [autoContinue, setAutoContinue] = useState(false);
  const [autostart, setAutostart] = useState(false);
  useEffect(() => { fetch("/local/v1/onboard/status").then((r) => r.json()).then((d) => setAutostart(!!d.autostart)).catch(() => {}); }, []);
  useEffect(() => {
    fetch("/local/v1/settings").then((r) => r.json())
      .then((d) => { setRepo(d.repo_url ?? ""); setOsakaEntry(d.osaka_gateway_url ?? ""); setAutoContinue(!!d.auto_continue); }).catch(() => {});
  }, []);
  const saveRepo = async () => {
    const r = await fetch("/local/v1/settings", {
      method: "POST", headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ repo_url: repo.trim() }),
    });
    if (r.ok) toast.success(repo.trim() ? "已保存，添加账号时会让 Muse 读仓库里的接入说明" : "已清空，添加账号时用内置的简短步骤");
    else toast.error("保存失败");
  };
  const saveOsakaEntry = async () => {
    const r = await fetch("/local/v1/settings", {
      method: "POST", headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ osaka_gateway_url: osakaEntry.trim() }),
    });
    if (r.ok) toast.success(osakaEntry.trim() ? "已保存，添加账号时提示词只带大阪网关入口和邀请码" : "已清空，添加账号时用内网地址版提示词");
    else toast.error("保存失败：大阪网关入口要填 https 地址，没上线就留空");
  };
  const savePort = async () => {
    const n = Number(port);
    if (!Number.isInteger(n) || n < 1024 || n > 65535) {
      toast.error("端口填 1024–65535 之间的数字");
      return;
    }
    const r = await fetch("/local/v1/settings/port", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ port: n }),
    });
    if (r.ok) toast.success(`已保存，重启 MuseBridge 后用 ${n} 端口`);
    else toast.error("保存失败");
  };

  const rows: [string, string][] = [
    ["版本", connection?.version ?? "…"],
    ["接口版本", connection?.api_version ?? "…"],
    ["网关地址", connection?.gateway_addr ?? "…"],
    ["数据目录", connection?.data_dir ?? "…"],
    ["工作区", connection?.roots.join("、") ?? "…"],
    [
      "1MCP",
      connection
        ? connection.mcp.reachable
          ? `已连接，${connection.mcp.tools ?? 0} 个工具`
          : `未连接${connection.mcp.error ? "：" + connection.mcp.error : ""}`
        : "…",
    ],
    [
      "审批强度",
      activity
        ? `${MODE_LABEL[activity.mode]}（${MODE_DESC[activity.mode]}，在接入配置页改）`
        : "…",
    ],
  ];

  return (
    <div className="flex flex-col gap-6 pb-16">
      <PageHeader title="设置" description="常规选项与版本信息。" />
      <Card>
        <CardContent className="flex flex-col pt-4">
          {rows.map(([k, v]) => (
            <div
              key={k}
              className="flex gap-4 border-b py-3 text-sm last:border-0"
            >
              <span className="w-24 shrink-0 text-muted-foreground">{k}</span>
              <span className="min-w-0 font-mono break-all">{v}</span>
            </div>
          ))}
        </CardContent>
      </Card>

      <Card>
        <CardContent className="flex flex-col gap-2 pt-4 text-sm">
          <div className="flex items-center justify-between gap-4">
            <div className="font-medium">已授权项目自动继续</div>
            <Switch
              checked={autoContinue}
              aria-label="已授权项目自动继续"
              onCheckedChange={async (next) => {
                const r = await fetch("/local/v1/settings", {
                  method: "POST", headers: { "Content-Type": "application/json" },
                  body: JSON.stringify({ auto_continue: next }),
                });
                if (r.ok) { setAutoContinue(next); toast.success(next ? "已开启：已授权工作区的等待确认会自动放行" : "已关闭：等待确认都要你点头"); }
                else toast.error("保存失败");
              }}
            />
          </div>
          <p className="text-muted-foreground">
            开启后，Muse 在已授权工作区里被安全检查拦住等确认时，任务页横幅倒计时 5 秒自动放行并记录日志，不用你点头。
            删除、公开、凭据、付款类永远要人工确认。默认关。
          </p>
        </CardContent>
      </Card>

      <Card>
        <CardContent className="flex flex-col gap-2 pt-4 text-sm">
          <div className="font-medium">网关端口</div>
          <p className="text-muted-foreground">
            现在用的是 {connection?.gateway_addr ?? "…"}。端口被别的程序占了可以改一个，保存后重启生效；启动时端口被占也会自动往后找空闲的。
          </p>
          <div className="flex gap-2">
            <Input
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
        <CardContent className="flex flex-col gap-2 pt-4 text-sm">
          <div className="font-medium">接入说明仓库</div>
          <p className="text-muted-foreground">
            项目仓库发布后把地址填这里，添加账号时只给 Muse 一句话，让它读仓库里的
            ONBOARDING.md 照着接入。留空则用内置的简短步骤。
          </p>
          <div className="flex gap-2">
            <Input value={repo} onChange={(e) => setRepo(e.target.value)}
              placeholder="比如 https://github.com/ASTACLE/MuseBridge" className="max-w-md" />
            <Button variant="outline" onClick={saveRepo}>保存</Button>
          </div>
        </CardContent>
      </Card>

      <Card>
        <CardContent className="flex flex-col gap-2 pt-4 text-sm">
          <div className="font-medium">大阪网关入口</div>
          <p className="text-muted-foreground">
            大阪网关公网入口上线后把 https 地址填这里，添加账号时复制的提示词就只带这个入口和邀请码，
            新 Muse 经网关验身份、按账号组网开关自动拿配置进内网。还没上线就留空，
            提示词用内网地址版手动组网，不要填一个打不开的入口。
          </p>
          <div className="flex gap-2">
            <Input value={osakaEntry} onChange={(e) => setOsakaEntry(e.target.value)}
              placeholder="网关上线后填 https 入口，没上线留空" className="max-w-md" />
            <Button variant="outline" onClick={saveOsakaEntry}>保存</Button>
          </div>
        </CardContent>
      </Card>

      <Card>
        <CardContent className="flex flex-col gap-3 pt-4 text-sm">
          <div className="font-medium">常规</div>
          <div className="flex items-center justify-between gap-4">
            <div><div>开机自动启动</div><p className="text-muted-foreground">登录电脑后自动启动 MuseBridge。</p></div>
            <Switch checked={autostart} aria-label="开机自动启动"
              onCheckedChange={async (next) => {
                const r = await fetch("/local/v1/onboard/autostart", { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ enabled: next }) });
                if (r.ok) { setAutostart(next); toast.success(next ? "已开启开机自启" : "已关闭开机自启"); } else toast.error("保存失败");
              }}
            />
          </div>
          <div className="flex items-center justify-between gap-4">
            <div><div>关闭时最小化到托盘</div><p className="text-muted-foreground">关掉窗口不会退出，托盘还留着，连接不断。</p></div>
            <span className="shrink-0 text-muted-foreground">已开启</span>
          </div>
          <div className="flex items-center justify-between gap-4">
            <div>界面语言</div><span className="text-muted-foreground">简体中文</span>
          </div>
        </CardContent>
      </Card>

      <Card>
        <CardContent className="flex flex-col gap-2 pt-4 text-sm">
          <div className="font-medium">窗口与托盘</div>
          <p className="text-muted-foreground">
            关掉窗口不会退出程序，托盘还留着。点托盘图标看小浮窗（连接状态、Muse
            的进度和正在干什么），右键托盘可以打开大窗口或退出。
          </p>
          <p className="text-muted-foreground">
            开机自启在上面「常规」里开关。
          </p>
        </CardContent>
      </Card>

      <Card>
        <CardContent className="flex flex-col gap-2 pt-4 text-sm">
          <div className="font-medium">关于</div>
          <p className="text-muted-foreground">
            MuseBridge 把任意一个 Muse 账号连到这台电脑：EasyTier
            是主通道、Tailscale 是备用通道，网关是唯一的门，1MCP
            是本地的手。批准在 Muse
            里完成；网关管账号、工作区、工具档位和强制汇报。
          </p>
          <p className="text-muted-foreground">
            字体：系统字体（Segoe UI / 微软雅黑 / 苹方，等宽用 Consolas），不打包网页字体。
          </p>
        </CardContent>
      </Card>
    </div>
  );
}
