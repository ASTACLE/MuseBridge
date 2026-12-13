import { describe, expect, it, vi } from "vitest";

const mocks = vi.hoisted(() => ({ error: vi.fn(), success: vi.fn() }));
vi.mock("sonner", () => ({ toast: mocks }));

import { toast } from "./toast";

describe("toast wrapper", () => {
  it("errors never auto-dismiss and can be closed", () => {
    toast.error("失败了");
    expect(mocks.error).toHaveBeenCalledWith("失败了", {
      duration: Infinity,
      closeButton: true,
    });
  });
  it("success keeps default short feedback", () => {
    toast.success("好了");
    expect(mocks.success).toHaveBeenCalledWith("好了");
  });
});
