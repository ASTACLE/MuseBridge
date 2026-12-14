import { render, screen } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import Dashboard from "./Dashboard";
import type { JobView } from "@/lib/api";

const job: JobView = {
  job_id: "job-1",
  token_id: "tok-1",
  mode: "standard",
  program: "npm",
  args: ["run", "build"],
  command: "npm run build",
  cwd: "D:\\Demo",
  root: "D:\\Demo",
  timeout_sec: 120,
  status: "unknown",
  created_at: new Date().toISOString(),
  output: "",
  launcher_error: false,
};

vi.mock("@/lib/api", () => ({
  getJson: vi.fn(async () => ({ auto_records: [] })),
  listTokens: vi.fn(async () => []),
  listJobs: vi.fn(async () => ({
    jobs: [job],
    version: 1,
    history_error: "audit log unreadable",
  })),
}));

describe("Dashboard 最近运行", () => {
  it("unknown 显示「被重启打断」，history_error 显示历史缺口提示", async () => {
    render(<Dashboard onNavigate={() => {}} />);
    expect(await screen.findByText("被重启打断")).toBeInTheDocument();
    const hint = await screen.findByText(/历史运行记录没读全/);
    expect(hint).toHaveTextContent("重启前的记录可能缺失");
    expect(hint).toHaveTextContent("audit log unreadable");
  });
});
