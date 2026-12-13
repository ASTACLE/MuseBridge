import { describe, expect, it } from "vitest";
import { silenceState, TASK_STATUS_DOT, TASK_STATUS_LABEL } from "./task-status";
import type { TaskInfo } from "./api";

const base = {
  id: "t-1", token_id: "tok", project: "p", workspace: "w", plan: [],
  current_step: 0, doing: "", purpose: "", status: "running",
  started_at: "2026-12-13T10:00:00Z", last_report_at: "2026-12-13T10:00:00Z",
  last_activity_at: "2026-12-13T10:00:00Z",
} as TaskInfo;
const at = (sec: number) => Date.parse("2026-12-13T10:00:00Z") + sec * 1000;

describe("silence three-state", () => {
  it("under 60s normal, 60-180 hint, over 180 feedback", () => {
    expect(silenceState(base, at(59)).state).toBe("normal");
    expect(silenceState(base, at(60)).state).toBe("hint");
    expect(silenceState(base, at(179)).state).toBe("hint");
    expect(silenceState(base, at(180)).state).toBe("feedback");
  });
  it("local heartbeat counts as life", () => {
    const t = { ...base, last_heartbeat_at: "2026-12-13T10:04:30Z" };
    expect(silenceState(t, at(300)).state).toBe("normal");
  });
  it("waiting/paused never silent", () => {
    expect(silenceState({ ...base, status: "waiting" }, at(3600)).state).toBe("normal");
    expect(silenceState({ ...base, status: "paused" }, at(3600)).state).toBe("normal");
  });
});

describe("vocabulary + pulse （批5)", () => {
  it("one label per status, no synonyms", () => {
    expect(TASK_STATUS_LABEL.running).toBe("进行中");
    expect(TASK_STATUS_LABEL.waiting).toBe("等你确认");
    expect(Object.values(TASK_STATUS_LABEL)).not.toContain("运行中");
    expect(Object.values(TASK_STATUS_LABEL)).not.toContain("正在处理");
  });
  it("pulse only when truly running", () => {
    expect(TASK_STATUS_DOT.running).toContain("animate-pulse");
    for (const st of ["waiting", "paused", "done", "stopped", "stalled", "closeable"] as const)
      expect(TASK_STATUS_DOT[st]).not.toContain("animate-pulse");
  });
});
