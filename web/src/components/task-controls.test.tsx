import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it, vi } from "vitest";
import { ControlBar } from "./task-controls";
import { ConfirmProvider } from "./confirm-dialog";
import type { TaskInfo } from "@/lib/api";

const controlTask = vi.fn().mockResolvedValue({});
vi.mock("@/lib/api", async (orig) => {
  const actual = await orig<typeof import("@/lib/api")>();
  return { ...actual, controlTask: (...a: unknown[]) => controlTask(...a) };
});

const task = {
  id: "t-1", token_id: "tok", project: "p", workspace: "w", plan: [],
  current_step: 0, doing: "", purpose: "", status: "running",
  started_at: new Date(Date.now() - 12 * 60000).toISOString(),
  last_report_at: new Date().toISOString(),
  last_activity_at: new Date().toISOString(),
} as TaskInfo;

function renderBar(collapsed: boolean, onExpand = vi.fn()) {
  return render(
    <ConfirmProvider>
      <ControlBar task={task} collapsed={collapsed} areaW={390} onExpand={onExpand} />
    </ConfirmProvider>,
  );
}

describe("capsule B （批5)", () => {
  it("icon-only: dot+clock, bare pause, solid stop, three-dot anchor, no text buttons", () => {
    renderBar(false);
    expect(screen.getByRole("button", { name: "暂停" })).toBeInTheDocument();
    const stop = screen.getByRole("button", { name: "停止" });
    expect(stop.className).toContain("bg-primary");
    expect(stop.className).toContain("rounded-full");
    expect(screen.getByRole("button", { name: "自动审批和工作区" })).toBeInTheDocument();
    expect(screen.queryByText("暂停")).not.toBeInTheDocument();
    expect(screen.queryByText("停止")).not.toBeInTheDocument();
    expect(screen.queryByText(/运行中/)).not.toBeInTheDocument();
  });
  it("correction: inline field, send appears with text, sends directive, shrinks back", async () => {
    renderBar(false);
    const input = screen.getByLabelText("纠偏指令");
    expect(screen.queryByRole("button", { name: "发送纠偏" })).not.toBeInTheDocument();
    await userEvent.type(input, "先停下改方向");
    await userEvent.click(screen.getByRole("button", { name: "发送纠偏" }));
    expect(controlTask).toHaveBeenCalledWith("t-1", "directive", "先停下改方向");
    expect(await screen.findByText(/纠偏已排队/)).toBeInTheDocument();
    expect(input).toHaveValue("");
    expect(screen.queryByRole("button", { name: "发送纠偏" })).not.toBeInTheDocument();
  });
  it("folded anchor tap expands; expanded anchor tap opens menu", async () => {
    const onExpand = vi.fn();
    const { rerender } = renderBar(true, onExpand);
    await userEvent.click(screen.getByRole("button", { name: "展开控制胶囊" }));
    expect(onExpand).toHaveBeenCalledTimes(1);
    rerender(
      <ConfirmProvider>
        <ControlBar task={task} collapsed={false} areaW={390} onExpand={onExpand} />
      </ConfirmProvider>,
    );
    await userEvent.click(screen.getByRole("button", { name: "自动审批和工作区" }));
    expect(await screen.findByText(/自动审批：/)).toBeInTheDocument();
    expect(screen.getByText(/工作区：/)).toBeInTheDocument();
  });
});
