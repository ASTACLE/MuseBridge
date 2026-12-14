import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it } from "vitest";
import { ControlBar } from "./task-controls";
import { ConfirmProvider } from "./confirm-dialog";
import type { TaskInfo } from "@/lib/api";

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

describe("胶囊 Muse 形态（2026-12-14 定版）", () => {
  it("时长+纠偏框+停止实心+暂停描边+审批档位+工作区，无三点", () => {
    renderBar();
    expect(screen.getByLabelText("纠偏输入")).toBeInTheDocument();
    const stop = screen.getByRole("button", { name: "停止" });
    expect(stop.className).toContain("bg-primary");
    expect(screen.getByRole("button", { name: "暂停" }).className).toContain("border");
    expect(screen.getByRole("button", { name: "审批档位和工作区" })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "工作区" })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "收起控制胶囊" })).toBeInTheDocument();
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

  it("下拉按钮收起展开胶囊", async () => {
    renderBar();
    await userEvent.click(screen.getByRole("button", { name: "收起控制胶囊" }));
    expect(screen.queryByLabelText("纠偏输入")).not.toBeInTheDocument();
    await userEvent.click(screen.getByRole("button", { name: "展开控制胶囊" }));
    expect(screen.getByLabelText("纠偏输入")).toBeInTheDocument();
  });
});
