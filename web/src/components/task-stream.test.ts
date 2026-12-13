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

  it("group summary is counts only, never raw command or paths", () => {
    const label = groupLabel("mixed", [
      ev({ category: "command", tool: "exec", target: "npm run build -- --secret-flag" }),
      ev({ id: 2, category: "write", tool: "write", target: "web/src/pages/Tasks.tsx", lines_added: 3, lines_removed: 1 }),
      ev({ id: 3, category: "read", target: "DESIGN.md" }),
    ]);
    expect(label).toBe("已运行 1 条命令 · 已改 1 个文件 · 已探索 1 个文件");
    expect(label).not.toContain("npm");
    expect(label).not.toContain("Tasks.tsx");
  });

  it("summary dedupes files and reports running/failed honestly", () => {
    const label = groupLabel("mixed", [
      ev({ category: "write", tool: "write", target: "a.ts" }),
      ev({ id: 2, category: "write", tool: "write", target: "a.ts" }),
      ev({ id: 3, category: "command", tool: "exec", target: "npm test", status: "running" }),
      ev({ id: 4, category: "command", tool: "exec", target: "npm run build" }),
      ev({ id: 5, category: "read", target: "b.ts", status: "error" }),
    ]);
    expect(label).toBe("正在运行 1 条命令 · 已运行 1 条命令 · 已改 1 个文件 · 已探索 1 个文件 · 1 个失败");
  });

  it("user directive quoting stall phrasing is never swallowed", () => {
    const items = buildStream([
      ev({ id: 1, tool: "directive", category: "directive", source: "user", target: "已向 Muse 反馈这句别再刷屏了" }),
    ]);
    expect(items.map((i) => i.kind)).toEqual(["directive"]);
  });

  it("consecutive tool activity across categories folds into one group", () => {
    const items = buildStream([
      ev({ id: 1, category: "read", target: "a.ts" }),
      ev({ id: 2, category: "write", tool: "write", target: "b.ts" }),
      ev({ id: 3, category: "command", tool: "exec", target: "npm test" }),
      ev({ id: 4, tool: "report", category: "report", target: "跑完了，继续下一步因为要验证" }),
      ev({ id: 5, category: "read", target: "c.ts" }),
    ]);
    expect(items.map((i) => i.kind)).toEqual(["group", "narration", "group"]);
    expect(items[0].kind === "group" && items[0].events).toHaveLength(3);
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

describe("system vs user directive separation", () => {
  it("stall feedback stays out of the stream, banner counter only", () => {
    const items = buildStream([
      ev({ id: 1, tool: "directive", category: "directive", source: "stall-feedback", target: "系统已向 Muse 反馈：超过 3 分钟没动静" }),
      ev({ id: 2, tool: "directive", category: "directive", source: "stall-feedback", target: "系统已向 Muse 反馈：超过 3 分钟没动静" }),
      ev({ id: 3, tool: "directive", category: "directive", source: "user", target: "先做前端，别碰后端" }),
    ]);
    // Stall feedback never enters the stream at all: it lives
    // only in the banner counter.
    expect(items.map((i) => i.kind)).toEqual(["directive"]);
  });

  it("legacy auto yellow cards fold by phrasing; real corrections stay", () => {
    const items = buildStream([
      ev({ id: 1, tool: "directive", category: "directive", target: "已向 Muse 反馈 1 次：任务超过 1 分钟没动静" }),
      ev({ id: 2, tool: "directive", category: "directive", target: "已向 Muse 反馈 2 次：任务超过 1 分钟没动静" }),
      ev({ id: 3, tool: "directive", category: "directive", target: "你暂停了这个任务" }),
      ev({ id: 4, tool: "directive", category: "directive", target: "胶囊位置不对，改回右下角" }),
    ]);
    expect(items.map((i) => i.kind)).toEqual(["system", "directive"]);
    expect(items[0].kind === "system" && items[0].count).toBe(1);
  });

  it("repeated narration updates in place instead of stacking", () => {
    const items = buildStream([
      ev({ id: 1, tool: "report", category: "report", target: "正在跑几何测试，因为要验证窄框" }),
      ev({ id: 2, tool: "report", category: "report", target: "正在跑几何测试，因为要验证窄框" }),
    ]);
    expect(items).toHaveLength(1);
  });
});
