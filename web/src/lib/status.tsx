import {
  createContext,
  useCallback,
  useContext,
  useEffect,
  useRef,
  useState,
  type ReactNode,
} from "react";
import {
  getActivity,
  getConnection,
  type ActivitySnapshot,
  type ConnectionInfo,
} from "./api";
import { EASYTIER_TOAST_ID, toast } from "./toast";

/* Global live status: connection info and the activity snapshot
 * (progress reports + event feed), pushed over SSE
 * (/local/v1/events) so the sidebar, status bar, dashboard and
 * floating window always agree; a slow 15s poll remains only as
 * fallback for connection state and dropped streams.
 * Local-first feel: last known values stay on screen while a refresh
 * is in flight; failures keep the old values and set `stale`
 * instead of blanking the UI. */

type StatusState = {
  connection: ConnectionInfo | null;
  activity: ActivitySnapshot | null;
  stale: boolean;
  /* Per-resource failure, so pages can tell the four states apart:
   * data null + error null = still loading; data null + error =
   * failed (show retry, never an empty state); data + error = stale
   * old data. `stale` alone could not express the first two. */
  connectionError: string | null;
  activityError: string | null;
  /* When activity last fetched OK. While reconnecting, silence
   * timers freeze at this instant instead of counting up on
   * stale data and crying stall. */
  activityOkAt: number | null;
  reconnecting: boolean;
  refresh: () => void;
};

const StatusContext = createContext<StatusState>({
  connection: null,
  activity: null,
  stale: false,
  connectionError: null,
  activityError: null,
  activityOkAt: null,
  reconnecting: false,
  refresh: () => {},
});

export function StatusProvider({ children }: { children: ReactNode }) {
  const [connection, setConnection] = useState<ConnectionInfo | null>(null);
  const [activity, setActivity] = useState<ActivitySnapshot | null>(null);
  const [stale, setStale] = useState(false);
  const [connectionError, setConnectionError] = useState<string | null>(null);
  const [activityError, setActivityError] = useState<string | null>(null);
  const [activityOkAt, setActivityOkAt] = useState<number | null>(null);
  const inFlight = useRef(false);

  const refresh = useCallback(() => {
    if (inFlight.current) return;
    inFlight.current = true;
    Promise.allSettled([getConnection(), getActivity()])
      .then(([conn, act]) => {
        const msg = (e: unknown) =>
          e instanceof Error && e.message ? e.message : String(e);
        if (conn.status === "fulfilled") {
          setConnection(conn.value);
          setConnectionError(null);
          // The live status is the one judgement source: a
          // healthy channel reading retires any earlier
          // "not listening" state toast instead of leaving a
          // stale false alarm next to the green top-bar dot.
          if (conn.value.easytier?.listening) toast.dismiss(EASYTIER_TOAST_ID);
        } else setConnectionError(msg(conn.reason));
        if (act.status === "fulfilled") {
          setActivity(act.value);
          setActivityError(null);
          setActivityOkAt(Date.now());
        } else setActivityError(msg(act.reason));
        setStale(conn.status !== "fulfilled" || act.status !== "fulfilled");
      })
      .finally(() => {
        inFlight.current = false;
      });
  }, []);

  useEffect(() => {
    refresh();
    const id = setInterval(() => { if (!document.hidden) refresh(); }, 15000);
    // Push: fetch-streaming SSE (EventSource cannot send the
    // session header). Any version bump triggers a refetch;
    // reconnect with backoff, the 15s poll covers gaps.
    let stop = false;
    let ctrl: AbortController | null = null;
    let delay = 1000;
    const connect = async () => {
      while (!stop) {
        try {
          ctrl = new AbortController();
          const res = await fetch("/local/v1/events", { signal: ctrl.signal });
          if (!res.ok || !res.body) throw new Error(String(res.status));
          delay = 1000;
          const reader = res.body.getReader();
          const dec = new TextDecoder();
          let buf = "";
          for (;;) {
            const { done, value } = await reader.read();
            if (done) break;
            buf += dec.decode(value, { stream: true });
            if (buf.includes("\n\n")) { buf = ""; if (!document.hidden) refresh(); }
          }
        } catch { /* reconnect below */ }
        if (stop) break;
        await new Promise((r) => setTimeout(r, delay));
        delay = Math.min(delay * 2, 15000);
      }
    };
    void connect();
    return () => { stop = true; ctrl?.abort(); clearInterval(id); };
  }, [refresh]);

  return (
    <StatusContext.Provider value={{ connection, activity, stale, connectionError, activityError, activityOkAt, reconnecting: activity !== null && activityError !== null, refresh }}>
      {children}
    </StatusContext.Provider>
  );
}

export function useStatus() {
  return useContext(StatusContext);
}
