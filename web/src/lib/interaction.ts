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
export const draftKey = (taskId: string) => `mb-draft-${taskId}`;
export const scrollKey = (taskId: string) => `mb-scroll-${taskId}`;
export const planExpandKey = (taskId: string) => `mb-plan-expand-${taskId}`;
