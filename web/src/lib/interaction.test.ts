import { describe, expect, it } from "vitest";
import { nearBottom, notifyTier, planScrollStep, returnSummary, sameKindCount } from "./interaction";
describe("interaction", () => {
  it("tiers", () => {
    expect(notifyTier("info")).toBe("toast");
    expect(notifyTier("approval")).toBe("card");
    expect(notifyTier("persistent-error")).toBe("banner");
  });
  it("same kind", () => {
    const a = { decision: { rule: "ask.delete" }, request: { task_id: "t1" } };
    expect(sameKindCount([a, a, { decision: { rule: "x" }, request: { task_id: "t1" } }], a)).toBe(2);
  });
  it("summary and bottom", () => {
    expect(returnSummary(3, "running", false)).toContain("新增 3 条");
    expect(nearBottom(1000, 850, 100)).toBe(true);
    expect(nearBottom(1000, 0, 100)).toBe(false);
  });
  it("plan bar scroll collapse/reveal with debounce", () => {
    // 小幅下滑不触发，累计过阈值才收起
    let s = planScrollStep(0, 50, 300);
    expect(s.action).toBeNull();
    s = planScrollStep(s.acc, 50, 350);
    expect(s.action).toBe("collapse");
    expect(s.acc).toBe(0);
    // 方向反转清零重计：来回小抖动永不触发
    s = planScrollStep(40, -20, 300);
    expect(s).toEqual({ acc: -20, action: null });
    s = planScrollStep(s.acc, 20, 320);
    expect(s.action).toBeNull();
    // 上划累计过阈值带出
    s = planScrollStep(-60, -60, 200);
    expect(s.action).toBe("reveal");
    // 单格滚轮大 delta 封顶，不立刻翻栏
    expect(planScrollStep(0, 120, 300).action).toBeNull();
    // 回到顶部立即带出
    expect(planScrollStep(50, -5, 10).action).toBe("reveal");
    expect(planScrollStep(0, 5, 10).action).toBeNull();
  });
});
