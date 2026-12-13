import { act, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it, vi } from "vitest";
import { useLoad } from "./use-load";
import { LoadError, StaleBanner } from "@/components/async-state";
import { Button } from "@/components/ui/button";

function Probe({ loader }: { loader: () => Promise<string[]> }) {
  const load = useLoad(loader);
  return (
    <div>
      <span data-testid="status">{load.status}</span>
      <span data-testid="data">{load.data ? load.data.join(",") : "无数据"}</span>
      <span data-testid="error">{load.error ?? ""}</span>
      <Button onClick={() => load.reload()}>刷新</Button>
    </div>
  );
}

describe("useLoad four states", () => {
  it("loading, then ready with data (empty array is a real empty)", async () => {
    render(<Probe loader={async () => []} />);
    expect(screen.getByTestId("status")).toHaveTextContent("loading");
    await waitFor(() => expect(screen.getByTestId("status")).toHaveTextContent("ready"));
    expect(screen.getByTestId("data").textContent).toBe("");
  });

  it("first-load failure is error, never an empty ready", async () => {
    render(<Probe loader={async () => { throw new Error("网关没响应"); }} />);
    await waitFor(() => expect(screen.getByTestId("status")).toHaveTextContent("error"));
    expect(screen.getByTestId("error")).toHaveTextContent("网关没响应");
    expect(screen.getByTestId("data")).toHaveTextContent("无数据");
  });

  it("refresh failure keeps old data marked stale, retry recovers", async () => {
    let fail = false;
    const loader = vi.fn(async () => {
      if (fail) throw new Error("断线");
      return ["账号甲"];
    });
    render(<Probe loader={loader} />);
    await waitFor(() => expect(screen.getByTestId("status")).toHaveTextContent("ready"));
    fail = true;
    await userEvent.click(screen.getByRole("button", { name: "刷新" }));
    await waitFor(() => expect(screen.getByTestId("status")).toHaveTextContent("stale"));
    expect(screen.getByTestId("data")).toHaveTextContent("账号甲");
    expect(screen.getByTestId("error")).toHaveTextContent("断线");
    fail = false;
    await userEvent.click(screen.getByRole("button", { name: "刷新" }));
    await waitFor(() => expect(screen.getByTestId("status")).toHaveTextContent("ready"));
    expect(screen.getByTestId("error")).toHaveTextContent("");
  });

  it("a slow earlier load cannot overwrite a newer one", async () => {
    let release!: (v: string[]) => void;
    const slow = new Promise<string[]>((r) => { release = r; });
    let calls = 0;
    const loader = () => (++calls === 1 ? slow : Promise.resolve(["新数据"]));
    render(<Probe loader={loader} />);
    await userEvent.click(screen.getByRole("button", { name: "刷新" }));
    await waitFor(() => expect(screen.getByTestId("data")).toHaveTextContent("新数据"));
    await act(async () => { release(["旧数据"]); });
    expect(screen.getByTestId("data")).toHaveTextContent("新数据");
  });
});

describe("async-state banners", () => {
  it("failure says it is not empty and offers retry", async () => {
    const onRetry = vi.fn();
    render(<LoadError title="账号列表" error="boom" onRetry={onRetry} />);
    expect(screen.getByRole("alert")).toHaveTextContent("账号列表加载失败：boom");
    expect(screen.getByRole("alert")).toHaveTextContent("这不是空的");
    await userEvent.click(screen.getByRole("button", { name: "重试" }));
    expect(onRetry).toHaveBeenCalledOnce();
  });

  it("stale banner marks old data as possibly out of date", () => {
    render(<StaleBanner error="断线" onRetry={() => {}} />);
    expect(screen.getByRole("alert")).toHaveTextContent("可能已经过期");
    expect(screen.getByRole("alert").className).toContain("text-warn-foreground");
  });
});
