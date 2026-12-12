import { useCallback, useEffect, useRef, useState } from "react";
import {
  CheckIcon,
  ChevronDownIcon,
  ChevronRightIcon,
  ChevronUpIcon,
  CircleIcon,
  EyeIcon,
  FolderIcon,
  PlusIcon,
  FilePenIcon,
  LoaderIcon,
  MoreHorizontalIcon,
  PauseIcon,
  PlayIcon,
  SearchIcon,
  SquareIcon,
  TerminalIcon,
  Undo2Icon,
  WrenchIcon,
} from "lucide-react";
import {
  controlTask,
  getTaskChanges,
  retryCheckpoint,
  undoTask,
  type ActivityEvent,
  type TaskChange,
  type TaskInfo,
} from "@/lib/api";
import { formatBytes, timeAgo } from "@/lib/format";
import { Button } from "@/components/ui/button";
import { cn } from "@/lib/utils";
import { useConfirm } from "@/components/confirm-dialog";

/* Feedback stream (2026-12-09, Codex/Claude style): a task reads
 * as a narrative ledger, not a dashboard card. Header "已处理
 * X分Y秒", the agent's purpose reports as human sentences, action
 * groups folded into grey summary lines （已探索 N 个文件 / 已运行
 * N 条命令 / N 个文件已更改 +a -b), plan as a quiet checklist
 * section, and a steering bar at the bottom （纠偏 / 暂停 / 停止）. */

export function useNow(intervalMs = 1000): number {
  const [now, setNow] = useState(Date.now());
  useEffect(() => {
    const t = setInterval(() => setNow(Date.now()), intervalMs);
    return () => clearInterval(t);
  }, [intervalMs]);
  return now;
}

function elapsed(task: TaskInfo, toMs: number): string {
  let ms = toMs - new Date(task.started_at).getTime() - (task.paused_total_ms ?? 0);
  if (task.paused_at) ms -= toMs - new Date(task.paused_at).getTime();
  const sec = Math.max(0, Math.floor(ms / 1000));
  if (sec < 60) return `${sec} 秒`;
  const min = Math.floor(sec / 60);
  if (min < 60) return `${min} 分 ${sec % 60} 秒`;
  return `${Math.floor(min / 60)} 小时 ${min % 60} 分`;
}

const SUMMARY: Record<string, (n: number) => string> = {
  read: (n) => `已探索 ${n} 个文件`,
  search: (n) => `已搜索 ${n} 次`,
  write: (n) => `已写入 ${n} 个文件`,
  command: (n) => `已运行 ${n} 条命令`,
  other: (n) => `已调用 ${n} 个工具`,
};

const CATEGORY_ICON: Record<string, typeof EyeIcon> = {
  read: EyeIcon,
  search: SearchIcon,
  write: FilePenIcon,
  command: TerminalIcon,
  other: WrenchIcon,
};

type StreamItem =
  | { kind: "narration"; key: string; text: string; at: string }
  | { kind: "directive"; key: string; text: string; at: string }
  | { kind: "blocked"; key: string; e: ActivityEvent; count: number }
  | { kind: "group"; key: string; category: string; events: ActivityEvent[] };

function buildStream(events: ActivityEvent[]): StreamItem[] {
  const chronological = [...events].sort((a, b) => a.id - b.id);
  const items: StreamItem[] = [];
  for (const e of chronological) {
    if (e.tool === "report") {
      items.push({ kind: "narration", key: String(e.id), text: e.target, at: e.at });
      continue;
    }
    if (e.category === "directive" || e.tool === "directive") {
      items.push({ kind: "directive", key: String(e.id), text: e.target, at: e.at });
      continue;
    }
    if (e.status === "blocked") {
      const last = items[items.length - 1];
      if (last?.kind === "blocked" && blockedText(last.e) === blockedText(e)) last.count++;
      else items.push({ kind: "blocked", key: String(e.id), e, count: 1 });
      continue;
    }
    const category = e.category ?? "other";
    const last = items[items.length - 1];
    if (last?.kind === "group" && last.category === category) {
      last.events.push(e);
    } else {
      items.push({ kind: "group", key: String(e.id), category, events: [e] });
    }
  }
  return items;
}

