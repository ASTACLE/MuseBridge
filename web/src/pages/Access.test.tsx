import { render, screen } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import Access from "./Access";

function stubConn(easytier: unknown) {
  vi.stubGlobal("fetch", vi.fn(async (url: string) => {
    if (url === "/local/v1/onboard/status")
      return { ok: true, json: async () => ({
        done: true, autostart: false, roots: [], easytier,
        tailscale: { installed: false, running: false, dns_name: "", serve_gateway: false, serve_mcp: false },
        mcp: { reachable: false, tools: 0 },
      }) };
    if (url === "/local/v1/elevated")
      return { ok: true, json: async () => ({ requests: [] }) };
    if (url === "/local/v1/tools")
      return { ok: true, json: async () => ({ gateway: [], total: 0, groups: {}, tools: [] }) };
    return { ok: true, json: async () => ({}) };
  }));
}

describe("Access unknown/unconfigured states", () => {
  it("unconfigured EasyTier says 未配置 (not 已暂停) and start is disabled", async () => {
    stubConn({ addr: "", listening: false, paused: false });
    render(<Access />);
    expect(await screen.findByText("● 未配置")).toBeInTheDocument();
    expect(screen.queryByText("● 已暂停")).not.toBeInTheDocument();
    expect(screen.getByRole("button", { name: "开启连接" })).toBeDisabled();
    expect(screen.getByText("● 未安装")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "开启备用" })).toBeDisabled();
  });

  it("configured but paused channel says 已暂停 and start is enabled", async () => {
    stubConn({ addr: "10.0.0.1:18080", listening: false, paused: true });
    render(<Access />);
    expect(await screen.findByText("● 已暂停")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "开启连接" })).toBeEnabled();
  });

  it("connection load failure is an error, not paused, actions disabled", async () => {
    vi.stubGlobal("fetch", vi.fn(async () => { throw new Error("断线"); }));
    render(<Access />);
    expect(await screen.findByText(/连接状态加载失败/)).toBeInTheDocument();
    expect(screen.queryByText("● 已暂停")).not.toBeInTheDocument();
    expect(screen.getByRole("button", { name: "开启连接" })).toBeDisabled();
    expect(await screen.findByText(/提权请求加载失败/)).toBeInTheDocument();
    expect(screen.queryByText("暂无提权请求")).not.toBeInTheDocument();
  });
});
