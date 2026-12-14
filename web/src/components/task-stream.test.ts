import { describe, expect, it } from "vitest";
import { blockedText, buildStream, checkpointNoteOnce, finishSummary, groupLabel } from "./task-stream";
import type { ActivityEvent } from "@/lib/api";

const ev = (partial: Partial<ActivityEvent>): ActivityEvent => ({
  id: 1, at: "2026-12-13T03:00:00Z", token_id: "tok", tool: "read",
  target: "a.txt", duration_ms: 0, status: "ok", task_id: "t-1",
  ...partial,
});

describe("feedback stream content", () => {
  it("tool calls fold inside the assistant bubble, never bare rows", () => {
    const items = buildStream([
      ev({ id: 1, tool: "report", target: "我正在检查现状，因为要先摸清问题", category: "report" }),
      ev({ id: 2, category: "read", target: "internal/gateway/router.go" }),
      ev({ id: 3, category: "read", target: "internal/activity/task.go" }),
      ev({ id: 4, tool: "finish", category: "finish", target: "做完了", summary: { conclusion: "已完成", evidence: ["测试全过"], files: ["a.go"] } }),
    ]);
    expect(items.map((i) => i.kind)).toEqual(["narration", "finish"]);
    expect(items[0].kind === "narration" && items[0].groups[0].events).toHaveLength(2);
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
    expect(items.map((i) => i.kind)).toEqual(["narration", "narration"]);
    expect(items[0].kind === "narration" && items[0].groups[0].events).toHaveLength(3);
    expect(items[1].kind === "narration" && items[1].groups[0].events).toHaveLength(1);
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

describe("action categories and finish summary (质感整改）", () => {
  it("reported actions count by real verb category, never N个动作", () => {
    const label = groupLabel("mixed", [
      ev({ category: "action", tool: "action", target: "已修改 web/src/components/task-stream.tsx：聚合小结" }),
      ev({ id: 2, category: "action", tool: "action", target: "已读取 DESIGN.md：对照定版" }),
      ev({ id: 3, category: "action", tool: "action", target: "已运行 npm test：全过" }),
      ev({ id: 4, category: "action", tool: "action", target: "已验证 窄宽截图：与参考一致" }),
      ev({ id: 5, category: "action", tool: "action", target: "已部署 MuseBridge v0.4.82：健康检查通过" }),
    ]);
    expect(label).toBe("已运行 1 条命令 · 已改 1 个文件 · 已探索 1 个文件 · 已验证 1 项 · 已部署");
    expect(label).not.toContain("动作");
  });

  it("unknown action verb keeps its own word with count", () => {
    const label = groupLabel("mixed", [
      ev({ category: "action", tool: "action", target: "已唤醒 电脑上的 MuseBridge" }),
    ]);
    expect(label).toBe("已唤醒 1 次");
  });

  it("finish folds evidence into one summary line, detail kept", () => {
    const sum = finishSummary(ev({
      tool: "finish", category: "finish", target: "做完了",
      summary: {
        conclusion: "反馈流质感整改完成",
        evidence: ["103 个测试全过", "已部署 v0.4.82，健康检查通过，哈希 abc123"],
        files: ["a.tsx", "b.tsx"],
      },
    }));
    expect(sum.line).toBe("验证通过 · 103 个测试 · 已部署 · 改动 2 个文件");
    expect(sum.line).not.toContain("abc123");
    expect(sum.details.join(" ")).toContain("abc123");
  });

  it("finish does not restate the preceding narration", () => {
    const items = buildStream([
      ev({ id: 1, tool: "report", category: "report", target: "我已经把反馈流质感整改做完并部署好了，现在向你汇报结论" }),
      ev({ id: 2, category: "action", tool: "action", target: "已部署 MuseBridge v0.4.82：健康检查通过" }),
      ev({ id: 3, tool: "finish", category: "finish", target: "我已经把反馈流质感整改做完并部署好了，现在向你汇报结论", summary: { conclusion: "反馈流质感整改完成", evidence: ["测试全过"], files: [] } }),
    ]);
    expect(items.map((i) => i.kind)).toEqual(["finish"]);
    expect(items[0].kind === "finish" && items[0].groups[0].events).toHaveLength(1);
  });

  it("different narration before finish is kept", () => {
    const items = buildStream([
      ev({ id: 1, tool: "report", category: "report", target: "我正在跑几何测试，因为要验证窄框不破版" }),
      ev({ id: 2, tool: "finish", category: "finish", target: "全部做完了", summary: { conclusion: "反馈流质感整改完成", evidence: [], files: [] } }),
    ]);
    expect(items.map((i) => i.kind)).toEqual(["narration", "finish"]);
  });
});

describe("checkpoint note dedupe", () => {
  it("reports the same failure reason in full once, then short", () => {
    const note = "查找的目录「Muse/x」不存在或读不了，没法留存档点，改动不可撤销";
    expect(checkpointNoteOnce(note, "t-a")).toBe(note);
    // Same card re-rendering keeps the full reason (no flash).
    expect(checkpointNoteOnce(note, "t-a")).toBe(note);
    expect(checkpointNoteOnce(note, "t-b")).toBe("未留存档点，改动不可撤销。");
    expect(checkpointNoteOnce("另一个原因", "t-b")).toBe("另一个原因");
  });
});

describe("auto-continue note position (2026-12-15)", () => {
  it("sits in-stream at its effective time, not pinned on top", () => {
    // Recorded late by the backend sweep (largest id) but
    // stamped with the countdown expiry: it must sort between
    // the wait and the work that followed, by at, not by id.
    const items = buildStream([
      ev({ id: 1, tool: "report", category: "report", at: "2026-12-15T00:00:00Z", target: "被安全检查拦住，等确认" }),
      ev({ id: 2, tool: "report", category: "report", at: "2026-12-15T00:01:00Z", target: "倒计时后继续干活" }),
      ev({ id: 3, tool: "auto-continue", category: "auto-continue", source: "system", at: "2026-12-15T00:00:05Z", target: "已自动继续（已授权项目自动继续）：被安全检查拦住" }),
    ]);
    expect(items.map((i) => i.kind)).toEqual(["narration", "auto-continue", "narration"]);
    expect(items[1].kind === "auto-continue" && items[1].text).toContain("已自动继续");
  });

  it("each release keeps its own place; history (finished) stream unchanged", () => {
    const items = buildStream([
      ev({ id: 1, tool: "auto-continue", category: "auto-continue", source: "system", at: "2026-12-15T00:00:05Z", target: "已自动继续：第一次" }),
      ev({ id: 2, tool: "report", category: "report", at: "2026-12-15T00:02:00Z", target: "继续干活" }),
      ev({ id: 3, tool: "auto-continue", category: "auto-continue", source: "system", at: "2026-12-15T00:03:05Z", target: "已自动继续：第二次" }),
      ev({ id: 4, tool: "finish", category: "finish", at: "2026-12-15T00:04:00Z", target: "做完了", summary: { conclusion: "已完成", evidence: [], files: [] } }),
    ]);
    expect(items.map((i) => i.kind)).toEqual(["auto-continue", "narration", "auto-continue", "finish"]);
  });
});
