import { useCallback, useEffect, useState } from "react";
import { toast } from "sonner";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import { Input } from "@/components/ui/input";
import { Skeleton } from "@/components/ui/skeleton";
import { useConfirm } from "@/components/confirm-dialog";

/* 账号页 = 连接列表。管的是「哪些 Muse 连着这台电脑」：
 * 一行一个连接（头像/名字/状态点/最后活动/当前任务/权限人话），
 * 点行展开改权限和工作区，停用/移除按钮直接可见。
 * 添加 = 发邀请：点一下就生成接入提示词并自动复制，不填名字不选目录；
 * 对方敲门自报名字头像设备后，这一行变成待批准（只出现一次），
 * 批准时才选权限（默认只读、执行不勾）与工作区。 */

type Scopes = { search: boolean; read: boolean; write: boolean; exec: boolean };
type Account = {
  id: string; name: string; scopes: Scopes; roots: string[];
  state: "online" | "offline" | "disabled";
  running_tasks: number; last_activity?: string; current_task?: string;
  avatar_url?: string; device?: string; has_access_key?: boolean;
};
type Stage = "waiting_join" | "waiting_approval" | "joining" | "rejected" | "cancelled" | "expired";
type Pending = {
  id: string; name: string; stage: Stage;
  scopes: Scopes; roots: string[]; new_peers: string[];
  reported_name?: string; avatar_url?: string; device?: string;
  expires_at: string;
};

const READ_ONLY: Scopes = { search: true, read: true, write: false, exec: false };
const SCOPES = [
  { key: "search", label: "搜索" }, { key: "read", label: "读" },
  { key: "write", label: "写" }, { key: "exec", label: "执行" },
] as const;
const COLORS = ["#0a64d8", "#7c3aed", "#059669", "#d97706", "#dc2626", "#0891b2", "#db2777"];

function colorOf(name: string) {
  let h = 0;
  for (const c of name) h = (h * 31 + c.charCodeAt(0)) >>> 0;
  return COLORS[h % COLORS.length];
}

function Avatar({ name, url, dim }: { name: string; url?: string; dim?: boolean }) {
  const cls = `size-10 shrink-0 rounded-full ${dim ? "opacity-50" : ""}`;
  if (url) return <img src={url} alt={name} className={`${cls} object-cover`} />;
  return (
    <span className={`${cls} flex items-center justify-center text-base font-semibold text-white`}
      style={{ background: colorOf(name) }}>
      {name.slice(0, 1)}
    </span>
  );
}

async function post(url: string, body?: unknown, method = "POST") {
  const r = await fetch(url, {
    method, headers: { "Content-Type": "application/json" },
    body: body ? JSON.stringify(body) : undefined,
  });
  if (!r.ok) throw new Error((await r.text()).trim());
  return r.json().catch(() => ({}));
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
        <label key={s.key} className="flex cursor-pointer items-center gap-1.5 text-sm">
          <Checkbox checked={scopes[s.key]}
            onCheckedChange={(z) => setScopes({ ...scopes, [s.key]: z === true })} />
          {s.label}
        </label>
      ))}
      <span className="text-sm text-muted-foreground">「执行」= 能跑命令，权限最大，默认不给</span>
    </div>
  );
}

