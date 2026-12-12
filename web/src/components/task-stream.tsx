import { useEffect, useRef, useState } from "react";
import { AlertTriangleIcon, ChevronRightIcon, EyeIcon, FilePenIcon, SearchIcon, TerminalIcon, Undo2Icon, WrenchIcon } from "lucide-react";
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

export function elapsed(task: TaskInfo, toMs: number): string {
  let ms = toMs - new Date(task.started_at).getTime() - (task.paused_total_ms ?? 0);
  if (task.paused_at) ms -= toMs - new Date(task.paused_at).getTime();
  const sec = Math.max(0, Math.floor(ms / 1000));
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
  if (e.category === "action" || e.category === "command" || e.category === "search") return target;
  const parts = target.split(/[\\/]/).filter(Boolean);
  return parts[parts.length - 1] || target;
}

function eventLabel(e: ActivityEvent): string {
  const object = shortObject(e);
  if (e.category === "action") return object;
  if (e.category === "command") return `${e.status === "running" ? "正在运行" : "已运行"} ${object}`;
  if (e.category === "read") return e.tool === "list" ? `已列出目录 ${object}` : `已读取 ${object}`;
  if (e.category === "search") return `已搜索 ${object}`;
  if (e.category === "write") return e.tool === "mkdir" ? `已建目录 ${object}` : `已编辑 ${object}`;
  return `已调用 ${TOOL_CN[e.tool] ?? e.tool}${object ? ` ${object}` : ""}`;
}

function groupLabel(category: string, events: ActivityEvent[]): string {
  if (events.length === 1) return eventLabel(events[0]);
  const objects = [...new Set(events.map(shortObject))];
  const preview = objects.slice(0, 2).join("、");
  const more = objects.length > 2 ? "…" : "";
  if (category === "read") return `已探索 ${events.length} 个文件 · ${preview}${more}`;
  if (category === "search") return `已搜索 ${events.length} 次 · ${preview}${more}`;
  if (category === "write") return `已编辑 ${events.length} 个文件 · ${preview}${more}`;
  if (category === "command") {
    const running = events.some((e) => e.status === "running");
    return `${running ? "正在运行" : "已运行"} ${events.length} 条命令 · ${preview}${more}`;
  }
  if (category === "action") return `${preview}${more} · 等 ${events.length} 个动作`;
  return `已调用 ${events.length} 个工具 · ${preview}${more}`;
}

function durationWord(ms: number): string {
  const sec = Math.max(0, Math.round(ms / 1000));
  if (sec < 60) return `${sec} 秒`;
  return `${Math.floor(sec / 60)} 分 ${sec % 60} 秒`;
}

type StreamItem =
  | { kind: "narration"; key: string; text: string; detail?: string; at: string }
  | { kind: "directive"; key: string; text: string; at: string }
  | { kind: "blocked"; key: string; e: ActivityEvent; count: number }
  | { kind: "group"; key: string; category: string; events: ActivityEvent[] };

