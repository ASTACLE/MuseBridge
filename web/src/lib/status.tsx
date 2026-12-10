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

/* Global live status: connection info and the activity snapshot
 * (progress reports + event feed), polled in the background so the
 * sidebar, status bar, dashboard and floating window always agree.
 * Local-first feel: last known values stay on screen while a refresh
 * is in flight; failures keep the old values and set `stale`
 * instead of blanking the UI. */

type StatusState = {
  connection: ConnectionInfo | null;
  activity: ActivitySnapshot | null;
  stale: boolean;
  refresh: () => void;
};

const StatusContext = createContext<StatusState>({
  connection: null,
  activity: null,
  stale: false,
  refresh: () => {},
});

export function StatusProvider({ children }: { children: ReactNode }) {
  const [connection, setConnection] = useState<ConnectionInfo | null>(null);
  const [activity, setActivity] = useState<ActivitySnapshot | null>(null);
  const [stale, setStale] = useState(false);
  const inFlight = useRef(false);

  const refresh = useCallback(() => {
    if (inFlight.current) return;
    inFlight.current = true;
    Promise.allSettled([getConnection(), getActivity()])
      .then(([conn, act]) => {
        let ok = true;
        if (conn.status === "fulfilled") setConnection(conn.value);
        else ok = false;
        if (act.status === "fulfilled") setActivity(act.value);
        else ok = false;
        setStale(!ok);
      })
      .finally(() => {
        inFlight.current = false;
      });
  }, []);

  useEffect(() => {
    refresh();
    const id = setInterval(() => { if (!document.hidden) refresh(); }, 2000);
    return () => clearInterval(id);
  }, [refresh]);

  return (
    <StatusContext.Provider value={{ connection, activity, stale, refresh }}>
      {children}
    </StatusContext.Provider>
  );
}

export function useStatus() {
  return useContext(StatusContext);
}
