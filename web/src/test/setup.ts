import "@testing-library/jest-dom/vitest";
import { cleanup } from "@testing-library/react";
import { afterEach } from "vitest";

// globals are off (explicit imports in tests), so RTL auto-cleanup
// does not register itself; unmount after every test here.
afterEach(() => {
  cleanup();
});
