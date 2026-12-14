import { act, fireEvent, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { ControlBar } from "./task-controls";
import { ConfirmProvider } from "./confirm-dialog";
import type { TaskInfo } from "@/lib/api";

const api = vi.hoisted(() => ({
  controlTask: vi.fn(() => Promise.resolve()),
}));
vi.mock("@/lib/api", () => ({
  controlTask: api.controlTask,
  getJson: () => Promise.resolve({}),
  postJson: () => Promise.resolve({}),
  getTaskChanges: () => Promise.resolve({}),
  retryCheckpoint: () => Promise.resolve(),
  undoTask: () => Promise.resolve(),
}));

const task = {
  id: "t-1", token_id: "tok", project: "p", workspace: "w", plan: [],
  current_step: 0, doing: "", purpose: "", status: "running",
  started_at: new Date(Date.now() - 12 * 60000).toISOString(),
  last_report_at: new Date().toISOString(),
  last_activity_at: new Date().toISOString(),
} as TaskInfo;

function renderBar() {
  return render(
    <ConfirmProvider>
      <ControlBar task={task} />
    </ConfirmProvider>,
  );
}

describe("发送钮键盘可达（P0：只有 pointer 事件时键盘激活是死按钮）", () => {
  beforeEach(() => { api.controlTask.mockClear(); });

  it("Tab 能聚焦发送钮，Enter 排队发送，Space 同样可达", async () => {
    renderBar();
    await userEvent.type(screen.getByLabelText("纠偏输入"), "先停一下");
    await userEvent.tab();
    const send = screen.getByRole("button", { name: /发送纠偏/ });
    expect(send).toHaveFocus();
    expect(send.className).not.toContain("outline-none");
    await userEvent.keyboard("{Enter}");
    expect(api.controlTask).toHaveBeenCalledTimes(1);
    expect(api.controlTask).toHaveBeenCalledWith("t-1", "directive", "先停一下");

    await userEvent.type(screen.getByLabelText("纠偏输入"), "再想想");
    screen.getByRole("button", { name: /发送纠偏/ }).focus();
    await userEvent.keyboard(" ");
    expect(api.controlTask).toHaveBeenCalledTimes(2);
    expect(api.controlTask).toHaveBeenLastCalledWith("t-1", "directive", "再想想");
  });

  it("Shift+Enter 是长按的键盘等价：立即纠偏", async () => {
    renderBar();
    await userEvent.type(screen.getByLabelText("纠偏输入"), "马上停");
    screen.getByRole("button", { name: /发送纠偏/ }).focus();
    await userEvent.keyboard("{Shift>}{Enter}{/Shift}");
    expect(api.controlTask).toHaveBeenCalledTimes(1);
    expect(api.controlTask).toHaveBeenCalledWith("t-1", "directive-immediate", "马上停");
  });

  it("指针点击只发一次（pointerup 与随后的 click 不双发）", async () => {
    renderBar();
    await userEvent.type(screen.getByLabelText("纠偏输入"), "点一下");
    await userEvent.click(screen.getByRole("button", { name: /发送纠偏/ }));
    expect(api.controlTask).toHaveBeenCalledTimes(1);
    expect(api.controlTask).toHaveBeenCalledWith("t-1", "directive", "点一下");
  });

  it("长按立即发送，松手后的 click 不再补发排队版", async () => {
    renderBar();
    await userEvent.type(screen.getByLabelText("纠偏输入"), "长按停");
    const send = screen.getByRole("button", { name: /发送纠偏/ });
    vi.useFakeTimers();
    try {
      fireEvent.pointerDown(send);
      await act(async () => { vi.advanceTimersByTime(550); });
      expect(api.controlTask).toHaveBeenCalledTimes(1);
      expect(api.controlTask).toHaveBeenCalledWith("t-1", "directive-immediate", "长按停");
      fireEvent.pointerUp(send);
      fireEvent.click(send);
      await act(async () => {});
      expect(api.controlTask).toHaveBeenCalledTimes(1);
    } finally {
      vi.useRealTimers();
    }
  });
});

describe("胶囊 Muse 形态（2026-12-14 定版）", () => {
  it("时长+纠偏框+停止实心+暂停描边+审批档位+工作区，无三点", () => {
    renderBar();
    expect(screen.getByLabelText("纠偏输入")).toBeInTheDocument();
    const stop = screen.getByRole("button", { name: "停止" });
    expect(stop.className).toContain("bg-primary");
    expect(screen.getByRole("button", { name: "暂停" }).className).toContain("border");
    expect(screen.getByRole("button", { name: "审批档位和工作区" })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "工作区" })).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /控制胶囊/ })).not.toBeInTheDocument();
  });

  it("打字时停止暂停自动工作区消失，发送出现；清空恢复", async () => {
    renderBar();
    await userEvent.type(screen.getByLabelText("纠偏输入"), "先停一下");
    expect(screen.getByRole("button", { name: /发送纠偏/ })).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "停止" })).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "暂停" })).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "工作区" })).not.toBeInTheDocument();
    await userEvent.clear(screen.getByLabelText("纠偏输入"));
    expect(screen.getByRole("button", { name: "停止" })).toBeInTheDocument();
  });

  it("无居中裸箭头，胶囊常驻（Muse 手机端同位置无此件）", () => {
    const { container } = renderBar();
    expect(container.querySelector("[data-mb-capsule-toggle]")).toBeNull();
    expect(screen.getByLabelText("纠偏输入")).toBeInTheDocument();
  });
});
