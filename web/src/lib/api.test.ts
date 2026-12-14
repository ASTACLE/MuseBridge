import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { cachedJson, subscribeCacheError, subscribeCacheUpdated } from "./api";

const PATH = "/local/v1/market";
const KEY = "mb-cache:" + PATH;

function jsonRes(body: unknown, ok = true, status = ok ? 200 : 500) {
  return new Response(JSON.stringify(body), {
    status,
    statusText: ok ? "OK" : "Server Error",
    headers: { "content-type": "application/json" },
  });
}

function cachedRaw(): unknown {
  const raw = sessionStorage.getItem(KEY);
  return raw === null ? null : JSON.parse(raw);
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
    await expect(cachedJson<unknown>(PATH)).rejects.toThrow("boom");
    expect(sessionStorage.getItem(KEY)).toBeNull();
  });

  it("background revalidate does not overwrite cache with an error body, notifies stale not updated", async () => {
    sessionStorage.setItem(KEY, JSON.stringify({ v: 1 }));
    vi.stubGlobal("fetch", vi.fn(async () => jsonRes({ error: "boom" }, false)));
    const seen: unknown[] = [];
    const errors: string[] = [];
    const offUpdated = subscribeCacheUpdated(PATH, (d) => seen.push(d));
    const offError = subscribeCacheError(PATH, (e) => errors.push(e));
    try {
      await expect(cachedJson<{ v: number }>(PATH)).resolves.toEqual({ v: 1 });
      await flush();
      expect(cachedRaw()).toEqual({ v: 1 });
      expect(seen).toEqual([]);
      expect(errors).toEqual(["boom"]);
    } finally {
      offUpdated();
      offError();
    }
  });

  it("background revalidate updates cache and notifies listeners with new data", async () => {
    sessionStorage.setItem(KEY, JSON.stringify({ v: 1 }));
    vi.stubGlobal("fetch", vi.fn(async () => jsonRes({ v: 2 })));
    const seen: unknown[] = [];
    const offUpdated = subscribeCacheUpdated(PATH, (d) => seen.push(d));
    try {
      await expect(cachedJson<{ v: number }>(PATH)).resolves.toEqual({ v: 1 }); // stale paint
      await flush();
      expect(cachedRaw()).toEqual({ v: 2 });
      expect(seen).toEqual([{ v: 2 }]);
    } finally {
      offUpdated();
    }
  });

  it("fresh bypasses the stale copy (post-switch reload cannot bounce back)", async () => {
    sessionStorage.setItem(KEY, JSON.stringify({ enabled: true }));
    vi.stubGlobal("fetch", vi.fn(async () => jsonRes({ enabled: false })));
    await expect(cachedJson<{ enabled: boolean }>(PATH, { fresh: true })).resolves.toEqual({ enabled: false });
    expect(cachedRaw()).toEqual({ enabled: false });
  });

  it("a slow background revalidate cannot overwrite a fresh fetch that landed first", async () => {
    sessionStorage.setItem(KEY, JSON.stringify({ v: 1 }));
    let releaseBg!: (r: Response) => void;
    const bg = new Promise<Response>((r) => { releaseBg = r; });
    const fetchMock = vi.fn()
      .mockImplementationOnce(() => bg) // background revalidate (slow, stale data)
      .mockImplementationOnce(async () => jsonRes({ v: 3 })); // fresh fetch
    vi.stubGlobal("fetch", fetchMock);
    await expect(cachedJson<{ v: number }>(PATH)).resolves.toEqual({ v: 1 });
    await expect(cachedJson<{ v: number }>(PATH, { fresh: true })).resolves.toEqual({ v: 3 });
    releaseBg(jsonRes({ v: 2 }));
    await flush();
    expect(cachedRaw()).toEqual({ v: 3 });
  });
});
