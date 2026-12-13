import { useCallback, useEffect, useState } from "react";
import { toast } from "@/lib/toast";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import { Input } from "@/components/ui/input";
import { useConfirm } from "@/components/confirm-dialog";
import { getJson, postJson } from "@/lib/api";
import { useLoad } from "@/lib/use-load";
import { LoadError, LoadSkeleton, StaleBanner } from "@/components/async-state";
import { StatusDot } from "@/components/status-dot";

/* 账号页 = 矩阵节点总控页（docs/accounts-page-design.md 第一步）：
 * 页首真实汇总，待处理区（有才显示）+ 已接入账号区（在线优先排序），
 * 一行一个连接（头像/名字/状态点/最后活动/当前任务/权限人话），
 * 点行展开改权限和工作区，停用/移除按钮直接可见。
 * 虚拟 IP/心跳/矩阵开关等 MuseMesh 真数据通了再点亮，不造假占位。
 * 添加 = 发邀请：点一下就生成接入提示词并自动复制，不填名字不选目录；
 * 对方敲门自报名字头像设备后，这一行变成待批准（只出现一次），
 * 批准时才选权限（默认只读、执行不勾）与工作区。 */

type Scopes = { search: boolean; read: boolean; write: boolean; exec: boolean };
type Account = {
  id: string; name: string; scopes: Scopes; roots: string[];
  state: "online" | "offline" | "disabled";
  running_tasks: number; last_activity?: string; current_task?: string;
  avatar_url?: string; device?: string; has_access_key?: boolean;
  network_enabled?: boolean;
};
type Stage = "waiting_join" | "waiting_approval" | "joining" | "rejected" | "cancelled" | "expired";
type Pending = {
  id: string; name: string; stage: Stage;
  scopes: Scopes; roots: string[];
  reported_name?: string; avatar_url?: string; device?: string;
  expires_at: string;
};

const READ_ONLY: Scopes = { search: true, read: true, write: false, exec: false };
const SCOPES = [
  { key: "search", label: "搜索" }, { key: "read", label: "读" },
  { key: "write", label: "写" }, { key: "exec", label: "执行" },
] as const;
const COLORS = ["var(--primary)", "var(--tile-3)", "var(--tile-2)", "var(--tile-4)", "var(--tile-5)", "var(--tile-6)", "var(--tile-1)"];

function colorOf(name: string) {
  let h = 0;
  for (const c of name) h = (h * 31 + c.charCodeAt(0)) >>> 0;
  return COLORS[h % COLORS.length];
}

function Avatar({ name, url, dim }: { name: string; url?: string; dim?: boolean }) {
  const cls = `size-10 shrink-0 rounded-full ${dim ? "opacity-50" : ""}`;
  if (url) return <img src={url} alt={name} className={`${cls} object-cover`} />;
  return (
    <span className={`${cls} flex items-center justify-center text-base font-semibold text-primary-foreground`}
      style={{ background: colorOf(name) }}>
      {name.slice(0, 1)}
    </span>
  );
}


function ago(iso?: string): string {
  if (!iso) return "还没活动过";
  const s = Math.max(0, (Date.now() - new Date(iso).getTime()) / 1000);
  if (s < 90) return "刚刚活动";
  if (s < 3600) return `${Math.round(s / 60)} 分钟前活动`;
  if (s < 86400) return `${Math.round(s / 3600)} 小时前活动`;
  return `${Math.round(s / 86400)} 天前活动`;
}

function countdown(expiresAt: string, now: number): string {
  const s = Math.max(0, Math.floor((new Date(expiresAt).getTime() - now) / 1000));
  return `${Math.floor(s / 60)}:${String(s % 60).padStart(2, "0")}`;
}

/* 权限人话一行：「能读能写不能执行 · 工作区：MuseBridge-v03」 */
function permText(scopes: Scopes, roots: string[], workspace: string): string {
  const can = SCOPES.filter((s) => scopes[s.key]).map((s) => s.label);
  const cannot = (["write", "exec"] as const).filter((k) => !scopes[k])
    .map((k) => (k === "write" ? "写" : "执行"));
  let text = can.length ? `能${can.join("能")}` : "什么都不能做";
  if (cannot.length) text += `，不能${cannot.join("、不能")}`;
  const norm = (p: string) => p.replace(/[\\/]+$/, "").toLowerCase();
  if (roots.length === 1 && workspace && norm(roots[0]) === norm(workspace)) {
    return `${text} · 工作区：全部项目`;
  }
  const names = roots.map((r) => r.replace(/[\\/]+$/, "").split(/[\\/]/).pop() || r);
  return `${text} · 工作区：${names.join("、")}`;
}

