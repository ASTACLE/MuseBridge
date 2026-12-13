import { describe, expect, it, vi } from "vitest";

const mocks = vi.hoisted(() => ({ error: vi.fn(), success: vi.fn(), dismiss: vi.fn() }));
vi.mock("sonner", () => ({ toast: mocks }));

import { EASYTIER_TOAST_ID, toast } from "./toast";

describe("toast wrapper", () => {
  it("errors never auto-dismiss and can be closed", () => {
    toast.error("失败了");
    expect(mocks.error).toHaveBeenCalledWith("失败了", {
      duration: Infinity,
      closeButton: true,
    });
  });
  it("state errors auto-dismiss under a stable id and can be retired on recovery", () => {
    toast.stateError(EASYTIER_TOAST_ID, "主通道未监听");
    expect(mocks.error).toHaveBeenCalledWith("主通道未监听", {
      id: EASYTIER_TOAST_ID,
      duration: 8000,
      closeButton: true,
    });
    toast.dismiss(EASYTIER_TOAST_ID);
    expect(mocks.dismiss).toHaveBeenCalledWith(EASYTIER_TOAST_ID);
  });
  it("success keeps default short feedback", () => {
    toast.success("好了");
    expect(mocks.success).toHaveBeenCalledWith("好了");
  });
});
