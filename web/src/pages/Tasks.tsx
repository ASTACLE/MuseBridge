import { useState } from "react";
import { Trash2Icon, XIcon } from "lucide-react";
import { useStatus } from "@/lib/status";
import { clearFinishedTasks, deleteTask, type TaskInfo } from "@/lib/api";
import { TaskCard, useNow } from "@/components/task-card";
import { cn } from "@/lib/utils";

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
};

const STATUS_DOT: Record<TaskInfo["status"], string> = {
  running: "bg-ok animate-pulse",
  paused: "bg-warn",
  done: "bg-primary/60",
  stopped: "bg-muted-foreground/40",
  stalled: "bg-warn",
  closeable: "bg-muted-foreground/40",
};

const FOLD_AFTER = 6;

export default function Tasks() {
  const { activity, refresh } = useStatus();
  const now = useNow();
  const tasks = activity?.tasks ?? [];
  const events = activity?.events ?? [];
  const [selected, setSelected] = useState<string>("");
  const [expanded, setExpanded] = useState(false);
  const current = tasks.find((t) => t.id === selected) ?? tasks[0];
  const finished = tasks.filter((t) => t.status === "done" || t.status === "stopped" || t.status === "stalled" || t.status === "closeable");
  const visible = expanded ? tasks : tasks.slice(0, FOLD_AFTER);

  if (tasks.length === 0) {
    return (
      <div className="flex flex-col gap-2">
        <p className="text-sm text-muted-foreground">
          还没有任务。Muse 开工时会先报计划，这里就会出现反馈流：
          已处理多久、正在做什么、探索/运行/更改了什么，一眼能看清，还能纠偏、暂停、停止。
        </p>
      </div>
    );
  }
  return (
    <div className="flex flex-col gap-3">
      <div className="flex flex-wrap items-center gap-1.5">
        {visible.map((t) => (
          <span
            key={t.id}
            className={cn(
              "inline-flex items-center gap-1.5 rounded-full border py-1 pr-1.5 pl-3 text-[13px]",
              current?.id === t.id
                ? "bg-primary text-primary-foreground"
                : t.status === "stopped"
                  ? "text-muted-foreground/70 hover:bg-muted/60"
                  : "hover:bg-muted/60",
            )}
          >
            <button className="inline-flex items-center gap-1.5" onClick={() => setSelected(t.id)}>
              <span className={cn("size-2 rounded-full", STATUS_DOT[t.status])} />
              {taskLabel(t)}
              <span className={cn("text-xs", current?.id === t.id ? "opacity-80" : "text-muted-foreground")}>
                {STATUS_LABEL[t.status]}
              </span>
            </button>
            {(t.status === "done" || t.status === "stopped" || t.status === "stalled" || t.status === "closeable" || t.status === "paused") && (
              <button
                aria-label="删除这个历史任务"
                title="删除这个历史任务"
                className="rounded-full p-0.5 opacity-60 hover:opacity-100"
                onClick={async () => {
                  if (!window.confirm(`删除历史任务「${taskLabel(t)}」？只删这条记录，不动文件。`)) return;
                  await deleteTask(t.id).catch(() => {});
                  if (selected === t.id) setSelected("");
                  refresh();
                }}
              >
                <XIcon className="size-3.5" />
              </button>
            )}
          </span>
        ))}
        {tasks.length > FOLD_AFTER && (
          <button
            className="rounded-full border px-3 py-1 text-[13px] text-muted-foreground hover:bg-muted/60"
            onClick={() => setExpanded((v) => !v)}
          >
            {expanded ? "收起" : `展开全部 ${tasks.length} 个`}
          </button>
        )}
        {finished.length > 0 && (
          <button
            className="ml-auto inline-flex items-center gap-1 rounded-full border px-3 py-1 text-[13px] text-muted-foreground hover:bg-muted/60"
            onClick={async () => {
              if (!window.confirm(`清除 ${finished.length} 个已完成/已停止任务的记录？只删记录，不动文件。`)) return;
              await clearFinishedTasks().catch(() => {});
              setSelected("");
              refresh();
            }}
          >
            <Trash2Icon className="size-3.5" /> 清除已完成/已停止（{finished.length}）
          </button>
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