function WorkspacePicker({ roots, setRoots }: { roots: string; setRoots: (r: string) => void }) {
  const [folders, setFolders] = useState<string[]>([]);
  const [recent, setRecent] = useState<string[]>([]);
  const [newName, setNewName] = useState("");
  const loadWs = () => fetch("/local/v1/workspaces").then((r) => r.json())
    .then((d) => { setFolders(d.folders ?? []); setRecent(d.recent ?? []); }).catch(() => {});
  useEffect(() => { loadWs(); }, []);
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
        <div className="flex flex-wrap items-center gap-1.5">
          <span className="text-xs text-muted-foreground">最近用过</span>
          {recent.map((f) => chip(f))}
        </div>
      )}
      <div className="flex max-h-32 flex-wrap gap-1.5 overflow-auto">
        {chip("", "全部项目")}
        {folders.map((f) => chip(f))}
      </div>
      <div className="flex items-center gap-2">
        <Input value={newName} placeholder="新建项目文件夹名" className="w-52"
          onChange={(e) => setNewName(e.target.value)} />
        <Button size="sm" variant="outline" disabled={!newName.trim()} onClick={async () => {
          try {
            await post("/local/v1/workspaces/create", { name: newName.trim() });
            setRoots(newName.trim()); setNewName(""); loadWs();
            toast.success("项目文件夹已建好并选为工作区");
          } catch (e) { toast.error((e as Error).message); }
        }}>新建并选它</Button>
      </div>
      {!roots && <div className="text-sm text-amber-600 dark:text-amber-400">⚠ 选了「全部项目」= 所有项目都给它。只想给某个项目，点上面的项目名。</div>}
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
  const [accounts, setAccounts] = useState<Account[] | null>(null);
  const [pending, setPending] = useState<Pending[]>([]);
  const [workspace, setWorkspace] = useState("");
  const [busy, setBusy] = useState(false);
  const [now, setNow] = useState(Date.now());
  // 展开中的行：账号 id（改权限和工作区）或待批准 id（选权限和工作区后允许）
  const [openId, setOpenId] = useState<string | null>(null);
  const [edit, setEdit] = useState<{ name: string; scopes: Scopes; roots: string } | null>(null);
  const [approve, setApprove] = useState<{ scopes: Scopes; roots: string }>({ scopes: READ_ONLY, roots: "" });

  const load = useCallback(() => {
    fetch("/local/v1/accounts").then((r) => r.json()).then((d) => {
      setAccounts(d.accounts ?? []);
      setPending((d.pending ?? []).sort(
        (a: Pending, b: Pending) => STAGE_ORDER[a.stage] - STAGE_ORDER[b.stage]));
      setWorkspace(d.workspace ?? "");
    }).catch(() => {});
  }, []);
  useEffect(() => {
    load();
    const poll = setInterval(load, 2500);
    const tick = setInterval(() => setNow(Date.now()), 1000);
    return () => { clearInterval(poll); clearInterval(tick); };
  }, [load]);

  const invite = async (replaceId?: string) => {
    setBusy(true);
    try {
      const r = await post("/local/v1/accounts/add", {});
      await navigator.clipboard.writeText(r.copy_text).catch(() => {});
      if (replaceId) await post(`/local/v1/pairing/${replaceId}/cancel`).catch(() => {});
      toast.success("接入提示词已复制，粘贴给要接入的 Muse 就行");
      load();
    } catch (e) { toast.error(`发邀请失败：${(e as Error).message}`); }
    setBusy(false);
  };

  const recopy = async (p: Pending) => {
    try {
      const r = await post(`/local/v1/pairing/${p.id}/copy`);
      await navigator.clipboard.writeText(r.copy_text);
      toast.success("接入提示词已重新复制");
    } catch (e) { toast.error((e as Error).message); load(); }
  };

  const cancelInvite = async (p: Pending) => {
    try {
      await post(`/local/v1/pairing/${p.id}/cancel`);
      toast.success(TERMINAL.includes(p.stage) ? "已清除" : "邀请已取消");
      load();
    } catch (e) { toast.error(`操作失败：${(e as Error).message}`); }
  };

  const decide = async (p: Pending, ok: boolean) => {
    try {
      await post(`/local/v1/pairing/${p.id}/${ok ? "approve" : "reject"}`,
        ok ? { ...approve.scopes, roots: rootsList(approve.roots) } : undefined);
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
      await post(`/local/v1/accounts/${a.id}/update`,
        { name: edit.name.trim(), ...edit.scopes, roots: rootsList(edit.roots) });
      toast.success("已保存，立刻生效");
      setOpenId(null); load();
    } catch (e) { toast.error(`保存失败：${(e as Error).message}`); }
  };

  const toggleAccount = async (a: Account) => {
    try {
      await post(`/local/v1/accounts/${a.id}/${a.state === "disabled" ? "enable" : "disable"}`);
      toast.success(a.state === "disabled"
        ? `「${a.name}」已启用`
        : `「${a.name}」已停用，它立刻不能操作这台电脑`);
      load();
    } catch (e) { toast.error(`操作失败：${(e as Error).message}`); }
  };

  const copyAccessKey = async (a: Account, reset = false) => {
    if (reset && !(await confirm({ key: "reset-key", title: `重置「${a.name}」的接入密钥？`, description: "旧密钥立刻失效，需要把新密钥重新填进它的连接器卡。", confirmLabel: "重置", destructive: true }))) return;
    try {
      const r = await post(`/local/v1/accounts/${a.id}/access-key${reset ? "/reset" : ""}`);
      await navigator.clipboard.writeText(r.access_key);
      toast.success("接入密钥已复制，粘贴到 Muse 弹出的连接卡里");
      load();
    } catch (e) { toast.error((e as Error).message); load(); }
  };

  const removeAccount = async (a: Account) => {
    if (!(await confirm({ key: "remove-account", title: `移除账号「${a.name}」？`, description: "它立刻连不上，需要重新发邀请接入。", confirmLabel: "移除", destructive: true }))) return;
    try {
      await post(`/local/v1/accounts/${a.id}/remove`, undefined, "DELETE");
      toast.success("已移除");
      if (openId === a.id) setOpenId(null);
      load();
    } catch (e) { toast.error(`移除失败：${(e as Error).message}`); }
  };

  const empty = accounts !== null && accounts.length === 0 && pending.length === 0;

  return (
    <div className="flex flex-col gap-4">
      <div className="flex flex-wrap items-center gap-3">
        <div className="min-w-48 flex-1">
          <div className="text-base font-semibold">账号</div>
          <div className="text-sm text-muted-foreground">哪些 Muse 连着这台电脑，在这里管。</div>
        </div>
        {!empty && (
          <Button disabled={busy} onClick={() => invite()}>
            {busy ? "发邀请中…" : "添加账号"}
          </Button>
        )}
      </div>

      {accounts === null ? <Skeleton className="h-32 w-full" /> : empty ? (
        <div className="flex min-h-[62vh] flex-col items-center justify-center gap-5 text-center">
          <div className="max-w-md text-base text-muted-foreground">
            还没有 Muse 连着这台电脑。点添加，把接入提示词粘贴给它，
            它敲门后你在这里点允许，就能连上。
          </div>
          <Button size="lg" disabled={busy} onClick={() => invite()}>
            {busy ? "发邀请中…" : "添加账号"}
          </Button>
        </div>
      ) : (
        <div className="overflow-hidden rounded-xl border">
          {pending.map((p) => {
            const displayName = p.reported_name || p.name;
            if (p.stage === "waiting_approval") {
              const open = openId === p.id;
              return (
                <div key={p.id} className="border-b border-amber-300 bg-amber-50 last:border-b-0 dark:border-amber-800 dark:bg-amber-950/30">
                  <div className="flex flex-wrap items-center gap-3 px-4 py-3">
                    <Avatar name={displayName} url={p.avatar_url} />
                    <div className="min-w-48 flex-1">
                      <div className="flex flex-wrap items-center gap-2 font-medium">
                        {displayName}
                        <Badge className="bg-amber-400 text-amber-950 hover:bg-amber-400">待批准</Badge>
                        {p.device && <span className="text-sm font-normal text-muted-foreground">设备 {p.device}</span>}
                      </div>
                      <div className="text-sm text-muted-foreground">
                        正在请求操作这台电脑，选好权限和工作区再允许
                      </div>
                    </div>
                    <Button size="sm" onClick={() => {
                      setApprove({ scopes: READ_ONLY, roots: "" });
                      setOpenId(open ? null : p.id);
                    }}>允许</Button>
                    <Button size="sm" variant="destructive" onClick={() => decide(p, false)}>拒绝</Button>
                  </div>
                  {open && (
                    <div className="flex flex-col gap-3 border-t border-amber-200 px-4 py-3 dark:border-amber-900">
                      <ScopePicker scopes={approve.scopes}
                        setScopes={(s) => setApprove({ ...approve, scopes: s })} />
                      <WorkspacePicker roots={approve.roots}
                        setRoots={(r) => setApprove({ ...approve, roots: r })} />
                      <div className="text-sm text-muted-foreground">
                        批准后：{permText(approve.scopes,
                          rootsList(approve.roots).length ? rootsList(approve.roots) : [workspace], workspace)}
                      </div>
                      <div className="flex gap-2">
                        <Button size="sm" onClick={() => decide(p, true)}>确认允许接入</Button>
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
                  <div className="min-w-48 flex-1">
                    <div className="font-medium">
                      {p.stage === "joining" ? displayName : "等待加入"}
                    </div>
                    <div className="text-sm text-muted-foreground">
                      {p.stage === "joining"
                        ? "已允许，正在生成接入密钥…"
                        : <>邀请已发出 · 等待对方加入 · 还剩 {countdown(p.expires_at, now)} 过期
                            {p.new_peers.length > 0 && <> · 尾网里出现了新设备「{p.new_peers.join("、")}」</>}</>}
                    </div>
                  </div>
                  {p.stage === "waiting_join" && (
                    <>
                      <Button size="sm" variant="outline" onClick={() => recopy(p)}>重新复制接入提示词</Button>
                      <Button size="sm" variant="ghost" onClick={() => cancelInvite(p)}>取消邀请</Button>
                    </>
                  )}
                </div>
              );
            }
            return (
              <div key={p.id} className="flex flex-wrap items-center gap-3 border-b px-4 py-3 opacity-80 last:border-b-0">
                <Avatar name={displayName} url={p.avatar_url} dim />
                <div className="min-w-48 flex-1">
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

          {accounts.map((a) => {
            const open = openId === a.id;
            const dot = a.state === "online" ? "bg-emerald-500"
              : a.state === "disabled" ? "bg-red-400" : "bg-zinc-300 dark:bg-zinc-600";
            const stateText = a.state === "online" ? "在线"
              : a.state === "disabled" ? "已停用" : "离线";
            return (
              <div key={a.id} className="border-b last:border-b-0">
                <div className="flex flex-wrap items-center gap-3 px-4 py-3 hover:bg-muted/50"
                  onClick={() => {
                    if (open) { setOpenId(null); return; }
                    setEdit({ name: a.name, scopes: a.scopes, roots: relRoots(a.roots, workspace) });
                    setOpenId(a.id);
                  }}>
                  <span className="relative shrink-0">
                    <Avatar name={a.name} url={a.avatar_url} dim={a.state === "disabled"} />
                    <span className={`absolute right-0 bottom-0 size-3 rounded-full border-2 border-background ${dot}`} />
                  </span>
                  <div className="min-w-48 flex-1">
                    <div className="flex flex-wrap items-center gap-2 font-medium">
                      {a.name}
                      <span className="text-sm font-normal text-muted-foreground">{stateText}</span>
                      {a.device && <span className="text-sm font-normal text-muted-foreground">设备 {a.device}</span>}
                      {a.running_tasks > 0 && <Badge variant="outline">{a.running_tasks} 个任务进行中</Badge>}
                    </div>
                    <div className="text-sm text-muted-foreground">
                      {ago(a.last_activity)}
                      {a.current_task ? ` · 正在做：${a.current_task}` : " · 暂无进行中任务"}
                    </div>
                    <div className="text-sm text-muted-foreground">
                      {permText(a.scopes, a.roots, workspace)}
                    </div>
                  </div>
                  {a.has_access_key && (
                    <Button size="sm" onClick={(e) => { e.stopPropagation(); copyAccessKey(a); }}>
                      复制接入密钥
                    </Button>
                  )}
                  <Button size="sm" variant="outline"
                    onClick={(e) => { e.stopPropagation(); copyAccessKey(a, true); }}>
                    重置密钥
                  </Button>
                  <Button size="sm" variant="outline"
                    onClick={(e) => { e.stopPropagation(); toggleAccount(a); }}>
                    {a.state === "disabled" ? "启用" : "停用"}
                  </Button>
                  <Button size="sm" variant="destructive"
                    onClick={(e) => { e.stopPropagation(); removeAccount(a); }}>
                    移除
                  </Button>
                </div>
                {open && edit && (
                  <div className="flex flex-col gap-3 border-t bg-muted/40 px-4 py-3">
                    <div className="flex flex-col gap-1.5">
                      <label className="text-sm font-medium">名字</label>
                      <Input value={edit.name} className="w-52"
                        onChange={(e) => setEdit({ ...edit, name: e.target.value })} />
                    </div>
                    <ScopePicker scopes={edit.scopes}
                      setScopes={(s) => setEdit({ ...edit, scopes: s })} />
                    <WorkspacePicker roots={edit.roots}
                      setRoots={(r) => setEdit({ ...edit, roots: r })} />
                    <div className="flex gap-2">
                      <Button size="sm" onClick={() => saveEdit(a)}>保存，立刻生效</Button>
                      <Button size="sm" variant="ghost" onClick={() => setOpenId(null)}>取消</Button>
                    </div>
                  </div>
                )}
              </div>
            );
          })}
        </div>
      )}
    </div>
  );
}
