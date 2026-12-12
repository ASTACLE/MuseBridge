import { describe, expect, it } from "vitest";
import { blockedText, buildStream, groupLabel } from "./task-stream";
import type { ActivityEvent } from "@/lib/api";

const ev = (partial: Partial<ActivityEvent>): ActivityEvent => ({
  id: 1, at: "2026-12-13T03:00:00Z", token_id: "tok", tool: "read",
  target: "a.txt", duration_ms: 0, status: "ok", task_id: "t-1",
  ...partial,
});

describe("feedback stream content", () => {
  it("groups consecutive tool calls and keeps narration separate", () => {
    const items = buildStream([
      ev({ id: 1, tool: "report", target: "我正在检查现状，因为要先摸清问题", category: "report" }),
      ev({ id: 2, category: "read", target: "internal/gateway/router.go" }),
      ev({ id: 3, category: "read", target: "internal/activity/task.go" }),
      ev({ id: 4, tool: "finish", category: "finish", target: "做完了", summary: { conclusion: "已完成", evidence: ["测试全过"], files: ["a.go"] } }),
    ]);
    expect(items.map((i) => i.kind)).toEqual(["narration", "group", "finish"]);
  });

  it("group summary names verb and objects, with relative paths", () => {
    const label = groupLabel("write", [
      ev({ category: "write", tool: "write", target: "internal/gateway/router.go" }),
      ev({ id: 2, category: "write", tool: "write", target: "web/src/pages/Tasks.tsx" }),
    ]);
    expect(label).toContain("已编辑 2 个文件");
    expect(label).toContain("internal/gateway/router.go");
  });

  it("blocked line uses structured reason and next step, small inline", () => {
    const text = blockedText(ev({
      tool: "write", status: "blocked", category: "blocked",
      reason_code: "plan_stale", next_step: "先更新计划清单再重试",
    }));
    expect(text).toContain("计划太久没更新");
    expect(text).toContain("下一步：先更新计划清单再重试");
  });

  it("merges repeated identical blocked lines", () => {
    const blocked = ev({ tool: "exec", status: "blocked", category: "blocked", reason_code: "no_task" });
    const items = buildStream([blocked, { ...blocked, id: 2 }]);
    expect(items).toHaveLength(1);
    expect(items[0].kind === "blocked" && items[0].count).toBe(2);
  });
});
