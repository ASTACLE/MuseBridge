import { useCallback, useEffect, useState } from "react";
import { toast } from "sonner";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent } from "@/components/ui/card";
import { Checkbox } from "@/components/ui/checkbox";
import { Input } from "@/components/ui/input";
import { Skeleton } from "@/components/ui/skeleton";
import { Textarea } from "@/components/ui/textarea";

/* 账号管理：管的是「哪些 Muse 账号连着这台电脑」。
 * 添加账号两步：① 新 Muse 加入尾网并敲门 ② 在这里选权限
 * 目录点允许。后台凭证不暴露，界面上没有那个概念。 */

type Scopes = { search: boolean; read: boolean; write: boolean; exec: boolean };
type Account = {
  id: string; name: string; scopes: Scopes; roots: string[];
  state: "online" | "offline" | "disabled";
  running_tasks: number; last_report?: string; avatar_url?: string;
};
type Pending = {
  id: string; name: string; stage: "waiting_join" | "waiting_approval";
  scopes: Scopes; roots: string[]; new_peers: string[];
  reported_name?: string; avatar_url?: string; device?: string;
};

function Avatar({ name, url }: { name: string; url?: string }) {
  if (url) return <img src={url} alt={name} className="size-10 shrink-0 rounded-full object-cover" />;
  return (
    <span className="flex size-10 shrink-0 items-center justify-center rounded-full text-base font-semibold text-white" style={{ background: colorOf(name) }}>
      {name.slice(0, 1)}
    </span>
  );
}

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

async function post(url: string, body?: unknown, method = "POST") {
  const r = await fetch(url, {
    method, headers: { "Content-Type": "application/json" },
    body: body ? JSON.stringify(body) : undefined,
  });
  if (!r.ok) throw new Error(await r.text());
  return r.json().catch(() => ({}));
}

function ago(iso?: string): string {
  if (!iso) return "还没汇报过";
  const s = Math.max(0, (Date.now() - new Date(iso).getTime()) / 1000);
  if (s < 90) return "刚刚汇报过";
  if (s < 3600) return `${Math.round(s / 60)} 分钟前汇报`;
  if (s < 86400) return `${Math.round(s / 3600)} 小时前汇报`;
  return `${Math.round(s / 86400)} 天前汇报`;
}

function ScopePicker({ scopes, setScopes }: { scopes: Scopes; setScopes: (s: Scopes) => void }) {
  return (
    <div className="flex flex-wrap items-center gap-4">
      {SCOPES.map((s) => (
        <label key={s.key} className="flex cursor-pointer items-center gap-1.5 text-sm">
          <Checkbox checked={scopes[s.key]} onCheckedChange={(z) => setScopes({ ...scopes, [s.key]: z === true })} />
          {s.label}
        </label>
      ))}
      <span className="text-sm text-muted-foreground">「执行」= 能跑命令，权限最大</span>
    </div>
  );
}

function RootsField({ roots, setRoots }: { roots: string; setRoots: (r: string) => void }) {
  return (
    <div className="flex flex-col gap-1.5">
      <label className="text-sm font-medium">授权目录（一行一个，相对工作区；留空 = 整个工作区）</label>
      <Textarea value={roots} onChange={(e) => setRoots(e.target.value)} placeholder={"比如：\nMuseBridge-v03"} className="min-h-14" />
      {!roots.trim() && (
        <div className="text-sm text-amber-600 dark:text-amber-400">
          ⚠ 留空 = 整个工作区都给它。只想给某个项目，就填项目目录名。
        </div>
      )}
    </div>
  );
}

const rootsList = (roots: string) => roots.split("\n").map((x) => x.trim()).filter(Boolean);
const scopeText = (s: Scopes) => SCOPES.filter((x) => s[x.key]).map((x) => x.label).join("、") || "无";

