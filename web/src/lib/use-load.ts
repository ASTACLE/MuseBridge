import { useCallback, useEffect, useRef, useState } from "react";
import { errorText } from "./errors";

/* Four-state loading, shared by every page (batch-1 root fix).
 *
 * The old pattern encoded "unknown" as null / [] / false / "" and
 * swallowed failures into the same value, so the UI could not tell
 * loading from failed from genuinely empty — a failed fetch showed
 * "还没有账号", an endless skeleton, or switches that looked off.
 * This hook keeps the four states distinct:
 *   loading — never loaded yet, nothing honest to show but a skeleton
 *   error   — never loaded and the fetch failed: show failure + retry,
 *             never an empty state, and actions stay disabled
 *   ready   — data on screen is current
 *   stale   — refresh failed but older data exists: keep showing it,
 *             marked as possibly out of date, with a retry
 * Pages render from `status`, not from whether data happens to be
 * null/empty, so the states cannot collapse back into each other. */

export type LoadStatus = "loading" | "ready" | "error" | "stale";

export interface LoadState<T> {
  status: LoadStatus;
  data: T | null;
  error: string | null;
  updatedAt: number | null;
}

export interface UseLoad<T> extends LoadState<T> {
  /** True only when data is present and current. Gate saves/switches
   *  that would overwrite server state on this. */
  ready: boolean;
  reload: (fresh?: boolean) => void;
  /** Replace with confirmed data (server response, cache refresh,
   *  or an optimistic flip a following reload will confirm). Clears
   *  the stale marker; if the confirming reload then fails, the
   *  data is marked stale again by that failure. */
  setData: (data: T) => void;
  /** Functional form of setData, split out so neither signature
   * needs a cast to tell value from updater (T could itself be
   * a function type, so typeof cannot narrow the union). */
  updateData: (updater: (prev: T | null) => T | null) => void;
  /** Mark existing data stale without a fetch (e.g. a background
   *  cache revalidation failed behind the page's back). */
  markStale: (error: string) => void;
}

/* errorText (lib/api) is the one unknown->text narrowing; this
 * hook used to carry a private copy of it. */

export function useLoad<T>(
  loader: (fresh: boolean) => Promise<T>,
  opts?: { pollMs?: number; pollFresh?: boolean },
): UseLoad<T> {
  const [state, setState] = useState<LoadState<T>>({
    status: "loading",
    data: null,
    error: null,
    updatedAt: null,
  });
  const loaderRef = useRef(loader);
  useEffect(() => {
    loaderRef.current = loader;
  });
  const generation = useRef(0);
  const mounted = useRef(true);
  useEffect(() => {
    mounted.current = true;
    const gen = generation;
    return () => {
      mounted.current = false;
      gen.current++;
    };
  }, []);

  const reload = useCallback((fresh = false) => {
    const gen = ++generation.current;
    loaderRef
      .current(fresh)
      .then((data) => {
        if (!mounted.current || gen !== generation.current) return;
        setState({ status: "ready", data, error: null, updatedAt: Date.now() });
      })
      .catch((e: unknown) => {
        if (!mounted.current || gen !== generation.current) return;
        setState((prev) =>
          prev.data !== null
            ? { ...prev, status: "stale", error: errorText(e) }
            : { status: "error", data: null, error: errorText(e), updatedAt: null },
        );
      });
  }, []);

  const pollMs = opts?.pollMs;
  const pollFresh = opts?.pollFresh ?? false;
  useEffect(() => {
    reload();
    if (!pollMs) return;
    const id = setInterval(() => reload(pollFresh), pollMs);
    return () => clearInterval(id);
  }, [reload, pollMs, pollFresh]);

  const applyData = useCallback((data: T | null) => {
    if (data === null) return;
    setState({ status: "ready", data, error: null, updatedAt: Date.now() });
  }, []);
  const setData = useCallback<UseLoad<T>["setData"]>(
    (data) => applyData(data),
    [applyData],
  );
  const updateData = useCallback<UseLoad<T>["updateData"]>(
    (updater) => {
      setState((prev) => {
        const data = updater(prev.data);
        return data === null
          ? prev
          : { status: "ready", data, error: null, updatedAt: Date.now() };
      });
    },
    [],
  );

  const markStale = useCallback((error: string) => {
    setState((prev) =>
      prev.data !== null && prev.status !== "stale"
        ? { ...prev, status: "stale", error }
        : prev,
    );
  }, []);

  return { ...state, ready: state.status === "ready", reload, setData, updateData, markStale };
}
