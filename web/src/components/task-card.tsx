import { useEffect, useRef, useState } from "react";
import { CheckIcon, ChevronDownIcon,
  ChevronRightIcon, ChevronUpIcon, CircleIcon, LoaderIcon, PlayIcon } from "lucide-react";
import { controlTask, type ActivityEvent, type TaskInfo } from "@/lib/api";
import { timeAgo } from "@/lib/format";
import { cn } from "@/lib/utils";
import { blockedText, buildStream, Changes, elapsed, GroupLine } from "@/components/task-stream";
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
  /* Floating control pill: hidden by default so it never covers
   * the stream. Scrolling down (toward the latest) brings it out;
   * scrolling up to browse, clicking/tapping the stream, or a few
   * idle seconds tucks it away again. Hovering or keyboard focus
   * inside the pill keeps it out. */
  const [pillVisible, setPillVisible] = useState(false);
  /* Only the narrow layout tucks the pill away; on wide screens
   * there is room, so it stays resident. */
  const [isNarrow, setIsNarrow] = useState(
    () => typeof window !== "undefined" && window.matchMedia("(max-width: 767px)").matches,
  );
  useEffect(() => {
    const mq = window.matchMedia("(max-width: 767px)");
    const onChange = () => {
      setIsNarrow(mq.matches);
      if (mq.matches) setPillVisible(false);
    };
    mq.addEventListener("change", onChange);
    return () => mq.removeEventListener("change", onChange);
  }, []);
  const pillShown = !isNarrow || pillVisible;
  const pillTimer = useRef<number | undefined>(undefined);
  const pillHeld = useRef(false);
  const lastScrollTop = useRef(0);
  const suppressPillUntil = useRef(0);
  const hidePill = () => {
    if (!isNarrow) return;
    window.clearTimeout(pillTimer.current);
    setPillVisible(false);
  };
  const armPillTimer = () => {
    window.clearTimeout(pillTimer.current);
    pillTimer.current = window.setTimeout(() => {
      if (!pillHeld.current) setPillVisible(false);
    }, 3500);
  };
  const showPill = () => {
    setPillVisible(true);
    armPillTimer();
  };
  useEffect(() => () => window.clearTimeout(pillTimer.current), []);
  useEffect(() => {
    if (pillVisible) armPillTimer();
  }, [pillVisible]);
  // A status change (paused / waiting) briefly surfaces the pill
  // so the resume/confirm action is discoverable, then it tucks
  // away again on the idle timer.
  const [prevStatus, setPrevStatus] = useState(task.status);
  if (prevStatus !== task.status) {
    setPrevStatus(task.status);
    if (task.status === "paused" || task.status === "waiting") setPillVisible(true);
  }
  const lastEventKey = events.length ? `${events[events.length-1].at}-${events.length}` : "";
  useEffect(() => {
    const el = streamRef.current;
    if (el && stickRef.current) {
      suppressPillUntil.current = performance.now() + 800;
      el.scrollTo({ top: el.scrollHeight, behavior: "smooth" });
    }
  }, [lastEventKey, task.status, task.doing]);
  const onStreamScroll = () => {
    const el = streamRef.current; if (!el) return;
    const nearBottom = el.scrollHeight - el.scrollTop - el.clientHeight < 80;
    stickRef.current = nearBottom;
    setShowJump(!nearBottom);
    const delta = el.scrollTop - lastScrollTop.current;
    lastScrollTop.current = el.scrollTop;
    if (performance.now() < suppressPillUntil.current) return;
    if (delta > 6) showPill();
    else if (delta < -6) hidePill();
  };
  const onStreamWheel = (e: React.WheelEvent) => {
    // Wheel still counts at the very bottom, where no scroll
    // event fires because there is nowhere further to go.
    if (e.deltaY > 4) showPill();
    else if (e.deltaY < -4) hidePill();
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
  const doneSteps = task.plan.filter((x) => x.status === "done");
  const restSteps = task.plan.filter((x) => x.status !== "done");
  const projectName = task.project && !/^[?\s]+$/.test(task.project) ? task.project : "未命名任务";
  const elapsedWord = elapsed(task, endMs);
  const dotCls = task.status === "done" ? "bg-ok" : task.status === "running" ? "bg-primary animate-pulse" : task.status === "paused" || task.status === "waiting" ? "bg-warn animate-pulse" : "bg-muted-foreground/50";
  const stepRow = (step: (typeof task.plan)[number], i: number) => (
    <li key={i} className={cn("flex items-center gap-2 px-1 py-1 text-sm leading-5", step.status === "in_progress" && "font-medium")}>
      {step.status === "done" ? (
        <CheckIcon className="size-3.5 shrink-0 text-ok" />
      ) : step.status === "in_progress" ? (
        <LoaderIcon className={cn("size-3.5 shrink-0 text-primary", task.status === "running" && "animate-spin")} />
      ) : (
        <CircleIcon className="size-3.5 shrink-0 text-muted-foreground/40" />
      )}
      <span className={cn("min-w-0 flex-1 truncate", step.status === "done" && "text-muted-foreground")}>{step.title}</span>
      {step.status === "in_progress" && <span className="ml-auto shrink-0 text-xs text-primary">当前步</span>}
    </li>
  );
  const waitedSec = task.waiting_since ? Math.max(0, Math.floor((now - new Date(task.waiting_since).getTime()) / 1000)) : 0;
  const autoInSec = task.waiting_auto_at ? Math.max(0, Math.ceil((new Date(task.waiting_auto_at).getTime() - now) / 1000)) : null;
  return (
    <section className={cn("flex flex-col gap-2 px-1 py-2", !compact && "min-h-0 flex-1")}>
      {task.status === "waiting" && (
        <div role="alert" className="shrink-0 rounded-xl border border-warn/50 bg-warn-bg px-4 py-3 text-sm text-warn">
          <div className="font-semibold">
            {autoInSec !== null ? `等待确认 · ${autoInSec} 秒后自动继续` : "等你确认，它停在这里了"}
            <span className="ml-2 text-xs font-normal opacity-80">已等 {waitedSec < 60 ? `${waitedSec} 秒` : `${Math.floor(waitedSec / 60)} 分 ${waitedSec % 60} 秒`}{waitedSec >= 300 ? "，等很久了" : ""}</span>
          </div>
          <p className="mt-1">{task.waiting_reason || "被安全检查拦住，等你确认继续处理这个仓库"}</p>
          <p className="mt-1 text-xs opacity-90">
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
        <div className="shrink-0 rounded-xl border border-warn/50 bg-warn-bg px-4 py-3 text-sm text-warn">
          <div className="font-semibold">已停滞，它超过 5 分钟没心跳了</div>
          <p className="mt-1 text-xs opacity-90">不是等你确认，也没有继续按钮——它可能已经结束或断了。时长已冻结，不计入进行中。</p>
        </div>
      )}
      {task.status === "running" && task.auto_note && (
        <p className="shrink-0 rounded-md bg-ok/10 px-3 py-2 text-xs text-ok">{task.auto_note}</p>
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
            <span className="shrink-0 text-sm font-semibold tabular-nums">已处理 {elapsedWord}</span>
            {task.plan.length > 0 && <span className="shrink-0 text-xs text-muted-foreground tabular-nums">· {doneCount}/{task.plan.length} 步</span>}
            <span className="min-w-0 flex-1 truncate text-xs text-muted-foreground">{finished || task.status !== "running" ? statusWord : projectName}</span>
            <span className="shrink-0 text-xs text-muted-foreground">计划</span>
            <ChevronDownIcon className="size-4 shrink-0 text-muted-foreground" />
          </span>
        </button>
      ) : (
        <div className="flex shrink-0 flex-col gap-1 border-b pb-2">
          <div className="flex items-center gap-2">
            <span className={cn("size-2 shrink-0 rounded-full", dotCls)} />
            <span className="shrink-0 text-sm font-semibold tabular-nums">已处理 {elapsedWord}</span>
            <span className="min-w-0 flex-1 truncate text-xs text-muted-foreground">{task.status === "running" ? projectName : statusWord}</span>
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
          {silent && (
            <span className="w-fit rounded-full bg-warn-bg px-2 py-1 text-xs font-medium text-warn">超过 1 分钟没动静，可能卡住了</span>
          )}
          {(task.directives?.length ?? 0) > 0 && <p className="mb-plan-directive truncate rounded-md bg-warn-bg px-2 py-1 text-xs text-warn">纠偏变更：{task.directives![task.directives!.length-1].text}</p>}
          {task.plan.length > 0 && (
            <ol className="flex flex-col">
              {doneSteps.length > 0 && !showDone && (
                <li>
                  <Button variant="ghost" size="sm" onClick={() => setShowDone(true)} className="justify-start px-2 font-normal text-muted-foreground">
                    <CheckIcon className="size-3.5 shrink-0 text-ok" /> 已完成 {doneSteps.length} 步
                    <ChevronRightIcon className="size-3.5" />
                  </Button>
                </li>
              )}
              {showDone && doneSteps.map(stepRow)}
              {showDone && doneSteps.length > 0 && (
                <li>
                  <Button variant="link" size="sm" onClick={() => setShowDone(false)} className="px-2 text-xs text-muted-foreground">收起已完成</Button>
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
        <div className="relative min-h-0 flex-1">
          <div ref={streamRef} onScroll={onStreamScroll} onWheel={onStreamWheel}
            onPointerDown={() => hidePill()}
            className="h-full overflow-y-auto pr-1">
          <div className="flex flex-col gap-1">
            {task.instruction && (
              <div className="my-2 rounded-r-xl border-l-4 border-primary bg-muted/50 px-3 py-2 text-sm">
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
                        <CheckIcon className="size-4 shrink-0 text-ok" />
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
                case "directive":
                  return (
                    <div key={item.key} className="my-2 rounded-r-xl border-l-4 border-warn bg-warn-bg/50 px-3 py-2 text-sm">
                      <span className="mr-2 text-xs font-semibold text-warn">你的指令</span>
                      {item.text}
                    </div>
                  );
                case "blocked":
                  return (
                    <p key={item.key} className="rounded-md bg-bad-bg/60 px-2 py-1 text-sm">
                      {blockedText(item.e)}{item.count > 1 ? `（重复 ${item.count} 次，已合并）` : ""}
                    </p>
                  );
                case "group": {
                  const isLatestGroup = !stream.slice(stream.indexOf(item) + 1).some((x) => x.kind === "group");
                  return <GroupLine key={item.key} category={item.category} events={item.events} now={now} defaultOpen={isLatestGroup} />;
                }
              }
            })}
          </div>


          <Changes task={task} />
          {showJump && <Button variant="outline" size="sm" onClick={jumpBottom} className="sticky bottom-20 float-right rounded-full text-xs">回到底部 ↓</Button>}
          {/* Spacer so the last stream items can scroll clear of
              the floating pill instead of hiding behind it. */}
          <div className="h-20" />
          </div>
          <div
            data-mb-control-pill={pillShown ? "visible" : "hidden"}
            aria-hidden={!pillShown}
            onMouseEnter={() => { pillHeld.current = true; window.clearTimeout(pillTimer.current); }}
            onMouseLeave={() => { pillHeld.current = false; showPill(); }}
            onFocus={() => { pillHeld.current = true; window.clearTimeout(pillTimer.current); setPillVisible(true); }}
            onBlur={() => { pillHeld.current = false; showPill(); }}
            className={cn(
              "absolute bottom-3 left-1/2 z-20 w-max max-w-full -translate-x-1/2 transition-all duration-200 ease-standard",
              pillShown
                ? "translate-y-0 opacity-100"
                : "pointer-events-none translate-y-24 opacity-0",
            )}
          >
            <ControlBar task={task} />
          </div>
        </div>
      )}
    </section>
  );
}
