import { fireEvent, render, screen } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { JumpToBottomButton } from "./jump-button";

describe("回到底部 pill（居中 accent tint + 条数）", () => {
  it("有新动态时显示条数，不只是圆点", () => {
    render(<JumpToBottomButton unseen={3} onClick={() => {}} />);
    const btn = screen.getByRole("button", { name: "有 3 条新动态，回到底部" });
    expect(btn).toHaveTextContent("3 条新动态");
    expect(btn.className).toContain("mb-jump-pill");
  });

  it("条数封顶 99+，无新动态时是回到底部", () => {
    const { rerender } = render(
      <JumpToBottomButton unseen={120} onClick={() => {}} />,
    );
    expect(screen.getByRole("button")).toHaveTextContent("99+ 条新动态");
    rerender(<JumpToBottomButton unseen={0} onClick={() => {}} />);
    expect(screen.getByRole("button", { name: "回到底部" })).toHaveTextContent(
      "回到底部",
    );
  });

  it("点击触发回到底部", () => {
    const onClick = vi.fn();
    render(<JumpToBottomButton unseen={1} onClick={onClick} />);
    fireEvent.click(screen.getByRole("button"));
    expect(onClick).toHaveBeenCalledTimes(1);
  });
});
