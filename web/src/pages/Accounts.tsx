import { useCallback, useEffect, useRef, useState } from "react";
import { toast } from "@/lib/toast";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import { Input } from "@/components/ui/input";
import {
  Select, SelectContent, SelectItem, SelectTrigger, SelectValue,
} from "@/components/ui/select";
import { useConfirm } from "@/components/confirm-dialog";
import { errorText, getJson, isRecord, postJson, type OkResponse } from "@/lib/api";
import { useLoad } from "@/lib/use-load";
import { LoadError, LoadSkeleton, StaleBanner } from "@/components/async-state";
import { StatusDot } from "@/components/status-dot";

/* 账号页 = 矩阵节点总控页（docs/accounts-page-design.md 第一步）：
 * 页首真实汇总，待处理区（有才显示）+ 已接入账号区（在线优先排序），
 * 一行一个连接（头像/名字/状态点/最后活动/当前任务/权限人话），
 * 点行展开改权限和工作区，停用/移除按钮直接可见。
 * MuseMesh 增量（第4/6步）：收起态合并节点真数据（虚拟 IP/心跳/
 * 版本/组网通否，没有节点数据不显示），展开态矩阵开关即时保存、
 * 远程文件夹浏览，待批准跨账号执行置顶，底部矩阵审计可按节点筛。
 * 添加 = 发邀请：点一下就生成接入提示词并自动复制，不填名字不选目录；
 * 对方敲门自报名字头像设备后，这一行变成待批准（只出现一次），
 * 批准时才选权限（默认只读、执行不勾）与工作区。 */

type Scopes = { search: boolean; read: boolean; write: boolean; exec: boolean };
/* MuseMesh 矩阵权限（账号 mesh 字段，缺失 = 全关）与节点真数据。
 * 节点字段只有装了节点工具的账号才有，没有就不显示、不造假。 */
type MeshRole = "report" | "file" | "exec";
type MeshPerms = {
  role: MeshRole;
  file_transfer: boolean; remote_folder: boolean;
  folder_write: boolean; folder_delete: boolean;
  cross_exec: boolean; exec_whitelist: string[];
};
type MeshNode = {
  token_id: string; name?: string; device?: string;
  network_enabled?: boolean; online?: boolean; version?: string;
  virtual_ip?: string; network_up?: boolean; watch_dir?: string;
  task_id?: string; last_change?: string; changes?: number;
  last_seen?: string;
};
type MeshJob = {
  id: string; kind: string; from_id?: string; from_name?: string;
  to_id?: string; to_name?: string; status: string; path?: string;
  command?: string; title?: string; created_at?: string;
  result?: string; error?: string;
};
type MeshAuditEntry = {
  time: string; token_id: string; op: string; detail: string; result: string;
};
const MESH_OFF: MeshPerms = {
  role: "report",
  file_transfer: false, remote_folder: false, folder_write: false,
  folder_delete: false, cross_exec: false, exec_whitelist: [],
};
/* 旧记录没有 role：按开关推导档位（与后端 EffectiveRole 一致，
 * 不放大权限）。 */
function meshRoleOf(m: Partial<MeshPerms>): MeshRole {
  if (m.role === "report" || m.role === "file" || m.role === "exec") return m.role;
  if (m.cross_exec) return "exec";
  if (m.file_transfer || m.remote_folder) return "file";
  return "report";
}
/* 选档位时开关的投影（与后端 Normalize 一致）：文件夹写入/删除
 * 是 file/exec 档内的单独 opt-in，降到只汇报时一并关掉。 */
function meshWithRole(prev: MeshPerms, role: MeshRole): MeshPerms {
  if (role === "report") {
    return { ...prev, role, file_transfer: false, remote_folder: false,
      folder_write: false, folder_delete: false, cross_exec: false };
  }
  if (role === "file") {
    return { ...prev, role, file_transfer: true, remote_folder: true, cross_exec: false };
  }
  return { ...prev, role, file_transfer: true, remote_folder: true, cross_exec: true };
}
type Account = {
  id: string; name: string; scopes: Scopes; roots: string[];
  state: "online" | "offline" | "disabled";
  running_tasks: number; last_activity?: string; current_task?: string;
  avatar_url?: string; device?: string; has_access_key?: boolean;
  network_enabled?: boolean; mesh?: Partial<MeshPerms>;
};
type Stage = "waiting_join" | "waiting_approval" | "joining" | "rejected" | "cancelled" | "expired";
type Pending = {
  id: string; name: string; stage: Stage;
  scopes: Scopes; roots: string[];
  reported_name?: string; avatar_url?: string; device?: string;
  node_fingerprint?: string;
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
 * 关 = 它自己装 EasyTier 进 Link。默认关（字段 network_enabled 不变）。 */
function NetworkPicker({ enabled, setEnabled }: { enabled: boolean; setEnabled: (v: boolean) => void }) {
  return (
    <div className="flex flex-col gap-1">
      <label className="flex cursor-pointer items-center gap-2 text-sm">
        <Checkbox checked={enabled}
          onCheckedChange={(z) => setEnabled(z === true)} />
        允许 MuseMesh 节点工具自动组网进 Link
      </label>
      <div className="text-sm text-muted-foreground">
        默认关。开着时节点工具自动组网进 Link；关着时它自己装 EasyTier 进 Link 敲门。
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
            await postJson<OkResponse>("/local/v1/workspaces/create", { name: newName.trim() });
            setRoots(newName.trim()); setNewName(""); loadWs();
            toast.success("项目文件夹已建好并选为工作区");
          } catch (e) { toast.error(errorText(e)); }
        }}>新建并选它</Button>
      </div>
      {roots === null && <div className="text-sm text-warn-foreground">还没选工作区：点一个项目名，或者明确点「全部项目」。没选不能确认批准。</div>}
      {roots === "" && <div className="text-sm text-warn-foreground">⚠ 选了「全部项目」= 所有项目都给它。只想给某个项目，点上面的项目名。</div>}
    </div>
  );
}

