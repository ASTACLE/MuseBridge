import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it, vi } from "vitest";
import Settings from "./Settings";

describe("Settings unknown state", () => {
  it("switches and inputs stay disabled until real values load", async () => {
    let release!: (v: unknown) => void;
    const pending = new Promise((r) => { release = r; });
    vi.stubGlobal("fetch", vi.fn(async (url: string) => {
      if (url === "/local/v1/settings") return pending;
      return { ok: true, json: async () => ({ autostart: true }) };
    }));
    render(<Settings />);
    // While loading, auto-continue must not look "off" and be flippable,
    // and the repo input must not be editable-then-overwritten.
    expect(screen.getByRole("radio", { name: /默认审批/ })).toBeDisabled();
    expect(screen.getByPlaceholderText(/正在加载已保存的地址/)).toBeDisabled();
    release({
      ok: true,
      json: async () => ({ repo_url: "https://example.com/repo", auto_continue: true }),
    });
    expect(await screen.findByDisplayValue("https://example.com/repo")).toBeEnabled();
    expect(screen.getByRole("radio", { name: /自动审查/ })).toBeEnabled();
    expect(screen.getByRole("radio", { name: /自动审查/ })).toHaveAttribute("aria-checked", "true");
  });

  it("load failure shows error and keeps controls disabled", async () => {
    vi.stubGlobal("fetch", vi.fn(async () => { throw new Error("断线"); }));
    render(<Settings />);
    expect(await screen.findByText(/设置加载失败/)).toBeInTheDocument();
    expect(screen.getByRole("radio", { name: /默认审批/ })).toBeDisabled();
    expect(screen.getByRole("switch", { name: "开机自动启动" })).toHaveAttribute("aria-disabled", "true");
  });
  it("初始节点没配置时明说还没配置（无默认节点），填了能保存", async () => {
    const posts: { url: string; body: unknown }[] = [];
    vi.stubGlobal("fetch", vi.fn(async (url: string, init?: RequestInit) => {
      if (url === "/local/v1/settings/link-secret" && init?.method === "POST") {
        const body = JSON.parse(String(init.body));
        posts.push({ url, body });
        return {
          ok: true,
          json: async () => ({
            link_secret_set: false,
            link_network_name: "Link",
            link_peers: body.link_peers,
          }),
        };
      }
      if (url === "/local/v1/settings")
        return {
          ok: true,
          json: async () => ({
            auto_continue: true,
            link_secret_set: false,
            link_network_name: "Link",
            link_peers: [],
          }),
        };
      return { ok: true, json: async () => ({ autostart: true }) };
    }));
    render(<Settings />);
    const input = await screen.findByLabelText("Link 初始节点");
    expect(screen.getByText("还没配置")).toBeInTheDocument();
    expect(screen.queryByText(/默认大阪节点/)).not.toBeInTheDocument();
    await userEvent.type(input, "tcp://203.0.113.10:443, udp://203.0.113.10:11010");
    await userEvent.click(screen.getByRole("button", { name: "保存节点" }));
    expect(posts).toEqual([
      {
        url: "/local/v1/settings/link-secret",
        body: { link_peers: ["tcp://203.0.113.10:443", "udp://203.0.113.10:11010"] },
      },
    ]);
    expect(await screen.findByDisplayValue(/tcp:\/\/203\.0\.113\.10:443/)).toBeEnabled();
  });

  it("保存密码时一并带上未保存的初始节点（同一次请求）", async () => {
    const posts: { url: string; body: unknown }[] = [];
    vi.stubGlobal("fetch", vi.fn(async (url: string, init?: RequestInit) => {
      if (url === "/local/v1/settings/link-secret" && init?.method === "POST") {
        const body = JSON.parse(String(init.body));
        posts.push({ url, body });
        return {
          ok: true,
          json: async () => ({
            link_secret_set: true,
            link_network_name: "Link",
            link_peers: body.link_peers ?? [],
          }),
        };
      }
      if (url === "/local/v1/settings")
        return {
          ok: true,
          json: async () => ({
            auto_continue: true,
            link_secret_set: false,
            link_network_name: "Link",
            link_peers: [],
          }),
        };
      return { ok: true, json: async () => ({ autostart: true }) };
    }));
    render(<Settings />);
    const peersInput = await screen.findByLabelText("Link 初始节点");
    await userEvent.type(peersInput, "tcp://203.0.113.10:443");
    // Deliberately do NOT click 保存节点; saving the password
    // must carry the unsaved peers in the same POST.
    await userEvent.type(screen.getByLabelText("Link 组网密码"), "test-secret");
    const saveButtons = screen.getAllByRole("button", { name: "保存" });
    await userEvent.click(saveButtons[saveButtons.length - 1]);
    expect(posts).toEqual([
      {
        url: "/local/v1/settings/link-secret",
        body: { link_secret: "test-secret", link_peers: ["tcp://203.0.113.10:443"] },
      },
    ]);
  });

  it("完全允许文案写清三类例外，审查者未接入时明说灰区等你", async () => {
    vi.stubGlobal("fetch", vi.fn(async (url: string) => {
      if (url === "/local/v1/settings")
        return { ok: true, json: async () => ({ auto_continue: false, approval_mode: "full" }) };
      if (url === "/local/v1/security-stats")
        return {
          ok: true,
          json: async () => ({
            policy: { allowed: 0, asked: 0, denied: 0, granted: 0, approved: 0, rejected: 0, replayed: 0 },
            approval_pass_rate: 0, stall_false_alarm_rate: 0, stall: { episodes: 0, false_alarms: 0 },
            review_queue_depth: 2, reviewer_online: false, reviewer_last_seen: null,
          }),
        };
      return { ok: true, json: async () => ({ autostart: true }) };
    }));
    render(<Settings />);
    // Full access still cards three ask classes; the copy must
    // say so and must not claim out-of-scope is unasked.
    expect(await screen.findByText(/仍弹卡：读受保护路径、越界、跨节点；deny 硬线直接拒绝/)).toBeInTheDocument();
    expect(screen.getByText(/完全允许正在生效：多数动作不问直接放行；仍弹卡问你：读受保护路径、越界、跨节点/)).toBeInTheDocument();
    expect(screen.queryByText(/越界动作不再问你/)).not.toBeInTheDocument();
    expect(await screen.findByText(/审查者未接入.*待审查队列 2 条；灰区会等你批准，不会自动批/)).toBeInTheDocument();
  });

  it("审查者在线时显示在线与队列深度", async () => {
    vi.stubGlobal("fetch", vi.fn(async (url: string) => {
      if (url === "/local/v1/settings")
        return { ok: true, json: async () => ({ auto_continue: true, approval_mode: "auto" }) };
      if (url === "/local/v1/security-stats")
        return {
          ok: true,
          json: async () => ({
            policy: { allowed: 0, asked: 0, denied: 0, granted: 0, approved: 0, rejected: 0, replayed: 0 },
            approval_pass_rate: 0, stall_false_alarm_rate: 0, stall: { episodes: 0, false_alarms: 0 },
            review_queue_depth: 1, reviewer_online: true, reviewer_last_seen: "2026-12-15T00:00:00Z",
          }),
        };
      return { ok: true, json: async () => ({ autostart: true }) };
    }));
    render(<Settings />);
    expect(await screen.findByText(/审查者在线（最近 5 分钟内有轮询），待审查队列 1 条/)).toBeInTheDocument();
  });
});