export default function Accounts() {
  const [accounts, setAccounts] = useState<Account[] | null>(null);
  const [pending, setPending] = useState<Pending[]>([]);
  const [wizard, setWizard] = useState<null | { id: string; name: string; copy: string }>(null);
  const [newName, setNewName] = useState("");
  const [busy, setBusy] = useState(false);
  const [approveScopes, setApproveScopes] = useState<Scopes>({ search: true, read: true, write: true, exec: false });
  const [approveRoots, setApproveRoots] = useState("");
  const [editing, setEditing] = useState<null | { id: string; name: string; scopes: Scopes; roots: string }>(null);

  const load = useCallback(() => {
    fetch("/local/v1/accounts").then((r) => r.json()).then((d) => {
      setAccounts(d.accounts ?? []); setPending(d.pending ?? []);
    }).catch(() => {});
  }, []);
  useEffect(() => {
    // Deep link #accounts/wizard/<id> opens the wizard at that
    // pending request (step 2 when it is already knocking).
    const m = location.hash.match(/accounts\/wizard\/([\w-]+)/);
    if (m) setWizard({ id: m[1], name: "", copy: "" });
    load();
    const id = setInterval(load, 2500);
    return () => clearInterval(id);
  }, [load]);

  const wizardPending = wizard ? pending.find((p) => p.id === wizard.id) : undefined;
  const wizardName = wizard?.name || wizardPending?.name || "";
  const wizardDone = wizard && !wizardPending && (accounts ?? []).some((a) => a.name === wizard.name);

  const startWizard = async () => {
    if (!newName.trim()) { toast.error("先给这个账号起个名字"); return; }
    setBusy(true);
    try {
      const r = await post("/local/v1/accounts/add", { name: newName.trim() });
      setWizard({ id: r.id, name: newName.trim(), copy: r.copy_text });
      setApproveScopes({ search: true, read: true, write: true, exec: false });
      setApproveRoots("");
      await navigator.clipboard.writeText(r.copy_text).catch(() => {});
      toast.success("接入的话已自动复制，粘贴给新 Muse 就行");
      load();
    } catch (e) { toast.error(`开始失败：${(e as Error).message}`); }
    setBusy(false);
  };

  const decide = async (p: Pending, ok: boolean) => {
    try {
      await post(`/local/v1/pairing/${p.id}/${ok ? "approve" : "reject"}`,
        ok ? { ...approveScopes, roots: rootsList(approveRoots) } : undefined);
      toast.success(ok ? `已允许「${p.name}」接入` : `已拒绝「${p.name}」，没有建账号`);
      if (!ok) setWizard(null);
      setTimeout(load, 1200); load();
    } catch (e) { toast.error(`操作失败：${(e as Error).message}`); }
  };

  const saveEdit = async () => {
    if (!editing) return;
    try {
      await post(`/local/v1/accounts/${editing.id}/update`,
        { name: editing.name.trim(), ...editing.scopes, roots: rootsList(editing.roots) });
      toast.success("已保存，立刻生效");
      setEditing(null); load();
    } catch (e) { toast.error(`保存失败：${(e as Error).message}`); }
  };

  const step = !wizard || !wizard.id ? 0 : wizardDone ? 3 : wizardPending?.stage === "waiting_approval" ? 2 : 1;

  return (
    <div className="flex flex-col gap-4">
      <div className="flex flex-wrap items-center gap-3">
        <div className="min-w-48 flex-1">
          <div className="text-base font-semibold">账号</div>
          <div className="text-sm text-muted-foreground">哪些 Muse 账号连着这台电脑，在这里管。</div>
        </div>
        {!wizard && <Button onClick={() => setWizard({ id: "", name: "", copy: "" })}>添加账号</Button>}
      </div>

      {wizard && (
        <Card className="border-primary/40">
          <CardContent className="flex flex-col gap-4 pt-4">
            <div className="flex flex-wrap items-center gap-2 text-sm">
              <span className="font-semibold">添加账号</span>
              {["第一步：加入尾网", "第二步：批准接入"].map((label, i) => (
                <Badge key={label} variant={step === i + 1 ? "default" : step > i + 1 ? "ok" : "secondary"}>
                  {step > i + 1 ? "✓ " : ""}{label}
                </Badge>
              ))}
              <span className="flex-1" />
              <Button size="sm" variant="ghost" onClick={() => setWizard(null)}>取消</Button>
            </div>

            {step === 0 && (
              <div className="flex flex-wrap items-end gap-3">
                <div className="flex flex-col gap-1.5">
                  <label className="text-sm font-medium">账号名字</label>
                  <Input value={newName} onChange={(e) => setNewName(e.target.value)} placeholder="比如：主号 / 小号 2" className="w-52" />
                </div>
                <Button disabled={busy} onClick={startWizard}>{busy ? "准备中…" : "开始，复制接入的话"}</Button>
              </div>
            )}

            {step === 1 && wizardPending && (
              <div className="flex flex-col gap-2 text-sm">
                <div>把下面这句话粘贴给「{wizardName}」，它会先加入你的尾网（授权卡在聊天里点一下），再自己敲门报名字和头像。</div>
                {wizard.copy && <div className="rounded-lg bg-muted p-3">{wizard.copy}</div>}
                <div className="rounded-lg bg-muted p-3">
                  {wizardPending.new_peers.length > 0
                    ? <>尾网里出现了新设备「{wizardPending.new_peers.join("、")}」，等它敲门…</>
                    : <>等待它加入尾网并敲门…（以敲门为准，尾网设备列表可能慢几秒）</>}
                </div>
                <div>
                  <Button size="sm" variant="outline" onClick={() => navigator.clipboard.writeText(wizard.copy).then(() => toast.success("已复制"))}>
                    再复制一次接入的话
                  </Button>
                </div>
              </div>
            )}

            {step === 2 && wizardPending && (
              <div className="flex flex-col gap-3">
                <div className="flex items-center gap-3 rounded-lg bg-amber-50 p-3 text-sm dark:bg-amber-950/30">
                  <Avatar name={wizardPending.reported_name || wizardName} url={wizardPending.avatar_url} />
                  <div>
                    「{wizardPending.reported_name || wizardName}」已加入尾网，正在请求操作这台电脑。
                    {wizardPending.device && <span className="text-muted-foreground">（设备 {wizardPending.device}）</span>}
                    选好权限和目录，点允许。
                  </div>
                </div>
                <ScopePicker scopes={approveScopes} setScopes={setApproveScopes} />
                <RootsField roots={approveRoots} setRoots={setApproveRoots} />
                <div className="flex gap-2">
                  <Button onClick={() => decide(wizardPending, true)}>允许接入</Button>
                  <Button variant="destructive" onClick={() => decide(wizardPending, false)}>拒绝</Button>
                </div>
              </div>
            )}

            {step === 3 && (
              <div className="flex items-center gap-3 text-sm">
                <span>✓ 「{wizardName}」已接入，账号卡片在下面。</span>
                <Button size="sm" variant="outline" onClick={() => { setWizard(null); setNewName(""); }}>完成</Button>
              </div>
            )}
          </CardContent>
        </Card>
      )}

      {pending.filter((p) => p.stage === "waiting_approval" && p.id !== wizard?.id).map((p) => (
        <Card key={p.id} className="border-amber-400 bg-amber-50 dark:bg-amber-950/30">
          <CardContent className="flex flex-wrap items-center gap-3 pt-4">
            <Avatar name={p.reported_name || p.name} url={p.avatar_url} />
            <div className="min-w-48 flex-1">
              <div className="font-medium">「{p.reported_name || p.name}」正在请求接入{p.device ? `（设备 ${p.device}）` : ""}</div>
              <div className="text-sm text-muted-foreground">
                权限：{scopeText(p.scopes)} · 目录：{p.roots.join("、") || "整个工作区"}
              </div>
            </div>
            <Button onClick={() => { setApproveScopes(p.scopes); setWizard({ id: p.id, name: p.name, copy: "" }); }}>去批准</Button>
            <Button variant="destructive" onClick={() => decide(p, false)}>拒绝</Button>
          </CardContent>
        </Card>
      ))}

      {accounts === null ? <Skeleton className="h-32 w-full" /> :
        accounts.length === 0 && pending.length === 0 ? (
          <Card><CardContent className="pt-4 text-sm text-muted-foreground">
            还没有账号。点「添加账号」，把一句话粘贴给 Muse，它加入尾网后你在这里点允许，就能连上这台电脑。
          </CardContent></Card>
        ) : (
          <div className="flex flex-col gap-2">
            {pending.filter((p) => p.id !== wizard?.id).map((p) => (
              <Card key={p.id} className="border-dashed">
                <CardContent className="flex flex-wrap items-center gap-3 pt-4">
                  <Avatar name={p.reported_name || p.name} url={p.avatar_url} />
                  <div className="min-w-48 flex-1">
                    <div className="flex items-center gap-2 font-medium">
                      {p.reported_name || p.name}
                      <Badge variant="secondary">{p.stage === "waiting_approval" ? "待批准" : "等待加入尾网"}</Badge>
                    </div>
                    <div className="text-sm text-muted-foreground">接入还没完成</div>
                  </div>
                </CardContent>
              </Card>
            ))}
            {accounts.map((a) => (
              <Card key={a.id}>
                <CardContent className="flex flex-col gap-3 pt-4">
                  <div className="flex flex-wrap items-center gap-3">
                    <Avatar name={a.name} url={a.avatar_url} />
                    <div className="min-w-48 flex-1">
                      <div className="flex items-center gap-2 font-medium">
                        {a.name}
                        <Badge variant={a.state === "online" ? "ok" : "secondary"}>
                          {a.state === "online" ? "在线" : a.state === "disabled" ? "已停用" : "离线"}
                        </Badge>
                        {a.running_tasks > 0 && <Badge variant="outline">{a.running_tasks} 个任务进行中</Badge>}
                      </div>
                      <div className="text-sm text-muted-foreground">
                        {ago(a.last_report)} · 权限 {scopeText(a.scopes)} · 目录 {a.roots.join("、") || "整个工作区"}
                      </div>
                    </div>
                    <Button size="sm" variant="outline" onClick={() => setEditing(
                      editing?.id === a.id ? null
                        : { id: a.id, name: a.name, scopes: a.scopes, roots: a.roots.join("\n") })}>
                      改权限/目录
                    </Button>
                    <Button size="sm" variant="outline" onClick={async () => {
                      await post(`/local/v1/accounts/${a.id}/${a.state === "disabled" ? "enable" : "disable"}`);
                      toast.success(a.state === "disabled" ? `「${a.name}」已启用` : `「${a.name}」已停用，它立刻不能操作这台电脑`);
                      load();
                    }}>{a.state === "disabled" ? "启用" : "停用"}</Button>
                    <Button size="sm" variant="destructive" onClick={async () => {
                      if (!confirm(`移除账号「${a.name}」？它立刻连不上，需要重新走添加账号流程。`)) return;
                      await post(`/local/v1/accounts/${a.id}/remove`, undefined, "DELETE");
                      toast.success("已移除"); load();
                    }}>移除</Button>
                  </div>
                  {editing?.id === a.id && (
                    <div className="flex flex-col gap-3 rounded-lg bg-muted/60 p-3">
                      <div className="flex flex-col gap-1.5">
                        <label className="text-sm font-medium">名字</label>
                        <Input value={editing.name} onChange={(e) => setEditing({ ...editing, name: e.target.value })} className="w-52" />
                      </div>
                      <ScopePicker scopes={editing.scopes} setScopes={(s) => setEditing({ ...editing, scopes: s })} />
                      <RootsField roots={editing.roots} setRoots={(r) => setEditing({ ...editing, roots: r })} />
                      <div className="flex gap-2">
                        <Button size="sm" onClick={saveEdit}>保存，立刻生效</Button>
                        <Button size="sm" variant="ghost" onClick={() => setEditing(null)}>取消</Button>
                      </div>
                    </div>
                  )}
                </CardContent>
              </Card>
            ))}
          </div>
        )}
    </div>
  );
}
