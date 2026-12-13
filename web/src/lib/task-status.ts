import type { TaskInfo } from "./api";

/* Shared task-status mapping (批3, 批5 pulse only when truly
 * running — waiting/paused are stopped states, pulsing lied): Tasks balls, task card header
 * and control pill used to each carry their own dot/label table
 * and drifted. One source here; components only render. */
export const TASK_STATUS_LABEL: Record<TaskInfo["status"], string> = {
  running: "进行中",
  paused: "已暂停",
  done: "已完成",
  stopped: "已停止",
  stalled: "已停滞",
  closeable: "可关闭",
  waiting: "等你确认",
};

export const TASK_STATUS_DOT: Record<TaskInfo["status"], string> = {
  running: "bg-ok animate-pulse",
  paused: "bg-warn",
  done: "bg-ok",
  stopped: "bg-muted-foreground/50",
  stalled: "bg-warn",
  closeable: "bg-muted-foreground/50",
  waiting: "bg-warn",
};

/* Silence three-state (user定版 2026-12-13), mirrors backend
 * StallHintAfter/StallFeedbackAfter: <60s normal, 60-180s weak
 * yellow hint only, >=180s formal feedback with counter.
 * lastSeen = max(gateway activity, local-work heartbeat). */
export type SilenceState = "normal" | "hint" | "feedback";

export function lastSeenMs(task: TaskInfo): number {
  const act = new Date(task.last_activity_at).getTime();
  const hb = task.last_heartbeat_at ? new Date(task.last_heartbeat_at).getTime() : 0;
  return Math.max(act, hb);
}

export function silenceState(task: TaskInfo, nowMs: number): { state: SilenceState; silentSec: number } {
  const silentSec = Math.max(0, Math.floor((nowMs - lastSeenMs(task)) / 1000));
  if (task.status !== "running") return { state: "normal", silentSec };
  if (silentSec >= 180) return { state: "feedback", silentSec };
  if (silentSec >= 60) return { state: "hint", silentSec };
  return { state: "normal", silentSec };
}

export function silentWord(sec: number): string {
  if (sec < 60) return `${sec} 秒`;
  return `${Math.floor(sec / 60)} 分 ${sec % 60} 秒`;
}

/* Last action shown in the silence banner: whichever is NEWER —
 * the local-work heartbeat detail or the last report's doing.
 * Preferring heartbeat unconditionally showed a stale local edit
 * as the "last action" long after a fresher report (review). */
export function lastActionText(task: TaskInfo): string {
  const hbAt = task.last_heartbeat_at ? new Date(task.last_heartbeat_at).getTime() : 0;
  const reportAt = new Date(task.last_report_at).getTime() || 0;
  if (task.heartbeat_detail && hbAt >= reportAt) return task.heartbeat_detail;
  return task.doing || task.heartbeat_detail || "（还没汇报）";
}

/* Feedback counter wording: at 0 the first feedback is queued /
 * about to be delivered — "已反馈 0 次" reads as already sent
 * zero times, which is nonsense (review). Only claim a count
 * once at least one feedback really went out. */
export function stallFeedbackText(count: number | undefined): string {
  const n = count ?? 0;
  return n > 0 ? `已向 Muse 反馈 ${n} 次` : "正在向 Muse 反馈";
}
