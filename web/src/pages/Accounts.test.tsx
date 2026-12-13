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

beforeEach(() => {
  posts = [];
  pending = [];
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
      json: async () => ({ accounts: [account], pending, workspace: "D:\\Workspace\\Muse" }),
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
