import { useMemo, useState } from "react";
import { Trash2Icon, XIcon } from "lucide-react";
import { useStatus } from "@/lib/status";
import { clearFinishedTasks, deleteTask, type TaskInfo } from "@/lib/api";
import { TaskCard, useNow } from "@/components/task-card";
import { cn } from "@/lib/utils";
import { toast } from "sonner";
import { useConfirm } from "@/components/confirm-dialog";
import { Button } from "@/components/ui/button";
import { Badge } from "@/components/ui/badge";
import { Card, CardContent } from "@/components/ui/card";

/* Feedback-stream task page: pick a task, read its narrative
 * ledger, steer it from the bottom bar. The switcher labels each
 * task by name + start time + Chinese status so same-named tasks
 * stay distinguishable; finished history can be cleared. */

export function taskLabel(t: TaskInfo): string {
  const raw = (t.project || "").trim();
  const broken = !raw || /^[?\s]+$/.test(raw) || raw.includes("�");
  const base = t.workspace ? t.workspace.split(/[\\/]/).filter(Boolean).pop() : "";
  const name = broken ? base || "未命名任务" : raw;
  const d = new Date(t.started_at);
  const hh = String(d.getHours()).padStart(2, "0");
  const mm = String(d.getMinutes()).padStart(2, "0");
  return `${name} · ${hh}:${mm}`;
}

const STATUS_LABEL: Record<TaskInfo["status"], string> = {
  running: "进行中",
  paused: "已暂停",
  done: "已完成",
  stopped: "已停止",
  stalled: "已停滞",
  closeable: "可关闭",
  waiting: "等你确认",
};

const STATUS_DOT: Record<TaskInfo["status"], string> = {
  running: "bg-ok animate-pulse",
  paused: "bg-warn",
  done: "bg-primary/60",
  stopped: "bg-muted-foreground/40",
  stalled: "bg-warn",
  closeable: "bg-muted-foreground/40",
  waiting: "bg-warn animate-pulse",
};


