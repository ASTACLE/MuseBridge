import { useState } from "react";
import { toast } from "@/lib/toast";
import { useStatus } from "@/lib/status";
import { Button } from "@/components/ui/button";
import { Switch } from "@/components/ui/switch";
import { Input } from "@/components/ui/input";
import { Card, CardContent } from "@/components/ui/card";
import { errorText, getJson, postJson, type OkResponse } from "@/lib/api";
import { useLoad } from "@/lib/use-load";
import { LoadError, StaleBanner } from "@/components/async-state";
import { useConfirm } from "@/components/confirm-dialog";

type SettingsData = {
  repo_url?: string;
  osaka_gateway_url?: string;
  auto_continue: boolean;
  approval_mode?: string;
  link_secret_set?: boolean;
  link_network_name?: string;
  link_peers?: string[];
  sandbox_enabled?: boolean;
  net_allowlist?: string[];
};

type ReviewerNode = {
  token_id: string; name?: string; node_name?: string; role?: string;
  online?: boolean; mesh?: { file_transfer?: boolean };
};

type SecurityStats = {
  policy: { allowed: number; asked: number; denied: number; granted: number; approved: number; rejected: number; replayed: number; auto_approved?: number; review_approved?: number; review_rejected?: number };
  auto_paused?: boolean;
  review_queue_depth?: number;
  reviewer_online?: boolean;
  reviewer_last_seen?: string | null;
  approval_pass_rate: number;
  stall_false_alarm_rate: number;
  stall: { episodes: number; false_alarms: number };
};

/* Settings: real facts only, no fake switches. Mode and tool tiers
 * live on the Access page （接入配置）; theme lives in the header toggle. */