function meshOf(a: Account, override?: MeshPerms): MeshPerms {
  if (override) return override;
  const merged = { ...MESH_OFF, ...(a.mesh ?? {}),
    exec_whitelist: a.mesh?.exec_whitelist ?? [] };
  return { ...merged, role: meshRoleOf(a.mesh ?? {}) };
}

/* 心跳相对时间（不带「活动」后缀，节点行用） */
function heartbeatAgo(iso: string): string {
  const s = Math.max(0, (Date.now() - new Date(iso).getTime()) / 1000);
  if (Number.isNaN(s)) return iso;
  if (s < 90) return "刚刚";
  if (s < 3600) return `${Math.round(s / 60)} 分钟前`;
  if (s < 86400) return `${Math.round(s / 3600)} 小时前`;
  return `${Math.round(s / 86400)} 天前`;
}

/* 节点收起态一行：只拼后端真给的字段；没有节点工具的账号
 * （只有 token_id/name/online 等基础字段）返回 null，整行不显示。 */
function nodeLine(node?: MeshNode): string | null {
  if (!node) return null;
  const hasNodeData = !!(node.virtual_ip || node.version || node.last_seen ||
    node.network_up !== undefined);
  if (!hasNodeData) return null;
  const parts: string[] = [];
  if (node.virtual_ip) parts.push(`节点 ${node.virtual_ip}`);
  if (node.last_seen) parts.push(`心跳 ${heartbeatAgo(node.last_seen)}`);
  if (node.version) parts.push(`节点版本 ${node.version}`);
  if (node.network_up !== undefined) parts.push(node.network_up ? "组网通" : "组网不通");
  if (node.online === false) parts.push("节点离线");
  return parts.join(" · ");
}

type MeshKey = "folder_write" | "folder_delete";
const MESH_ROLES: { key: MeshRole; label: string; desc: string }[] = [
  { key: "report", label: "只汇报", desc: "只能报计划、心跳和接收任务描述，不能传文件、不能被远程看文件夹、不能被跨账号执行" },
  { key: "file", label: "可传文件", desc: "在只汇报之上：能和其他账号传文件，能被浏览远程文件夹（只读起步，写入/删除在下面单独开）" },
  { key: "exec", label: "可执行", desc: "在可传文件之上：能被其他账号跨账号执行命令。开着也每次都要你在这里批准，或命令在白名单里才放行" },
];
const MESH_FOLDER_SWITCHES: { key: MeshKey; label: string; desc: string }[] = [
  { key: "folder_write", label: "文件夹写入", desc: "允许往它的远程文件夹里写文件" },
  { key: "folder_delete", label: "文件夹删除", desc: "允许删它远程文件夹里的文件，删前二次确认" },
];

/* 节点权限分档：选一档代替五个独立开关（容易开错组合），
 * 文件夹写入/删除保留为档内单独开关。改动即时 POST mesh
 * 接口，失败由父级回滚+toast。 */
function MeshPicker({ mesh, busy, onRole, onToggle }: {
  mesh: MeshPerms; busy: boolean;
  onRole: (role: MeshRole) => void;
  onToggle: (key: MeshKey, value: boolean) => void;
}) {
  const role = meshRoleOf(mesh);
  return (
    <div className="flex flex-col gap-2">
      <label className="text-sm font-medium">节点权限（MuseMesh，改动立刻生效）</label>
      <div className="flex flex-wrap gap-2" role="group" aria-label="节点权限档位">
        {MESH_ROLES.map((r) => (
          <Button key={r.key} size="sm" disabled={busy}
            variant={role === r.key ? "default" : "outline"}
            aria-pressed={role === r.key}
            className="min-h-11"
            onClick={() => onRole(r.key)}>
            {r.label}
          </Button>
        ))}
      </div>
      <div className="text-sm text-muted-foreground">
        {MESH_ROLES.find((r) => r.key === role)?.desc}
        {role === "exec" && mesh.exec_whitelist.length > 0 &&
          `（白名单已有 ${mesh.exec_whitelist.length} 条）`}
      </div>
      {MESH_FOLDER_SWITCHES.map((s) => {
        const disabled = busy || role === "report";
        return (
          <div key={s.key} className="flex flex-col gap-1">
            <label className={`flex min-h-11 items-center gap-2 text-sm ${disabled ? "text-muted-foreground" : "cursor-pointer"}`}>
              <Checkbox checked={mesh[s.key]} disabled={disabled}
                aria-label={s.label}
                onCheckedChange={(z) => onToggle(s.key, z === true)} />
              {s.label}
            </label>
            <div className="text-sm text-muted-foreground">
              {s.desc}
              {role === "report" ? "（先选「可传文件」或「可执行」才能开这个）" : ""}
            </div>
          </div>
        );
      })}
    </div>
  );
}

/* 执行白名单：条目是 argv 词串（"git status"），后端按词逐个精确
 * 匹配命令开头（后面可再带参数），含 shell 元字符的命令永远不
 * 放行。这里增删都走父级整包保存（即时生效、失败回滚）；输入先
 * 本地校验说人话，后端再校验一遍不信任前端。 */
