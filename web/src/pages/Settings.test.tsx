import { render, screen } from "@testing-library/react";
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
    expect(screen.getByRole("switch", { name: "已授权项目自动继续" })).toHaveAttribute("aria-disabled", "true");
    expect(screen.getByPlaceholderText(/正在加载已保存的地址/)).toBeDisabled();
    release({
      ok: true,
      json: async () => ({ repo_url: "https://example.com/repo", auto_continue: true }),
    });
    expect(await screen.findByDisplayValue("https://example.com/repo")).toBeEnabled();
    expect(screen.getByRole("switch", { name: "已授权项目自动继续" })).not.toHaveAttribute("aria-disabled", "true");
  });

  it("load failure shows error and keeps controls disabled", async () => {
    vi.stubGlobal("fetch", vi.fn(async () => { throw new Error("断线"); }));
    render(<Settings />);
    expect(await screen.findByText(/设置加载失败/)).toBeInTheDocument();
    expect(screen.getByRole("switch", { name: "已授权项目自动继续" })).toHaveAttribute("aria-disabled", "true");
    expect(screen.getByRole("switch", { name: "开机自动启动" })).toHaveAttribute("aria-disabled", "true");
  });
});
