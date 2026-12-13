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

beforeEach(() => {
  posts = [];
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
      json: async () => ({ accounts: [account], pending: [], workspace: "D:\\Workspace\\Muse" }),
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
