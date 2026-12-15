/* Interaction rationalization helpers (2026-12-15): pure,
 * testable decisions shared by task card / approvals / controls.
 * No reduced-motion item (user removed it). */
export type NotifyTier = "toast" | "card" | "banner";
/** 打扰分级：小事 toast、大事卡、持续问题横幅。 */
export function notifyTier(kind: "info" | "approval" | "persistent-error" | "waiting"): NotifyTier {
  if (kind === "approval" || kind === "waiting") return "card";
  if (kind === "persistent-error") return "banner";
  return "toast";
}
/** 审批合并：同 rule 同 task 的排队卡计数，授权范围按钮已有。 */
export function sameKindCount<T extends { decision: { rule?: string }; request: { task_id?: string } }>(
  list: T[], head: T,
): number {
  return list.filter((a) => a.decision.rule === head.decision.rule && a.request.task_id === head.request.task_id).length;
}
/** 回来摘要文案。 */
export function returnSummary(added: number, status: string, needUser: boolean): string {
  const need = needUser ? "需要你处理" : status === "running" ? "还在跑，不用你管" : status === "paused" ? "已暂停" : status === "waiting" ? "等你确认" : "已结束";
  return `你离开时新增 ${added} 条 · ${need}`;
}
/** 贴底判定。 */
export function nearBottom(scrollHeight: number, scrollTop: number, clientHeight: number): boolean {
  return scrollHeight - scrollTop - clientHeight < 80;
}
/** 步骤栏随滚动收起/带出：向内容下方滚动（scrollTop 增大）累计过阈值收起，
 * 向内容上方滚动累计过阈值带出；方向反转清零重计防抖，回到顶部立即带出。
 * 纯函数，调用方只把用户滚动喂进来（程序滚动须先过滤）。 */
export const PLAN_SCROLL_THRESHOLD = 96;
const PLAN_SCROLL_EVENT_CAP = 60; // 单事件贡献封顶：一格滚轮(~100px)不立刻翻栏
export function planScrollStep(
  acc: number, delta: number, scrollTop: number,
): { acc: number; action: "collapse" | "reveal" | null } {
  if (scrollTop <= 24 && delta <= 0) return { acc: 0, action: "reveal" };
  if (delta === 0) return { acc, action: null };
  const capped = Math.max(-PLAN_SCROLL_EVENT_CAP, Math.min(PLAN_SCROLL_EVENT_CAP, delta));
  const next = acc !== 0 && Math.sign(acc) !== Math.sign(capped) ? capped : acc + capped;
  if (next >= PLAN_SCROLL_THRESHOLD) return { acc: 0, action: "collapse" };
  if (next <= -PLAN_SCROLL_THRESHOLD) return { acc: 0, action: "reveal" };
  return { acc: next, action: null };
}
export const draftKey = (taskId: string) => `mb-draft-${taskId}`;
export const scrollKey = (taskId: string) => `mb-scroll-${taskId}`;
export const planExpandKey = (taskId: string) => `mb-plan-expand-${taskId}`;