/* 目录编辑时显示相对工作区的写法，保存时后端自动拼回绝对路径。 */
function relRoots(roots: string[], workspace: string): string {
  const norm = (p: string) => p.replace(/[\\/]+$/, "");
  return roots.map((r) => {
    if (workspace && norm(r).toLowerCase() === norm(workspace).toLowerCase()) return "";
    if (workspace && norm(r).toLowerCase().startsWith(norm(workspace).toLowerCase() + "\\")) {
      return norm(r).slice(norm(workspace).length + 1);
    }
    return r;
  }).filter(Boolean).join("\n");
}
const rootsList = (roots: string) => roots.split("\n").map((x) => x.trim()).filter(Boolean);

function ScopePicker({ scopes, setScopes }: { scopes: Scopes; setScopes: (s: Scopes) => void }) {
  return (
    <div className="flex flex-wrap items-center gap-4">
      {SCOPES.map((s) => (
        <label key={s.key} className="flex cursor-pointer items-center gap-2 text-sm">
          <Checkbox checked={scopes[s.key]}
            onCheckedChange={(z) => setScopes({ ...scopes, [s.key]: z === true })} />
          {s.label}
        </label>
      ))}
      <span className="text-sm text-muted-foreground">「执行」= 能跑命令，权限最大，默认不给</span>
    </div>
  );
}

/* 组网开关：开 = 允许 MuseMesh 节点工具自动组网进 Link；
 * 关 = 它自己装 EasyTier 进 Link。默认关。MuseMesh 还没上线，
 * 开关现在只记录选择，不会自动组网（字段 network_enabled 不变）。 */
function NetworkPicker({ enabled, setEnabled }: { enabled: boolean; setEnabled: (v: boolean) => void }) {
  return (
    <div className="flex flex-col gap-1">
      <label className="flex cursor-pointer items-center gap-2 text-sm">
        <Checkbox checked={enabled}
          onCheckedChange={(z) => setEnabled(z === true)} />
        允许 MuseMesh 节点工具自动组网进 Link
      </label>
      <div className="text-sm text-muted-foreground">
        默认关。MuseMesh 节点工具还没上线，开着也只记录这个选择、不会自动组网；关着时它自己装 EasyTier 进 Link 敲门。
      </div>
    </div>
  );
}

/* roots 为 null 表示还没选（批准新账号时用）：没选不等于全部项目，
 * 必须亲手点一个项目、或亲手点「全部项目」，才能确认批准。
 * 编辑已有账号时 roots 始终是字符串（空字符串 = 全部项目）。 */