const WHITELIST_MAX = 32;
const WHITELIST_ENTRY_MAX = 256;
/* 与后端 token.shellMetaChars 完全一致（含 % ^ 引号 反斜杠 [ ]），改一边必须改另一边。 */
const SHELL_META = /[;&|$`><(){}*?~#!%^"'\\[\]\n\r]/;

function whitelistProblem(command: string, args: string, existing: string[]): string {
  const cmd = command.trim();
  const argWords = args.trim() ? args.trim().split(/\s+/) : [];
  if (!cmd) return "先填命令，比如 git、npm、echo。";
  if (/\s/.test(cmd)) return "命令只能填一个词（程序名），参数填到右边那格。";
  const entry = [cmd, ...argWords].join(" ");
  if (/["']/.test(entry)) {
    return "不能用引号：每个参数就是一个词，带空格的参数没法用白名单精确匹配，这类命令每次批准更稳妥。";
  }
  if (SHELL_META.test(entry)) {
    return "不能带 ; & | $ > < % ^ \\ [ ] 这类 shell 符号：白名单只认命令和参数本身，不支持管道、重定向、串联命令和带反斜杠的路径（命令填程序名就行）。";
  }
  if (entry.length > WHITELIST_ENTRY_MAX) return `这一条太长了（最多 ${WHITELIST_ENTRY_MAX} 个字符）。`;
  if (existing.includes(entry)) return `「${entry}」已经在白名单里了，不用重复添加。`;
  if (existing.length >= WHITELIST_MAX) return `白名单最多 ${WHITELIST_MAX} 条，先删掉不用的再添加。`;
  return "";
}

function ExecWhitelist({ accountName, mesh, busy, onSave }: {
  accountName: string; mesh: MeshPerms; busy: boolean;
  onSave: (next: string[], doneText: string) => Promise<boolean>;
}) {
  const confirm = useConfirm();
  const [command, setCommand] = useState("");
  const [args, setArgs] = useState("");
  const [problem, setProblem] = useState("");
  const list = mesh.exec_whitelist;

  const add = async () => {
    const p = whitelistProblem(command, args, list);
    if (p) { setProblem(p); return; }
    const entry = [command.trim(), ...(args.trim() ? args.trim().split(/\s+/) : [])].join(" ");
    setProblem("");
    if (await onSave([...list, entry], `已把「${entry}」加入「${accountName}」的执行白名单，立刻生效`)) {
      setCommand(""); setArgs("");
    }
  };

  const remove = async (entry: string) => {
    if (!(await confirm({
      key: "mesh-whitelist-remove", title: `从白名单删掉「${entry}」？`,
      description: `删掉后，其他账号再让「${accountName}」执行这条命令，就要你在这里批准了。白名单本身随时可以再加回来。`,
      confirmLabel: "删掉", destructive: true,
    }))) return;
    await onSave(list.filter((e) => e !== entry),
      `已从「${accountName}」的执行白名单删掉「${entry}」，立刻生效`);
  };

  return (
    <div className="flex flex-col gap-2">
      <label className="text-sm font-medium">执行白名单（免批准命令）</label>
      <div className="text-sm text-muted-foreground">
        跨账号执行开着时，只有和下面条目逐词完全一致开头的命令不用你批准
        （比如条目「git status」放行 git status，后面再带参数也行；
        git push、git statusx 不放行）。带管道、重定向、串联符号的命令
        永远要批准，白名单也救不了。注意放行的是整条命令开头、后面参数
        不再检查：像 find、git 这类能靠参数旗标执行别的程序的工具
        （如 find 的 -exec、git 的 -c），只填程序名等于把旗标也一起放行，
        尽量把子命令一起填上（如 git status），拿不准就别加。
        {meshRoleOf(mesh) !== "exec" && " 现在没选「可执行」档，白名单填了也不生效，可以先填好再升档。"}
      </div>
      {list.length === 0 ? (
        <div className="text-sm text-muted-foreground">
          还没有白名单条目：跨账号执行的每条命令都要你在这里批准。
          有常用又安全的命令，在下面添加后就能免批准。
        </div>
      ) : (
        <div className="flex flex-col gap-1">
          {list.map((entry) => {
            const words = entry.split(/\s+/).filter(Boolean);
            return (
              <div key={entry} className="flex flex-col gap-1 rounded-xl bg-muted px-4 py-3">
                <div className="flex min-h-11 flex-wrap items-center gap-2">
                  <span className="text-xs text-muted-foreground">命令</span>
                  <code className="min-w-0 text-sm font-semibold break-all">{words[0]}</code>
                  <Button size="sm" variant="ghost" disabled={busy}
                    aria-label={`删除白名单条目 ${entry}`}
                    className="ml-auto"
                    onClick={() => remove(entry)}>
                    删除
                  </Button>
                </div>
                {words.length > 1 && (
                  <div className="flex flex-wrap items-center gap-1">
                    <span className="text-xs text-muted-foreground">参数</span>
                    {words.slice(1).map((w, i) => (
                      <code key={`${w}-${i}`}
                        className="rounded-full bg-muted px-2 py-1 text-sm break-all text-muted-foreground">
                        {w}
                      </code>
                    ))}
                  </div>
                )}
              </div>
            );
          })}
        </div>
      )}
      <div className="flex flex-wrap items-center gap-2">
        <div className="min-w-0 basis-32">
          <Input value={command} aria-label="白名单命令" placeholder="命令，如 git"
            disabled={busy}
            onChange={(e) => { setCommand(e.target.value); setProblem(""); }} />
        </div>
        <div className="min-w-0 flex-1 basis-48">
          <Input value={args} aria-label="白名单参数" placeholder="参数（可留空，空格分隔，如 status --short）"
            disabled={busy}
            onChange={(e) => { setArgs(e.target.value); setProblem(""); }}
            onKeyDown={(e) => { if (e.key === "Enter") void add(); }} />
        </div>
        <Button size="sm" variant="outline" disabled={busy || !command.trim()}
          onClick={() => void add()}>
          {busy ? "保存中…" : "添加到白名单"}
        </Button>
      </div>
      {problem && (
        <div role="alert" className="text-sm break-words text-bad-foreground">{problem}</div>
      )}
      <div className="text-sm text-muted-foreground">
        添加后立刻生效、不用再点保存。参数每个词都要对上才放行，
        不支持引号包住带空格的参数；拿不准的命令宁可每次批准。
      </div>
    </div>
  );
}

type FolderEntry = { name: string; dir: boolean; size?: number; mod?: string };

/* Node-returned entries cross as unknown JSON: keep only rows
 * whose fields really have the claimed types instead of casting
 * the whole array and crashing on a malformed row later. */
function isFolderEntry(v: unknown): v is FolderEntry {
  return isRecord(v) && typeof v.name === "string" && typeof v.dir === "boolean"
    && (v.size === undefined || typeof v.size === "number")
    && (v.mod === undefined || typeof v.mod === "string");
}

function fmtSize(n?: number): string {
  if (n === undefined || n === null) return "";
  if (n < 1024) return `${n} B`;
  if (n < 1024 * 1024) return `${(n / 1024).toFixed(1)} KB`;
  return `${(n / 1024 / 1024).toFixed(1)} MB`;
}

function joinPath(base: string, name: string): string {
  if (!base) return name;
  const sep = base.includes("\\") ? "\\" : "/";
  return base.endsWith(sep) ? base + name : base + sep + name;
}

/* 节点返回的英文错误翻成人话：说明 + 怎么办，不原样透传。 */
function humanJobError(raw: string): string {
  if (raw.includes("share_dir not configured")) {
    return "这个节点的共享目录还没建好。把节点工具升到最新版并重启守护，它会自动建默认共享目录；还不行就让那个 Muse 检查节点配置里的 share_dir。";
  }
  if (raw.includes("path escapes share_dir")) {
    return "这个路径在共享目录外面，节点拒绝访问。只能浏览共享目录里面的文件。";
  }
  if (raw.includes("no such file") || raw.includes("not exist")) {
    return "节点上没有这个文件或目录，检查一下路径拼写。";
  }
  return raw;
}

/* 远程文件夹浏览：POST mesh job 后轮询 jobs 查结果。
 * result 是 JSON 字符串（列目录含 entries，读文件含 content）。 */
function RemoteFolder({ account, mesh }: { account: Account; mesh: MeshPerms }) {
  const confirm = useConfirm();
  const [path, setPath] = useState("");
  const [entries, setEntries] = useState<FolderEntry[] | null>(null);
  const [listedPath, setListedPath] = useState("");
  const [content, setContent] = useState<{ path: string; text: string; truncated?: boolean } | null>(null);
  const [editing, setEditing] = useState<{ path: string; text: string; truncated?: boolean } | null>(null);
  const [busy, setBusy] = useState("");
  const [error, setError] = useState("");

  const runJob = async (kind: string, jobPath: string,
    extra: Record<string, unknown> = {}): Promise<MeshJob> => {
    const r = await postJson<{ job: MeshJob }>("/local/v1/mesh/jobs",
      { to: account.id, kind, path: jobPath, ...extra });
    let job = r.job;
    // 轮询 jobs 查这条 job 的结果，直到终态或超时（约 30 秒）
    for (let i = 0; i < 50; i++) {
      const d = await getJson<{ jobs?: MeshJob[] }>("/local/v1/mesh/jobs");
      const found = (d.jobs ?? []).find((j) => j.id === job.id);
      if (found) job = found;
      if (["done", "failed", "rejected"].includes(job.status)) return job;
      if (job.status === "pending_approval") {
        throw new Error("这条操作在等批准，批准后重新点一次");
      }
      await new Promise((res) => setTimeout(res, 600));
    }
    throw new Error("等了 30 秒还没结果，节点可能忙或离线，稍后重试");
  };

  const parseResult = (job: MeshJob): Record<string, unknown> => {
    if (job.status !== "done") {
      throw new Error(job.error ? humanJobError(job.error) : `操作没成功（状态 ${job.status}）`);
    }
    let parsed: unknown;
    try { parsed = JSON.parse(job.result ?? "{}"); }
    catch { throw new Error("节点返回的结果解析不了，不当成空结果"); }
    if (!isRecord(parsed)) throw new Error("节点返回的结果不是对象，不当成空结果");
    return parsed;
  };

  const list = async (p: string) => {
    setBusy("list"); setError("");
    try {
      const out = parseResult(await runJob("folder_list", p));
      setEntries(Array.isArray(out.entries) ? out.entries.filter(isFolderEntry) : []);
      setListedPath(p); setPath(p);
    } catch (e) { setError(errorText(e)); }
    setBusy("");
  };

  const read = async (p: string) => {
    setBusy(p); setError("");
    try {
      const out = parseResult(await runJob("folder_read", p));
      setContent({ path: p, text: String(out.content ?? ""), truncated: out.truncated === true });
    } catch (e) { setError(errorText(e)); }
    setBusy("");
  };

  const write = async () => {
    if (!editing) return;
    setBusy("write"); setError("");
    try {
      parseResult(await runJob("folder_write", editing.path, { content: editing.text }));
      toast.success(`已写入 ${editing.path}`);
      setEditing(null);
      await list(listedPath);
    } catch (e) { setError(errorText(e)); }
    setBusy("");
  };

  const remove = async (p: string) => {
    if (!(await confirm({
      key: "mesh-folder-delete", title: `删除远程文件「${p}」？`,
      description: `这是 ${account.name} 那台机器上的文件，删掉不能恢复。`,
      confirmLabel: "删除", destructive: true,
    }))) return;
    setBusy(p); setError("");
    try {
      parseResult(await runJob("folder_delete", p, { confirm: true }));
      toast.success(`已删除 ${p}`);
      if (content?.path === p) setContent(null);
      await list(listedPath);
    } catch (e) { setError(errorText(e)); }
    setBusy("");
  };

  return (
    <div className="flex flex-col gap-2">
      <label className="text-sm font-medium">远程文件夹（{account.name} 那台机器）</label>
      <div className="flex flex-wrap items-center gap-2">
        <div className="min-w-0 flex-1 basis-48">
          <Input value={path} aria-label="远程文件夹路径"
            placeholder="路径，留空看默认目录"
            onChange={(e) => setPath(e.target.value)} />
        </div>
        <Button size="sm" variant="outline" disabled={!!busy}
          onClick={() => list(path.trim())}>
          {busy === "list" ? "列目录中…" : "列目录"}
        </Button>
      </div>
      {error && (
        <div role="alert" className="rounded-xl border border-bad/40 bg-bad-bg px-4 py-3 text-sm break-words text-bad-foreground">
          远程文件夹操作失败：{error}
        </div>
      )}
      {entries !== null && (
        entries.length === 0 ? (
          <div className="text-sm text-muted-foreground">
            {listedPath ? `「${listedPath}」` : "这个目录"}是空的，没有文件
          </div>
        ) : (
          <div className="flex flex-col gap-1">
            {entries.map((en) => {
              const full = joinPath(listedPath, en.name);
              return (
                <div key={full} className="flex flex-wrap items-center gap-2">
                  <span className="min-w-0 flex-1 basis-40 text-sm break-all">
                    {en.name}{en.dir ? "（文件夹）" : ""}
                    {!en.dir && en.size !== undefined && (
                      <span className="text-xs text-muted-foreground"> · {fmtSize(en.size)}</span>
                    )}
                    {en.mod && <span className="text-xs text-muted-foreground"> · {en.mod}</span>}
                  </span>
                  {en.dir ? (
                    <Button size="sm" variant="outline" disabled={!!busy}
                      aria-label={`打开文件夹 ${en.name}`} onClick={() => list(full)}>打开</Button>
                  ) : (
                    <Button size="sm" variant="outline" disabled={!!busy}
                      aria-label={`查看文件 ${en.name}`} onClick={() => read(full)}>
                      {busy === full ? "读取中…" : "查看"}
                    </Button>
                  )}
                  {!en.dir && mesh.folder_write && (
                    <Button size="sm" variant="outline" disabled={!!busy}
                      aria-label={`写入文件 ${en.name}`}
                      onClick={() => {
                        if (content?.path === full && content.truncated) {
                          setError("这个文件太大，只读到了前一部分，为防把原文件写截断，这里不许编辑保存");
                          return;
                        }
                        if (content?.path !== full) {
                          setError("先点「查看」读出当前内容再写入，避免把原文件清空");
                          return;
                        }
                        setEditing({ path: full, text: content.text });
                      }}>写入</Button>
                  )}
                  {mesh.folder_delete && (
                    <Button size="sm" variant="destructive-outline" disabled={!!busy}
                      aria-label={`删除 ${en.name}`} onClick={() => remove(full)}>删除</Button>
                  )}
                </div>
              );
            })}
          </div>
        )
      )}
      {editing && (
        <div className="flex flex-col gap-2">
          <label className="text-sm font-medium break-all">写入 {editing.path}</label>
          <textarea value={editing.text} aria-label="要写入的内容" rows={6}
            className="w-full rounded-xl border border-input bg-transparent px-4 py-3 text-sm shadow-sm"
            onChange={(e) => setEditing({ ...editing, text: e.target.value })} />
          <div className="flex flex-wrap gap-2">
            <Button size="sm" disabled={busy === "write"} onClick={write}>
              {busy === "write" ? "写入中…" : "保存写入"}
            </Button>
            <Button size="sm" variant="ghost" onClick={() => setEditing(null)}>取消</Button>
          </div>
        </div>
      )}
      {content && (
        <div className="flex flex-col gap-2">
          <label className="text-sm font-medium break-all">{content.path}</label>
          <pre className="max-h-64 overflow-auto rounded-lg bg-muted p-3 text-xs break-words whitespace-pre-wrap">
            {content.text.length > 4000
              ? `${content.text.slice(0, 4000)}\n…（内容太长，只显示前 4000 字）`
              : content.text || "（空文件）"}
          </pre>
        </div>
      )}
    </div>
  );
}

const MESH_OP_LABEL: Record<string, string> = {
  mesh_file: "传文件", mesh_folder: "远程文件夹", mesh_task: "派任务",
  mesh_exec: "跨账号执行", mesh_approve: "执行审批", mesh_perms: "改矩阵开关",
  mesh_revoke: "吊销节点",
};
const MESH_RESULT_LABEL: Record<string, string> = {
  ok: "成功", done: "成功", approved: "已批准", pending: "待处理",
  pending_approval: "等批准", failed: "失败", refused: "已拒绝",
  rejected: "已拒绝", unauthorized: "未授权", blocked: "已拦截",
};

function fmtTime(iso: string): string {
  const d = new Date(iso);
  return Number.isNaN(d.getTime()) ? iso : d.toLocaleString();
}

/* 审计区：mesh audit 真记录，可按节点筛选。接口失败显示错误+重试，
 * 不伪装成没有记录；真没有就如实说没有。 */
function MeshAudit({ accounts, refreshKey }: { accounts: Account[]; refreshKey: number }) {
  const [filter, setFilter] = useState("all");
  const auditLoad = useLoad(
    () => getJson<{ entries?: MeshAuditEntry[] }>(
      filter === "all" ? "/local/v1/mesh/audit"
        : `/local/v1/mesh/audit?token_id=${encodeURIComponent(filter)}`,
    ).then((d) => [...(d.entries ?? [])].reverse().slice(0, 50)),
    { pollMs: 10000 },
  );
  const { reload } = auditLoad;
  useEffect(() => { reload(); }, [filter, refreshKey, reload]);
  const nameOf = (id: string) => accounts.find((a) => a.id === id)?.name ?? id;
  const entries = auditLoad.data;
  return (
    <section aria-label="矩阵审计" className="flex flex-col gap-2">
      <div className="flex flex-wrap items-center gap-2">
        <h2 className="text-sm font-semibold">矩阵审计</h2>
        <Select value={filter} onValueChange={(v) => setFilter(v ?? "all")}>
          <SelectTrigger className="w-40 max-w-full" aria-label="按节点筛选审计">
            <SelectValue>
              {(value: string | null) =>
                !value || value === "all" ? "全部节点" : nameOf(value)}
            </SelectValue>
          </SelectTrigger>
          <SelectContent>
            <SelectItem value="all">全部节点</SelectItem>
            {accounts.map((a) => (
              <SelectItem key={a.id} value={a.id}>{a.name}</SelectItem>
            ))}
          </SelectContent>
        </Select>
      </div>
      {auditLoad.status === "stale" && (
        <StaleBanner error={auditLoad.error} onRetry={reload} />
      )}
      {auditLoad.status === "loading" ? (
        <div className="text-sm text-muted-foreground">正在加载审计记录…</div>
      ) : entries === null ? (
        <LoadError title="矩阵审计" error={auditLoad.error} onRetry={reload} />
      ) : entries.length === 0 ? (
        <div className="rounded-xl border px-4 py-3 text-sm text-muted-foreground">
          {filter === "all"
            ? "还没有矩阵审计记录，传文件、远程文件夹、跨账号执行发生后会记在这里"
            : `「${nameOf(filter)}」还没有矩阵审计记录`}
        </div>
      ) : (
        <div className="overflow-hidden rounded-xl border">
          {entries.map((e, i) => (
            <div key={`${e.time}-${i}`}
              className="flex flex-wrap items-baseline gap-2 border-b px-4 py-3 text-sm last:border-b-0">
              <span className="shrink-0 text-xs text-muted-foreground">{fmtTime(e.time)}</span>
              <span className="shrink-0 font-medium">{e.token_id === "local" ? "小文" : nameOf(e.token_id)}</span>
              <span className="shrink-0">{MESH_OP_LABEL[e.op] ?? e.op}</span>
              <span className="min-w-0 flex-1 basis-40 break-words text-muted-foreground">{e.detail}</span>
              <Badge variant={["ok", "done", "approved"].includes(e.result) ? "outline" : "warn"}>
                {MESH_RESULT_LABEL[e.result] ?? MESH_RESULT_LABEL[e.result.split(":")[0]] ?? e.result}
              </Badge>
            </div>
          ))}
        </div>
      )}
    </section>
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
    () => getJson<{ accounts?: Account[]; pending?: Pending[]; workspace?: string; link_secret_set?: boolean }>("/local/v1/accounts"),
    { pollMs: 2500 },
  );
  /* MuseMesh 节点真数据与待批准执行：节点接口读不到时只是不显示
   * 节点字段（账号列表照常），待批准执行读不到要明说，不能装没有。 */
  const nodesLoad = useLoad(
    () => getJson<{ nodes?: MeshNode[] }>("/local/v1/nodes")
      .then((d) => d.nodes ?? []),
    { pollMs: 5000 },
  );
  const jobsLoad = useLoad(
    () => getJson<{ jobs?: MeshJob[] }>("/local/v1/mesh/jobs")
      .then((d) => d.jobs ?? []),
    { pollMs: 2500 },
  );
  const nodeById = new Map((nodesLoad.data ?? []).map((n) => [n.token_id, n]));
  const pendingExec = (jobsLoad.data ?? []).filter(
    (j) => j.status === "pending_approval" && j.kind === "exec");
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
  /* 矩阵开关即时保存的乐观覆盖：账号轮询把真值带回来后与覆盖一致；
   * 失败立刻回滚到保存前的值并 toast，不假装已保存。 */
  const [meshOverride, setMeshOverride] = useState<Record<string, MeshPerms>>({});
  /* busy 按账号记集合：单值会被并发保存别的账号冲掉，冲掉后本账号
   * 开关提前解禁、拿着旧值再保存就会互相覆盖。ref 守卫挡同账号重入。 */
  const [meshBusy, setMeshBusy] = useState<ReadonlySet<string>>(new Set());
  const meshSaving = useRef(new Set<string>());
  const [auditKey, setAuditKey] = useState(0);

  const { reload: reloadAccounts } = accountsLoad;
  const load = useCallback(() => reloadAccounts(), [reloadAccounts]);
  useEffect(() => {
    const tick = setInterval(() => setNow(Date.now()), 1000);
    return () => clearInterval(tick);
  }, []);

  const invite = async (replaceId?: string) => {
    setBusy(true);
    try {
      const r = await postJson<{ copy_text: string }>("/local/v1/accounts/add", {});
      // Clipboard can fail (focus/permission); never claim "已复制"
      // unless the write actually landed. The invite itself is
      // valid either way — the waiting row can re-copy it.
      let copied = true;
      try { await navigator.clipboard.writeText(r.copy_text); }
      catch { copied = false; }
      if (replaceId) await postJson<OkResponse>(`/local/v1/pairing/${replaceId}/cancel`).catch(() => {});
      if (copied) toast.success("接入提示词已复制，粘贴给要接入的 Muse 就行");
      else toast.error("邀请已生成，但接入提示词没复制上（剪贴板被拦）。在下面「等待加入」那一行点「重新复制接入提示词」");
      load();
    } catch (e) { toast.error(`发邀请失败：${errorText(e)}`); }
    setBusy(false);
  };

  const recopy = async (p: Pending) => {
    let r;
    try {
      r = await postJson<{ copy_text: string }>(`/local/v1/pairing/${p.id}/copy`);
    } catch (e) { toast.error(errorText(e)); load(); return; }
    try {
      await navigator.clipboard.writeText(r.copy_text);
      toast.success("接入提示词已重新复制");
    } catch {
      toast.error("没复制上（剪贴板被拦），点页面任意处让窗口获得焦点，再点一次「重新复制接入提示词」");
    }
  };

  const cancelInvite = async (p: Pending) => {
    try {
      await postJson<OkResponse>(`/local/v1/pairing/${p.id}/cancel`);
      toast.success(TERMINAL.includes(p.stage) ? "已清除" : "邀请已取消");
      load();
    } catch (e) { toast.error(`操作失败：${errorText(e)}`); }
  };

  const decide = async (p: Pending, ok: boolean) => {
    if (ok && approve.roots === null) {
      toast.error("还没选工作区，先点一个项目，或者明确点「全部项目」");
      return;
    }
    try {
      await postJson<OkResponse>(`/local/v1/pairing/${p.id}/${ok ? "approve" : "reject"}`,
        ok ? { ...approve.scopes, roots: rootsList(approve.roots ?? ""), network_enabled: approve.network } : undefined);
      toast.success(ok
        ? `已允许「${p.reported_name || p.name}」接入，在它那一行点复制接入密钥，填进它弹出的连接卡`
        : `已拒绝「${p.reported_name || p.name}」，没有建账号`);
      setOpenId(null);
      setTimeout(load, 1000); load();
    } catch (e) { toast.error(`操作失败：${errorText(e)}`); load(); }
  };

  const saveEdit = async (a: Account) => {
    if (!edit) return;
    try {
      await postJson<OkResponse>(`/local/v1/accounts/${a.id}/update`, {
        name: edit.name.trim(), ...edit.scopes,
        roots: rootsList(edit.roots), network_enabled: edit.network,
      });
      toast.success("已保存，立刻生效");
      setOpenId(null); load();
    } catch (e) { toast.error(`保存失败：${errorText(e)}`); }
  };

  /* 矩阵权限整包保存：开关和白名单共用一条路——乐观更新、POST
   * 即时生效、失败回滚原样并 toast 说清。返回是否保存成功，
   * 白名单添加失败时保留输入不清空。 */
  const saveMesh = async (a: Account, next: MeshPerms, doneText: string): Promise<boolean> => {
    if (meshSaving.current.has(a.id)) return false; // 同账号保存中：不叠加，避免旧值覆盖新值
    meshSaving.current.add(a.id);
    const prev = meshOf(a, meshOverride[a.id]);
    setMeshOverride((o) => ({ ...o, [a.id]: next }));
    setMeshBusy((b) => new Set(b).add(a.id));
    try {
      await postJson<OkResponse>(`/local/v1/accounts/${a.id}/mesh`, { mesh: next });
      toast.success(doneText);
      load(); setAuditKey((k) => k + 1);
      return true;
    } catch (e) {
      setMeshOverride((o) => ({ ...o, [a.id]: prev }));
      toast.error(`矩阵权限保存失败，已恢复原样：${errorText(e)}`);
      return false;
    } finally {
      meshSaving.current.delete(a.id);
      setMeshBusy((b) => { const n = new Set(b); n.delete(a.id); return n; });
    }
  };

  const toggleMesh = async (a: Account, key: MeshKey, value: boolean) => {
    const prev = meshOf(a, meshOverride[a.id]);
    const next: MeshPerms = { ...prev, [key]: value };
    const label = MESH_FOLDER_SWITCHES.find((s) => s.key === key)?.label ?? key;
    await saveMesh(a, next, `「${a.name}」${label}已${value ? "开" : "关"}，立刻生效`);
  };

  const setMeshRole = async (a: Account, role: MeshRole) => {
    const prev = meshOf(a, meshOverride[a.id]);
    if (meshRoleOf(prev) === role) return;
    const label = MESH_ROLES.find((r) => r.key === role)?.label ?? role;
    await saveMesh(a, meshWithRole(prev, role),
      `「${a.name}」节点权限已设为「${label}」，立刻生效`);
  };

  const saveWhitelist = async (a: Account, list: string[], doneText: string): Promise<boolean> => {
    const prev = meshOf(a, meshOverride[a.id]);
    return saveMesh(a, { ...prev, exec_whitelist: list }, doneText);
  };

  const decideExec = async (j: MeshJob, ok: boolean) => {
    if (!ok && !(await confirm({
      key: "reject-mesh-exec", title: "拒绝这次跨账号执行？",
      description: `「${j.from_name || j.from_id}」想让「${j.to_name || j.to_id}」执行：${j.command || j.title || ""}。拒绝后这条命令不会跑。`,
      confirmLabel: "拒绝", destructive: true,
    }))) return;
    try {
      await postJson<OkResponse>(`/local/v1/mesh/jobs/${j.id}/${ok ? "approve" : "reject"}`);
      toast.success(ok ? "已批准，节点领走后执行" : "已拒绝，这条命令不会跑");
      jobsLoad.reload(); setAuditKey((k) => k + 1);
    } catch (e) {
      toast.error(`操作失败：${errorText(e)}`);
      jobsLoad.reload();
    }
  };

  const toggleDisabled = async (a: Account) => {
    const disabling = a.state !== "disabled";
    try {
      await postJson<OkResponse>(`/local/v1/accounts/${a.id}/${disabling ? "disable" : "enable"}`);
      toast.success(disabling
        ? `已停用「${a.name}」，它立刻不能再操作这台电脑，点启用可恢复`
        : `已启用「${a.name}」`);
      load();
    } catch (e) { toast.error(`操作失败：${errorText(e)}`); load(); }
  };

  const removeAccount = async (a: Account) => {
    if (!(await confirm({
      key: "remove-account", title: `移除「${a.name}」？`,
      description: "移除后它的接入密钥立刻失效，账号记录一并删掉，不能恢复。只是暂时不让它用，点停用就行。",
      confirmLabel: "移除", destructive: true,
    }))) return;
    try {
      await postJson<OkResponse>(`/local/v1/accounts/${a.id}/remove`);
      toast.success(`已移除「${a.name}」`);
      setOpenId(null); load();
    } catch (e) { toast.error(`移除失败：${errorText(e)}`); load(); }
  };

  const copyAccessKey = async (a: Account, reset = false) => {
    if (reset && !(await confirm({ key: "reset-key", title: `重置「${a.name}」的接入密钥？`, description: "旧密钥立刻失效，需要把新密钥重新填进它的连接器卡。", confirmLabel: "重置", destructive: true }))) return;
    let r;
    try {
      r = await postJson<{ access_key: string }>(`/local/v1/accounts/${a.id}/access-key${reset ? "/reset" : ""}`);
    } catch (e) { toast.error(errorText(e)); load(); return; }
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

      {/* 待批准执行置顶：跨账号命令没批准绝不跑，批准入口最先看到 */}
      {accounts !== null && jobsLoad.status === "error" && (
        <LoadError title="待批准执行" error={jobsLoad.error}
          onRetry={() => jobsLoad.reload()} />
      )}
      {accounts !== null && pendingExec.length > 0 && (
        <section aria-label="待批准执行" className="flex flex-col gap-2">
          <h2 className="text-sm font-semibold">待批准执行（{pendingExec.length}）</h2>
          <div className="overflow-hidden rounded-xl border">
            {pendingExec.map((j) => (
              <div key={j.id} className="border-b border-warn/40 bg-warn-bg px-4 py-3 last:border-b-0">
                <div className="flex flex-wrap items-center gap-2">
                  <Badge variant="warn">待批准</Badge>
                  <span className="min-w-0 flex-1 basis-48 text-sm break-words">
                    {`「${j.from_name || j.from_id || "未知账号"}」想让「${j.to_name || j.to_id || "未知账号"}」执行命令${j.title ? `（${j.title}）` : ""}`}
                  </span>
                </div>
                <pre className="mt-2 overflow-auto rounded-lg bg-muted p-3 text-xs break-all whitespace-pre-wrap">
                  {j.command || "（后端没给命令原文）"}
                </pre>
                <div className="mt-2 flex flex-wrap gap-2">
                  <Button size="sm" onClick={() => decideExec(j, true)}>批准执行</Button>
                  <Button size="sm" variant="destructive-outline"
                    onClick={() => decideExec(j, false)}>拒绝</Button>
                </div>
              </div>
            ))}
          </div>
        </section>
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
                      <div className="text-sm break-words text-muted-foreground">
                        正在请求操作这台电脑，选好权限和工作区再允许
                        {p.node_fingerprint && <> · 节点指纹 <span className="font-mono">{p.node_fingerprint}</span></>}
                        {accountsLoad.data?.link_secret_set === false && (
                          <> · 还没填 Link 组网密码：先到设置页填好，不然批准了也下发不了组网配置</>
                        )}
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
                    {nodeLine(nodeById.get(a.id)) && (
                      <div className="text-sm break-words text-muted-foreground">
                        {nodeLine(nodeById.get(a.id))}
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
                    <MeshPicker mesh={meshOf(a, meshOverride[a.id])}
                      busy={meshBusy.has(a.id)}
                      onRole={(role) => setMeshRole(a, role)}
                      onToggle={(key, value) => toggleMesh(a, key, value)} />
                    <ExecWhitelist accountName={a.name}
                      mesh={meshOf(a, meshOverride[a.id])}
                      busy={meshBusy.has(a.id)}
                      onSave={(list, doneText) => saveWhitelist(a, list, doneText)} />
                    {meshRoleOf(meshOf(a, meshOverride[a.id])) !== "report" && (
                      nodeById.get(a.id)?.online ? (
                        <RemoteFolder account={a}
                          mesh={meshOf(a, meshOverride[a.id])} />
                      ) : (
                        <div className="text-sm text-muted-foreground">
                          远程文件夹已开，但这个节点现在不在线，等它上线后这里能浏览它的文件夹。
                        </div>
                      )
                    )}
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

      {accounts !== null && (
        <MeshAudit accounts={accounts} refreshKey={auditKey} />
      )}
    </div>
  );
}