function EventDetail({ e }: { e: ActivityEvent }) {
  return (
    <div className="py-0.5">
      <div className="flex items-center gap-2 text-[13px]">
        <span
          className={cn(
            "size-1.5 shrink-0 rounded-full",
            e.status === "ok" ? "bg-ok" : e.status === "running" ? "bg-primary animate-pulse" : "bg-bad",
          )}
        />
        <span className="min-w-0 flex-1 truncate font-mono text-xs text-muted-foreground" title={e.detail || e.target}>
          {e.target}
          {e.detail ? ` · ${e.detail}` : ""}
        </span>
        {(e.lines_added || e.lines_removed) ? (
          <span className="shrink-0 text-xs tabular-nums">
            <span className="text-ok">+{e.lines_added ?? 0}</span>{" "}
            <span className="text-bad">-{e.lines_removed ?? 0}</span>
          </span>
        ) : null}
        {(e.bytes ?? 0) > 0 && <span className="shrink-0 text-xs tabular-nums text-muted-foreground">{formatBytes(e.bytes!)}{e.duration_ms > 0 ? ` · ${formatBytes(e.bytes! / (e.duration_ms / 1000))}/s` : ""}</span>}
        <span className="shrink-0 text-xs text-muted-foreground">{timeAgo(e.at)}</span>
      </div>
      {e.output && (
        <pre className="mt-1 ml-3.5 max-h-48 overflow-auto rounded-md bg-muted/60 p-2 font-mono text-[11px] leading-relaxed whitespace-pre-wrap">
          {e.output}
        </pre>
      )}
    </div>
  );
}

function GroupLine({ category, events }: { category: string; events: ActivityEvent[] }) {
  const runningCmd = category === "command" && events.some((e) => e.status === "running");
  const [open, setOpen] = useState(false);
  const shown = open || runningCmd;
  const Icon = CATEGORY_ICON[category] ?? WrenchIcon;
  const running = events.some((e) => e.status === "running");
  const totalBytes = events.reduce((s, e) => s + (e.bytes ?? 0), 0);
  const totalMs = events.reduce((s, e) => s + (e.duration_ms ?? 0), 0);
  const label = running && category === "command"
    ? `正在运行命令…`
    : (SUMMARY[category] ?? SUMMARY.other)(events.length);
  return (
    <div>
      <button
        className="flex w-full items-center gap-1.5 rounded-md px-1 py-0.5 text-left text-sm text-foreground/70 hover:bg-muted/50"
        onClick={() => setOpen((v) => !v)}
      >
        <Icon className="size-4 shrink-0" />
        <span className={cn(running && "text-foreground")}>{label}</span>
        {totalBytes > 0 && <span className="text-xs tabular-nums text-muted-foreground">传输 {formatBytes(totalBytes)}{totalMs > 0 ? ` · ${formatBytes(totalBytes / (totalMs / 1000))}/s` : ""}{running ? " · 传输中" : ""}</span>}
        <ChevronRightIcon className={cn("size-3.5 shrink-0 transition-transform", shown && "rotate-90")} />
      </button>
      {shown && (
        <div className="ml-2 border-l pl-3">
          {events.map((e) => (
            <EventDetail key={e.id} e={e} />
          ))}
        </div>
      )}
    </div>
  );
}

const TOOL_CN: Record<string, string> = {
  write: "写入文件", mkdir: "建目录", exec: "运行命令",
  read: "读取文件", list: "列目录", search: "搜索",
};

function blockedText(e: ActivityEvent): string {
  const what = TOOL_CN[e.tool] ?? "一次操作";
  const d = e.detail || "";
  const why = d.includes("claimed")
    ? "另一个任务正在写同一个文件"
    : d.includes("paused")
      ? "任务已被你暂停"
      : d.includes("stopped")
        ? "任务已被你停止"
        : d.includes("directive") || d.includes("纠偏")
          ? "先送达你的纠偏指令"
          : d.includes("task")
            ? "它还没报计划领任务"
            : "不符合当前规则";
  return `已拦下${what}：${why}。`;
}