function WorkspacePicker({ roots, setRoots }: { roots: string | null; setRoots: (r: string) => void }) {
  const [newName, setNewName] = useState("");
  // A failed folder load must not look like "no projects exist":
  // that would steer the user into picking 全部项目 by mistake.
  const wsLoad = useLoad(() => getJson<{ folders?: string[]; recent?: string[] }>("/local/v1/workspaces"));
  const folders = wsLoad.data?.folders ?? [];
  const recent = wsLoad.data?.recent ?? [];
  const loadWs = () => wsLoad.reload();
  const chip = (name: string, label?: string) => (
    <button key={name} type="button" onClick={() => setRoots(name)}
      className={`rounded-full border px-3 py-1 text-sm ${roots === name ? "bg-primary text-primary-foreground" : "hover:bg-muted/60"}`}>
      {label ?? name}
    </button>
  );
  return (
    <div className="flex flex-col gap-2">
      <label className="text-sm font-medium">工作区（它只能在这个项目文件夹里干活）</label>
      {recent.length > 0 && (
        <div className="flex flex-wrap items-center gap-2">
          <span className="text-xs text-muted-foreground">最近用过</span>
          {recent.map((f) => chip(f))}
        </div>
      )}
      {wsLoad.status === "loading" && <div className="text-sm text-muted-foreground">正在加载项目文件夹…</div>}
      {wsLoad.status === "error" && <LoadError title="项目文件夹列表" error={wsLoad.error} onRetry={loadWs} />}
      {wsLoad.status === "stale" && <StaleBanner error={wsLoad.error} onRetry={loadWs} />}
      <div className="flex max-h-32 flex-wrap gap-2 overflow-auto">
        {chip("", "全部项目")}
        {folders.map((f) => chip(f))}
      </div>
      <div className="flex items-center gap-2">
        <Input value={newName} placeholder="新建项目文件夹名" aria-label="新建项目文件夹名" className="w-52"
          onChange={(e) => setNewName(e.target.value)} />
        <Button size="sm" variant="outline" disabled={!newName.trim()} onClick={async () => {
          try {
            await postJson("/local/v1/workspaces/create", { name: newName.trim() });
            setRoots(newName.trim()); setNewName(""); loadWs();
            toast.success("项目文件夹已建好并选为工作区");
          } catch (e) { toast.error((e as Error).message); }
        }}>新建并选它</Button>
      </div>
      {roots === null && <div className="text-sm text-warn-foreground">还没选工作区：点一个项目名，或者明确点「全部项目」。没选不能确认批准。</div>}
      {roots === "" && <div className="text-sm text-warn-foreground">⚠ 选了「全部项目」= 所有项目都给它。只想给某个项目，点上面的项目名。</div>}
    </div>
  );
}

const STAGE_ORDER: Record<Stage, number> = {
  waiting_approval: 0, joining: 1, waiting_join: 2, rejected: 3, expired: 4, cancelled: 5,
};
const TERMINAL: Stage[] = ["rejected", "cancelled", "expired"];
const TERMINAL_TEXT: Record<string, string> = {
  rejected: "你拒绝了这次接入，没有建账号",
  cancelled: "邀请已取消，对方再用也进不来",
  expired: "邀请过期了，对方没来得及加入",
};

