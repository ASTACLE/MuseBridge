import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { useEffect } from "react";
import { beforeEach, describe, expect, it } from "vitest";
import { ConfirmProvider, useConfirm } from "./confirm-dialog";

type ConfirmFn = ReturnType<typeof useConfirm>;
function Grab({ onReady }: { onReady: (fn: ConfirmFn) => void }) {
  const fn = useConfirm();
  useEffect(() => onReady(fn), [fn, onReady]);
  return null;
}

let confirmFn: ConfirmFn;
function setup() {
  render(
    <ConfirmProvider>
      <Grab onReady={(fn) => { confirmFn = fn; }} />
    </ConfirmProvider>,
  );
}

describe("ConfirmProvider queue", () => {
  beforeEach(() => localStorage.clear());

  it("concurrent confirms queue FIFO and every promise settles", async () => {
    setup();
    const first = confirmFn({ key: "a", title: "第一个？" });
    const second = confirmFn({ key: "b", title: "第二个？" });
    // Only the head of the queue is shown.
    expect(await screen.findByText("第一个？")).toBeInTheDocument();
    expect(screen.queryByText("第二个？")).not.toBeInTheDocument();

    await userEvent.click(screen.getByRole("button", { name: "确定" }));
    await expect(first).resolves.toBe(true);

    // The second caller was not dropped: its dialog appears next.
    expect(await screen.findByText("第二个？")).toBeInTheDocument();
    await userEvent.click(screen.getByRole("button", { name: "取消" }));
    await expect(second).resolves.toBe(false);
  });

  it("three queued confirms all settle in order", async () => {
    setup();
    const results: boolean[] = [];
    const ps = ["一", "二", "三"].map((t) =>
      confirmFn({ key: t, title: `确认${t}？` }).then((v) => results.push(v)),
    );
    for (const t of ["一", "二", "三"]) {
      expect(await screen.findByText(`确认${t}？`)).toBeInTheDocument();
      await userEvent.click(screen.getByRole("button", { name: "确定" }));
    }
    await Promise.all(ps);
    expect(results).toEqual([true, true, true]);
  });

  it("don't-ask-again granted to the head auto-resolves a queued same-key confirm", async () => {
    setup();
    const first = confirmFn({ key: "same", title: "同类一？" });
    const second = confirmFn({ key: "same", title: "同类二？" });
    expect(await screen.findByText("同类一？")).toBeInTheDocument();
    await userEvent.click(screen.getByRole("checkbox"));
    await userEvent.click(screen.getByRole("button", { name: "确定" }));
    await expect(first).resolves.toBe(true);
    await expect(second).resolves.toBe(true);
    expect(screen.queryByText("同类二？")).not.toBeInTheDocument();
  });

  it("destructive confirms can never be permanently skipped", async () => {
    localStorage.setItem("mb-confirm-skip:del", "1");
    setup();
    const p = confirmFn({ key: "del", title: "删除？", destructive: true, confirmLabel: "删除" });
    expect(await screen.findByText("删除？")).toBeInTheDocument();
    expect(screen.queryByRole("checkbox")).not.toBeInTheDocument();
    expect(screen.getByText(/不可逆操作/)).toBeInTheDocument();
    // Initial focus is on cancel, not the destructive button.
    expect(document.activeElement).toBe(screen.getByRole("button", { name: "取消" }));
    await userEvent.click(screen.getByRole("button", { name: "取消" }));
    await expect(p).resolves.toBe(false);
  });
});
