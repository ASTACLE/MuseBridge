import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it, vi } from "vitest";
import Logs from "./Logs";

function stubLogs(entries: unknown[]) {
  vi.stubGlobal("fetch", vi.fn(async () => ({
    ok: true,
    json: async () => ({ count: entries.length, entries }),
  })));
}

describe("Logs filter", () => {
  it("shows 全部操作 instead of raw all, Chinese results, date", async () => {
    stubLogs([
      { time: "2026-12-13T10:00:00+08:00", token_id: "tok1", op: "file_write", detail: "a.txt", result: "ok" },
      { time: "2026-12-12T09:00:00+08:00", token_id: "tok1", op: "tool_blocked", detail: "exec", result: "blocked" },
    ]);
    render(<Logs />);
    expect(await screen.findByText("a.txt")).toBeInTheDocument();
    // Regression: Base UI SelectValue rendered the raw value "all".
    expect(screen.getByText("全部操作")).toBeInTheDocument();
    expect(screen.queryByText("all")).not.toBeInTheDocument();
    expect(screen.getByText("成功")).toBeInTheDocument();
    expect(screen.getByText("已拦截")).toBeInTheDocument();
    expect(screen.queryByText("ok")).not.toBeInTheDocument();
  });

  it("search matches operation name", async () => {
    stubLogs([
      { time: "2026-12-13T10:00:00+08:00", token_id: "tok1", op: "file_write", detail: "a.txt", result: "ok" },
      { time: "2026-12-13T09:00:00+08:00", token_id: "tok1", op: "exec_submit", detail: "npm run build", result: "ok" },
    ]);
    render(<Logs />);
    expect(await screen.findByText("a.txt")).toBeInTheDocument();
    await userEvent.type(screen.getByLabelText("搜索日志"), "提交命令");
    expect(screen.queryByText("a.txt")).not.toBeInTheDocument();
    expect(screen.getByText("npm run build")).toBeInTheDocument();
  });

  it("filtered-empty state offers clearing the filter", async () => {
    stubLogs([
      { time: "2026-12-13T10:00:00+08:00", token_id: "tok1", op: "file_write", detail: "a.txt", result: "ok" },
    ]);
    render(<Logs />);
    expect(await screen.findByText("a.txt")).toBeInTheDocument();
    await userEvent.type(screen.getByLabelText("搜索日志"), "不存在的东西");
    expect(await screen.findByText(/被筛选挡住了/)).toBeInTheDocument();
    await userEvent.click(screen.getByRole("button", { name: "清除筛选，看全部" }));
    expect(await screen.findByText("a.txt")).toBeInTheDocument();
  });
});
