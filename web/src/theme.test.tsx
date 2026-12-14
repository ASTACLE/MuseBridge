import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, describe, expect, it } from "vitest";
import {
  ACCENT_PRESETS,
  isAccentPreset,
  ThemeProvider,
  ThemeToggle,
} from "./theme";

describe("强调色预设（主题库）", () => {
  beforeEach(() => {
    localStorage.clear();
    document.documentElement.removeAttribute("data-accent");
  });

  it("预设名单与校验：桥蓝默认，未知值拒绝", () => {
    expect(ACCENT_PRESETS[0].value).toBe("bridge");
    expect(isAccentPreset("violet")).toBe(true);
    expect(isAccentPreset("pink")).toBe(false);
    expect(isAccentPreset(null)).toBe(false);
  });

  it("菜单切换强调色：data-accent 与持久化同步", async () => {
    render(
      <ThemeProvider>
        <ThemeToggle />
      </ThemeProvider>,
    );
    expect(document.documentElement.getAttribute("data-accent")).toBe("bridge");
    await userEvent.click(screen.getByRole("button", { name: "切换主题" }));
    await userEvent.click(
      await screen.findByRole("menuitem", { name: "强调色：紫" }),
    );
    expect(document.documentElement.getAttribute("data-accent")).toBe("violet");
    expect(localStorage.getItem("musebridge-accent")).toBe("violet");
  });

  it("已存预设启动即生效，坏值回桥蓝", () => {
    localStorage.setItem("musebridge-accent", "teal");
    const { unmount } = render(
      <ThemeProvider>
        <span />
      </ThemeProvider>,
    );
    expect(document.documentElement.getAttribute("data-accent")).toBe("teal");
    unmount();
    localStorage.setItem("musebridge-accent", "bogus");
    render(
      <ThemeProvider>
        <span />
      </ThemeProvider>,
    );
    expect(document.documentElement.getAttribute("data-accent")).toBe("bridge");
  });
});