export default function Tasks() {
  const confirm = useConfirm();
  const { activity, refresh } = useStatus();
  const now = useNow();
  // Stable capsule order: by start time only, never by status or
  // activity, so capsules do not jump around while tasks run.
  const tasks = useMemo(
    () =>
      [...(activity?.tasks ?? [])].sort(
        (a, b) =>
          b.started_at.localeCompare(a.started_at) || a.id.localeCompare(b.id),
      ),
    [activity?.tasks],
  );
  const events = activity?.events ?? [];
  const [selected, setSelected] = useState<string>("");
  const [seen, setSeen] = useState<Record<string, string>>({});
  // Pin the selection once tasks first appear; new activity in
  // another task must not steal the view, it only gets an unread dot.
  // Adjusting state during render (React's recommended pattern for
  // state derived from props) re-renders before commit, so no
  // effect round-trip and no ref access during render.
  if (tasks.length > 0 && !tasks.some((t) => t.id === selected))
    setSelected(tasks[0].id);
  const current = tasks.find((t) => t.id === selected) ?? tasks[0];
  if (current && seen[current.id] !== current.last_activity_at)
    setSeen((prev) =>
      prev[current.id] === current.last_activity_at
        ? prev
        : { ...prev, [current.id]: current.last_activity_at },
    );
  const unread = (t: TaskInfo) =>
    t.id !== current?.id &&
    seen[t.id] !== undefined &&
    seen[t.id] !== t.last_activity_at;
  const finished = tasks.filter((t) => t.status !== "running" && t.status !== "waiting");

  if (tasks.length === 0) {
    return (
      <Card><CardContent>
        <p className="text-sm text-muted-foreground">
          还没有任务。Muse 开工时会先报计划，这里就会出现反馈流：
          已处理多久、正在做什么、探索/运行/更改了什么，一眼能看清，还能纠偏、暂停、停止。
        </p>
      </CardContent></Card>
    );
  }
  const running = tasks.filter((t) => t.status === "running").length;
  const waiting = tasks.filter((t) => t.status === "waiting").length;
  return (
    <div className="flex h-full min-h-0 flex-col gap-3">
      <div className="flex shrink-0 flex-wrap items-center gap-2">
        <h1 className="text-xl font-semibold">任务</h1>
        <Badge variant="secondary">进行中 {running}</Badge>
        {waiting > 0 && <Badge className="bg-warn-bg text-warn-foreground">等你确认 {waiting}</Badge>}
        <Badge variant="outline">全部 {tasks.length}</Badge>
      </div>
      {/* Browser-style tab strip: one row, never wraps. The selected
          capsule expands, the rest compress to dot + short name and
          shrink further as more tasks pile up; past the minimum
          width the strip scrolls sideways instead of wrapping. */}
      <div className="mb-task-strip flex shrink-0 items-center gap-2">
        <div className="flex min-w-0 flex-1 flex-nowrap items-center gap-2 overflow-x-auto px-1 py-2">
        {tasks.map((t) => {
          const active = current?.id === t.id;
          const finishedBall = !active && (t.status === "done" || t.status === "stopped" || t.status === "stalled" || t.status === "closeable");
          if (finishedBall) return (
            <span key={t.id} className="group/ball relative shrink-0">
            <button title={`${taskLabel(t)} · ${STATUS_LABEL[t.status]}，点击展开`} aria-label={`${taskLabel(t)} ${STATUS_LABEL[t.status]}`}
              onClick={() => setSelected(t.id)}
              className="mb-task-ball relative flex size-8 shrink-0 items-center justify-center rounded-full border bg-muted/40 transition-all duration-200 hover:z-10 hover:scale-110 hover:bg-muted">
              <span className={cn("block size-2.5 rounded-full", STATUS_DOT[t.status])} />
              {unread(t) && <span className="absolute top-0.5 right-0.5 size-1.5 rounded-full bg-primary ring-1 ring-background" />}
            </button>
            <button aria-label="删除这个历史任务" title="删除这个历史任务"
              className="absolute -top-1 -right-1 hidden size-4 items-center justify-center rounded-full border bg-background text-muted-foreground group-hover/ball:flex hover:text-destructive"
              onClick={async () => {
                if (!(await confirm({ key: "delete-task", title: `删除历史任务「${taskLabel(t)}」？`, description: "只删这条记录，不动文件。", confirmLabel: "删除", destructive: true }))) return;
                try { await deleteTask(t.id); } catch { toast.error("删除失败，再试一次"); return; }
                refresh();
              }}><XIcon className="size-3" /></button>
            </span>
          );
          return (
          <span
            key={t.id}
            title={`${taskLabel(t)} · ${STATUS_LABEL[t.status]}`}
            className={cn(
              "mb-task-capsule group inline-flex items-center gap-2 rounded-full border py-1 pr-2 pl-3 text-sm transition-all duration-200",
              t.status === "waiting"
                ? active
                  ? "max-w-72 min-w-44 flex-[2_1_220px] border-warn bg-warn-bg text-warn"
                  : "max-w-40 min-w-14 flex-[1_1_72px] border-warn bg-warn-bg/60 text-warn"
                : active
                  ? "max-w-72 min-w-44 flex-[2_1_220px] bg-primary text-primary-foreground"
                  : "max-w-40 min-w-14 flex-[1_1_72px]",
              !active && (t.status === "stopped" ? "text-muted-foreground/70 hover:bg-muted/60" : "hover:bg-muted/60"),
            )}
          >
            <button className="inline-flex min-w-0 flex-1 items-center gap-2" onClick={() => setSelected(t.id)}>
              <span className="relative shrink-0">
                <span className={cn("block size-2 rounded-full", STATUS_DOT[t.status])} />
                {unread(t) && (
                  <span className="absolute -top-1 -right-1 size-1.5 rounded-full bg-primary ring-1 ring-background" />
                )}
              </span>
              <span className="min-w-0 flex-1 truncate text-left">{taskLabel(t)}</span>
              {(active || t.status === "waiting") && (
                <span className="w-12 shrink-0 text-xs opacity-90">
                  {STATUS_LABEL[t.status]}
                </span>
              )}
            </button>
            {active && (t.status === "done" || t.status === "stopped" || t.status === "stalled" || t.status === "closeable" || t.status === "paused") ? (
              <button
                aria-label="删除这个历史任务"
                title="删除这个历史任务"
                className="shrink-0 rounded-full p-1 opacity-60 hover:opacity-100"
                onClick={async () => {
                  if (!(await confirm({ key: "delete-task", title: `删除历史任务「${taskLabel(t)}」？`, description: "只删这条记录，不动文件。", confirmLabel: "删除", destructive: true }))) return;
                  try { await deleteTask(t.id); } catch { toast.error("删除失败，再试一次"); return; }
                  if (selected === t.id) setSelected("");
                  refresh();
                }}
              >
                <XIcon className="size-3.5" />
              </button>
            ) : active ? (
              <span className="size-[22px] shrink-0" aria-hidden />
            ) : null}
          </span>
          );
        })}
        </div>
        {finished.length > 0 && (
          <Button
            variant="outline"
            className="mb-clear-finished h-auto shrink-0 gap-1 rounded-full px-3 py-1 whitespace-nowrap text-muted-foreground shadow-none hover:bg-muted/60"
            onClick={async () => {
              if (!(await confirm({ key: "clear-tasks", title: `清除 ${finished.length} 个历史任务的记录？`, description: "只删记录，不动文件。", confirmLabel: "清除", destructive: true }))) return;
              try { await clearFinishedTasks(); } catch { toast.error("清理失败，再试一次"); return; }
              if (finished.some((t) => t.id === selected)) setSelected("");
              refresh();
            }}
          >
            <Trash2Icon className="size-3.5" /><span className="mb-clear-label">清除历史任务</span>（{finished.length}）
          </Button>
        )}
      </div>
      {current && (
        <TaskCard
          key={current.id}
          task={current}
          now={now}
          events={events.filter((e) => e.task_id === current.id)}
        />
      )}
    </div>
  );
}