function splitDiff(diff: string): { path: string; body: string }[] {
  if (!diff) return [];
  const parts = diff.split(/(?=^diff --git )/m).filter(Boolean);
  return parts.map((body) => {
    const m = body.match(/^diff --git a\/(.+?) b\//m);
    return { path: m ? m[1] : "diff", body };
  });
}

function Changes({ task }: { task: TaskInfo }) {
  const confirm = useConfirm();
  const [changes, setChanges] = useState<TaskChange[] | null>(null);
  const [diff, setDiff] = useState("");
  const [open, setOpen] = useState(false);
  const [openFile, setOpenFile] = useState<string>("");
  const [busy, setBusy] = useState(false);
  const [msg, setMsg] = useState("");
  const loadedFor = useRef("");

  const load = async () => {
    setBusy(true);
    try {
      const res = await getTaskChanges(task.id);
      setChanges(res.changes);
      setDiff(res.diff ?? "");
    } catch (err) {
      setMsg(err instanceof Error ? err.message : "读取改动失败");
    } finally {
      setBusy(false);
    }
  };

  useEffect(() => {
    if (task.checkpoint?.undoable && loadedFor.current !== task.id + task.last_activity_at) {
      loadedFor.current = task.id + task.last_activity_at;
      void load();
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [task.id, task.last_activity_at, task.checkpoint?.undoable]);

  if (!task.checkpoint?.undoable) {
    return (
      <div className="flex flex-wrap items-center gap-2">
        <p className="text-[13px] text-foreground/70">
          {task.checkpoint?.note ?? "未留存档点，改动不可撤销。"}
          {" "}现在补留的话，存档点是此刻的状态，之后撤销只退回补留这一刻，退不回任务开始前。
        </p>
        <Button
          variant="outline"
          size="sm"
          disabled={busy}
          onClick={async () => {
            setBusy(true);
            try {
              const res = await retryCheckpoint(task.id);
              setMsg(res.ok ? "存档点补上了：撤销将退回补留这一刻（不是任务开始前）。" : res.note ?? "还是没留上，稍后再试。");
              if (res.ok) await load();
            } catch {
              setMsg("重试失败，稍后再试。");
            } finally {
              setBusy(false);
            }
          }}
        >
          现在补留存档点
        </Button>
        {msg && <p className="text-xs">{msg}</p>}
      </div>
    );
  }
  const added = (changes ?? []).reduce((a, c) => a + c.added, 0);
  const removed = (changes ?? []).reduce((a, c) => a + c.removed, 0);
  const files = splitDiff(diff);
  return (
    <div className="flex flex-col gap-1">
      <div className="flex flex-wrap items-center gap-2">
        <button
          className="inline-flex items-center gap-1.5 rounded-full border px-2.5 py-1 text-[13px] text-muted-foreground hover:bg-muted/50"
          onClick={() => { setOpen((v) => !v); if (!open) void load(); }}
        >
          <FilePenIcon className="size-3.5" />
          {changes === null
            ? "查看文件改动"
            : changes.length === 0
              ? "暂无文件改动"
              : `${changes.length} 个文件已更改`}
          {changes && changes.length > 0 && (
            <span className="tabular-nums">
              <span className="text-ok">+{added}</span> <span className="text-bad">-{removed}</span>
            </span>
          )}
          <ChevronRightIcon className={cn("size-3 transition-transform", open && "rotate-90")} />
        </button>
        {changes !== null && changes.length > 0 && (
        <Button
          variant="ghost"
          size="sm"
          disabled={busy}
          onClick={async () => {
            const active = task.status === "running" || task.status === "paused";
            const ok = await confirm({
              key: "undo-task",
              title: active ? "任务还在运行，确定撤销？" : "把文件退回任务开始前的状态？",
              description: active ? "撤销会先停止这个任务，再把文件退回任务开始前。" : undefined,
              confirmLabel: "撤销",
              destructive: true,
            });
            if (!ok) return;
            setBusy(true);
            try {
              if (active) await controlTask(task.id, "stop");
              await undoTask(task.id);
              setMsg("已退回任务开始前。");
              await load();
            } catch (err) {
              setMsg(err instanceof Error ? err.message : "撤销失败");
            } finally {
              setBusy(false);
            }
          }}
        >
          <Undo2Icon className="size-3.5" /> 撤销
        </Button>
        )}
      </div>
      {msg && <p className="text-xs">{msg}</p>}
      {open && changes && (
        <div className="flex flex-col">
          {changes.map((c) => {
            const fileDiff = files.find((f) => f.path === c.path || f.path.endsWith(c.path));
            return (
              <div key={c.path}>
                <button
                  className="flex w-full items-center gap-2 px-1 py-0.5 text-left text-[13px] hover:bg-muted/50"
                  onClick={() => setOpenFile(openFile === c.path ? "" : c.path)}
                >
                  <span className="min-w-0 flex-1 truncate font-mono text-xs">{c.path}</span>
                  {c.new && <span className="text-xs text-ok">新建</span>}
                  <span className="text-xs tabular-nums">
                    <span className="text-ok">+{c.added}</span> <span className="text-bad">-{c.removed}</span>
                  </span>
                </button>
                {openFile === c.path && fileDiff && (
                  <pre className="max-h-80 overflow-auto rounded-md bg-muted/60 p-2 font-mono text-[11px] leading-relaxed whitespace-pre-wrap">
                    {fileDiff.body}
                  </pre>
                )}
              </div>
            );
          })}
        </div>
      )}
    </div>
  );
}

/* Bottom control pill (2026-12-12, scheme C, Cursor-style,
 * Xiaowen picked): state-driven small pill — only status + stop
 * stay resident; pause / auto-approve / workspace live in the
 * overflow menu (progressive disclosure). Idle/finished tasks
 * show no pill at all. */
type Scopes = { search: boolean; read: boolean; write: boolean; exec: boolean };

function clockElapsed(task: TaskInfo, toMs: number): string {
  let ms = toMs - new Date(task.started_at).getTime() - (task.paused_total_ms ?? 0);
  if (task.paused_at) ms -= toMs - new Date(task.paused_at).getTime();
  const sec = Math.max(0, Math.floor(ms / 1000));
  const h = Math.floor(sec / 3600), m = Math.floor((sec % 3600) / 60), ss = sec % 60;
  const mm = h > 0 ? String(m).padStart(2, "0") : String(m);
  return `${h > 0 ? h + ":" : ""}${mm}:${String(ss).padStart(2, "0")}`;
}

function ControlBar({ task }: { task: TaskInfo }) {
  const confirm = useConfirm();
  const now = useNow(1000);
  const [busy, setBusy] = useState(false);
  const [menu, setMenu] = useState(false);
  const [wsOpen, setWsOpen] = useState(false);
  const [auto, setAuto] = useState<boolean | null>(null);
  const [account, setAccount] = useState<{ name: string; scopes: Scopes; roots: string[] } | null>(null);
  const [folders, setFolders] = useState<string[]>([]);
  const [workspaceBase, setWorkspaceBase] = useState("");
  const [msg, setMsg] = useState("");

  const load = useCallback(() => {
    fetch("/local/v1/settings").then((r) => r.json()).then((d) => setAuto(!!d.auto_continue)).catch(() => {});
    fetch("/local/v1/accounts").then((r) => r.json()).then((d) => {
      const a = (d.accounts ?? []).find((x: { id: string }) => x.id === task.token_id);
      if (a) setAccount({ name: a.name, scopes: a.scopes, roots: a.roots ?? [] });
      setWorkspaceBase(d.workspace ?? "");
    }).catch(() => {});
    fetch("/local/v1/workspaces").then((r) => r.json()).then((d) => setFolders(d.folders ?? [])).catch(() => {});
  }, [task.token_id]);
  useEffect(() => { if (menu) load(); }, [menu, load]);

  if (task.status === "done" || task.status === "stopped" || task.status === "stalled" || task.status === "closeable") return null;

  const post = async (url: string, body: unknown) => {
    const r = await fetch(url, { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify(body) });
    if (!r.ok) throw new Error((await r.text()).trim() || "保存失败");
    return r.json().catch(() => ({}));
  };
  const flash = (m: string) => { setMsg(m); setTimeout(() => setMsg(""), 2500); };
  const act = async (action: "pause" | "resume" | "stop" | "approve-waiting") => {
    setBusy(true); setMsg("");
    try { await controlTask(task.id, action, ""); setMenu(false); }
    catch (err) { flash(err instanceof Error ? err.message : "操作失败"); }
    finally { setBusy(false); }
  };
  const toggleAuto = async () => {
    const next = !auto;
    try { await post("/local/v1/settings", { auto_continue: next }); setAuto(next); flash(next ? "自动审批已开" : "自动审批已关，等待确认都要你点头"); }
    catch (e) { flash((e as Error).message); }
  };
  const setWorkspace = async (rel: string) => {
    try {
      await post(`/local/v1/accounts/${task.token_id}/update`, { roots: rel ? [rel] : [] });
      flash(rel ? `工作区已切到 ${rel}` : "工作区已切到全部项目");
      setWsOpen(false); load();
    } catch (e) { flash((e as Error).message); }
  };
  const pickFolder = async () => {
    flash("已弹出文件夹选择框…");
    try {
      const d = await post("/local/v1/workspaces/pick", {});
      if (d.cancelled) { flash("没选文件夹"); return; }
      await setWorkspace(d.workspace ?? "");
    } catch (e) { flash((e as Error).message); }
  };
  const rootLabel = (() => {
    if (!account || account.roots.length === 0) return "全部项目";
    return account.roots.map((r) => {
      const norm = r.replace(/[\\/]+$/, "");
      if (workspaceBase && norm.toLowerCase() === workspaceBase.replace(/[\\/]+$/, "").toLowerCase()) return "全部项目";
      return norm.split(/[\\/]/).pop() || norm;
    }).join("、");
  })();

  const waiting = task.status === "waiting";
  const paused = task.status === "paused";
  const statusWord = waiting ? "等你确认" : paused ? "已暂停" : "运行中";
  const dot = waiting ? "bg-warn" : paused ? "bg-muted-foreground/50" : "bg-ok";
  const menuItem = "flex w-full items-center gap-2 px-3.5 py-2.5 text-left text-sm hover:bg-muted/60 disabled:opacity-50";

  return (
    <div className="relative flex shrink-0 flex-col items-center gap-1 self-center">
      {menu && (
        <>
          <div className="fixed inset-0 z-40" onClick={() => { setMenu(false); setWsOpen(false); }} />
          <div className="absolute right-0 bottom-full z-50 mb-2 w-64 overflow-hidden rounded-2xl border bg-background py-1 shadow-xl">
            {paused ? (
              <button type="button" className={menuItem} disabled={busy} onClick={() => void act("resume")}>
                <PlayIcon className="size-4 shrink-0 text-muted-foreground" />恢复任务
              </button>
            ) : waiting ? null : (
              <button type="button" className={menuItem} disabled={busy} onClick={() => void act("pause")}>
                <PauseIcon className="size-4 shrink-0 text-muted-foreground" />暂停任务
              </button>
            )}
            <button type="button" role="switch" aria-checked={!!auto} className={menuItem} onClick={toggleAuto}
              title="已授权工作区的等待确认自动放行；删除/公开/凭据类仍要人工">
              <span className={cn("flex-1", auto && "font-medium text-primary")}>自动审批：{auto ? "开" : "关"}</span>
              <span className={cn("relative h-4 w-7 shrink-0 rounded-full transition-colors", auto ? "bg-primary" : "bg-muted-foreground/30")}>
                <span className={cn("absolute top-0.5 size-3 rounded-full bg-background shadow transition-all", auto ? "left-[14px]" : "left-0.5")} />
              </span>
            </button>
            <button type="button" className={menuItem} onClick={() => setWsOpen(!wsOpen)}
              title="它只能在选中的项目文件夹里干活">
              <FolderIcon className="size-4 shrink-0 text-muted-foreground" />
              <span className="min-w-0 flex-1 truncate">工作区：{rootLabel}</span>
              <ChevronDownIcon className={cn("size-3.5 shrink-0 opacity-60 transition-transform", wsOpen && "rotate-180")} />
            </button>
            {wsOpen && (
              <div className="max-h-56 overflow-auto border-t bg-muted/30 py-1">
                <button type="button" className={menuItem} onClick={() => setWorkspace("")}>
                  <FolderIcon className="size-4 shrink-0 text-muted-foreground" /><span className="flex-1">全部项目</span>
                  {rootLabel === "全部项目" && <CheckIcon className="size-4 text-primary" />}
                </button>
                {folders.map((f) => (
                  <button key={f} type="button" className={menuItem} onClick={() => setWorkspace(f)} title={f}>
                    <FolderIcon className="size-4 shrink-0 text-muted-foreground" />
                    <span className="min-w-0 flex-1 truncate">{f}</span>
                    {rootLabel === f && <CheckIcon className="size-4 shrink-0 text-primary" />}
                  </button>
                ))}
                <button type="button" className={menuItem} onClick={pickFolder}>
                  <PlusIcon className="size-4 shrink-0" />添加工作区…
                </button>
              </div>
            )}
            {msg && <p className="border-t px-3.5 py-2 text-xs text-muted-foreground">{msg}</p>}
          </div>
        </>
      )}
      <div className="flex items-center gap-2 rounded-full border border-black/5 bg-card/85 py-1.5 pr-1.5 pl-4 shadow-[0_8px_28px_rgb(0_0_0/.10),0_1px_4px_rgb(0_0_0/.06)] backdrop-blur-xl">
        <span className={cn("size-2 shrink-0 rounded-full", dot, !paused && !waiting && "animate-pulse")} />
        <span className="text-sm font-medium whitespace-nowrap tabular-nums">{statusWord} {clockElapsed(task, waiting && task.waiting_since ? new Date(task.waiting_since).getTime() : now)}</span>
        {waiting && !task.waiting_auto_at ? (
          <button type="button" disabled={busy} onClick={() => void act("approve-waiting")}
            className="inline-flex items-center gap-1.5 rounded-full bg-foreground px-3.5 py-1.5 text-sm font-medium text-background transition active:scale-95 disabled:opacity-50">
            <PlayIcon className="size-3.5" />确认继续
          </button>
        ) : paused ? (
          <button type="button" disabled={busy} onClick={() => void act("resume")}
            className="inline-flex items-center gap-1.5 rounded-full bg-foreground px-3.5 py-1.5 text-sm font-medium text-background transition active:scale-95 disabled:opacity-50">
            <PlayIcon className="size-3.5" />恢复
          </button>
        ) : waiting ? null : (
          <button type="button" disabled={busy}
            onClick={async () => {
              if (await confirm({ key: "stop-task", title: "停止这个任务？", description: "后续写文件/跑命令会被拒绝。", confirmLabel: "停止", destructive: true })) void act("stop");
            }}
            className="inline-flex items-center gap-1.5 rounded-full bg-primary px-3.5 py-1.5 text-sm font-medium text-primary-foreground transition hover:bg-primary/90 active:scale-95 disabled:opacity-50">
            <SquareIcon className="size-3 fill-current" />停止
          </button>
        )}
        <button type="button" aria-label="更多控制" title="暂停 / 自动审批 / 工作区"
          onClick={() => { setMenu(!menu); if (menu) setWsOpen(false); }}
          className={cn("inline-flex size-8 items-center justify-center rounded-full transition active:scale-95", menu ? "bg-muted text-foreground" : "text-muted-foreground hover:bg-muted/60")}>
          <MoreHorizontalIcon className="size-5" />
        </button>
      </div>
      {!menu && msg && <p className="text-xs text-muted-foreground">{msg}</p>}
      {(task.directives?.length ?? 0) > 0 && (
        <p className="text-xs text-warn">
          有 {task.directives!.length} 条纠偏待送达——等它下次汇报或调用工具时强制送达，它现在还没看到
        </p>
      )}
    </div>
  );
}

export function TaskCard({
  task,
  events,
  now,
  compact = false,
}: {
  task: TaskInfo;
  events: ActivityEvent[];
  now: number;
  compact?: boolean;
}) {
  const lastAgeSec = Math.floor((now - new Date(task.last_activity_at).getTime()) / 1000);
  const silent = task.status === "running" && lastAgeSec > 60;
  const endMs = task.status === "waiting" && task.waiting_since
    ? new Date(task.waiting_since).getTime()
    : task.finished_at ? new Date(task.finished_at).getTime() : now;
  const doneCount = task.plan.filter((s) => s.status === "done").length;
  const stream = buildStream(events);
  const statusWord =
    task.status === "done" ? "已完成"
    : task.status === "stopped" ? "已停止"
     : task.status === "paused" ? "已暂停"
    : task.status === "stalled" ? "已停滞（超过 5 分钟没心跳，不再计入进行中）"
    : task.status === "closeable" ? "可关闭（空闲超过 1 小时）"
    : task.status === "waiting" ? "等你确认"
    : "正在处理";
  const finished = task.status === "done" || task.status === "stopped" || task.status === "stalled" || task.status === "closeable";
  const [manual, setManual] = useState<string | null>(() => {
    try { return localStorage.getItem(`mb-plan-collapsed-${task.id}`); } catch { return null; }
  });
  const [showDone, setShowDone] = useState(false);
  const streamRef = useRef<HTMLDivElement>(null);
  const stickRef = useRef(true);
  const [showJump, setShowJump] = useState(false);
  const lastEventKey = events.length ? `${events[events.length-1].at}-${events.length}` : "";
  useEffect(() => {
    const el = streamRef.current;
    if (el && stickRef.current) el.scrollTo({ top: el.scrollHeight, behavior: "smooth" });
  }, [lastEventKey, task.status, task.doing]);
  const onStreamScroll = () => {
    const el = streamRef.current; if (!el) return;
    const nearBottom = el.scrollHeight - el.scrollTop - el.clientHeight < 80;
    stickRef.current = nearBottom;
    setShowJump(!nearBottom);
  };
  const jumpBottom = () => {
    const el = streamRef.current; if (!el) return;
    stickRef.current = true; setShowJump(false);
    el.scrollTo({ top: el.scrollHeight, behavior: "smooth" });
  };
  const prevFinished = useRef(finished);
  useEffect(() => {
    // 任务刚完成时自动折叠（清掉运行中的手动展开）；完成后手动展开再记住。
    if (finished && !prevFinished.current) {
      setManual(null);
      try { localStorage.removeItem(`mb-plan-collapsed-${task.id}`); } catch { /* ignore */ }
    }
    prevFinished.current = finished;
  }, [finished, task.id]);
  const collapsed = manual !== null ? manual === "1" : finished;
  const toggleCollapsed = () => {
    const next = collapsed ? "0" : "1";
    setManual(next);
    try { localStorage.setItem(`mb-plan-collapsed-${task.id}`, next); } catch { /* ignore */ }
  };
  const currentStep = task.plan.find((x) => x.status === "in_progress");
  const doneSteps = task.plan.filter((x) => x.status === "done");
  const restSteps = task.plan.filter((x) => x.status !== "done");
  const projectName = task.project && !/^[?\s]+$/.test(task.project) ? task.project : "未命名任务";
  const elapsedWord = `${task.status === "running" && !silent ? "正在处理" : "已处理"} ${elapsed(task, endMs)}`;
  const dotCls = task.status === "done" ? "bg-ok" : task.status === "running" ? "bg-primary animate-pulse" : task.status === "paused" || task.status === "waiting" ? "bg-warn animate-pulse" : "bg-muted-foreground/50";
  const progress = task.plan.length > 0 && (
    <div className="flex gap-0.5">
      {task.plan.map((step, i) => (
        <span key={i} className={cn("h-1 flex-1 rounded-full", step.status === "done" ? "bg-ok" : step.status === "in_progress" ? "bg-primary" : "bg-muted-foreground/25")} />
      ))}
    </div>
  );
  const stepRow = (step: (typeof task.plan)[number], i: number) => (
    <li key={i} className={cn("flex items-center gap-1.5 rounded px-1.5 py-0.5 text-[13px] leading-5", step.status === "in_progress" && "bg-primary/10 font-semibold")}>
      {step.status === "done" ? (
        <CheckIcon className="size-3.5 shrink-0 text-ok" />
      ) : step.status === "in_progress" ? (
        <LoaderIcon className={cn("size-3.5 shrink-0 text-primary", task.status === "running" && "animate-spin")} />
      ) : (
        <CircleIcon className="size-3.5 shrink-0 text-muted-foreground/40" />
      )}
      <span className={cn("min-w-0 flex-1 truncate", step.status === "done" && "text-muted-foreground line-through")}>{step.title}</span>
      {step.status === "in_progress" && <span className="ml-auto shrink-0 text-[11px] text-primary">当前步</span>}
    </li>
  );
  const waitedSec = task.waiting_since ? Math.max(0, Math.floor((now - new Date(task.waiting_since).getTime()) / 1000)) : 0;
  const autoInSec = task.waiting_auto_at ? Math.max(0, Math.ceil((new Date(task.waiting_auto_at).getTime() - now) / 1000)) : null;
  return (
    <section className={cn("flex flex-col gap-1.5 px-1 py-1.5", !compact && "min-h-0 flex-1")}>
      {task.status === "waiting" && (
        <div className="shrink-0 rounded-xl border border-warn/50 bg-warn-bg px-3.5 py-2.5 text-sm text-warn">
          <div className="font-semibold">
            {autoInSec !== null ? `等待确认 · ${autoInSec} 秒后自动继续` : "等你确认，它停在这里了"}
            <span className="ml-2 text-xs font-normal opacity-80">已等 {waitedSec < 60 ? `${waitedSec} 秒` : `${Math.floor(waitedSec / 60)} 分 ${waitedSec % 60} 秒`}{waitedSec >= 300 ? "，等很久了" : ""}</span>
          </div>
          <p className="mt-0.5">{task.waiting_reason || "被安全检查拦住，等你确认继续处理这个仓库"}</p>
          <p className="mt-0.5 text-xs opacity-90">
            {autoInSec !== null
              ? "已授权项目自动继续已开启，倒计时结束自动放行并记录日志；删除/公开/凭据类不会自动放行。"
              : "点头方式：点下面「确认继续」，或回聊天说「确认继续」。时长已冻结，这不是假运行，也不是停滞。"}
          </p>
          {autoInSec === null && (
            <Button size="sm" className="mt-2 rounded-full" onClick={() => void controlTask(task.id, "approve-waiting", "")}>
              <PlayIcon className="size-3.5" /> 确认继续
            </Button>
          )}
        </div>
      )}
      {task.status === "stalled" && (
        <div className="shrink-0 rounded-xl border border-warn/50 bg-warn-bg px-3.5 py-2.5 text-sm text-warn">
          <div className="font-semibold">已停滞，它超过 5 分钟没心跳了</div>
          <p className="mt-0.5 text-xs opacity-90">不是等你确认，也没有继续按钮——它可能已经结束或断了。时长已冻结，不计入进行中。</p>
        </div>
      )}
      {task.status === "running" && task.auto_note && (
        <p className="shrink-0 rounded-md bg-ok/10 px-2.5 py-1.5 text-xs text-ok">{task.auto_note}</p>
      )}
      {collapsed ? (
        <button
          onClick={toggleCollapsed}
          title="展开计划"
          className="flex shrink-0 flex-col gap-2 rounded-2xl border bg-card px-3 py-2 text-left shadow-card hover:bg-muted/40"
        >
          <span className="flex w-full items-center gap-2.5">
            <span className={cn("size-2.5 shrink-0 rounded-full", dotCls)} />
            <span className="min-w-0 flex-1">
              <span className="block truncate text-sm font-semibold">
                {currentStep?.title ?? (finished ? statusWord : task.doing || projectName)}
              </span>
              <span className="block truncate text-xs text-muted-foreground">
                {projectName} · {statusWord}
              </span>
            </span>
            {task.plan.length > 0 && (
              <span className="shrink-0 rounded-full bg-background px-2 py-0.5 text-xs font-medium tabular-nums">
                {doneCount}/{task.plan.length} 步
              </span>
            )}
            <span className="mb-plan-elapsed shrink-0 text-xs text-muted-foreground tabular-nums">{elapsedWord}</span>
            <ChevronDownIcon className="size-4 shrink-0 text-muted-foreground" />
          </span>
          {task.plan.length > 0 && (
            <span className="flex w-full gap-1">
              {task.plan.map((step, i) => (
                <span key={i} className={cn("h-1 flex-1 rounded-full", step.status === "done" ? "bg-ok" : step.status === "in_progress" ? "bg-primary" : "bg-muted-foreground/25")} />
              ))}
            </span>
          )}
        </button>
      ) : (
        <div className="flex shrink-0 flex-col gap-1.5 rounded-2xl border bg-card px-3 py-1.5 shadow-card">
          <div className="flex items-center gap-2">
            <span className={cn("size-2 shrink-0 rounded-full", dotCls)} />
            <span className="shrink-0 text-sm font-semibold tabular-nums">{elapsedWord}</span>
            <span className="min-w-0 flex-1 truncate text-[13px] text-foreground/70">{projectName}</span>
            <span className="hidden shrink-0 text-xs text-muted-foreground sm:inline">
              {statusWord}
              {task.status === "running" && ` · 最后活动 ${timeAgo(task.last_activity_at)}`}
              {task.waiting && ` · 等待中：${task.waiting}`}
            </span>
            {task.plan.length > 0 && <span className="shrink-0 text-xs text-muted-foreground tabular-nums">{doneCount}/{task.plan.length} 步</span>}
            <button onClick={toggleCollapsed} title="折叠计划" className="shrink-0 rounded-md p-0.5 text-muted-foreground hover:bg-muted">
              <ChevronUpIcon className="size-4" />
            </button>
          </div>
          {silent && (
            <span className="w-fit rounded-full bg-warn-bg px-2 py-0.5 text-xs font-medium text-warn">超过 1 分钟没动静，可能卡住了</span>
          )}
          {progress}
          {(task.directives?.length ?? 0) > 0 && <p className="mb-plan-directive truncate rounded-md bg-warn-bg px-2 py-1 text-xs text-warn">纠偏变更：{task.directives![task.directives!.length-1].text}</p>}
          {task.plan.length > 0 && (
            <ol className="flex flex-col">
              {doneSteps.length > 0 && !showDone && (
                <li>
                  <button onClick={() => setShowDone(true)} className="flex items-center gap-1.5 rounded px-1.5 py-0.5 text-[13px] leading-5 text-muted-foreground hover:bg-muted/60">
                    <CheckIcon className="size-3.5 shrink-0 text-ok" /> 已完成 {doneSteps.length} 步
                    <ChevronRightIcon className="size-3.5" />
                  </button>
                </li>
              )}
              {showDone && doneSteps.map(stepRow)}
              {showDone && doneSteps.length > 0 && (
                <li>
                  <button onClick={() => setShowDone(false)} className="px-1.5 py-0.5 text-xs text-muted-foreground hover:underline">收起已完成</button>
                </li>
              )}
              {restSteps.map(stepRow)}
            </ol>
          )}
        </div>
      )}

      {task.warning && <p className="shrink-0 rounded-md bg-warn-bg/60 px-2 py-1 text-xs">{task.warning}</p>}

      {compact ? (
        <p className="truncate text-sm">
          {task.doing || "（未汇报）"}
          {task.plan.length > 0 && (
            <span className="ml-2 text-xs text-muted-foreground">{doneCount}/{task.plan.length} 步</span>
          )}
        </p>
      ) : (
        <>
          <div ref={streamRef} onScroll={onStreamScroll} className="relative min-h-0 flex-1 overflow-y-auto pr-1">
          <div className="flex flex-col gap-1">
            {stream.length === 0 && (
              <p className="text-sm">{task.doing || "等待第一次汇报…"}</p>
            )}
            {stream.map((item) => {
              switch (item.kind) {
                case "narration":
                  return (
                    <p key={item.key} className="py-1 text-sm leading-relaxed">
                      {item.text}
                    </p>
                  );
                case "directive":
                  return (
                    <p key={item.key} className="py-1 text-sm">
                      <span className="mr-1.5 rounded bg-warn-bg px-1.5 py-0.5 text-xs">你的指令</span>
                      {item.text}
                    </p>
                  );
                case "blocked":
                  return (
                    <p key={item.key} className="rounded-md bg-bad-bg/60 px-2 py-1 text-[13px]">
                      {blockedText(item.e)}{item.count > 1 ? `（重复 ${item.count} 次，已合并）` : ""}
                    </p>
                  );
                case "group":
                  return <GroupLine key={item.key} category={item.category} events={item.events} />;
              }
            })}
          </div>


          <Changes task={task} />
          {showJump && <button onClick={jumpBottom} className="sticky bottom-2 float-right rounded-full border bg-background px-3 py-1 text-xs shadow">回到底部 ↓</button>}
          </div>
          <ControlBar task={task} />
        </>
      )}
    </section>
  );
}
