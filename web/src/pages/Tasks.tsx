import { useEffect, useMemo, useRef, useState } from "react";
import { Trash2Icon, XIcon } from "lucide-react";
import { useStatus } from "@/lib/status";
import { clearFinishedTasks, deleteTask, errorText, getJson, type TaskInfo } from "@/lib/api";
import { TaskCard, useNow } from "@/components/task-card";
import { toast } from "@/lib/toast";
import { useConfirm } from "@/components/confirm-dialog";
import { Button } from "@/components/ui/button";
import { Card, CardContent } from "@/components/ui/card";
import { LoadError, LoadSkeleton, StaleBanner } from "@/components/async-state";
import { TASK_STATUS_LABEL as STATUS_LABEL } from "@/lib/task-status";
import { StatusDot } from "@/components/status-dot";
import { ApprovalsPanel } from "@/components/approvals-panel";

/* Feedback-stream task page: pick a task, read its narrative
 * ledger, pause/stop it from the bottom bar. The switcher labels each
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



export default function Tasks() {
  const confirm = useConfirm();
  const { activity, activityError, refresh } = useStatus();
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
  const finished = tasks.filter((t) => t.status !== "running" && t.status !== "waiting" && t.status !== "paused"); // 暂停的任务还要恢复，不算历史，清除时不删

  /* +N overflow circle (Xiaowen 2026-12-13): the top row never
   * wraps and never scrolls. The current task stays expanded as a
   * pill, as many balls as fit stay visible, and everything that
   * does not fit folds into the last blue "+N" ball; clicking it
   * opens a detail list of the folded tasks. Running/waiting
   * tasks keep their balls outside first, finished ones fold
   * first. Capacity is measured from the real container and pill
   * widths, so widening/narrowing the window re-folds live. */
  const [moreOpen, setMoreOpen] = useState(false);
  const [pendingApprovals, setPendingApprovals] = useState<{ id: string; request?: { task_id?: string } }[]>([]);
  const [approvalsError, setApprovalsError] = useState("");
  useEffect(() => {
    const load = () => getJson<{ pending: { id: string; request?: { task_id?: string } }[] }>("/local/v1/approvals")
      .then((d) => { setPendingApprovals(d.pending ?? []); setApprovalsError(""); })
      .catch((e: unknown) => setApprovalsError(errorText(e, "没读到")));
    void load();
    const t = setInterval(() => void load(), 5000);
    return () => clearInterval(t);
  }, []);
  const [navW, setNavW] = useState(0);
  const [pillW, setPillW] = useState(320);
  const hasTasks = tasks.length > 0;
  const navRef = useRef<HTMLElement | null>(null);
  const pillLabelRef = useRef<HTMLSpanElement | null>(null);
  const moreBtnRef = useRef<HTMLButtonElement | null>(null);
  useEffect(() => {
    const el = navRef.current;
    if (!el) return;
    const ro = new ResizeObserver(() => setNavW(el.clientWidth));
    ro.observe(el);
    setNavW(el.clientWidth);
    return () => ro.disconnect();
  }, [hasTasks]);
  useEffect(() => {
    // Desired pill width from untruncated label (scrollWidth keeps
    // the full text width even while visually truncated).
    const label = pillLabelRef.current;
    if (!label) return;
    const want = label.scrollWidth + 84; // dot+gap+label padding+36px delete cross
    if (Math.abs(want - pillW) > 2) setPillW(want);
  }, [pillW, current?.id, current?.status]);
  useEffect(() => {
    if (!moreOpen) return;
    const onDown = (e: PointerEvent) => {
      if (!(e.target instanceof Node) || !navRef.current?.contains(e.target)) setMoreOpen(false);
    };
    const onKey = (e: KeyboardEvent) => {
      if (e.key === "Escape") {
        setMoreOpen(false);
        moreBtnRef.current?.focus();
      }
    };
    document.addEventListener("pointerdown", onDown);
    document.addEventListener("keydown", onKey);
    return () => {
      document.removeEventListener("pointerdown", onDown);
      document.removeEventListener("keydown", onKey);
    };
  }, [moreOpen]);
  const BALL = 44; // 36px ball + 8px gap
  const others = tasks
    .filter((t) => t.id !== current?.id)
    .sort((a, b) => {
      const rank = (t: TaskInfo) =>
        t.status === "waiting" || t.status === "running" ? 0 : 1;
      return rank(a) - rank(b);
    });
  const pillCap = navW > 0 ? Math.min(pillW, Math.max(160, navW * 0.62)) : pillW;
  // The clear-history trash ball lives on this same row (Xiaowen
  // 2026-12-13: no row of its own), so reserve its slot before
  // deciding how many task balls fit; the rest folds into "+N".
  const trashRoom = finished.length > 0 ? BALL : 0;
  const room =
    navW > 0 ? navW - pillCap - 8 - trashRoom : Number.POSITIVE_INFINITY;
  const visibleCount =
    others.length * BALL <= room
      ? others.length
      : Math.max(0, Math.floor((room - BALL) / BALL));
  const visibleOthers = others.slice(0, visibleCount);
  const hiddenOthers = others.slice(visibleCount);
  if (moreOpen && hiddenOthers.length === 0) setMoreOpen(false);

  // First frame / failed load is not "还没有任务": only a loaded
  // activity snapshot with zero tasks may say that.
  if (!activity) {
    return activityError ? (
      <LoadError title="任务列表" error={activityError} onRetry={refresh} />
    ) : (
      <LoadSkeleton className="h-32" />
    );
  }
  if (tasks.length === 0) {
    return (
      <div className="flex h-full flex-col gap-4">
        {activityError && <StaleBanner error={activityError} onRetry={refresh} />}
        <Card><CardContent>
          <p className="text-sm text-muted-foreground">
            还没有任务。Muse 开工时会先报计划，这里就会出现反馈流：
            已处理多久、正在做什么、探索/运行/更改了什么，一眼能看清，还能暂停、停止。
          </p>
        </CardContent></Card>
        <div className="flex-1" />
        <ApprovalsPanel />
      </div>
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
    <div className="flex h-full min-h-0 flex-col gap-6">
      {activityError && <StaleBanner error={activityError} onRetry={refresh} />}
      {approvalsError && pendingApprovals.length === 0 && (
      <div className="flex shrink-0 flex-wrap items-center gap-2" role="alert">
        <span className="rounded-full bg-muted px-3 py-2 text-xs text-muted-foreground">待批准没读到，别当成没有：{approvalsError}</span>
      </div>
      )}
      {pendingApprovals.length > 0 && (
      <div className="flex shrink-0 flex-wrap items-center gap-2">
        <Button variant="ghost" size="sm"
          onClick={() => {
            const a = pendingApprovals.find((x) => tasks.some((t) => t.id === x.request?.task_id));
            if (a?.request?.task_id) setSelected(a.request.task_id);
          }}
          className="mb-hit mb-hit-y8 h-auto rounded-full bg-muted px-3 py-2 text-xs font-normal text-muted-foreground hover:bg-muted hover:brightness-95"
          title="跳到待批准的任务，批准卡在胶囊上方">
          待批准 {pendingApprovals.length} · 点开处理
        </Button>
      </div>
      )}
      {waiting > 0 && (
      <div className="flex shrink-0 flex-wrap items-center gap-2">
        <Button variant="ghost" size="sm"
          onClick={() => { const w = tasks.find((t) => t.status === "waiting"); if (w) setSelected(w.id); }}
          className="mb-hit mb-hit-y8 h-auto rounded-full bg-muted px-3 py-2 text-xs font-normal text-muted-foreground hover:bg-muted hover:brightness-95"
          title="跳到等你确认的任务">
          等你确认 {waiting} · 点开处理
        </Button>
      </div>
      )}
      <div className="flex min-h-0 flex-1 flex-col gap-3">
        {/* Circle fold + "+N" overflow (Xiaowen 2026-12-13):
            current task expands to a full-name pill, other tasks
            fold to balls on the same single row; whatever does
            not fit folds into the last blue "+N" ball, which
            opens a detail list. No wrap, no scrollbar. */}
        <nav id="mb-task-tabs" aria-label="任务列表" ref={navRef}
          className="mb-task-list relative flex shrink-0 flex-nowrap items-center gap-2">
          {current && (
            <div style={{ maxWidth: pillCap }}
              className="flex h-9 min-w-0 shrink items-center gap-1 rounded-full bg-secondary">
              <button onClick={() => setSelected(current.id)} aria-current="true"
                title={`${taskLabel(current)} · ${STATUS_LABEL[current.status]}`}
                className="mb-hit mb-hit-y4 flex h-full min-w-0 items-center gap-2 px-3 text-left text-sm">
                <StatusDot status={current.status} />
                <span ref={pillLabelRef} className="truncate font-medium">{taskLabel(current)}</span>
                </button>
              {deletable(current) && (
                <button aria-label={`删除历史任务 ${taskLabel(current)}`} title="删除这个历史任务"
                  className="mb-hit mb-hit-del flex h-9 w-9 shrink-0 items-center justify-center rounded-full text-muted-foreground hover:text-bad-foreground" onClick={() => void del(current)}>
                  <XIcon className="size-3.5" />
                </button>
              )}
            </div>
          )}
          {visibleOthers.map((t) => (
            <button key={t.id} onClick={() => setSelected(t.id)}
              aria-label={`${taskLabel(t)} · ${STATUS_LABEL[t.status]}`}
              title={`${taskLabel(t)} · ${STATUS_LABEL[t.status]}`}
              className="mb-hit relative flex size-9 shrink-0 items-center justify-center rounded-full bg-muted text-sm font-semibold transition-colors hover:bg-secondary">
              {/* 任务球加首字：光靠颜色分不清是哪个任务 */}
              <span aria-hidden>{[...taskLabel(t)][0] ?? "任"}</span>
              <StatusDot status={t.status} size="md" ring className="absolute right-0 bottom-0" />
              {unread(t) && <StatusDot tone="primary" ring className="absolute top-0 right-0" />}
            </button>
          ))}
          {hiddenOthers.length > 0 && (
            <button ref={moreBtnRef} onClick={() => setMoreOpen((v) => !v)}
              aria-expanded={moreOpen} aria-haspopup="true"
              aria-label={`还有 ${hiddenOthers.length} 个任务，点开看详情`}
              title={`还有 ${hiddenOthers.length} 个任务`}
              className="mb-hit relative flex size-9 shrink-0 items-center justify-center rounded-full bg-secondary text-xs font-medium text-muted-foreground transition-colors hover:bg-muted">
              +{hiddenOthers.length}
              {hiddenOthers.some(unread) && <StatusDot tone="warn" ring className="absolute top-0 right-0" />}
            </button>
          )}
          {finished.length > 0 && (
            <Button variant="ghost" size="icon"
              aria-label={`清除历史（${finished.length}）`}
              title={`清除历史（${finished.length}）`}
              className="mb-hit ml-auto bg-muted text-muted-foreground hover:bg-secondary hover:text-bad-foreground"
              onClick={async () => {
                if (!(await confirm({ key: "clear-tasks", title: `清除 ${finished.length} 个历史任务的记录？`, description: "只删记录，不动文件。", confirmLabel: "清除", destructive: true }))) return;
                try { await clearFinishedTasks(); } catch { toast.error("清理失败，再试一次"); return; }
                if (finished.some((t) => t.id === selected)) setSelected("");
                refresh();
              }}>
              <Trash2Icon className="size-4" />
            </Button>
          )}
          {moreOpen && hiddenOthers.length > 0 && (
            <div role="menu" aria-label="收起的任务"
              className="animate-pop-in absolute top-full right-0 left-0 z-20 mt-2 max-h-80 overflow-y-auto rounded-xl bg-popover p-2 text-popover-foreground shadow-panel">
              {hiddenOthers.map((t) => (
                <div key={t.id} className="flex items-center gap-1 rounded-full hover:bg-muted">
                  <button role="menuitem" onClick={() => { setSelected(t.id); setMoreOpen(false); }}
                    className="flex min-w-0 flex-1 items-center gap-2 px-3 py-2 text-left text-sm">
                    <StatusDot status={t.status} />
                    <span className="min-w-0 flex-1 truncate font-medium">{taskLabel(t)}</span>
                    {unread(t) && <StatusDot tone="primary" />}
                    <span className="shrink-0 text-xs text-muted-foreground">{STATUS_LABEL[t.status]}</span>
                  </button>
                  {deletable(t) && (
                    <button aria-label={`删除历史任务 ${taskLabel(t)}`} title="删除这个历史任务"
                      className="flex size-11 shrink-0 items-center justify-center rounded-full text-muted-foreground hover:text-bad-foreground" onClick={() => void del(t)}>
                      <XIcon className="size-3.5" />
                    </button>
                  )}
                </div>
              ))}
            </div>
          )}
        </nav>
        <div className="flex min-h-0 min-w-0 flex-1 flex-col">
          {current && (
            <TaskCard key={current.id} task={current} now={now}
              events={events.filter((e) => e.task_id === current.id)} />
          )}
        </div>
        {pendingApprovals.some((a) => a.request?.task_id && !tasks.some((t) => t.id === a.request?.task_id)) && (
          <ApprovalsPanel />
        )}
      </div>
    </div>
  );
}
