import { render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { ConfirmProvider } from "@/components/confirm-dialog";
import Accounts from "./Accounts";

const account = {
  id: "tok_test", name: "测试账号",
  scopes: { search: true, read: true, write: false, exec: false },
  roots: ["D:\\Workspace\\Muse\\proj"], state: "offline",
  running_tasks: 0, network_enabled: false,
};

let posts: { url: string; body: unknown }[] = [];
let pending: unknown[] = [];
let accountsList: unknown[] = [account];

beforeEach(() => {
  posts = [];
  pending = [];
  accountsList = [account];
  vi.stubGlobal("fetch", vi.fn(async (url: string, init?: RequestInit) => {
    if (init?.method === "POST") {
      posts.push({ url, body: init.body ? JSON.parse(String(init.body)) : undefined });
      return { ok: true, json: async () => ({ ok: true }) };
    }
    if (url === "/local/v1/workspaces") {
      return { ok: true, json: async () => ({ folders: ["proj"], recent: [] }) };
    }
    return {
      ok: true,
      json: async () => ({ accounts: accountsList, pending, workspace: "D:\\Workspace\\Muse" }),
    };
  }));
});

function setup() {
  render(
    <ConfirmProvider>
      <Accounts />
    </ConfirmProvider>,
  );
}

describe("Accounts permission editing", () => {
  it("shows permission summary and saves edited scopes", async () => {
    setup();
    expect(await screen.findByText(/能搜索能读，不能写、不能执行/)).toBeInTheDocument();
    await userEvent.click(screen.getByText("测试账号"));
    await userEvent.click(await screen.findByRole("checkbox", { name: /执行/ }));
    await userEvent.click(screen.getByRole("button", { name: "保存，立刻生效" }));
    await waitFor(() => expect(posts).toHaveLength(1));
    expect(posts[0].url).toBe("/local/v1/accounts/tok_test/update");
    expect(posts[0].body).toMatchObject({ search: true, read: true, write: false, exec: true });
  });

  it("approve requires explicitly picking a workspace, not defaulting to all projects", async () => {
    pending = [{
      id: "pair_test", name: "新账号", stage: "waiting_approval",
      scopes: { search: true, read: true, write: false, exec: false },
      roots: [], reported_name: "新账号",
      expires_at: new Date(Date.now() + 600_000).toISOString(),
    }];
    setup();
    await userEvent.click(await screen.findByRole("button", { name: "查看并批准" }));
    const confirmBtn = await screen.findByRole("button", { name: "确认允许接入" });
    expect(confirmBtn).toBeDisabled();
    expect(screen.getAllByText(/还没选工作区/).length).toBeGreaterThan(0);
    await userEvent.click(screen.getByRole("button", { name: "全部项目" }));
    expect(confirmBtn).toBeEnabled();
    await userEvent.click(confirmBtn);
    await waitFor(() => expect(posts).toHaveLength(1));
    expect(posts[0].url).toBe("/local/v1/pairing/pair_test/approve");
    expect(posts[0].body).toMatchObject({ roots: [] });
  });

  it("disable and remove entries call their endpoints", async () => {
    setup();
    await userEvent.click(await screen.findByText("测试账号"));
    await userEvent.click(await screen.findByRole("button", { name: "停用这个账号" }));
    await waitFor(() => expect(posts.map((p) => p.url)).toContain("/local/v1/accounts/tok_test/disable"));
    await userEvent.click(screen.getByRole("button", { name: "移除这个账号" }));
    await userEvent.click(await screen.findByRole("button", { name: "移除" }));
    await waitFor(() => expect(posts.map((p) => p.url)).toContain("/local/v1/accounts/tok_test/remove"));
  });
});

describe("Accounts unsaved edit guard", () => {
  it("collapsing with unsaved changes asks before discarding", async () => {
    setup();
    await userEvent.click(await screen.findByText("测试账号"));
    await userEvent.click(await screen.findByRole("checkbox", { name: /执行/ }));
    await userEvent.click(screen.getByRole("button", { name: /测试账号，离线，收起设置/ }));
    expect(await screen.findByText(/放弃对「测试账号」的未保存修改/)).toBeInTheDocument();
    await userEvent.click(screen.getByRole("button", { name: "放弃修改" }));
    expect(screen.queryByRole("button", { name: "保存，立刻生效" })).not.toBeInTheDocument();
  });
});

describe("Accounts four states", () => {
  it("load failure shows error with retry, not skeleton or empty", async () => {
    vi.stubGlobal("fetch", vi.fn(async () => { throw new Error("网关没响应"); }));
    setup();
    expect(await screen.findByText(/账号列表加载失败/)).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "重试" })).toBeInTheDocument();
    expect(screen.queryByText(/还没有 Muse 连着这台电脑/)).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "添加账号" })).not.toBeInTheDocument();
  });
});

