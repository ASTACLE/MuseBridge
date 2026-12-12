import { useMemo, useState } from "react";
import { ChevronDownIcon, ChevronUpIcon, Trash2Icon, XIcon } from "lucide-react";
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
  // Top task tabs can fold away to give the feedback stream room;
  // the choice sticks across reloads. Collapsed still shows the
  // current task on a slim strip so context is never lost.
  const [tabsCollapsed, setTabsCollapsed] = useState<boolean>(() => {
    try { return localStorage.getItem("mb-task-tabs-collapsed") === "1"; } catch { return false; }
  });
  const toggleTabs = () => setTabsCollapsed((v) => {
    try { localStorage.setItem("mb-task-tabs-collapsed", v ? "0" : "1"); } catch { /* private mode */ }
    return !v;
  });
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
        <Button variant="ghost" size="sm" className="ml-auto rounded-full text-muted-foreground"
          aria-expanded={!tabsCollapsed} aria-controls="mb-task-tabs"
          title={tabsCollapsed ? "展开任务标签" : "折叠任务标签"} onClick={toggleTabs}>
          {tabsCollapsed ? <ChevronDownIcon className="size-4" /> : <ChevronUpIcon className="size-4" />}
          {tabsCollapsed ? `展开标签（${tasks.length}）` : "折叠标签"}
        </Button>
        {finished.length > 0 && (
          <Button variant="outline" size="sm" className="rounded-full text-muted-foreground shadow-none"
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
        {tabsCollapsed && current ? (
          <button type="button" onClick={toggleTabs} aria-expanded={false} aria-controls="mb-task-tabs"
            title="展开任务标签"
            className="flex shrink-0 items-center gap-2 self-start rounded-full bg-secondary px-3 py-2 text-sm">
            <span className={cn("block size-2 shrink-0 rounded-full", STATUS_DOT[current.status])} />
            <span className="max-w-64 truncate font-medium">{taskLabel(current)}</span>
            <span className="shrink-0 text-xs text-muted-foreground">{STATUS_LABEL[current.status]}</span>
            <span className="shrink-0 text-xs text-muted-foreground">共 {tasks.length} 个</span>
            <ChevronDownIcon className="size-4 shrink-0 text-muted-foreground" />
          </button>
        ) : (
        <nav id="mb-task-tabs" aria-label="任务列表" className="mb-task-list flex shrink-0 gap-1 overflow-x-auto pb-1">
          {tasks.map((t) => {
            const active = current?.id === t.id;
            return (
              <div key={t.id} className={cn("group flex shrink-0 items-center gap-1 rounded-full pr-1", active ? "bg-secondary" : "hover:bg-muted/60")}>
                <button onClick={() => setSelected(t.id)} aria-current={active ? "true" : undefined}
                  title={`${taskLabel(t)} · ${STATUS_LABEL[t.status]}`}
                  className="flex min-w-0 flex-1 items-center gap-2 px-3 py-2 text-left text-sm">
                  <span className="relative shrink-0">
                    <span className={cn("block size-2 rounded-full", STATUS_DOT[t.status])} />
                    {unread(t) && <span className="absolute -top-1 -right-1 size-1.5 rounded-full bg-primary ring-1 ring-background" />}
                  </span>
                  <span className={cn("whitespace-nowrap", active && "font-medium")}>{taskLabel(t)}</span>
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
        )}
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
