import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import {
  MODE_LABEL,
  TIER_LABEL,
  TOOL_LABEL,
  formatBytes,
  formatRate,
  jobCommand,
  jobStatusLabel,
  timeAgo,
} from "./format";

describe("jobCommand", () => {
  it("prefers the full command string when present", () => {
    expect(
      jobCommand({ command: "git status --short", program: "git", args: ["status"] }),
    ).toBe("git status --short");
  });

  it("falls back to program + args", () => {
    expect(jobCommand({ command: "", program: "npm", args: ["run", "build"] })).toBe(
      "npm run build",
    );
  });

  it("handles a bare program with no args", () => {
    expect(jobCommand({ command: "", program: "ls", args: [] })).toBe("ls");
  });
});

describe("timeAgo", () => {
  const now = new Date("2026-12-13T12:00:00.000Z").getTime();
  const ago = (ms: number) => new Date(now - ms).toISOString();

  beforeEach(() => {
    vi.useFakeTimers();
    vi.setSystemTime(now);
  });

  afterEach(() => {
    vi.useRealTimers();
  });

  it.each([
    [0, "刚刚"],
    [9_000, "刚刚"],
    [30_000, "30 秒前"],
    [59_000, "59 秒前"],
    [60_000, "1 分钟前"],
    [5 * 60_000, "5 分钟前"],
    [60 * 60_000, "1 小时前"],
    [3 * 60 * 60_000, "3 小时前"],
    [24 * 60 * 60_000, "1 天前"],
    [49 * 60 * 60_000, "2 天前"],
  ])("%i ms ago -> %s", (ms, label) => {
    expect(timeAgo(ago(ms))).toBe(label);
  });

  it("clamps future timestamps to 刚刚", () => {
    expect(timeAgo(ago(-60_000))).toBe("刚刚");
  });
});

describe("jobStatusLabel", () => {
  it.each([
    ["running", "运行中"],
    ["done", "成功"],
    ["failed", "失败"],
    ["timeout", "超时"],
    ["cancelled", "已取消"],
    ["unknown", "被重启打断"],
  ])("%s -> %s", (status, label) => {
    expect(jobStatusLabel(status)).toBe(label);
  });

  it("passes unknown statuses through unchanged", () => {
    expect(jobStatusLabel("queued")).toBe("queued");
  });
});

describe("formatBytes", () => {
  it.each([
    [0, "0 B"],
    [-1, "0 B"],
    [Number.NaN, "0 B"],
    [Number.POSITIVE_INFINITY, "0 B"],
    [512, "512 B"],
    [1023, "1023 B"],
    [1024, "1 KB"],
    [1536, "1.5 KB"],
    [1024 * 1024, "1 MB"],
    [1.5 * 1024 * 1024, "1.5 MB"],
    [1024 * 1024 * 1024, "1 GB"],
    [2.25 * 1024 * 1024 * 1024, "2.25 GB"],
  ])("%s -> %s", (n, label) => {
    expect(formatBytes(n)).toBe(label);
  });
});

describe("formatRate", () => {
  it("converts bytes-per-minute to a per-second rate", () => {
    expect(formatRate(0)).toBe("0 B/s");
    expect(formatRate(60 * 1024)).toBe("1 KB/s");
    expect(formatRate(60 * 1024 * 1024)).toBe("1 MB/s");
  });
});

describe("label maps", () => {
  it("covers every tool, tier and mode with a non-empty label", () => {
    for (const map of [TOOL_LABEL, TIER_LABEL, MODE_LABEL]) {
      for (const label of Object.values(map)) {
        expect(label.length).toBeGreaterThan(0);
      }
    }
    expect(TOOL_LABEL.exec).toBe("跑命令");
    expect(TIER_LABEL.block).toBe("禁止");
    expect(MODE_LABEL.strict).toBe("严格");
  });
});