export default function Accounts() {
  const confirm = useConfirm();
  const accountsLoad = useLoad(
    () => getJson<{ accounts?: Account[]; pending?: Pending[]; workspace?: string }>("/local/v1/accounts"),
    { pollMs: 2500 },
  );
  const accounts = accountsLoad.data ? (accountsLoad.data.accounts ?? []) : null;
  const pending = [...(accountsLoad.data?.pending ?? [])].sort(
    (a, b) => STAGE_ORDER[a.stage] - STAGE_ORDER[b.stage]);
  const workspace = accountsLoad.data?.workspace ?? "";
  /* 已接入排序：在线 > 离线 > 已停用，同组按最后活动倒序
   * （没活动过的排同组最后）。汇总数字全部实时计数，不写死。 */
  const STATE_ORDER = { online: 0, offline: 1, disabled: 2 } as const;
  const activityAt = (a: Account) =>
    (a.last_activity ? Date.parse(a.last_activity) : 0) || 0;
  const sortedAccounts = [...(accounts ?? [])].sort((a, b) =>
    STATE_ORDER[a.state] - STATE_ORDER[b.state] ||
    activityAt(b) - activityAt(a));
  const countOf = (state: Account["state"]) =>
    (accounts ?? []).filter((a) => a.state === state).length;
  const [busy, setBusy] = useState(false);
  const [now, setNow] = useState(() => Date.now());
  // 展开中的行：账号 id（改权限和工作区）或待批准 id（选权限和工作区后允许）
  const [openId, setOpenId] = useState<string | null>(null);
  const [edit, setEdit] = useState<{ name: string; scopes: Scopes; roots: string; network: boolean } | null>(null);
  const [approve, setApprove] = useState<{ scopes: Scopes; roots: string | null; network: boolean }>({ scopes: READ_ONLY, roots: null, network: false });

  const { reload: reloadAccounts } = accountsLoad;
  const load = useCallback(() => reloadAccounts(), [reloadAccounts]);
  useEffect(() => {
    const tick = setInterval(() => setNow(Date.now()), 1000);
    return () => clearInterval(tick);
  }, []);

  const invite = async (replaceId?: string) => {
    setBusy(true);
    try {
      const r = await postJson("/local/v1/accounts/add", {});
      // Clipboard can fail (focus/permission); never claim "已复制"
      // unless the write actually landed. The invite itself is
      // valid either way — the waiting row can re-copy it.
      let copied = true;
      try { await navigator.clipboard.writeText(r.copy_text); }
      catch { copied = false; }
      if (replaceId) await postJson(`/local/v1/pairing/${replaceId}/cancel`).catch(() => {});
      if (copied) toast.success("接入提示词已复制，粘贴给要接入的 Muse 就行");
      else toast.error("邀请已生成，但接入提示词没复制上（剪贴板被拦）。在下面「等待加入」那一行点「重新复制接入提示词」");
      load();
    } catch (e) { toast.error(`发邀请失败：${(e as Error).message}`); }
    setBusy(false);
  };

  const recopy = async (p: Pending) => {
    let r;
    try {
      r = await postJson(`/local/v1/pairing/${p.id}/copy`);
    } catch (e) { toast.error((e as Error).message); load(); return; }
    try {
      await navigator.clipboard.writeText(r.copy_text);
      toast.success("接入提示词已重新复制");
    } catch {
      toast.error("没复制上（剪贴板被拦），点页面任意处让窗口获得焦点，再点一次「重新复制接入提示词」");
    }
  };

  const cancelInvite = async (p: Pending) => {
    try {
      await postJson(`/local/v1/pairing/${p.id}/cancel`);
      toast.success(TERMINAL.includes(p.stage) ? "已清除" : "邀请已取消");
      load();
    } catch (e) { toast.error(`操作失败：${(e as Error).message}`); }
  };

  const decide = async (p: Pending, ok: boolean) => {
    if (ok && approve.roots === null) {
      toast.error("还没选工作区，先点一个项目，或者明确点「全部项目」");
      return;
    }
    try {
      await postJson(`/local/v1/pairing/${p.id}/${ok ? "approve" : "reject"}`,
        ok ? { ...approve.scopes, roots: rootsList(approve.roots ?? ""), network_enabled: approve.network } : undefined);
      toast.success(ok
        ? `已允许「${p.reported_name || p.name}」接入，在它那一行点复制接入密钥，填进它弹出的连接卡`
        : `已拒绝「${p.reported_name || p.name}」，没有建账号`);
      setOpenId(null);
      setTimeout(load, 1000); load();
    } catch (e) { toast.error(`操作失败：${(e as Error).message}`); load(); }
  };

  const saveEdit = async (a: Account) => {
    if (!edit) return;
    try {
      await postJson(`/local/v1/accounts/${a.id}/update`, {
        name: edit.name.trim(), ...edit.scopes,
        roots: rootsList(edit.roots), network_enabled: edit.network,
      });
      toast.success("已保存，立刻生效");
      setOpenId(null); load();
    } catch (e) { toast.error(`保存失败：${(e as Error).message}`); }
  };

  const toggleDisabled = async (a: Account) => {
    const disabling = a.state !== "disabled";
    try {
      await postJson(`/local/v1/accounts/${a.id}/${disabling ? "disable" : "enable"}`);
      toast.success(disabling
        ? `已停用「${a.name}」，它立刻不能再操作这台电脑，点启用可恢复`
        : `已启用「${a.name}」`);
      load();
    } catch (e) { toast.error(`操作失败：${(e as Error).message}`); load(); }
  };

  const removeAccount = async (a: Account) => {
    if (!(await confirm({
      key: "remove-account", title: `移除「${a.name}」？`,
      description: "移除后它的接入密钥立刻失效，账号记录一并删掉，不能恢复。只是暂时不让它用，点停用就行。",
      confirmLabel: "移除", destructive: true,
    }))) return;
    try {
      await postJson(`/local/v1/accounts/${a.id}/remove`);
      toast.success(`已移除「${a.name}」`);
      setOpenId(null); load();
    } catch (e) { toast.error(`移除失败：${(e as Error).message}`); load(); }
  };

  const copyAccessKey = async (a: Account, reset = false) => {
    if (reset && !(await confirm({ key: "reset-key", title: `重置「${a.name}」的接入密钥？`, description: "旧密钥立刻失效，需要把新密钥重新填进它的连接器卡。", confirmLabel: "重置", destructive: true }))) return;
    let r;
    try {
      r = await postJson(`/local/v1/accounts/${a.id}/access-key${reset ? "/reset" : ""}`);
    } catch (e) { toast.error((e as Error).message); load(); return; }
    try {
      await navigator.clipboard.writeText(r.access_key);
      toast.success("接入密钥已复制，粘贴到 Muse 弹出的连接卡里");
    } catch {
      toast.error("接入密钥没复制上（剪贴板被拦），点页面任意处让窗口获得焦点，再点一次「复制接入密钥」");
    }
    load();
  };

  // Unsaved edit guard: switching rows (or collapsing) with a
  // dirty edit asks first instead of silently discarding it.
  const editDirty = (a: Account) =>
    !!edit && openId === a.id &&
    (edit.name !== a.name || edit.network !== !!a.network_enabled ||
      edit.roots !== relRoots(a.roots, workspace) ||
      SCOPES.some((s) => edit.scopes[s.key] !== a.scopes[s.key]));
  const guardSwitch = async (from: Account | undefined): Promise<boolean> => {
    if (!from || !editDirty(from)) return true;
    return confirm({
      key: "discard-account-edit", title: `放弃对「${from.name}」的未保存修改？`,
      description: "权限、工作区等改动还没保存，切换后会丢掉。想保留先点「保存，立刻生效」。",
      confirmLabel: "放弃修改", destructive: true,
    });
  };

  const empty = accounts !== null && accounts.length === 0 && pending.length === 0;

  return (
    <div className="flex flex-col gap-4">
      <div className="flex flex-wrap items-center gap-3">
        {!empty && accounts !== null && (
          <>
            <Button disabled={busy} onClick={() => invite()}>
              {busy ? "发邀请中…" : "添加账号"}
            </Button>
            <span className="text-sm text-muted-foreground">
              {accounts.length} 个账号 · {countOf("online")} 在线 · {countOf("offline")} 离线 · {countOf("disabled")} 已停用
            </span>
          </>
        )}
      </div>

      {accountsLoad.status === "stale" && (
        <StaleBanner error={accountsLoad.error} onRetry={load} />
      )}
      {accountsLoad.status === "loading" ? <LoadSkeleton className="h-32" />
        : accounts === null ? (
          <LoadError title="账号列表" error={accountsLoad.error} onRetry={load} />
        ) : empty ? (
        <div className="flex min-h-[62vh] flex-col items-center justify-center gap-6 text-center">
          <div className="max-w-md text-base text-muted-foreground">
            还没有 Muse 连着这台电脑。点添加，把接入提示词粘贴给它，
            它敲门后你在这里点允许，就能连上。
          </div>
          <Button size="lg" disabled={busy} onClick={() => invite()}>
            {busy ? "发邀请中…" : "添加账号"}
          </Button>
        </div>
      ) : (
        <>
        {pending.length > 0 && (
        <section aria-label="待处理" className="flex flex-col gap-2">
          <h2 className="text-sm font-semibold">待处理（{pending.length}）</h2>
          <div className="overflow-hidden rounded-xl border">
          {pending.map((p) => {
            const displayName = p.reported_name || p.name;
            if (p.stage === "waiting_approval") {
              const open = openId === p.id;
              return (
                <div key={p.id} className="border-b border-warn/40 bg-warn-bg last:border-b-0">
                  <div className="flex flex-wrap items-center gap-3 px-4 py-3">
                    <Avatar name={displayName} url={p.avatar_url} />
                    <div className="min-w-0 flex-1 basis-48">
                      <div className="flex flex-wrap items-center gap-2 font-medium">
                        {displayName}
                        <Badge variant="warn">待批准</Badge>
                        {p.device && <span className="text-sm font-normal text-muted-foreground">设备 {p.device}</span>}
                      </div>
                      <div className="text-sm text-muted-foreground">
                        正在请求操作这台电脑，选好权限和工作区再允许
                      </div>
                    </div>
                    <Button size="sm" onClick={() => {
                      setApprove({ scopes: READ_ONLY, roots: null, network: false });
                      setOpenId(open ? null : p.id);
                    }}>查看并批准</Button>
                    <Button size="sm" variant="destructive-outline" onClick={async () => {
                      if (await confirm({ key: "reject-pairing", title: `拒绝「${displayName}」接入？`, description: "拒绝后不会建账号，对方这次敲门作废；想再接入需要重新发邀请。", confirmLabel: "拒绝", destructive: true })) decide(p, false);
                    }}>拒绝</Button>
                  </div>
                  {open && (
                    <div className="flex flex-col gap-3 border-t border-warn/30 px-4 py-3">
                      <ScopePicker scopes={approve.scopes}
                        setScopes={(s) => setApprove({ ...approve, scopes: s })} />
                      <NetworkPicker enabled={approve.network}
                        setEnabled={(v) => setApprove({ ...approve, network: v })} />
                      <WorkspacePicker roots={approve.roots}
                        setRoots={(r) => setApprove({ ...approve, roots: r })} />
                      <div className="text-sm text-muted-foreground">
                        {approve.roots === null
                          ? "批准后：还没选工作区，选好这里会显示它能碰哪些项目"
                          : <>批准后：{permText(approve.scopes,
                              rootsList(approve.roots).length ? rootsList(approve.roots) : [workspace], workspace)}</>}
                      </div>
                      <div className="flex gap-2">
                        <Button size="sm" disabled={approve.roots === null} onClick={() => decide(p, true)}>确认允许接入</Button>
                        <Button size="sm" variant="ghost" onClick={() => setOpenId(null)}>再想想</Button>
                      </div>
                    </div>
                  )}
                </div>
              );
            }
            if (p.stage === "waiting_join" || p.stage === "joining") {
              return (
                <div key={p.id} className="flex flex-wrap items-center gap-3 border-b border-dashed px-4 py-3 last:border-b-0">
                  <Avatar name={p.stage === "joining" ? displayName : "？"} url={p.avatar_url} dim />
                  <div className="min-w-0 flex-1 basis-48">
                    <div className="font-medium">
                      {p.stage === "joining" ? displayName : "等待加入"}
                    </div>
                    <div className="text-sm text-muted-foreground">
                      {p.stage === "joining"
                        ? "已允许，正在生成接入密钥…"
                        : <>邀请已发出 · 等待对方加入 · 还剩 {countdown(p.expires_at, now)} 过期</>}
                    </div>
                  </div>
                  {p.stage === "waiting_join" && (
                    <div className="flex w-full flex-wrap gap-2 pl-12">
                      <Button size="sm" variant="outline" onClick={() => recopy(p)}>重新复制接入提示词</Button>
                      <Button size="sm" variant="ghost" onClick={() => cancelInvite(p)}>取消邀请</Button>
                    </div>
                  )}
                </div>
              );
            }
            return (
              <div key={p.id} className="flex flex-wrap items-center gap-3 border-b px-4 py-3 opacity-80 last:border-b-0">
                <Avatar name={displayName} url={p.avatar_url} dim />
                <div className="min-w-0 flex-1 basis-48">
                  <div className="font-medium">{p.reported_name || "未加入的邀请"}</div>
                  <div className="text-sm text-muted-foreground">{TERMINAL_TEXT[p.stage]}</div>
                </div>
                <Button size="sm" variant="outline" disabled={busy} onClick={() => invite(p.id)}>
                  重新邀请
                </Button>
                <Button size="sm" variant="ghost" onClick={() => cancelInvite(p)}>知道了</Button>
              </div>
            );
          })}
          </div>
        </section>
        )}
        <section aria-label="已接入账号" className="flex flex-col gap-2">
          <h2 className="text-sm font-semibold">已接入账号（{sortedAccounts.length}）</h2>
          <div className="overflow-hidden rounded-xl border">
          {sortedAccounts.length === 0 && (
            <div className="px-4 py-3 text-sm text-muted-foreground">还没有已接入的账号</div>
          )}
          {sortedAccounts.map((a) => {
            const open = openId === a.id;
            const dotTone = a.state === "online" ? "ok" as const
              : a.state === "disabled" ? "bad" as const : "muted" as const;
            const stateText = a.state === "online" ? "在线"
              : a.state === "disabled" ? "已停用" : "离线";
            return (
              <div key={a.id} className="border-b last:border-b-0">
                <div className="flex flex-wrap items-center gap-3 px-4 py-3 hover:bg-muted/50">
                  {/* 账号行是真按钮：键盘可达、读屏可辨，不再是 div 点击 */}
                  <button type="button" aria-expanded={open}
                    aria-label={`${a.name}，${stateText}，${open ? "收起设置" : "展开设置"}`}
                    className="flex min-w-0 flex-1 items-center gap-3 text-left"
                    onClick={async () => {
                      const from = accounts.find((x) => x.id === openId);
                      if (!(await guardSwitch(from))) return;
                      if (open) { setOpenId(null); setEdit(null); return; }
                      setEdit({ name: a.name, scopes: a.scopes, roots: relRoots(a.roots, workspace), network: !!a.network_enabled });
                      setOpenId(a.id);
                    }}>
                  <span className="relative shrink-0">
                    <Avatar name={a.name} url={a.avatar_url} dim={a.state === "disabled"} />
                    <StatusDot tone={dotTone} size="md" className="absolute right-0 bottom-0 size-3 border-2 border-background" />
                  </span>
                  <div className="min-w-0 flex-1">
                    <div className="flex flex-wrap items-center gap-2 font-medium">
                      {a.name}
                      <span className="text-sm font-normal text-muted-foreground">{stateText}</span>
                      {a.running_tasks > 0 && <Badge variant="outline">{a.running_tasks} 个任务进行中</Badge>}
                    </div>
                    <div title={permText(a.scopes, a.roots, workspace)} className="line-clamp-2 text-sm break-words text-muted-foreground">
                      {ago(a.last_activity)} · {permText(a.scopes, a.roots, workspace)}
                    </div>
                    {(a.current_task || a.device) && (
                      <div className="flex min-w-0 items-baseline gap-2 text-sm text-muted-foreground">
                        {a.current_task && (
                          <span title={a.current_task} className="min-w-0 truncate">正在做：{a.current_task}</span>
                        )}
                        {a.device && <span className="shrink-0 text-xs">设备 {a.device}</span>}
                      </div>
                    )}
                  </div>
                  </button>
                  {a.has_access_key && (
                    <span className="flex w-full shrink-0 flex-col items-start gap-1 pl-12 sm:w-auto sm:items-end sm:pl-0">
                      <Button size="sm" variant="outline" title="复制后粘贴到 Muse 弹出的连接卡里；复制只走剪贴板，不显示明文" onClick={() => copyAccessKey(a)}>
                        复制接入密钥
                      </Button>
                      <span className="hidden text-xs text-muted-foreground sm:inline">复制后粘贴到连接卡</span>
                    </span>
                  )}
                </div>
                {open && edit && (
                  <div className="flex flex-col gap-3 border-t bg-muted/40 px-4 py-3">
                    <div className="flex flex-col gap-2">
                      <label className="text-sm font-medium">名字</label>
                      <Input value={edit.name} className="w-52"
                        onChange={(e) => setEdit({ ...edit, name: e.target.value })} />
                    </div>
                    <div className="flex flex-col gap-2">
                      <label className="text-sm font-medium">权限</label>
                      <ScopePicker scopes={edit.scopes}
                        setScopes={(s) => setEdit({ ...edit, scopes: s })} />
                    </div>
                    <NetworkPicker enabled={edit.network}
                      setEnabled={(v) => setEdit({ ...edit, network: v })} />
                    <WorkspacePicker roots={edit.roots} setRoots={(r) => setEdit({ ...edit, roots: r })} />
                    <div className="text-sm text-muted-foreground">
                      保存后：{permText(edit.scopes,
                        rootsList(edit.roots).length ? rootsList(edit.roots) : [workspace], workspace)}
                    </div>
                    <div className="flex flex-wrap gap-2">
                      <Button size="sm" onClick={() => saveEdit(a)}>保存，立刻生效</Button>
                      <Button size="sm" variant="ghost" onClick={async () => { if (await guardSwitch(a)) { setOpenId(null); setEdit(null); } }}>取消</Button>
                    </div>
                    <div className="flex flex-wrap gap-2 border-t pt-3">
                      <Button size="sm" variant="outline" onClick={() => toggleDisabled(a)}>
                        {a.state === "disabled" ? "启用这个账号" : "停用这个账号"}
                      </Button>
                      <Button size="sm" variant="outline" onClick={() => copyAccessKey(a, true)}>
                        重置接入密钥
                      </Button>
                      <Button size="sm" variant="destructive-outline" onClick={() => removeAccount(a)}>
                        移除这个账号
                      </Button>
                    </div>
                  </div>
                )}
              </div>
            );
          })}
          </div>
        </section>
        </>
      )}
    </div>
  );
}
