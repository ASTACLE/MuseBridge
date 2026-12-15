import { useEffect, useLayoutEffect, useRef, useState } from "react";
import { CheckIcon, ChevronDownIcon,
  ChevronRightIcon, ChevronUpIcon, CircleIcon, LoaderIcon } from "lucide-react";
import type { ActivityEvent, TaskInfo } from "@/lib/api";
import { timeAgo } from "@/lib/format";
import { cn } from "@/lib/utils";
import { AssistantBubble, blockedText, buildStream, Changes, elapsed, FinishLine, GroupLine } from "@/components/task-stream";
import { lastActionText, silenceState, silentWord, stallFeedbackText, TASK_STATUS_LABEL } from "@/lib/task-status";
import { StatusDot } from "@/components/status-dot";
import { useStatus } from "@/lib/status";
import { ControlBar } from "@/components/task-controls";
import { JumpToBottomButton } from "@/components/jump-button";
import { ApprovalsPanel } from "@/components/approvals-panel";
import { Button } from "@/components/ui/button";
import { nearBottom, notifyTier, planExpandKey, planScrollStep, returnSummary, scrollKey } from "@/lib/interaction";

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
  const lastAction = lastActionText(task);
  const endMs = task.status === "waiting" && task.waiting_since
    ? new Date(task.waiting_since).getTime()
    : task.finished_at ? new Date(task.finished_at).getTime() : now;
  const doneCount = task.plan.filter((s) => s.status === "done").length;
  const stream = buildStream(events);
  // Bubble entry plays only for items that arrive after first
  // render; history (initial keys) never replays.
  const [seenKeys] = useState(() => new Set(stream.map((i) => i.key)));
  const [enterMap] = useState(() => new Map<string, string>());
  const enterCls = (key: string, done = false) => {
    // Persist the class once assigned: the 1s clock re-render
    // must not strip it mid-animation and snap the bubble.
    const prev = enterMap.get(key);
    if (prev) return prev;
    if (seenKeys.has(key)) return undefined;
    seenKeys.add(key);
    const cls = done ? "mb-anim-done" : "mb-anim-bubble";
    enterMap.set(key, cls);
    return cls;
  };
  // Change summary is part of the assistant's last bubble
  // (semantic unification), never a bare row under the stream.
  const changesHost = (() => {
    for (let i = stream.length - 1; i >= 0; i--) {
      if (stream[i].kind === "narration" || stream[i].kind === "finish") return i;
    }
    return -1;
  })();
  const statusWord =
    task.status === "stalled" ? "已停滞（超过 5 分钟没心跳，不再计入进行中）"
    : task.status === "closeable" ? "可关闭（空闲超过 1 小时）"
    : TASK_STATUS_LABEL[task.status];
  const finished = task.status === "done" || task.status === "stopped" || task.status === "stalled" || task.status === "closeable";
  const [manual, setManual] = useState<string | null>(() => {
    try { return localStorage.getItem(`mb-plan-collapsed-${task.id}`); } catch { return null; }
  });
  const [showDone, setShowDone] = useState(() => { try { return localStorage.getItem(planExpandKey(task.id)) === "1"; } catch { return false; } });
  const [returnNote, setReturnNote] = useState("");
  const hiddenCount = useRef<number | null>(null);
  const scrollSavePending = useRef(false);
  const streamRef = useRef<HTMLDivElement>(null);
  const stickRef = useRef(true);
  const [showJump, setShowJump] = useState(false);
  const [unseen, setUnseen] = useState(0);
  const [approvalCount, setApprovalCount] = useState(0);
  const [approvalOverride, setApprovalOverride] = useState<boolean | null>(null);
  const [approvalSlot, setApprovalSlot] = useState(0);
  // 步骤栏随滚动收起/带出（2026-12-15）：只收起自己展开的栏，
  // 带出只撤销自己的收起；手动展开优先，抑制自动收起直到上划重新武装。
  const [scrollCollapsed, setScrollCollapsed] = useState(false);
  const scrollAccRef = useRef(0);
  const lastScrollTopRef = useRef<number | null>(null);
  const programmaticUntilRef = useRef(0);
  const programmaticTargetRef = useRef<number | null>(null);
  const manualExpandSuppressRef = useRef(false);
  const suppressUntilTopRef = useRef(0);
  const lastScrollAtRef = useRef(0);
  const lastToggleAtRef = useRef(0);
  const distBottomRef = useRef(0);
  /* Muse-form capsule (2026-12-14): resident full-width input
   * bar, centered chevron above collapses it. No three-dot fold. */
  const lastEventKey = events.length ? `${events[events.length-1].at}-${events.length}` : "";
  const prevEventCount = useRef(events.length);
  useEffect(() => { // 任务记忆：恢复滚动位置（贴底则仍贴底）
    const el = streamRef.current; if (!el) return;
    try { const v = sessionStorage.getItem(scrollKey(task.id));
      if (v && v !== "bottom") { el.scrollTop = Number(v) || 0; stickRef.current = nearBottom(el.scrollHeight, el.scrollTop, el.clientHeight); setShowJump(!stickRef.current); }
    } catch { /* ignore */ }
  }, [task.id]);
  useEffect(() => { // 回来摘要：离开期间新增计数
    const onVis = () => {
      if (document.hidden) hiddenCount.current = events.length;
      else if (hiddenCount.current !== null) {
        const added = events.length - hiddenCount.current; hiddenCount.current = null;
        if (added > 0) { setReturnNote(returnSummary(added, task.status, approvalCount > 0 || task.status === "waiting")); setTimeout(() => setReturnNote(""), 30000); }
      }
    };
    document.addEventListener("visibilitychange", onVis);
    return () => document.removeEventListener("visibilitychange", onVis);
  }, [events.length, task.status, approvalCount]);
  useEffect(() => {
    const el = streamRef.current;
    const added = events.length - prevEventCount.current;
    prevEventCount.current = events.length;
    if (!el) return;
    if (stickRef.current) {
      // Already pinned to the bottom: follow instantly, no
      // smooth-scroll fighting the reader's own gesture.
      el.scrollTop = el.scrollHeight;
      programmaticTargetRef.current = el.scrollTop;
    } else if (added > 0) {
      // Reading history: new events must not drag the view
      // down; count them on the jump button instead.
      setUnseen((n) => n + added);
      setShowJump(true);
    }
  }, [lastEventKey, events.length, task.status, task.doing]);
  const onStreamScroll = () => {
    const el = streamRef.current; if (!el) return;
    const top = el.scrollTop;
    const last = lastScrollTopRef.current;
    lastScrollTopRef.current = top;
    distBottomRef.current = el.scrollHeight - top - el.clientHeight;
    // 程序滚动（贴底跟随按目标位置标记、回到底部按时间窗）不算用户滚动。
    const isProgrammatic = (programmaticTargetRef.current !== null && Math.abs(top - programmaticTargetRef.current) <= 2)
      || Date.now() <= programmaticUntilRef.current;
    if (isProgrammatic) programmaticTargetRef.current = null;
    if (manualExpandSuppressRef.current && top > suppressUntilTopRef.current) manualExpandSuppressRef.current = false;
    if (last !== null && !isProgrammatic && approvalCount === 0) {
      if (Date.now() - lastScrollAtRef.current > 2000) scrollAccRef.current = 0; // 累计过期
      const step = planScrollStep(scrollAccRef.current, top - last, top);
      scrollAccRef.current = step.acc;
      const cooled = Date.now() - lastToggleAtRef.current > 500;
      const focusInBar = document.activeElement?.closest("[data-mb-plan-bar]") != null;
      if (step.action === "collapse" && cooled && !focusInBar && !manualExpandSuppressRef.current) {
        lastToggleAtRef.current = Date.now(); setScrollCollapsed(true);
      }
      if (step.action === "reveal" && cooled && scrollCollapsed) {
        lastToggleAtRef.current = Date.now(); setScrollCollapsed(false); manualExpandSuppressRef.current = false;
        if (finished) { setManual("0"); try { localStorage.setItem(`mb-plan-collapsed-${task.id}`, "0"); } catch { /* ignore */ } }
      }
    }
    lastScrollAtRef.current = Date.now();
    const nb = nearBottom(el.scrollHeight, el.scrollTop, el.clientHeight);
    stickRef.current = nb; setShowJump(!nb); if (nb) setUnseen(0);
    if (!scrollSavePending.current) { scrollSavePending.current = true; requestAnimationFrame(() => { scrollSavePending.current = false; try { sessionStorage.setItem(scrollKey(task.id), stickRef.current ? "bottom" : String(streamRef.current?.scrollTop ?? 0)); } catch { /* ignore */ } }); }
  };
  const jumpBottom = () => {
    const el = streamRef.current; if (!el) return;
    stickRef.current = true; setShowJump(false); setUnseen(0);
    programmaticUntilRef.current = Date.now() + 2000;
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
  const collapsed = approvalCount > 0 && approvalOverride === null ? true : approvalCount > 0 && approvalOverride !== null ? approvalOverride : scrollCollapsed ? true : manual !== null ? manual === "1" : finished; // 审批自动折叠优先，其次滚动收起，手动展开临时覆盖不写偏好
  const toggleCollapsed = () => {
    if (collapsed) { // 手动展开优先：清滚动收起并抑制到下次上划
      setScrollCollapsed(false);
      manualExpandSuppressRef.current = true;
      suppressUntilTopRef.current = (streamRef.current?.scrollTop ?? 0) + 400; // 抑制一段距离后恢复
      scrollAccRef.current = 0;
    }
    if (approvalCount > 0) { setApprovalOverride(!collapsed); return; }
    const next = collapsed ? "0" : "1";
    setManual(next);
    try { localStorage.setItem(`mb-plan-collapsed-${task.id}`, next); } catch { /* ignore */ }
  };
  useLayoutEffect(() => { // 步骤栏收起/带出改变流高度：真贴底才重钉，布局钳制 delta 不喂给判定
    const el = streamRef.current; if (!el) return;
    programmaticUntilRef.current = Date.now() + 120;
    if (distBottomRef.current <= 4) { el.scrollTop = el.scrollHeight; programmaticTargetRef.current = el.scrollTop; }
    lastScrollTopRef.current = el.scrollTop;
  }, [scrollCollapsed]);
  const projectName = task.project && !/^[?\s]+$/.test(task.project) ? task.project : "未命名任务";
  const elapsedWord = elapsed(task, endMs);
  const stepRow = (step: (typeof task.plan)[number], i: number) => (
    <li key={i} className={cn("flex items-center gap-2 px-1 py-1 text-sm leading-relaxed", step.status === "in_progress" && "font-medium")}>
      {step.status === "done" ? (
        <CheckIcon key="done" className="mb-anim-check size-3.5 shrink-0 text-ok-foreground" />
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
    <section className={cn("flex flex-col gap-3 px-1 pt-2", !compact && "min-h-0 flex-1")}>
      {task.status === "waiting" && (
        <div role={notifyTier("waiting") === "card" ? "alert" : "status"} className="shrink-0 rounded-xl bg-warn-bg/50 px-4 py-3 text-xs leading-relaxed text-warn-foreground">
          <div className="font-semibold">
            {autoInSec !== null ? `等你确认 · ${autoInSec} 秒后自动继续` : "等你确认，它停在这里了"}
            <span className="ml-2 text-xs font-normal opacity-80">已等 {waitedSec < 60 ? `${waitedSec} 秒` : `${Math.floor(waitedSec / 60)} 分 ${waitedSec % 60} 秒`}{waitedSec >= 300 ? "，等很久了" : ""}</span>
          </div>
          <p className="mt-1">{task.waiting_reason || "被安全检查拦住，等你确认继续处理这个仓库"}</p>
          <p className="mt-1 text-xs opacity-90">
            {autoInSec !== null
              ? "自动审批已开启，倒计时结束自动放行并记录日志；删除/公开/凭据类不会自动放行。"
              : "点头方式：点底部胶囊的播放图标确认继续，或回聊天说「确认继续」。时长已冻结，这不是假运行，也不是停滞。"}
          </p>
          {/* 确认只留一个入口：底部胶囊的「确认继续」。横幅只说明，
              不再放第二个按钮免得两处状态不一致。 */}
        </div>
      )}
      {task.status === "stalled" && (
        <div className="shrink-0 rounded-xl bg-warn-bg/50 px-4 py-3 text-xs leading-relaxed text-warn-foreground">
          <div className="font-semibold">已停滞，它超过 5 分钟没心跳了</div>
          <p className="mt-1 text-xs opacity-90">不是等你确认，也没有继续按钮——它可能已经结束或断了。时长已冻结，不计入进行中。</p>
        </div>
      )}
      {collapsed ? (
        <button
          onClick={toggleCollapsed}
          title="展开计划"
          aria-expanded={false}
          data-mb-plan-bar="" className="mb-anim-fade flex shrink-0 flex-col gap-1 px-1 py-1 text-left"
        >
          <span className="flex w-full items-center gap-2 border-y py-2">
            <StatusDot status={task.status} size="md" />
            {finished
              ? <span className="shrink-0 text-sm font-semibold tabular-nums">已处理 {elapsedWord}</span>
              : <span className="shrink-0 text-sm font-semibold">{statusWord}</span>}
            {task.plan.length > 0 && <span className="shrink-0 text-xs text-muted-foreground tabular-nums">· <span key={doneCount} className="mb-anim-num">{doneCount}</span>/{task.plan.length} 步</span>}
            {!finished && <span className="shrink-0 text-xs text-muted-foreground tabular-nums">· 已处理 {elapsedWord}</span>}
            {silence !== "normal" && (
              <span className="shrink-0 rounded-full bg-warn-bg/50 px-2 py-1 text-xs font-medium text-warn-foreground">
                {silence === "feedback" ? `卡住？${stallFeedbackText(task.stall_feedback_count)}` : `已静默 ${silentWord(silentSec)}`}
              </span>
            )}
            {reconnecting && <span className="shrink-0 text-xs text-muted-foreground">重连中…</span>}
            <span className="min-w-0 flex-1 truncate text-xs text-muted-foreground">{finished || task.status !== "running" ? statusWord : projectName}</span>
            <span className="shrink-0 text-xs text-muted-foreground">计划</span>
            <ChevronDownIcon className="size-4 shrink-0 text-muted-foreground" />
          </span>
        </button>
      ) : (
        <div data-mb-plan-bar="" className="mb-anim-fade flex shrink-0 flex-col gap-1 border-b pb-3">
          <div className="flex items-center gap-2">
            <StatusDot status={task.status} />
            {finished
              ? <span className="shrink-0 text-sm font-semibold tabular-nums">已处理 {elapsedWord}</span>
              : <span className="shrink-0 text-sm font-semibold">{statusWord}</span>}
            <span title={projectName} className="min-w-0 flex-1 truncate text-xs text-muted-foreground">{projectName}</span>
            <span className="hidden shrink-0 text-xs text-muted-foreground sm:inline">
              {task.status === "running" && `最后活动 ${timeAgo(task.last_activity_at)}`}
              {task.waiting && `等待中：${task.waiting}`}
            </span>
            {task.plan.length > 0 && <span className="shrink-0 text-xs text-muted-foreground tabular-nums">· <span key={doneCount} className="mb-anim-num">{doneCount}</span>/{task.plan.length} 步</span>}
            {!finished && <span className="shrink-0 text-xs text-muted-foreground tabular-nums">· 已处理 {elapsedWord}</span>}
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
            <span className="w-fit rounded-full bg-warn-bg/50 px-2 py-1 text-xs font-medium text-warn-foreground">
              超过 3 分钟没动静，{stallFeedbackText(task.stall_feedback_count)} · 最后动作：{lastAction}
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
              <p title={latest.text} className="mb-plan-directive truncate rounded-full bg-warn-bg/50 px-3 py-1 text-xs text-warn-foreground">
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
                  <Button variant="ghost" size="sm" onClick={() => { const n = !showDone; setShowDone(n); try { localStorage.setItem(planExpandKey(task.id), n ? "1" : "0"); } catch { /* ignore */ } }} className="justify-start px-2 font-normal text-muted-foreground" aria-expanded={showDone}>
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

      {returnNote && <Button variant="ghost" size="sm" onClick={() => setReturnNote("")} className="shrink-0 justify-start rounded-full bg-muted px-3 text-xs font-normal text-muted-foreground" title="点掉">{returnNote}</Button>}
      <span aria-live="polite" className="sr-only truncate">{`${projectName}：${task.status === "waiting" ? "等你确认" : finished ? "任务已结束" : approvalCount > 0 ? `有 ${approvalCount} 张待批准` : ""}`}</span>
      {task.warning && <p className="shrink-0 rounded-xl bg-warn-bg/40 px-4 py-3 text-xs leading-relaxed text-warn-foreground">{task.warning}</p>}

      {compact ? (
        <p className="truncate text-sm">
          {task.doing || "（未汇报）"}
          {task.plan.length > 0 && (
            <span className="ml-2 text-xs text-muted-foreground">{doneCount}/{task.plan.length} 步</span>
          )}
        </p>
      ) : (
        <div className="relative min-h-0 flex-1">
          <div ref={streamRef} data-mb-stream-scroll="" onScroll={onStreamScroll}
            className="h-full overflow-y-auto pr-1">
          <div className="flex flex-col gap-3 px-1 pt-2">
            {task.instruction && (
              <div className="ml-auto w-fit max-w-3/4 rounded-xl mb-user-bubble px-4 py-3 text-sm leading-relaxed sm:max-w-md">
                {task.instruction}
              </div>
            )}
            {stream.length === 0 && (
              <AssistantBubble>{task.doing || "等待第一次汇报…"}<Changes task={task} /></AssistantBubble>
            )}
            {stream.map((item, idx) => {
              switch (item.kind) {
                case "narration": {
                  const detail = item.detail && item.detail !== item.text && item.detail !== "task started" && !item.text.includes(item.detail)
                    ? item.detail
                    : "";
                  return (
                    <AssistantBubble key={item.key} wide={item.groups.length > 0 || idx === changesHost} className={enterCls(item.key)}>
                      {item.text && <span>{item.text}{detail && <span className="text-muted-foreground"> {detail}</span>}</span>}
                      {item.groups.map((g, i) => (
                        <GroupLine key={i} category={g.category} events={g.events} now={now} bare={!item.text && i === 0} />
                      ))}
                      {idx === changesHost && <Changes task={task} />}
                    </AssistantBubble>
                  );
                }
                case "finish":
                  return <FinishLine key={item.key} e={item.e} groups={item.groups} now={now} className={enterCls(item.key, true)}>{idx === changesHost && <Changes task={task} />}</FinishLine>;
                case "system":
                  return (
                    <p key={item.key} className={cn("px-1 text-xs leading-relaxed text-muted-foreground", enterCls(item.key))}>
                      · {item.text}{item.count > 1 ? `（共 ${item.count} 次，已合并）` : ""}
                    </p>
                  );
                case "directive":
                  return (
                    <div key={item.key} className={cn("ml-auto w-fit max-w-3/4 rounded-xl mb-user-bubble px-4 py-3 text-sm leading-relaxed sm:max-w-md", enterCls(item.key))}>
                      {item.text}
                    </div>
                  );
                case "auto-continue":
                  // In-stream at its effective-time position
                  // (buildStream sorts by at), not pinned on top.
                  return (
                    <p key={item.key} className={cn("rounded-xl bg-ok-bg px-4 py-3 text-xs text-ok-foreground", enterCls(item.key))}>{item.text}</p>
                  );
                case "blocked":
                  return (
                    <p key={item.key} className={cn("max-w-prose rounded-xl bg-bad-bg/50 px-4 py-3 text-sm leading-relaxed", enterCls(item.key))}>
                      {blockedText(item.e)}{item.count > 1 ? `（重复 ${item.count} 次，已合并）` : ""}
                    </p>
                  );
              }
            })}
            {changesHost === -1 && stream.length > 0 && (
              <AssistantBubble wide><Changes task={task} /></AssistantBubble>
            )}
          </div>

          {/* Spacer so the last stream items can scroll clear of
              the floating pill and the jump button instead of
              hiding behind them: spacer > bottom stack height
              (jump pill + approval + capsule + gaps) + breathing
              room, asserted in geometry. Exactly-112 left the
              last line touching the buttons (user screenshot). */}
          <div data-mb-stream-spacer="" className={approvalSlot > 0 ? "h-[36rem]" : "h-40"} />
          </div>
          {/* Jump-to-bottom lives OUTSIDE the scroll flow: as a
              sticky float inside the stream it rode on top of
              the last lines of text. Absolute over the stream's
              bottom right, above the pill; the spacer above
              guarantees the stream end can scroll clear of it. */}
          {/* Bottom stack, Muse form (2026-12-14 user final):
              approval card directly above the composer capsule,
              never pinned at the top of the stream. Jump button
              rides on top of the stack so it can never cover the
              approval card or the capsule, whatever their height.
              Capsule stays resident on finished tasks as follow-up
              input (Muse form; layout must not jump). */}
          <div
            data-mb-control-pill="visible"
            className="pointer-events-none absolute right-0 bottom-0 left-0 z-20 flex flex-col gap-2 px-1"
          >
            {showJump && (
              <div className="flex justify-center">
                <JumpToBottomButton unseen={unseen} onClick={jumpBottom} />
              </div>
            )}
                        <ApprovalsPanel taskId={task.id} onCountChange={setApprovalSlot} onApprovalCountChange={setApprovalCount} />
            {!finished && <p className={cn("pointer-events-none truncate px-2 text-xs", silence === "normal" ? "text-muted-foreground" : "text-warn-foreground")} title={task.doing || lastAction}>正在：{task.doing || lastAction} · 已处理 {elapsedWord}{silence !== "normal" ? ` · 已静默 ${silentWord(silentSec)}` : ""}</p>}
            <ControlBar task={task} onSent={jumpBottom} />
          </div>
        </div>
      )}
    </section>
  );
}
