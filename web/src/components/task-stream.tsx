import { useEffect, useRef, useState } from "react";
import { ChevronRightIcon, EyeIcon, FilePenIcon, SearchIcon, TerminalIcon, Undo2Icon, WrenchIcon } from "lucide-react";
import { controlTask, getTaskChanges, retryCheckpoint, undoTask, type ActivityEvent, type TaskChange, type TaskInfo } from "@/lib/api";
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
  const [now, setNow] = useState(() => Date.now());
  useEffect(() => {
    const t = setInterval(() => setNow(Date.now()), intervalMs);
    return () => clearInterval(t);
  }, [intervalMs]);
  return now;
}

// elapsedMs is the single source for task clock math (paused time
// excluded); elapsed/clockElapsed only format it differently.
export function elapsedMs(task: TaskInfo, toMs: number): number {
  let ms = toMs - new Date(task.started_at).getTime() - (task.paused_total_ms ?? 0);
  if (task.paused_at) ms -= toMs - new Date(task.paused_at).getTime();
  return Math.max(0, ms);
}

export function elapsed(task: TaskInfo, toMs: number): string {
  const sec = Math.floor(elapsedMs(task, toMs) / 1000);
  if (sec < 60) return `${sec} 秒`;
  const min = Math.floor(sec / 60);
  if (min < 60) return `${min} 分 ${sec % 60} 秒`;
  return `${Math.floor(min / 60)} 小时 ${min % 60} 分`;
}

const CATEGORY_ICON: Record<string, typeof EyeIcon> = {
  read: EyeIcon,
  search: SearchIcon,
  write: FilePenIcon,
  command: TerminalIcon,
  other: WrenchIcon,
  action: WrenchIcon,
};

function shortObject(e: ActivityEvent): string {
  const target = (e.target || "").trim();
  if (!target) return "未命名对象";
  // Relative path, not just basename: same-named files in
  // different folders must stay distinguishable.
  return target.replace(/\\/g, "/");
}

function eventLabel(e: ActivityEvent): string {
  const object = shortObject(e);
  if (e.category === "action") return object;
  if (e.category === "command") return `${e.status === "running" ? "正在运行" : "已运行"} ${object}`;
  if (e.category === "read") return e.tool === "list" ? `已列出目录 ${object}` : `已读取 ${object}`;
  if (e.category === "search") return `已搜索 ${object}`;
  if (e.category === "write") return e.tool === "mkdir" ? `已建目录 ${object}` : `已改 ${object}`;
  return `已调用 ${TOOL_CN[e.tool] ?? e.tool}${object ? ` ${object}` : ""}`;
}

/* One folded summary line per run of tool activity (Codex
 * style, Xiaowen approved 2026-12-13): counts only, never raw
 * command text or paths in the summary — details/diff appear
 * only after expanding. Segments in fixed order so the line
 * reads the same every time: commands, writes, reads, searches. */
export function groupLabel(_category: string, events: ActivityEvent[]): string {
  const by = (c: string) => events.filter((e) => (e.category ?? "other") === c);
  const uniq = (list: ActivityEvent[]) => new Set(list.map(shortObject)).size;
  const segments: string[] = [];
  const cmds = by("command");
  const runningCmds = cmds.filter((e) => e.status === "running").length;
  if (runningCmds) segments.push(`正在运行 ${runningCmds} 条命令`);
  if (cmds.length - runningCmds) segments.push(`已运行 ${cmds.length - runningCmds} 条命令`);
  const writes = by("write").filter((e) => e.tool !== "mkdir");
  if (writes.length) segments.push(`已改 ${uniq(writes)} 个文件`);
  const mkdirs = by("write").filter((e) => e.tool === "mkdir");
  if (mkdirs.length) segments.push(`已建 ${mkdirs.length} 个目录`);
  const reads = by("read").filter((e) => e.tool !== "list");
  if (reads.length) segments.push(`已探索 ${uniq(reads)} 个文件`);
  const lists = by("read").filter((e) => e.tool === "list");
  if (lists.length) segments.push(`已列 ${lists.length} 个目录`);
  const searches = by("search");
  if (searches.length) segments.push(`已搜索 ${searches.length} 次`);
  const actions = by("action");
  if (actions.length) segments.push(`${actions.length} 个动作`);
  const rest = events.length - cmds.length - by("write").length - by("read").length - searches.length - actions.length;
  if (rest > 0) segments.push(`已调用 ${rest} 个工具`);
  const failed = events.filter((e) => e.status === "error").length;
  if (failed) segments.push(`${failed} 个失败`);
  return segments.join(" · ");
}

