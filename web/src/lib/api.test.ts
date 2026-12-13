import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { CACHE_ERROR_EVENT, CACHE_UPDATED_EVENT, cachedJson } from "./api";

const PATH = "/local/v1/market";
const KEY = "mb-cache:" + PATH;

function jsonRes(body: unknown, ok = true, status = ok ? 200 : 500) {
  return {
    ok,
    status,
    statusText: ok ? "OK" : "Server Error",
    json: async () => body,
    text: async () => JSON.stringify(body),
  } as Response;
}

const flush = () => new Promise((r) => setTimeout(r, 0));

describe("cachedJson", () => {
  beforeEach(() => {
    sessionStorage.clear();
    vi.restoreAllMocks();
  });
  afterEach(() => {
    vi.unstubAllGlobals();
  });

  it("never caches an error response on first load", async () => {
    vi.stubGlobal("fetch", vi.fn(async () => jsonRes({ error: "boom" }, false)));
    await expect(cachedJson(PATH)).rejects.toThrow("boom");
    expect(sessionStorage.getItem(KEY)).toBeNull();
  });

  it("background revalidate does not overwrite cache with an error body, notifies stale not updated", async () => {
    sessionStorage.setItem(KEY, JSON.stringify({ v: 1 }));
    vi.stubGlobal("fetch", vi.fn(async () => jsonRes({ error: "boom" }, false)));
    const seen: unknown[] = [];
    const errors: unknown[] = [];
    const on = (e: Event) => seen.push((e as CustomEvent).detail);
    const onErr = (e: Event) => errors.push((e as CustomEvent).detail);
    window.addEventListener(CACHE_UPDATED_EVENT, on);
    window.addEventListener(CACHE_ERROR_EVENT, onErr);
    try {
      await expect(cachedJson(PATH)).resolves.toEqual({ v: 1 });
      await flush();
      expect(JSON.parse(sessionStorage.getItem(KEY)!)).toEqual({ v: 1 });
      expect(seen).toEqual([]);
      expect(errors).toEqual([{ path: PATH, error: "boom" }]);
    } finally {
      window.removeEventListener(CACHE_UPDATED_EVENT, on);
      window.removeEventListener(CACHE_ERROR_EVENT, onErr);
    }
  });

  it("background revalidate updates cache and notifies listeners with new data", async () => {
    sessionStorage.setItem(KEY, JSON.stringify({ v: 1 }));
    vi.stubGlobal("fetch", vi.fn(async () => jsonRes({ v: 2 })));
    const seen: { path: string; data: unknown }[] = [];
    const on = (e: Event) => seen.push((e as CustomEvent).detail);
    window.addEventListener(CACHE_UPDATED_EVENT, on);
    try {
      await expect(cachedJson(PATH)).resolves.toEqual({ v: 1 }); // stale paint
      await flush();
      expect(JSON.parse(sessionStorage.getItem(KEY)!)).toEqual({ v: 2 });
      expect(seen).toEqual([{ path: PATH, data: { v: 2 } }]);
    } finally {
      window.removeEventListener(CACHE_UPDATED_EVENT, on);
    }
  });

  it("fresh bypasses the stale copy (post-switch reload cannot bounce back)", async () => {
    sessionStorage.setItem(KEY, JSON.stringify({ enabled: true }));
    vi.stubGlobal("fetch", vi.fn(async () => jsonRes({ enabled: false })));
    await expect(cachedJson(PATH, { fresh: true })).resolves.toEqual({ enabled: false });
    expect(JSON.parse(sessionStorage.getItem(KEY)!)).toEqual({ enabled: false });
  });

  it("a slow background revalidate cannot overwrite a fresh fetch that landed first", async () => {
    sessionStorage.setItem(KEY, JSON.stringify({ v: 1 }));
    let releaseBg!: (r: Response) => void;
    const bg = new Promise<Response>((r) => { releaseBg = r; });
    const fetchMock = vi.fn()
      .mockImplementationOnce(() => bg) // background revalidate (slow, stale data)
      .mockImplementationOnce(async () => jsonRes({ v: 3 })); // fresh fetch
    vi.stubGlobal("fetch", fetchMock);
    await expect(cachedJson(PATH)).resolves.toEqual({ v: 1 });
    await expect(cachedJson(PATH, { fresh: true })).resolves.toEqual({ v: 3 });
    releaseBg(jsonRes({ v: 2 }));
    await flush();
    expect(JSON.parse(sessionStorage.getItem(KEY)!)).toEqual({ v: 3 });
  });
});
