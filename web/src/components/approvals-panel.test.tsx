import { act, fireEvent, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { ApprovalsPanel, approvalTitle, type Approval } from "./approvals-panel";

const approval: Approval = {
  id: "appr_1",
  full_text: "curl.exe -I https://example.com",
  status: "pending",
  expires_at: new Date(Date.now() + 9 * 60000).toISOString(),
  request: { tool: "exec", dir: "muse/MuseBridge-repo", task_id: "t-1" },
  decision: {
    verdict: "ask",
    level: "sensitive",
    reasons: ["要联网或往外发数据"],
    reversible: false,
    exfil: true,
    rule: "ask.network",
  },
};

const mockState = vi.hoisted(
  (): { pending: Approval[]; error: string | null } => ({
    pending: [],
    error: null,
  }),
);
vi.mock("@/lib/api", () => ({
  getJson: () => mockState.error
    ? Promise.reject(new Error(mockState.error))
    : Promise.resolve({ pending: mockState.pending }),
  postJson: () => Promise.resolve({}),
}));

beforeEach(() => { mockState.error = null; });
afterEach(() => { vi.useRealTimers(); });

describe("审批卡 Muse 形态", () => {
  beforeEach(() => { mockState.pending = [approval]; });
  it("一句人话标题带目标域名", () => {
    expect(approvalTitle(approval)).toBe("允许 Muse 联网访问 example.com 吗");
    expect(
      approvalTitle({ ...approval, decision: { ...approval.decision, rule: "ask.delete" } }),
    ).toBe("允许 Muse 删除文件吗");
    // Multi-host must not hide later targets behind the first.
    expect(
      approvalTitle({ ...approval, full_text: "curl https://a.com && curl https://b.com/x" }),
    ).toBe("允许 Muse 联网访问 a.com 等 2 个地址吗");
  });

  it("默认只有批准/拒绝两主按钮，同类授权与拒绝理由折在更多选项里", async () => {
    render(<ApprovalsPanel />);
    expect(await screen.findByText("允许 Muse 联网访问 example.com 吗")).toBeInTheDocument();
    expect(screen.getByText("curl.exe -I https://example.com")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "批准" })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "拒绝" })).toBeInTheDocument();
    expect(screen.queryByText(/本任务内同类都批/)).not.toBeInTheDocument();
    expect(screen.queryByPlaceholderText(/拒绝理由/)).not.toBeInTheDocument();
    expect(screen.getByText(/不能撤销/)).toBeInTheDocument();

    await userEvent.click(screen.getByRole("button", { name: /更多选项/ }));
    expect(screen.getByText(/本任务内同类都批/)).toBeInTheDocument();
    expect(screen.getByText(/本目录同类都批/)).toBeInTheDocument();
    expect(screen.getByPlaceholderText(/拒绝理由/)).toBeInTheDocument();
  });
});

describe("审批卡底部排队形态", () => {
  it("多个审批一次只显示一张，其余排队计数", async () => {
    mockState.pending = [
      approval,
      { ...approval, id: "appr_2", full_text: "rm old.log",
        decision: { ...approval.decision, rule: "ask.delete" } },
    ];
    render(<ApprovalsPanel taskId="t-1" />);
    expect(await screen.findByText("允许 Muse 联网访问 example.com 吗")).toBeInTheDocument();
    expect(screen.getByText(/1\/2 · 排队 1/)).toBeInTheDocument();
    expect(screen.queryByText("允许 Muse 删除文件吗")).not.toBeInTheDocument();
    expect(screen.getAllByRole("button", { name: "批准" })).toHaveLength(1);
  });

  it("只显示当前任务的审批，别任务的不串过来", async () => {
    mockState.pending = [
      { ...approval, id: "appr_other", request: { ...approval.request, task_id: "t-other" } },
    ];
    render(<ApprovalsPanel taskId="t-1" />);
    await new Promise((r) => setTimeout(r, 50));
    expect(screen.queryByText(/允许 Muse/)).not.toBeInTheDocument();
  });
});

describe("审批拉取失败不静默（P0：catch 吞掉装成无待批准）", () => {
  it("从没读到就失败：可见错误态+重试，不报 0 个待批准，重试成功出卡", async () => {
    mockState.pending = [approval];
    mockState.error = "网关没响应";
    const onCountChange = vi.fn();
    render(<ApprovalsPanel taskId="t-1" onCountChange={onCountChange} />);
    expect(await screen.findByRole("alert")).toHaveTextContent("待批准列表加载失败");
    expect(screen.getByRole("alert")).toHaveTextContent("网关没响应");
    expect(screen.queryByText(/允许 Muse/)).not.toBeInTheDocument();
    // Unknown is not zero: parent reserves one slot for the banner.
    expect(onCountChange).toHaveBeenLastCalledWith(1);

    mockState.error = null;
    fireEvent.click(screen.getByRole("button", { name: "重试" }));
    expect(await screen.findByText("允许 Muse 联网访问 example.com 吗")).toBeInTheDocument();
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
  });

  it("读到过卡后刷新失败：卡保留并标过期，可重试", async () => {
    mockState.pending = [approval];
    vi.useFakeTimers();
    render(<ApprovalsPanel taskId="t-1" />);
    await act(async () => {});
    expect(screen.getByText("允许 Muse 联网访问 example.com 吗")).toBeInTheDocument();

    mockState.error = "连接断了";
    await act(async () => { vi.advanceTimersByTime(5000); });
    expect(screen.getByRole("alert")).toHaveTextContent(/可能已经过期/);
    expect(screen.getByText("允许 Muse 联网访问 example.com 吗")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "重新加载" })).toBeInTheDocument();
  });

  it("读到过空后刷新失败：明说可能已经有了，不装无待批准", async () => {
    mockState.pending = [];
    vi.useFakeTimers();
    render(<ApprovalsPanel taskId="t-1" />);
    await act(async () => {});

    mockState.error = "连接断了";
    await act(async () => { vi.advanceTimersByTime(5000); });
    expect(screen.getByRole("alert")).toHaveTextContent(/现在可能已经有了/);
    expect(screen.getByRole("button", { name: "重试" })).toBeInTheDocument();

    mockState.error = null;
    mockState.pending = [approval];
    fireEvent.click(screen.getByRole("button", { name: "重试" }));
    await act(async () => {});
    expect(screen.getByText("允许 Muse 联网访问 example.com 吗")).toBeInTheDocument();
  });
});