function durationWord(ms: number): string {
  const sec = Math.max(0, Math.round(ms / 1000));
  if (sec < 60) return `${sec} 秒`;
  return `${Math.floor(sec / 60)} 分 ${sec % 60} 秒`;
}

type StreamItem =
  | { kind: "narration"; key: string; text: string; detail?: string; at: string }
  | { kind: "directive"; key: string; text: string; at: string }
  | { kind: "system"; key: string; text: string; count: number; at: string }
  | { kind: "finish"; key: string; e: ActivityEvent; at: string }
  | { kind: "blocked"; key: string; e: ActivityEvent; count: number }
  | { kind: "group"; key: string; category: string; events: ActivityEvent[] };

/* Who produced a directive event. New events carry source
 * (user/system/stall-feedback) — root fix in the backend.
 * Legacy events have no source: classify by their known system
 * phrasing so old auto-feedback yellow cards fold into one grey
 * system line, while anything unrecognized stays a user
 * instruction card (never hide a real correction). */
export function directiveSource(e: ActivityEvent): "user" | "system" {
  if (e.source === "user") return "user";
  if (e.source) return "system";
  const t = e.target || "";
  if (
    t.startsWith("已向 Muse 反馈") ||
    t.startsWith("系统已向 Muse 反馈") ||
    t.startsWith("你在 MuseBridge 点了") ||
    t.startsWith("你暂停了这个任务") ||
    t.startsWith("你恢复了这个任务") ||
    t.startsWith("你停止了这个任务") ||
    t.startsWith("等待确认（将自动继续）")
  ) return "system";
  return "user";
}

