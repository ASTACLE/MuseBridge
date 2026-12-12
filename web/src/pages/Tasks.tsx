import { useMemo, useState } from "react";
import { Trash2Icon, XIcon } from "lucide-react";
import { useStatus } from "@/lib/status";
import { clearFinishedTasks, deleteTask, type TaskInfo } from "@/lib/api";
import { TaskCard, useNow } from "@/components/task-card";
import { cn } from "@/lib/utils";
import { toast } from "sonner";
import { useConfirm } from "@/components/confirm-dialog";
import { Button } from "@/components/ui/button";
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
  const waiting = tasks.filter((t) => t.status === "waiting").length;
  const del = async (t: TaskInfo) => {
    if (!(await confirm({ key: "delete-task", title: `删除历史任务「${taskLabel(t)}」？`, description: "只删这条记录，不动文件。", confirmLabel: "删除", destructive: true }))) return;
    try { await deleteTask(t.id); } catch { toast.error("删除失败，再试一次"); return; }
    if (selected === t.id) setSelected("");
    refresh();
  };
  const deletable = (t: TaskInfo) => ["done","stopped","stalled","closeable","paused"].includes(t.status);
  return (
    <div className="flex h-full min-h-0 flex-col gap-3">
      <div className="flex shrink-0 flex-wrap items-center gap-2">
        <h1 className="text-xl font-semibold">任务</h1>
        {waiting > 0 && <span className="rounded-full bg-warn-bg px-2 py-1 text-xs font-medium text-warn-foreground">等你确认 {waiting}</span>}
        {finished.length > 0 && (
          <Button variant="outline" size="sm" className="ml-auto rounded-full text-muted-foreground shadow-none"
            onClick={async () => {
              if (!(await confirm({ key: "clear-tasks", title: `清除 ${finished.length} 个历史任务的记录？`, description: "只删记录，不动文件。", confirmLabel: "清除", destructive: true }))) return;
              try { await clearFinishedTasks(); } catch { toast.error("清理失败，再试一次"); return; }
              if (finished.some((t) => t.id === selected)) setSelected("");
              refresh();
            }}>
            <Trash2Icon className="size-3.5" />清除历史（{finished.length}）
          </Button>
        )}
      </div>
      <div className="flex min-h-0 flex-1 flex-col gap-3">
        {/* Circle fold (Xiaowen's original, restored 2026-12-13):
            current task expands to a full-name pill, every other
            task folds to a small ball; hover a ball for its name,
            click to switch. No scrollbar, no overflow menu. */}
        <nav id="mb-task-tabs" aria-label="任务列表" className="mb-task-list flex shrink-0 flex-wrap items-center gap-2">
          {tasks.map((t) => {
            const active = current?.id === t.id;
            if (!active) {
              return (
                <button key={t.id} onClick={() => setSelected(t.id)}
                  aria-label={`${taskLabel(t)} · ${STATUS_LABEL[t.status]}`}
                  title={`${taskLabel(t)} · ${STATUS_LABEL[t.status]}`}
                  className="relative flex size-9 shrink-0 items-center justify-center rounded-full bg-muted transition-colors hover:bg-secondary">
                  <span className={cn("block size-2.5 rounded-full", STATUS_DOT[t.status])} />
                  {unread(t) && <span className="absolute top-0 right-0 size-2 rounded-full bg-primary ring-2 ring-background" />}
                </button>
              );
            }
            return (
              <div key={t.id} className="flex min-w-0 items-center gap-1 rounded-full bg-secondary pr-1">
                <button onClick={() => setSelected(t.id)} aria-current="true"
                  title={`${taskLabel(t)} · ${STATUS_LABEL[t.status]}`}
                  className="flex min-w-0 items-center gap-2 px-3 py-2 text-left text-sm">
                  <span className={cn("block size-2 shrink-0 rounded-full", STATUS_DOT[t.status])} />
                  <span className="truncate font-medium">{taskLabel(t)}</span>
                  <span className="shrink-0 text-xs text-muted-foreground">{STATUS_LABEL[t.status]}</span>
                </button>
                {deletable(t) && (
                  <button aria-label={`删除历史任务 ${taskLabel(t)}`} title="删除这个历史任务"
                    className="shrink-0 rounded-full p-1 text-muted-foreground hover:text-destructive" onClick={() => void del(t)}>
                    <XIcon className="size-3.5" />
                  </button>
                )}
              </div>
            );
          })}
        </nav>
        <div className="flex min-h-0 min-w-0 flex-1 flex-col">
          {current && (
            <TaskCard key={current.id} task={current} now={now}
              events={events.filter((e) => e.task_id === current.id)} />
          )}
        </div>
      </div>
    </div>
  );
}
