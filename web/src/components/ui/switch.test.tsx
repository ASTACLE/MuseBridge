import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { useState } from "react";
import { describe, expect, it, vi } from "vitest";
import { Switch } from "./switch";

describe("Switch", () => {
  it("renders unchecked by default with switch semantics", () => {
    render(<Switch aria-label="自动审批" />);
    const toggle = screen.getByRole("switch", { name: "自动审批" });
    expect(toggle).toBeInTheDocument();
    expect(toggle).toHaveAttribute("aria-checked", "false");
    expect(toggle).toBeEnabled();
  });

  it("reports the new checked state on click (controlled)", async () => {
    const onCheckedChange = vi.fn();
    render(
      <Switch aria-label="工具开关" checked={false} onCheckedChange={onCheckedChange} />,
    );
    await userEvent.click(screen.getByRole("switch", { name: "工具开关" }));
    expect(onCheckedChange).toHaveBeenCalledTimes(1);
    expect(onCheckedChange.mock.calls[0][0]).toBe(true);
  });

  it("toggles aria-checked when the parent applies the change", async () => {
    function Harness() {
      const [checked, setChecked] = useState(false);
      return (
        <Switch
          aria-label="通知"
          checked={checked}
          onCheckedChange={(value) => setChecked(value === true)}
        />
      );
    }
    render(<Harness />);
    const toggle = screen.getByRole("switch", { name: "通知" });
    await userEvent.click(toggle);
    expect(toggle).toHaveAttribute("aria-checked", "true");
    await userEvent.click(toggle);
    expect(toggle).toHaveAttribute("aria-checked", "false");
  });

  it("does not toggle while disabled", async () => {
    const onCheckedChange = vi.fn();
    render(
      <Switch
        aria-label="已锁定"
        checked
        disabled
        onCheckedChange={onCheckedChange}
      />,
    );
    const toggle = screen.getByRole("switch", { name: "已锁定" });
    expect(toggle).toHaveAttribute("aria-checked", "true");
    await userEvent.click(toggle);
    expect(onCheckedChange).not.toHaveBeenCalled();
  });
});