export function buildStream(events: ActivityEvent[]): StreamItem[] {
  const chronological = [...events].sort((a, b) => a.id - b.id);
  const items: StreamItem[] = [];
  for (const e of chronological) {
    if (e.tool === "report") {
      items.push({ kind: "narration", key: String(e.id), text: e.target, detail: e.detail, at: e.at });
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
          {e.detail && e.detail !== e.target ? <span> · {e.detail}</span> : null}
        </span>
        {(e.lines_added || e.lines_removed) ? (
          <span className="shrink-0 text-xs tabular-nums">
            <span className="text-ok">+{e.lines_added ?? 0}</span>{" "}
            <span className="text-bad">-{e.lines_removed ?? 0}</span>
          </span>
        ) : null}
        {(e.bytes ?? 0) > 0 && <span className="shrink-0 text-xs tabular-nums text-muted-foreground">{formatBytes(e.bytes!)}{e.duration_ms > 0 ? ` · ${formatBytes(e.bytes! / (e.duration_ms / 1000))}/s` : ""}</span>}
        {e.duration_ms > 0 && <span className="shrink-0 text-xs tabular-nums text-muted-foreground">{durationWord(e.duration_ms)}</span>}
        <span className="shrink-0 text-xs text-muted-foreground">{timeAgo(e.at)}</span>
      </div>
      {e.output && (
        <pre className="mt-1 ml-4 max-h-48 overflow-auto rounded-lg bg-terminal p-3 font-mono text-xs leading-relaxed whitespace-pre-wrap text-terminal-foreground">
          {e.output}
        </pre>
      )}
    </div>
  );
}

export function GroupLine({ category, events, now }: { category: string; events: ActivityEvent[]; now?: number }) {
  const running = events.some((e) => e.status === "running");
  const hasError = events.some((e) => e.status === "error");
  const [open, setOpen] = useState(running || hasError);
  const shown = open || running;
  const Icon = CATEGORY_ICON[category] ?? WrenchIcon;
  const totalBytes = events.reduce((sum, e) => sum + (e.bytes ?? 0), 0);
  const totalMs = events.reduce((sum, e) => sum + (e.duration_ms ?? 0), 0);
  const added = events.reduce((sum, e) => sum + (e.lines_added ?? 0), 0);
  const removed = events.reduce((sum, e) => sum + (e.lines_removed ?? 0), 0);
  const runningSince = running ? Math.min(...events.filter((e) => e.status === "running").map((e) => new Date(e.at).getTime())) : 0;
  const runningMs = running && now ? Math.max(0, now - runningSince) : 0;
  return (
    <div>
      <button
        className="flex w-full items-start gap-2 rounded-md px-1 py-1 text-left text-sm text-muted-foreground hover:bg-muted/50"
        onClick={() => setOpen((v) => !v)}
        aria-expanded={shown}
      >
        <Icon className={cn("mt-1 size-3.5 shrink-0", running && "animate-pulse text-primary")} />
        <span className={cn("min-w-0 flex-1 break-all", running && "font-medium text-foreground")}>{groupLabel(category, events)}</span>
        {(added > 0 || removed > 0) && (
          <span className="shrink-0 text-xs tabular-nums"><span className="text-ok">+{added}</span> <span className="text-bad">-{removed}</span></span>
        )}
        {runningMs > 0 && <span className="shrink-0 text-xs tabular-nums text-primary">已运行 {durationWord(runningMs)}</span>}
        {!running && category === "command" && totalMs > 0 && <span className="shrink-0 text-xs tabular-nums">{durationWord(totalMs)}</span>}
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

export function blockedText(e: ActivityEvent): string {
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

export function BlockedCard({ taskId, e, count }: { taskId: string; e: ActivityEvent; count: number }) {
  const [dismissed, setDismissed] = useState(false);
  const [sent, setSent] = useState(false);
  const [busy, setBusy] = useState(false);
  if (dismissed) return null;
  const what = TOOL_CN[e.tool] ?? "一次操作";
  return (
    <div role="alert" className="my-2 rounded-xl border border-warn/50 border-l-4 bg-card px-4 py-3 shadow-sm">
      <div className="flex items-center gap-2 text-sm font-semibold">
        <AlertTriangleIcon className="size-4 shrink-0 text-warn" />
        已拦下：{what}
        {count > 1 && <span className="text-xs font-normal text-muted-foreground">重复 {count} 次，已合并</span>}
      </div>
      <p className="mt-1 text-sm leading-relaxed text-muted-foreground">
        {blockedText(e).replace(`已拦下${what}：`, "")}这次没有执行，不是程序出错。补齐规则后可以让它重试。
      </p>
      {sent ? (
        <p className="mt-2 text-xs font-medium text-ok">已通知它按规则补齐后重试。</p>
      ) : (
        <div className="mt-3 flex flex-wrap gap-2">
          <Button
            size="sm"
            className="rounded-full"
            disabled={busy}
            onClick={async () => {
              setBusy(true);
              try {
                await controlTask(taskId, "directive", "刚才被拦的操作已确认，请按规则补齐后重试。");
                setSent(true);
              } finally {
                setBusy(false);
              }
            }}
          >
            通知它重试
          </Button>
          <Button size="sm" variant="outline" className="rounded-full" disabled={busy} onClick={() => setDismissed(true)}>
            保持拦截
          </Button>
        </div>
      )}
    </div>
  );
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
    return (
      <div className="flex flex-wrap items-center gap-2">
        <p className="text-sm text-foreground/70">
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
          className="inline-flex items-center gap-2 rounded-md px-1 py-1 text-sm text-muted-foreground hover:bg-muted/50"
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
                  className="flex w-full items-center gap-2 px-1 py-1 text-left text-sm hover:bg-muted/50"
                  onClick={() => setOpenFile(openFile === c.path ? "" : c.path)}
                >
                  <span className="min-w-0 flex-1 truncate font-mono text-xs">{c.path}</span>
                  {c.new && <span className="text-xs text-ok">新建</span>}
                  <span className="text-xs tabular-nums">
                    <span className="text-ok">+{c.added}</span> <span className="text-bad">-{c.removed}</span>
                  </span>
                </button>
                {openFile === c.path && fileDiff && (
                  <pre className="max-h-80 overflow-auto rounded-md bg-muted/60 p-2 font-mono text-xs leading-relaxed whitespace-pre-wrap">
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