export function buildStream(events: ActivityEvent[]): StreamItem[] {
  const chronological = [...events].sort((a, b) => a.id - b.id);
  const items: StreamItem[] = [];
  for (const e of chronological) {
    if (e.category === "finish" || e.tool === "finish") {
      items.push({ kind: "finish", key: String(e.id), e, at: e.at });
      continue;
    }
    if (e.category === "directive" || e.tool === "directive") {
      // Stall feedback lives only in the banner counter
      // (2026-12-13定版）: never a stream line, not even grey.
      if (e.source === "stall-feedback" || (!e.source && ((e.target || "").startsWith("已向 Muse 反馈") || (e.target || "").startsWith("系统已向 Muse 反馈")))) continue;
      if (directiveSource(e) === "system") {
        // Auto/system feedback never becomes a big card: merge
        // consecutive ones into one grey line with a count.
        const last = items[items.length - 1];
        if (last?.kind === "system") { last.count++; last.at = e.at; }
        else items.push({ kind: "system", key: String(e.id), text: e.target, count: 1, at: e.at });
      } else {
        items.push({ kind: "directive", key: String(e.id), text: e.target, at: e.at });
      }
      continue;
    }
    if (e.tool === "report") {
      // Semantic in-place update: a repeated narration replaces
      // the previous line instead of stacking duplicates.
      const last = items[items.length - 1];
      if (last?.kind === "narration" && last.text === e.target) {
        last.at = e.at; last.detail = e.detail;
      } else {
        items.push({ kind: "narration", key: String(e.id), text: e.target, detail: e.detail, at: e.at });
      }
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
    if (last?.kind === "group") {
      // Consecutive tool activity folds into ONE summary line
      // even across categories （已运行 N 条命令 · 已改 N 个文件）;
      // narration/directive/finish break the run.
      last.events.push(e);
      if (last.category !== category) last.category = "mixed";
    } else {
      items.push({ kind: "group", key: String(e.id), category, events: [e] });
    }
  }
  return items;
}

function EventDetail({ e }: { e: ActivityEvent }) {
  return (
    <div className="py-1">
      <div className="flex items-start gap-2 text-sm">
        <span
          className={cn(
            "mt-2 size-1.5 shrink-0 rounded-full",
            e.status === "ok" ? "bg-ok" : e.status === "running" ? "bg-primary animate-pulse" : "bg-bad",
          )}
        />
        <span className="min-w-0 flex-1 text-xs break-all text-muted-foreground" title={e.detail || e.target}>
          <span className="font-medium text-foreground/80">{eventLabel(e)}</span>
          {e.detail && e.detail !== e.target ? <span>{` · ${e.detail}`}</span> : null}
        </span>
        {(e.lines_added || e.lines_removed) ? (
          <span className="shrink-0 text-xs tabular-nums">
            <span className="text-ok-foreground">+{e.lines_added ?? 0}</span>{" "}
            <span className="text-bad-foreground">-{e.lines_removed ?? 0}</span>
          </span>
        ) : null}
        {(e.bytes ?? 0) > 0 && <span className="shrink-0 text-xs tabular-nums text-muted-foreground">{formatBytes(e.bytes!)}{e.duration_ms > 0 ? ` · ${formatBytes(e.bytes! / (e.duration_ms / 1000))}/s` : ""}</span>}
        {e.duration_ms > 0 && <span className="shrink-0 text-xs tabular-nums text-muted-foreground">{durationWord(e.duration_ms)}</span>}
        <span className="shrink-0 text-xs text-muted-foreground">{timeAgo(e.at)}</span>
      </div>
      {e.output && (
        <pre className="mt-1 ml-4 max-h-48 overflow-auto rounded-lg bg-muted/60 p-2 font-mono text-xs leading-relaxed whitespace-pre-wrap">
          {e.output}
        </pre>
      )}
    </div>
  );
}

export function GroupLine({ category, events, now, defaultOpen = false }: { category: string; events: ActivityEvent[]; now?: number; defaultOpen?: boolean }) {
  const running = events.some((e) => e.status === "running");
  const hasError = events.some((e) => e.status === "error");
  const [open, setOpen] = useState(defaultOpen);
  const shown = open;
  const Icon = CATEGORY_ICON[category] ?? (events.some((e) => e.category === "command") ? TerminalIcon : WrenchIcon);
  const totalBytes = events.reduce((sum, e) => sum + (e.bytes ?? 0), 0);
  const totalMs = events.reduce((sum, e) => sum + (e.duration_ms ?? 0), 0);
  const added = events.reduce((sum, e) => sum + (e.lines_added ?? 0), 0);
  const removed = events.reduce((sum, e) => sum + (e.lines_removed ?? 0), 0);
  const runningSince = running ? Math.min(...events.filter((e) => e.status === "running").map((e) => new Date(e.at).getTime())) : 0;
  const runningMs = running && now ? Math.max(0, now - runningSince) : 0;
  return (
    <div>
      <button
        className="flex w-full items-start gap-2 rounded-full px-2 py-1 text-left text-xs text-muted-foreground hover:bg-muted/50"
        onClick={() => setOpen((v) => !v)}
        aria-expanded={shown}
      >
        <Icon className={cn("mt-1 size-3.5 shrink-0", running && "animate-pulse text-primary", hasError && !running && "text-bad-foreground")} />
        <span className={cn("min-w-0 flex-1 break-all", running && "font-medium text-foreground")}>{groupLabel(category, events)}</span>
        {(added > 0 || removed > 0) && (
          <span className="shrink-0 text-xs tabular-nums"><span className="text-ok-foreground">+{added}</span> <span className="text-bad-foreground">-{removed}</span></span>
        )}
        {runningMs > 0 && <span className="shrink-0 text-xs tabular-nums text-primary">已运行 {durationWord(runningMs)}</span>}
        {!running && events.some((e) => e.category === "command") && totalMs > 0 && <span className="shrink-0 text-xs tabular-nums">{durationWord(totalMs)}</span>}
        {totalBytes > 0 && <span className="shrink-0 text-xs tabular-nums">{formatBytes(totalBytes)}{running ? " · 传输中" : ""}</span>}
        <ChevronRightIcon className={cn("mt-1 size-3.5 shrink-0 transition-transform", shown && "rotate-90")} />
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
  read: "读取文件", list: "列目录", search: "搜索", action: "动作", report: "汇报",
};

const BLOCKED_WHY: Record<string, string> = {
  no_task: "它还没报计划领任务",
  unknown_task: "任务编号不存在",
  wrong_token: "任务编号不是它的",
  stopped: "任务已被你停止",
  paused: "任务已被你暂停",
  waiting: "等你确认",
  waiting_auto: "在等自动放行倒计时",
  finished: "任务已经结束",
  plan_done_no_finish: "计划打满了但没报完成",
  plan_stale: "计划太久没更新",
  report_expired: "汇报过期了",
  directive: "先送达你的纠偏指令",
  file_claimed: "另一个任务正在写同一个文件",
  tool_blocked: "这个工具在设置里被关了",
};

export function blockedText(e: ActivityEvent): string {
  const what = TOOL_CN[e.tool] ?? "一次操作";
  const why = (e.reason_code && BLOCKED_WHY[e.reason_code]) || "不符合当前规则";
  const next = e.next_step ? `下一步：${e.next_step}。` : "";
  return `已拦下${what}：${why}。${next}`;
}

function splitDiff(diff: string): { path: string; body: string }[] {
  if (!diff) return [];
  const parts = diff.split(/(?=^diff --git )/m).filter(Boolean);
  return parts.map((body) => {
    const m = body.match(/^diff --git a\/(.+?) b\//m);
    return { path: m ? m[1] : "diff", body };
  });
}

export function Changes({ task }: { task: TaskInfo }) {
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
    // One quiet line, not a warning block: the note already says
    // why (usually the reported workspace is not a git repo on
    // this PC); repeating the full explanation every render
    //spammed the stream end. Details live in the title tooltip.
    return (
      <div className="flex flex-wrap items-center gap-x-2 gap-y-1">
        <p className="text-xs text-muted-foreground"
          title="现在补留的话，存档点是此刻的状态，之后撤销只退回补留这一刻，退不回任务开始前。">
          {task.checkpoint?.note ?? "未留存档点，改动不可撤销。"}
        </p>
        <Button
          variant="ghost"
          size="sm"
          className="h-7 px-2 text-xs text-muted-foreground"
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
          className="inline-flex items-center gap-2 rounded-full px-2 py-1 text-sm text-muted-foreground hover:bg-muted/50"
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
              <span className="text-ok-foreground">+{added}</span> <span className="text-bad-foreground">-{removed}</span>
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
              description: active
                ? "撤销会先停止这个任务，再把文件退回任务开始前。撤销前的状态会先备份到仓库的 .git 目录里，退错了能找回。"
                : "撤销前的状态会先备份到仓库的 .git 目录里，退错了能找回。",
              confirmLabel: "撤销",
              destructive: true,
            });
            if (!ok) return;
            setBusy(true);
            try {
              if (active) await controlTask(task.id, "stop");
              const res = await undoTask(task.id);
              setMsg(res.note ?? "已退回任务开始前。");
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
                  className="flex w-full items-center gap-2 px-1 py-1 text-left text-sm hover:bg-muted/50"
                  onClick={() => setOpenFile(openFile === c.path ? "" : c.path)}
                >
                  <span className="min-w-0 flex-1 truncate font-mono text-xs">{c.path}</span>
                  {c.new && <span className="text-xs text-ok-foreground">新建</span>}
                  <span className="text-xs tabular-nums">
                    <span className="text-ok-foreground">+{c.added}</span> <span className="text-bad-foreground">-{c.removed}</span>
                  </span>
                </button>
                {openFile === c.path && fileDiff && (
                  <pre className="max-h-80 overflow-auto rounded-lg bg-muted/60 p-2 font-mono text-xs leading-relaxed whitespace-pre-wrap">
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
