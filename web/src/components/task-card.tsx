import { useEffect, useLayoutEffect, useRef, useState } from "react";
import { CheckIcon, ChevronDownIcon,
  ChevronRightIcon, ChevronUpIcon, CircleIcon, LoaderIcon, MoreHorizontalIcon } from "lucide-react";
import type { ActivityEvent, TaskInfo } from "@/lib/api";
import { timeAgo } from "@/lib/format";
import { cn } from "@/lib/utils";
import { blockedText, buildStream, Changes, elapsed, GroupLine } from "@/components/task-stream";
import { silenceState, silentWord, TASK_STATUS_DOT } from "@/lib/task-status";
import { useStatus } from "@/lib/status";
import { ControlBar } from "@/components/task-controls";
import { Button } from "@/components/ui/button";

export { useNow } from "@/components/task-stream";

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
  // Disconnect freeze: while reconnecting, silence timers stop
  // at the last successful fetch and the header says 重连中 —
  // counting up on stale data cried stall during network drops.
  const { reconnecting, activityOkAt } = useStatus();
  const effNow = reconnecting && activityOkAt ? activityOkAt : now;
  const { state: silence, silentSec } = silenceState(task, effNow);
  const lastAction = task.heartbeat_detail || task.doing || "（还没汇报）";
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
  /* Floating control pill: resident (2026-12-13 Xiaowen: no
   * scroll-down-to-reveal). The EXPANDED capsule is centered;
   * on narrow screens it folds to a three-dot round button at
   * the bottom right, overlapping the expanded capsule's
   * bottom line. Tapping grows it leftward while it slides
   * to center; interacting anywhere else folds it back to
   * the bottom-right round button. Wide screens always show
   * the full centered pill. */
  const [isNarrow, setIsNarrow] = useState(
    () => typeof window !== "undefined" && window.matchMedia("(max-width: 767px)").matches,
  );
  const [pillOpen, setPillOpen] = useState(false);
  const pillAreaRef = useRef<HTMLDivElement>(null);
  const [areaW, setAreaW] = useState(0);
  const [pillW, setPillW] = useState(0);
  useLayoutEffect(() => {
    const el = pillAreaRef.current;
    if (!el) return;
    const measure = () => setAreaW(el.clientWidth);
    measure();
    const ro = new ResizeObserver(measure);
    ro.observe(el);
    return () => ro.disconnect();
  }, [compact]);
  const pillCollapsed = isNarrow && !pillOpen;
  const pillX = areaW > 0
    ? pillCollapsed
      ? Math.max(0, areaW - 12 - 36)
      : Math.max(0, (areaW - Math.min(pillW || 36, Math.max(36, areaW - 24))) / 2)
    : 0;
  useEffect(() => {
    if (!isNarrow || !pillOpen) return;
    // Collapse timing (2026-12-13 batch 2): the old pointerdown
    // listener folded the pill the instant a finger landed
    // anywhere else, including the start of a scroll gesture.
    // Now: finger-down alone never folds; a tap elsewhere folds
    // on release (pointerup with little travel); a scroll
    // gesture folds once travel confirms it is a scroll, not a
    // tap. Scrolling never re-expands the pill.
    let start: { x: number; y: number } | null = null;
    const isOutside = (e: PointerEvent) => {
      const t = e.target as HTMLElement;
      // 确认框（停止等）打开时点框内按钮不收胶囊，免得框还没答胶囊先没了
      if (t.closest('[role="dialog"],[role="alertdialog"]')) return false;
      // 菜单遮罩虽在胶囊容器里，点它就是点别处：关菜单的同时一次收起，
      // 不用点两次
      return Boolean(t.closest("[data-mb-pill-menu-overlay]") || !t.closest("[data-mb-control-pill]"));
    };
    const onDown = (e: PointerEvent) => {
      start = isOutside(e) ? { x: e.clientX, y: e.clientY } : null;
    };
    const onMove = (e: PointerEvent) => {
      if (!start) return;
      if (Math.hypot(e.clientX - start.x, e.clientY - start.y) >= 10) {
        start = null;
        setPillOpen(false); // scroll gesture confirmed
      }
    };
    const onUp = (e: PointerEvent) => {
      if (!start) return;
      const travel = Math.hypot(e.clientX - start.x, e.clientY - start.y);
      start = null;
      if (travel < 10) setPillOpen(false); // tap elsewhere, on release
    };
    const onWheel = (e: WheelEvent) => {
      if (!(e.target as HTMLElement).closest("[data-mb-control-pill]")) setPillOpen(false);
    };
    document.addEventListener("pointerdown", onDown);
    document.addEventListener("pointermove", onMove);
    document.addEventListener("pointerup", onUp);
    document.addEventListener("pointercancel", onUp);
    document.addEventListener("wheel", onWheel, { passive: true });
    return () => {
      document.removeEventListener("pointerdown", onDown);
      document.removeEventListener("pointermove", onMove);
      document.removeEventListener("pointerup", onUp);
      document.removeEventListener("pointercancel", onUp);
      document.removeEventListener("wheel", onWheel);
    };
  }, [isNarrow, pillOpen]);
  useEffect(() => {
    const mq = window.matchMedia("(max-width: 767px)");
    const onChange = () => { setIsNarrow(mq.matches); setPillOpen(false); };
    mq.addEventListener("change", onChange);
    return () => mq.removeEventListener("change", onChange);
  }, []);
  const lastEventKey = events.length ? `${events[events.length-1].at}-${events.length}` : "";
  useEffect(() => {
    const el = streamRef.current;
    if (el && stickRef.current) {
      el.scrollTo({ top: el.scrollHeight, behavior: "smooth" });
    }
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
  const projectName = task.project && !/^[?\s]+$/.test(task.project) ? task.project : "未命名任务";
  const elapsedWord = elapsed(task, endMs);
  const dotCls = TASK_STATUS_DOT[task.status];
  const stepRow = (step: (typeof task.plan)[number], i: number) => (
    <li key={i} className={cn("flex items-center gap-2 px-1 py-1 text-sm leading-5", step.status === "in_progress" && "font-medium")}>
      {step.status === "done" ? (
        <CheckIcon className="size-3.5 shrink-0 text-ok-foreground" />
      ) : step.status === "in_progress" ? (
        <LoaderIcon className={cn("size-3.5 shrink-0 text-primary", task.status === "running" && "animate-spin")} />
      ) : (
        <CircleIcon className="size-3.5 shrink-0 text-muted-foreground/40" />
      )}
      <span title={step.title} className={cn("min-w-0 flex-1 truncate", step.status === "done" && "text-muted-foreground")}>{step.title}</span>
      {step.status === "in_progress" && <span className="ml-auto shrink-0 text-xs text-primary">当前步</span>}
    </li>
  );
  const waitedSec = task.waiting_since ? Math.max(0, Math.floor((now - new Date(task.waiting_since).getTime()) / 1000)) : 0;
  const autoInSec = task.waiting_auto_at ? Math.max(0, Math.ceil((new Date(task.waiting_auto_at).getTime() - now) / 1000)) : null;
  return (
    <section className={cn("flex flex-col gap-2 px-1 py-2", !compact && "min-h-0 flex-1")}>
      {task.status === "waiting" && (
        <div role="alert" className="shrink-0 rounded-xl border border-warn/50 bg-warn-bg px-4 py-3 text-sm text-warn-foreground">
          <div className="font-semibold">
            {autoInSec !== null ? `等待确认 · ${autoInSec} 秒后自动继续` : "等你确认，它停在这里了"}
            <span className="ml-2 text-xs font-normal opacity-80">已等 {waitedSec < 60 ? `${waitedSec} 秒` : `${Math.floor(waitedSec / 60)} 分 ${waitedSec % 60} 秒`}{waitedSec >= 300 ? "，等很久了" : ""}</span>
          </div>
          <p className="mt-1">{task.waiting_reason || "被安全检查拦住，等你确认继续处理这个仓库"}</p>
          <p className="mt-1 text-xs opacity-90">
            {autoInSec !== null
              ? "已授权项目自动继续已开启，倒计时结束自动放行并记录日志；删除/公开/凭据类不会自动放行。"
              : "点头方式：点底部胶囊的「确认继续」，或回聊天说「确认继续」。时长已冻结，这不是假运行，也不是停滞。"}
          </p>
          {/* 确认只留一个入口：底部胶囊的「确认继续」。横幅只说明，
              不再放第二个按钮免得两处状态不一致。 */}
        </div>
      )}
      {task.status === "stalled" && (
        <div className="shrink-0 rounded-xl border border-warn/50 bg-warn-bg px-4 py-3 text-sm text-warn-foreground">
          <div className="font-semibold">已停滞，它超过 5 分钟没心跳了</div>
          <p className="mt-1 text-xs opacity-90">不是等你确认，也没有继续按钮——它可能已经结束或断了。时长已冻结，不计入进行中。</p>
        </div>
      )}
      {task.status === "running" && task.auto_note && (
        <p className="shrink-0 rounded-md bg-ok-bg px-3 py-2 text-xs text-ok-foreground">{task.auto_note}</p>
      )}
      {collapsed ? (
        <button
          onClick={toggleCollapsed}
          title="展开计划"
          aria-expanded={false}
          className="flex shrink-0 flex-col gap-1 px-1 py-1 text-left"
        >
          <span className="flex w-full items-center gap-2 border-y py-2">
            <span className={cn("size-2.5 shrink-0 rounded-full", dotCls)} />
            {finished
              ? <span className="shrink-0 text-sm font-semibold tabular-nums">已处理 {elapsedWord}</span>
              : <span className="shrink-0 text-sm font-semibold">{statusWord}</span>}
            {task.plan.length > 0 && <span className="shrink-0 text-xs text-muted-foreground tabular-nums">· {doneCount}/{task.plan.length} 步</span>}
            {silence !== "normal" && (
              <span className="shrink-0 rounded-full bg-warn-bg px-2 py-1 text-xs font-medium text-warn-foreground">
                {silence === "feedback" ? `卡住？已反馈 ${task.stall_feedback_count ?? 0} 次` : `已静默 ${silentWord(silentSec)}`}
              </span>
            )}
            {reconnecting && <span className="shrink-0 text-xs text-muted-foreground">重连中…</span>}
            <span className="min-w-0 flex-1 truncate text-xs text-muted-foreground">{finished || task.status !== "running" ? statusWord : projectName}</span>
            <span className="shrink-0 text-xs text-muted-foreground">计划</span>
            <ChevronDownIcon className="size-4 shrink-0 text-muted-foreground" />
          </span>
        </button>
      ) : (
        <div className="flex shrink-0 flex-col gap-1 border-b pb-2">
          <div className="flex items-center gap-2">
            <span className={cn("size-2 shrink-0 rounded-full", dotCls)} />
            {finished
              ? <span className="shrink-0 text-sm font-semibold tabular-nums">已处理 {elapsedWord}</span>
              : <span className="shrink-0 text-sm font-semibold">{statusWord}</span>}
            <span title={projectName} className="min-w-0 flex-1 truncate text-xs text-muted-foreground">{projectName}</span>
            <span className="hidden shrink-0 text-xs text-muted-foreground sm:inline">
              {task.status === "running" && `最后活动 ${timeAgo(task.last_activity_at)}`}
              {task.waiting && `等待中：${task.waiting}`}
            </span>
            {task.plan.length > 0 && <span className="shrink-0 text-xs text-muted-foreground tabular-nums">· {doneCount}/{task.plan.length} 步</span>}
            <span className="shrink-0 text-xs text-muted-foreground">计划</span>
            <Button variant="ghost" size="icon-sm" onClick={toggleCollapsed} title="折叠计划" aria-label="折叠计划" aria-expanded={true} className="shrink-0 text-muted-foreground">
              <ChevronUpIcon className="size-4" />
            </Button>
          </div>
          {reconnecting && (
            <span className="w-fit rounded-full bg-muted px-2 py-1 text-xs text-muted-foreground">
              与 MuseBridge 断开，正在重连…静默计时已冻结，不会误报卡住
            </span>
          )}
          {!reconnecting && silence === "hint" && (
            <span className="w-fit rounded-full bg-warn-bg/60 px-2 py-1 text-xs text-warn-foreground">
              已静默 {silentWord(silentSec)} · 最后动作：{lastAction}（先弱提示，不打断它）
            </span>
          )}
          {!reconnecting && silence === "feedback" && (
            <span className="w-fit rounded-full bg-warn-bg px-2 py-1 text-xs font-medium text-warn-foreground">
              超过 3 分钟没动静，已向 Muse 反馈 {task.stall_feedback_count ?? 0} 次 · 最后动作：{lastAction}
            </span>
          )}
          {task.status === "running" && silence === "normal" && task.last_heartbeat_at && (
            <span className="w-fit px-1 text-xs text-ok-foreground">
              本地干活中 · {task.heartbeat_detail || "有文件改动"} · 心跳 {timeAgo(task.last_heartbeat_at)}
            </span>
          )}
          {(() => {
            const userDirs = (task.directives ?? []).filter((d) => d.source !== "stall-feedback");
            const latest = userDirs[userDirs.length - 1];
            const inStream = latest && stream.some((i) => i.kind === "directive" && i.text === latest.text);
            return latest && !inStream && (
              <p title={latest.text} className="mb-plan-directive truncate rounded-md bg-warn-bg px-2 py-1 text-xs text-warn-foreground">
                纠偏变更：{latest.text}
              </p>
            );
          })()}
          {task.plan.length > 0 && (() => {
            // Plan height cap （批3）: default shows only previous /
            // current / next step; expand reveals the whole list.
            const cur = Math.max(0, Math.min(task.plan.length - 1, (task.current_step || 1) - 1));
            const windowIdx = [cur - 1, cur, cur + 1].filter((i) => i >= 0 && i < task.plan.length);
            const shownIdx = showDone ? task.plan.map((_, i) => i) : windowIdx;
            const hidden = task.plan.length - windowIdx.length;
            return (
            <ol className="flex flex-col">
              {shownIdx.map((i) => stepRow(task.plan[i], i))}
              {hidden > 0 && (
                <li>
                  <Button variant="ghost" size="sm" onClick={() => setShowDone(!showDone)} className="justify-start px-2 font-normal text-muted-foreground" aria-expanded={showDone}>
                    {showDone ? "收起计划" : `展开全部 ${task.plan.length} 步（还有 ${hidden} 步没显示）`}
                    <ChevronRightIcon className={cn("size-3.5 transition-transform", showDone && "rotate-90")} />
                  </Button>
                </li>
              )}
            </ol>
            );
          })()}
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
        <div ref={pillAreaRef} className="relative min-h-0 flex-1">
          <div ref={streamRef} onScroll={onStreamScroll}
            className="h-full overflow-y-auto pr-1">
          <div className="flex flex-col gap-1">
            {task.instruction && (
              <div className="my-1 rounded-r-lg border-l-2 border-primary bg-muted/50 px-3 py-2 text-sm">
                <span className="mr-2 text-xs font-semibold text-primary">你的原话</span>
                {task.instruction}
              </div>
            )}
            {stream.length === 0 && (
              <p className="text-sm">{task.doing || "等待第一次汇报…"}</p>
            )}
            {stream.map((item) => {
              switch (item.kind) {
                case "narration": {
                  const detail = item.detail && item.detail !== item.text && item.detail !== "task started" && !item.text.includes(item.detail)
                    ? item.detail
                    : "";
                  const hhmm = new Date(item.at).toLocaleTimeString("zh-CN", { hour: "2-digit", minute: "2-digit", hour12: false });
                  return (
                    <p key={item.key} className="py-1 text-sm leading-relaxed">
                      <span className="mr-2 text-xs tabular-nums text-muted-foreground">{hhmm}</span>
                      {item.text}
                      {detail && <span className="text-muted-foreground"> {detail}</span>}
                    </p>
                  );
                }
                case "finish": {
                  const sum = item.e.summary;
                  return (
                    <div key={item.key} className="my-3 rounded-xl bg-card px-4 py-3 shadow-card">
                      <div className="flex items-center gap-2 text-sm font-semibold">
                        <CheckIcon className="size-4 shrink-0 text-ok-foreground" />
                        全部完成
                      </div>
                      <p className="mt-1 text-sm leading-relaxed">{sum?.conclusion || item.e.target}</p>
                      {sum && sum.evidence.length > 0 && (
                        <ul className="mt-1 flex flex-col gap-1 text-sm text-muted-foreground">
                          {sum.evidence.map((ev) => <li key={ev}>验证：{ev}</li>)}
                        </ul>
                      )}
                      {sum && sum.files.length > 0 && (
                        <p className="mt-1 text-xs break-all text-muted-foreground">改动文件：{sum.files.join("、")}</p>
                      )}
                    </div>
                  );
                }
                case "system":
                  return (
                    <p key={item.key} className="px-1 py-1 text-xs text-muted-foreground">
                      · {item.text}{item.count > 1 ? `（共 ${item.count} 次，已合并）` : ""}
                    </p>
                  );
                case "directive":
                  return (
                    <div key={item.key} className="my-1 rounded-r-lg border-l-2 border-warn bg-warn-bg/40 px-3 py-2 text-sm">
                      <span className="mr-2 text-xs font-semibold text-warn-foreground">你的指令</span>
                      {item.text}
                    </div>
                  );
                case "blocked":
                  return (
                    <p key={item.key} className="rounded-md bg-bad-bg/60 px-2 py-1 text-sm">
                      {blockedText(item.e)}{item.count > 1 ? `（重复 ${item.count} 次，已合并）` : ""}
                    </p>
                  );
                case "group":
                  // Default folded one-line summary; running/error
                  // groups open themselves inside GroupLine.
                  return <GroupLine key={item.key} category={item.category} events={item.events} now={now} />;
              }
            })}
          </div>


          <Changes task={task} />
          {/* Spacer so the last stream items can scroll clear of
              the floating pill and the jump button instead of
              hiding behind them: 112px >= jump top offset
              (bottom-16 + 44px button) asserted in geometry. */}
          <div data-mb-stream-spacer="" className="h-28" />
          </div>
          {/* Jump-to-bottom lives OUTSIDE the scroll flow: as a
              sticky float inside the stream it rode on top of
              the last lines of text. Absolute over the stream's
              bottom right, above the pill; the spacer above
              guarantees the stream end can scroll clear of it. */}
          {showJump && <Button variant="outline" size="sm" onClick={jumpBottom} className="absolute right-3 bottom-16 z-20 rounded-full bg-background text-xs shadow-float">回到底部 ↓</Button>}
          {finished ? null : (
            <div
              data-mb-control-pill={pillCollapsed ? "round" : "visible"}
              onClick={() => { if (pillCollapsed) setPillOpen(true); }}
              style={{ transform: `translateX(${pillX}px)` }}
              className="absolute bottom-3 left-0 z-20 transition-transform duration-200 motion-reduce:transition-none"
            >
              <ControlBar task={task} collapsed={pillCollapsed} maxWidth={areaW > 0 ? Math.max(36, areaW - 24) : undefined} onNaturalWidth={setPillW} />
              {isNarrow && (
                <Button
                  type="button"
                  variant="ghost"
                  aria-label="展开控制胶囊"
                  aria-expanded={pillOpen}
                  title="展开控制胶囊"
                  tabIndex={pillOpen ? -1 : 0}
                  onClick={(e) => { e.stopPropagation(); setPillOpen(true); }}
                  className={cn(
                    "mb-hit absolute bottom-0 left-1/2 flex size-9 -translate-x-1/2 items-center justify-center rounded-full p-0 transition-all duration-200 motion-reduce:transition-none",
                    pillOpen
                      ? "pointer-events-none scale-75 rotate-90 opacity-0"
                      : "scale-100 rotate-0 opacity-100  active:scale-95",
                  )}
                >
                  <MoreHorizontalIcon className="size-5" />
                  <span className={cn("absolute top-0 right-0 size-2 rounded-full ring-2 ring-background", dotCls)} />
                </Button>
              )}
            </div>
          )}
        </div>
      )}
    </section>
  );
}
