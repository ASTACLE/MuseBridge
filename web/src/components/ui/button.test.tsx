import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it, vi } from "vitest";
import { Button } from "./button";

describe("Button", () => {
  it("renders its label as a plain button by default", () => {
    render(<Button>保存</Button>);
    const button = screen.getByRole("button", { name: "保存" });
    expect(button).toBeInTheDocument();
    // Default type must not submit a surrounding form.
    expect(button).toHaveAttribute("type", "button");
    expect(button).toHaveAttribute("data-slot", "button");
    expect(button).toBeEnabled();
  });

  it("fires onClick when clicked", async () => {
    const onClick = vi.fn();
    render(<Button onClick={onClick}>删除</Button>);
    await userEvent.click(screen.getByRole("button", { name: "删除" }));
    expect(onClick).toHaveBeenCalledTimes(1);
  });

  it("does not fire onClick while disabled", async () => {
    const onClick = vi.fn();
    render(
      <Button disabled onClick={onClick}>
        提交中
      </Button>,
    );
    const button = screen.getByRole("button", { name: "提交中" });
    expect(button).toBeDisabled();
    await userEvent.click(button);
    expect(onClick).not.toHaveBeenCalled();
  });

  it("applies variant and size classes", () => {
    render(
      <Button variant="destructive" size="sm">
        危险操作
      </Button>,
    );
    const button = screen.getByRole("button", { name: "危险操作" });
    expect(button.className).toContain("bg-destructive");
    expect(button.className).toContain("h-8");
  });

  it("merges a custom className and forwards other props", () => {
    render(
      <Button className="w-full" type="submit" aria-label="确认提交">
        确认
      </Button>,
    );
    const button = screen.getByRole("button", { name: "确认提交" });
    expect(button.className).toContain("w-full");
    expect(button).toHaveAttribute("type", "submit");
  });
});
