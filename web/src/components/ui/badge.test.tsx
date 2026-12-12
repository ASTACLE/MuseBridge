import { render, screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { Badge } from "./badge";

describe("Badge", () => {
  it("renders its text with the default variant", () => {
    render(<Badge>运行中</Badge>);
    const badge = screen.getByText("运行中");
    expect(badge).toBeInTheDocument();
    expect(badge).toHaveAttribute("data-slot", "badge");
    expect(badge.className).toContain("bg-primary");
  });

  it.each([
    ["ok", "bg-ok-bg"],
    ["warn", "bg-warn-bg"],
    ["bad", "bg-bad-bg"],
    ["outline", "border"],
  ] as const)("variant %s uses %s", (variant, className) => {
    render(<Badge variant={variant}>状态</Badge>);
    expect(screen.getByText("状态").className).toContain(className);
  });

  it("merges a custom className", () => {
    render(<Badge className="shrink">标签</Badge>);
    // tailwind-merge: the later shrink wins over the base shrink-0.
    expect(screen.getByText("标签").className).toContain("shrink");
    expect(screen.getByText("标签").className).not.toContain("shrink-0");
  });
});