export default function Settings() {
  const confirm = useConfirm();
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
  const [linkPeersEdit, setLinkPeersEdit] = useState<string | null>(null);
  const [repoEdit, setRepoEdit] = useState<string | null>(null);
  const [osakaEdit, setOsakaEdit] = useState<string | null>(null);
  const repo = repoEdit ?? settingsLoad.data?.repo_url ?? "";
  const osakaEntry = osakaEdit ?? settingsLoad.data?.osaka_gateway_url ?? "";
  const approvalMode = settingsLoad.data?.approval_mode === "auto" || settingsLoad.data?.approval_mode === "full"
    ? settingsLoad.data.approval_mode
    : settingsLoad.data?.auto_continue ? "auto" : "ask";
  const sandboxOn = settingsLoad.data?.sandbox_enabled ?? true;
  const statsLoad = useLoad<SecurityStats>(() => getJson<SecurityStats>("/local/v1/security-stats"), { pollMs: 5000 });
  /* Cloud reviewer provision: pick an online node, MB mints/
   * rotates the reviewer identity and delivers it as
   * reviewer-token.txt through the mesh file channel. The
   * plaintext never reaches this page. */
  const nodesLoad = useLoad<ReviewerNode[]>(
    () => getJson<{ nodes?: ReviewerNode[] }>("/local/v1/nodes").then((d) => d.nodes ?? []),
    { pollMs: 5000 },
  );
  const onlineNodes = (nodesLoad.data ?? []).filter((n) => n.online && n.role !== "reviewer");
  const [reviewerNodePick, setReviewerNodePick] = useState<string | null>(null);
  const reviewerNodeId = reviewerNodePick && onlineNodes.some((n) => n.token_id === reviewerNodePick)
    ? reviewerNodePick
    : onlineNodes.length === 1 ? onlineNodes[0].token_id : "";
  const reviewerNode = onlineNodes.find((n) => n.token_id === reviewerNodeId);
  const [provisioning, setProvisioning] = useState(false);
  const provisionReviewer = async () => {
    if (!reviewerNodeId || provisioning) return;
    setProvisioning(true);
    try {
      const out = await postJson<{ node_name?: string; created?: boolean }>("/local/v1/reviewer/provision", { node_id: reviewerNodeId });
      toast.success(`审查者身份已${out.created ? "创建" : "轮换"}并下发到「${out.node_name ?? reviewerNode?.name ?? "所选节点"}」，云端审查进程读 share/inbox/reviewer-token.txt 后开始轮询`);
      statsLoad.reload?.();
    } catch (e) { toast.error(`启用失败：${errorText(e)}`); }
    finally { setProvisioning(false); }
  };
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
  const linkPeers = linkPeersEdit ?? (settingsLoad.data?.link_peers ?? []).join(", ");
  const parseLinkPeers = (): string[] | null => {
    const peers = linkPeers.split(/[\s,，、]+/).map((x) => x.trim()).filter(Boolean);
    return peers.length > 0 && peers.every((x) => /^(tcp|udp):\/\//.test(x)) ? peers : null;
  };
  const saveLinkSecret = async (clear: boolean) => {
    if (!settingsReady) return;
    /* Unsaved peers ride along in the same POST: saving the
     * password alone used to persist it against the OLD peers
     * (or be refused for "no peers" while peers sat typed but
     * unsaved in the input above). Invalid unsaved peers abort
     * the whole save instead of silently dropping the edit. */
    const peersDirty = linkPeersEdit !== null &&
      linkPeersEdit !== (settingsLoad.data?.link_peers ?? []).join(", ");
    const peers = peersDirty ? parseLinkPeers() : null;
    if (peersDirty && peers === null) {
      toast.error("初始节点还没保存且格式不对：至少填一个 tcp:// 或 udp:// 开头的地址，改好再保存密码");
      return;
    }
    try {
      const saved = await postJson<{ link_secret_set: boolean; link_network_name?: string; link_peers?: string[] }>("/local/v1/settings/link-secret", {
        link_secret: clear ? "" : linkSecretEdit,
        ...(peers ? { link_peers: peers } : {}),
      });
      if (settingsLoad.data) settingsLoad.setData({ ...settingsLoad.data, link_secret_set: saved.link_secret_set, link_network_name: saved.link_network_name, link_peers: saved.link_peers });
      setLinkSecretEdit("");
      if (peers) setLinkPeersEdit(null);
      toast.success(clear ? "已清空 Link 密码，新账号批准时不会下发组网配置" : "已保存 Link 密码（加密存本机，不会再显示），批准新账号时自动下发组网配置");
    } catch (e) { toast.error(`保存失败：${errorText(e)}`); }
  };
  /* Initial nodes (peers) the new node dials to join Link.
   * Backend has no default node any more (hardcoded Osaka peer
   * removed): empty means unconfigured and saving a secret is
   * refused there, so the input lives here and empty state says
   * so plainly instead of implying a default exists. */
  const saveLinkPeers = async () => {
    if (!settingsReady) return;
    const peers = parseLinkPeers();
    if (peers === null) {
      toast.error("初始节点至少填一个 tcp:// 或 udp:// 开头的地址，多个用逗号隔开");
      return;
    }
    try {
      const saved = await postJson<{ link_secret_set: boolean; link_network_name?: string; link_peers?: string[] }>("/local/v1/settings/link-secret", {
        link_peers: peers,
      });
      if (settingsLoad.data) settingsLoad.setData({ ...settingsLoad.data, link_secret_set: saved.link_secret_set, link_network_name: saved.link_network_name, link_peers: saved.link_peers });
      setLinkPeersEdit(null);
      toast.success("已保存初始节点，批准新账号时随组网配置下发");
    } catch (e) { toast.error(`保存失败：${errorText(e)}`); }
  };
  const savePort = async () => {
    const n = Number(port);
    if (!Number.isInteger(n) || n < 1024 || n > 65535) {
      toast.error("端口填 1024–65535 之间的数字");
      return;
    }
    try {
      await postJson<OkResponse>("/local/v1/settings/port", { port: n });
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
    <div className="flex flex-col gap-4 pb-8">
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
                  await postJson<OkResponse>("/local/v1/onboard/autostart", { enabled: next });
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
            下面填的初始节点和这个密码）加密下发给它，不用再手动填。没有默认节点：
            初始节点没填时保存密码会被拒绝，新节点也组不了网。密码加密存在这台电脑上，
            保存后不会再显示出来；改密码时重新填一遍保存即可。
          </p>
          <label htmlFor="mb-setting-link-peers" className="font-medium">
            初始节点
            {settingsReady && (settingsLoad.data?.link_peers ?? []).length === 0 && (
              <span className="ml-2 text-xs font-normal text-warn-foreground">还没配置</span>
            )}
            {linkPeersEdit !== null && linkPeersEdit !== (settingsLoad.data?.link_peers ?? []).join(", ") && (
              <span className="ml-2 text-xs font-normal text-warn-foreground">未保存</span>
            )}
          </label>
          <div className="flex gap-2">
            <Input id="mb-setting-link-peers" aria-label="Link 初始节点" value={linkPeers} disabled={!settingsReady}
              onChange={(e) => setLinkPeersEdit(e.target.value)}
              placeholder={settingsReady ? "比如 tcp://203.0.113.10:443，多个用逗号隔开" : "正在加载…"} className="max-w-md" />
            <Button variant="outline" disabled={!settingsReady} onClick={saveLinkPeers}>保存节点</Button>
          </div>
          <p className="text-muted-foreground">
            EasyTier 监听地址（extra_addr）：{connection?.easytier?.addr
              ? `${connection.easytier.addr}${connection.easytier.listening ? "（监听中）" : "（未监听）"}`
              : "还没配置"}。这一项没有设置页开关，在 config.json 写 extra_addr
            或启动前设环境变量 MUSEBRIDGE_EXTRA_ADDR，重启后生效；没配时生成不了接入文本。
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


      <h2 className="text-sm font-semibold">审批档位</h2>
      <Card>
        <CardContent className="flex flex-col gap-2 text-sm">
          <div className="flex flex-col gap-1" role="radiogroup" aria-label="审批档位">
            {([
              ["ask", "默认审批 Ask for approval", "越界动作问你，批准卡在胶囊上方"],
              ["auto", "自动审查 Approve for me", "规则表明确安全直接批，灰区云端独立审查进程审查，敏感永不自批等你"],
              ["full", "完全允许 Full access", "多数动作不问直接放行；仍弹卡：读受保护路径、越界、跨节点；deny 硬线直接拒绝，沙箱开关独立"],
            ] as const).map(([value, label, desc]) => (
              <Button key={value} type="button" variant="ghost" role="radio" aria-checked={approvalMode === value}
                disabled={!settingsReady}
                className={"h-auto justify-start gap-3 rounded-xl px-3 py-2 text-left font-normal " + (approvalMode === value ? "bg-muted" : "hover:bg-muted/60")}
                onClick={async () => {
                  if (!settingsReady || approvalMode === value) return;
                  if (value === "full" && !(await confirm({ key: "full-access", title: "开启完全允许？", description: "多数动作不问直接放行，包括删除和联网发数据；仍弹卡问你：读受保护路径、越界、跨节点。deny 硬线直接拒绝，沙箱开关独立不变。随时可切回。", confirmLabel: "开启完全允许", destructive: true }))) return;
                  try {
                    const saved = await postJson<SettingsData>("/local/v1/settings", { approval_mode: value });
                    settingsLoad.setData(saved);
                    toast.success(value === "full" ? "完全允许已开：多数不问；读受保护路径/越界/跨节点仍弹卡，deny 硬线直接拒绝"
                      : value === "auto" ? "自动审查已开" : "默认审批：越界都问你");
                  } catch { toast.error("保存失败"); }
                }}>
                <span className={"flex size-5 shrink-0 items-center justify-center rounded-full border " + (approvalMode === value ? "border-primary" : "")}>
                  {approvalMode === value && <span className="size-2.5 rounded-full bg-primary" />}
                </span>
                <span className="min-w-0 flex-1">
                  <span className={"block font-medium " + (value === "full" ? "text-warn-foreground" : "")}>{label}</span>
                  <span className="block text-muted-foreground">{desc}</span>
                </span>
              </Button>
            ))}
          </div>
          {approvalMode === "full" && (
            <p className="rounded-xl bg-warn-bg/50 px-4 py-3 font-medium text-warn-foreground">
              完全允许正在生效：多数动作不问直接放行；仍弹卡问你：读受保护路径、越界、跨节点。deny 硬线直接拒绝，开启已记审计；沙箱开关在下面独立控制。
            </p>
          )}
          <p className="text-muted-foreground">
            自动审查的审查者是云端独立审查进程（不用副账号）：独立进程、独立上下文，只看卡面（你的原指令、计划当前步和完整动作），
            网关会拒绝申请动作的 token 裁决自己的卡；审查者身份只能看审查队列和裁决，碰不了文件、执行和组网，
            reviewer-token.txt 已列为受保护路径，经网关读/写该令牌文件会被拦截。
            如实说明边界：它和干活的 Muse 在同一台云端机器、同一个用户下运行，这不是密码学隔离——能直接读云端本地文件或进程的人仍可能拿到令牌，靠的是本机文件权限和不外泄；
            deny/never 类动作服务端会在裁决时复检，审查者批不了。没人审查就等你，不无审查放行；连续拒绝 3 次自动暂停。沙箱与审批档位分开，改档位不动沙箱。
            {statsLoad.data && typeof statsLoad.data.reviewer_online === "boolean" ? (
              statsLoad.data.reviewer_online
                ? ` 审查者在线（最近 5 分钟内有轮询），待审查队列 ${statsLoad.data.review_queue_depth ?? 0} 条。`
                : ` 审查者未接入（最近 5 分钟内没人轮询审查队列），待审查队列 ${statsLoad.data.review_queue_depth ?? 0} 条；灰区会等你批准，不会自动批。`
            ) : statsLoad.data ? " 审查者状态未知（接口没返回）。" : " 审查者状态加载中…"}
          </p>
          <div className="flex flex-col gap-2">
            <div className="font-medium">云端独立审查进程</div>
            <p className="text-muted-foreground">
              一键创建或轮换审查者身份，并经文件互传下发到所选在线节点（reviewer-token.txt，落到节点 share/inbox/）。
              令牌明文不会显示在这页；再次点击即轮换，旧令牌立刻失效。目标节点要在线且文件互传档位已开。
            </p>
            <div className="flex flex-wrap items-center gap-2">
              <select
                aria-label="审查进程下发节点"
                className="h-9 max-w-xs rounded-lg border border-input bg-background px-2 text-sm disabled:opacity-50"
                value={reviewerNodeId}
                disabled={onlineNodes.length === 0 || provisioning}
                onChange={(e) => setReviewerNodePick(e.target.value)}
              >
                {onlineNodes.length === 0 && <option value="">没有在线节点</option>}
                {onlineNodes.length > 1 && reviewerNodeId === "" && <option value="">选一个在线节点</option>}
                {onlineNodes.map((n) => (
                  <option key={n.token_id} value={n.token_id}>
                    {n.node_name && n.node_name !== n.name ? `${n.name}（${n.node_name}）` : n.name}
                  </option>
                ))}
              </select>
              <Button variant="outline" disabled={!reviewerNodeId || provisioning} onClick={() => void provisionReviewer()}>
                {provisioning ? "下发中…" : "一键启用/轮换审查者"}
              </Button>
            </div>
            <p className="text-muted-foreground">
              {!nodesLoad.data
                ? "在线节点加载中…"
                : onlineNodes.length === 0
                  ? "现在没有在线节点：先让云端节点的 MuseMesh 上线，再回来启用。"
                  : onlineNodes.length === 1
                    ? `只有一个在线节点，已默认选「${onlineNodes[0].name}」。`
                    : `有 ${onlineNodes.length} 个在线节点，选审查进程跑在哪个节点上。`}
              {reviewerNode && reviewerNode.mesh?.file_transfer === false
                ? " 所选节点的文件互传没开：先在节点总控把档位开到「可传文件」或以上，否则下发会被拒绝。"
                : ""}
            </p>
          </div>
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
              审批重放拦截 {statsLoad.data.policy.replayed} 次 ·
              自动审查：规则直批 {statsLoad.data.policy.auto_approved ?? 0} · 审查进程批 {statsLoad.data.policy.review_approved ?? 0} ·
              审查转你 {statsLoad.data.policy.review_rejected ?? 0}
              {statsLoad.data.auto_paused ? " · 已熔断暂停" : ""}
            </p>
          ) : (
            <p className="text-muted-foreground">安全统计加载中…</p>
          )}
          {statsLoad.data?.auto_paused && (
            <div className="flex items-center gap-2">
              <p className="flex-1 text-warn-foreground">审查进程连续拒绝 3 次，自动审查已暂停，批准请求都等你。</p>
              <Button variant="outline" onClick={async () => {
                try { await postJson<OkResponse>("/local/v1/auto-review/resume", {}); toast.success("自动审查已恢复"); statsLoad.reload?.(); }
                catch { toast.error("恢复失败"); }
              }}>恢复自动审查</Button>
            </div>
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