describe("Accounts sections, summary, sorting (design step 1)", () => {
  const mk = (id: string, name: string, state: string, minAgo: number, extra = {}) => ({
    id, name, state, running_tasks: 0, network_enabled: false,
    scopes: { search: true, read: true, write: false, exec: false },
    roots: ["D:\\Workspace\\Muse\\proj"],
    last_activity: new Date(Date.now() - minAgo * 60000).toISOString(),
    ...extra,
  });

  it("shows counted sections, real summary, online-first sort", async () => {
    accountsList = [
      mk("a1", "停用甲", "disabled", 1),
      mk("a2", "离线旧", "offline", 600),
      mk("a3", "在线甲", "online", 300),
      mk("a4", "离线新", "offline", 5),
    ];
    pending = [{
      id: "pair_w", name: "等待者", stage: "waiting_join",
      scopes: { search: true, read: true, write: false, exec: false },
      roots: [], expires_at: new Date(Date.now() + 600_000).toISOString(),
    }];
    setup();
    expect(await screen.findByText("4 个账号 · 1 在线 · 2 离线 · 1 已停用")).toBeInTheDocument();
    expect(screen.getByRole("heading", { name: "待处理（1）" })).toBeInTheDocument();
    expect(screen.getByRole("heading", { name: "已接入账号（4）" })).toBeInTheDocument();
    const rows = screen.getAllByRole("button", { name: /展开设置/ })
      .map((b) => b.getAttribute("aria-label"));
    expect(rows).toEqual([
      "在线甲，在线，展开设置",
      "离线新，离线，展开设置",
      "离线旧，离线，展开设置",
      "停用甲，已停用，展开设置",
    ]);
  });

  it("hides the pending section when there is nothing pending", async () => {
    setup();
    expect(await screen.findByRole("heading", { name: "已接入账号（1）" })).toBeInTheDocument();
    expect(screen.queryByRole("heading", { name: /待处理/ })).not.toBeInTheDocument();
    expect(screen.getByText("1 个账号 · 0 在线 · 1 离线 · 0 已停用")).toBeInTheDocument();
  });

  it("shows current task and device collapsed, only with real data", async () => {
    accountsList = [mk("a1", "干活甲", "online", 1,
      { current_task: "账号页分区改造", device: "示例设备", running_tasks: 1 })];
    setup();
    expect(await screen.findByText("正在做：账号页分区改造")).toBeInTheDocument();
    expect(screen.getByText("设备 示例设备")).toBeInTheDocument();
  });

  it("no current-task line when backend gives none", async () => {
    setup();
    await screen.findByText("测试账号");
    expect(screen.queryByText(/正在做：/)).not.toBeInTheDocument();
  });

  it("network switch uses MuseMesh wording, honest not-yet-live, field unchanged", async () => {
    setup();
    await userEvent.click(await screen.findByText("测试账号"));
    const box = await screen.findByRole("checkbox", { name: /允许 MuseMesh 节点工具自动组网进 Link/ });
    expect(screen.getByText(/MuseMesh 节点工具还没上线，开着也只记录这个选择/)).toBeInTheDocument();
    expect(screen.getByText(/关着时它自己装 EasyTier 进 Link/)).toBeInTheDocument();
    expect(screen.queryByText(/大阪网关/)).not.toBeInTheDocument();
    await userEvent.click(box);
    await userEvent.click(screen.getByRole("button", { name: "保存，立刻生效" }));
    await waitFor(() => expect(posts).toHaveLength(1));
    expect(posts[0].body).toMatchObject({ network_enabled: true });
  });
});
