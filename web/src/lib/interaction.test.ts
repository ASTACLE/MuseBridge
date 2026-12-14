import { describe, expect, it } from "vitest";
import { nearBottom, notifyTier, returnSummary, sameKindCount } from "./interaction";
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
});
