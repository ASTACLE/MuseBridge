// api.ts: calls the local backend only. It never talks to 1MCP
// directly, and never stores a token in plaintext.
import { errorText } from "./errors";
export interface TokenScopes {
  search: boolean;
  read: boolean;
  write: boolean;
  exec: boolean;
}

export interface TokenInfo {
  id: string;
  name: string;
  scopes: TokenScopes;
  roots: string[];
  status: "active" | "disabled";
  created_at: string;
  updated_at: string;
}

export { errorText } from "./errors";

/** Narrow unknown JSON/event detail to a record before reading fields. */
export function isRecord(v: unknown): v is Record<string, unknown> {
  return typeof v === "object" && v !== null && !Array.isArray(v);
}

/** Response of action endpoints whose body the caller does not
 * read beyond success (postJson already throws on !ok). Naming it
 * keeps postJson's generic mandatory without inventing fields. */
export interface OkResponse {
  ok?: boolean;
  message?: string;
}

const inflight = new Map<string, Promise<unknown>>();

/* Stale-while-revalidate cache for slow list endpoints (market /
 * tools): paint instantly from sessionStorage, refresh in the
 * background. Rules that keep the UI honest:
 * - only ok responses are ever cached (an error body must not
 *   poison later paints);
 * - a background refresh notifies listeners via CACHE_UPDATED_EVENT
 *   so a page showing the stale copy swaps in the new data instead
 *   of waiting for its next poll;
 * - { fresh: true } bypasses the stale copy (use after a mutation,
 *   e.g. a tool switch, so the control does not bounce back);
 * - a per-path generation stops a slow background refresh from
 *   overwriting data a fresh fetch already landed. */
export const CACHE_UPDATED_EVENT = "mb-cache-updated";
export interface CacheUpdatedDetail<T = unknown> { path: string; data: T }
export interface CacheErrorDetail { path: string; error: string }

/* Typed cache-event subscription: the event detail crosses the
 * DOM as unknown, so narrow it here once instead of every page
 * force-casting CustomEvent<{...}>. Returns the unsubscribe fn.
 * The data payload is asserted to T at this boundary (same
 * caller-asserted contract as cachedJson<T> below). */
export function subscribeCacheUpdated<T>(
  path: string,
  cb: (data: T) => void,
): () => void {
  const on = (e: Event) => {
    if (!(e instanceof CustomEvent)) return;
    const d: unknown = e.detail;
    if (isRecord(d) && d.path === path) cb(d.data as T);
  };
  window.addEventListener(CACHE_UPDATED_EVENT, on);
  return () => window.removeEventListener(CACHE_UPDATED_EVENT, on);
}

export function subscribeCacheError(
  path: string,
  cb: (error: string) => void,
): () => void {
  const on = (e: Event) => {
    if (!(e instanceof CustomEvent)) return;
    const d: unknown = e.detail;
    if (isRecord(d) && d.path === path && typeof d.error === "string")
      cb(d.error);
  };
  window.addEventListener(CACHE_ERROR_EVENT, on);
  return () => window.removeEventListener(CACHE_ERROR_EVENT, on);
}
/* Background revalidation failed behind a stale cache paint: pages
 * showing that copy must mark it stale instead of presenting it as
 * current. Detail: { path, error }. */
export const CACHE_ERROR_EVENT = "mb-cache-error";
const cacheGen = new Map<string, number>();

function writeCache(path: string, data: unknown, notify: boolean) {
  try {
    sessionStorage.setItem("mb-cache:" + path, JSON.stringify(data));
  } catch { /* cache unavailable */ }
  if (notify && typeof window !== "undefined") {
    window.dispatchEvent(
      new CustomEvent(CACHE_UPDATED_EVENT, { detail: { path, data } }),
    );
  }
}

export async function cachedJson<T>(
  path: string,
  opts?: { fresh?: boolean },
): Promise<T> {
  if (!opts?.fresh) {
    try {
      const c = sessionStorage.getItem("mb-cache:" + path);
      if (c) {
        const gen = cacheGen.get(path) ?? 0;
        void fetch(path)
          .then(async (r) => {
            if (!r.ok) {
              // Never cache an error body, but do tell the page its
              // stale copy could not be refreshed.
              if ((cacheGen.get(path) ?? 0) === gen && typeof window !== "undefined")
                window.dispatchEvent(new CustomEvent(CACHE_ERROR_EVENT, {
                  detail: { path, error: await errorMessage(r) },
                }));
              return;
            }
            const d: unknown = await r.json();
            if ((cacheGen.get(path) ?? 0) !== gen) return; // fresher data won
            writeCache(path, d, true);
          })
          .catch((e: unknown) => {
            if ((cacheGen.get(path) ?? 0) === gen && typeof window !== "undefined")
              window.dispatchEvent(new CustomEvent(CACHE_ERROR_EVENT, {
                detail: { path, error: errorText(e) },
              }));
          });
        const parsed: unknown = JSON.parse(c);
        return parsed as T; // boundary assertion: caller names T, cache holds that endpoint's JSON
      }
    } catch { /* cache unavailable */ }
  }
  cacheGen.set(path, (cacheGen.get(path) ?? 0) + 1);
  const d = await localJson<T>(path); // throws on !ok, so errors never cache
  writeCache(path, d, false);
  return d;
}
// Backend errors all share one shape: {"error": msg, "code": stable}.
// Show the human message; fall back to raw text for anything else.
export async function errorMessage(res: Response): Promise<string> {
  const text = await res.text();
  try {
    const body: unknown = JSON.parse(text);
    if (isRecord(body) && typeof body.error === "string" && body.error)
      return body.error;
  } catch { /* not JSON, use raw text */ }
  return text.trim() || res.statusText;
}

// postJson is THE way pages POST to /local/v1/*: one error shape,
 // one JSON parse. Pages used to each carry a private copy of this
 // because localJson was not exported — copies drift, errors differ.
 // The generic is MANDATORY (no default): the old default
 // Record<string, any> let every caller read any field with zero
 // checking, so a renamed backend field compiled fine and broke
 // at runtime. Callers name the response shape they read, or
 // OkResponse when they only care that it succeeded.
export async function postJson<T>(path: string, body?: unknown, method = "POST"): Promise<T> {
  const res = await fetch(path, {
    method,
    headers: { "Content-Type": "application/json" },
    body: body === undefined ? undefined : JSON.stringify(body),
  });
  if (!res.ok) throw new Error(await errorMessage(res));
  const data: unknown = await res.json().catch(() => ({}));
  return data as T; // boundary assertion: caller names T (see cachedJson)
}

/* getJson is THE way pages GET /local/v1/*: throws on !ok with the
 * backend's human message. Raw fetch().then(r => r.json()) parsed
 * error bodies as if they were data (settings silently became
 * empty/off), which is how failures masqueraded as empty states. */
export async function getJson<T>(path: string): Promise<T> {
  return localJson<T>(path);
}

/* The single JSON boundary: res.json() is untyped, so the parsed
 * value is held as unknown and asserted to the caller's T exactly
 * once, here. There is no runtime schema validation — T is the
 * caller's contract with the local backend, and making it
 * mandatory at every call site is what keeps that contract
 * visible instead of dissolving into any. */
async function localJson<T>(path: string, init?: RequestInit): Promise<T> {
  if (!init?.method || init.method === "GET") {
    const hit = inflight.get(path); if (hit) return hit as Promise<T>;
    const pr = (async (): Promise<unknown> => { const res = await fetch(path, init); if (!res.ok) throw new Error(await errorMessage(res)); return res.json(); })();
    inflight.set(path, pr); try { return (await pr) as T; } finally { inflight.delete(path); }
  }
  const res = await fetch(path, init);
  if (!res.ok) throw new Error(await errorMessage(res));
  const data: unknown = await res.json();
  return data as T;
}

export async function listTokens(): Promise<TokenInfo[]> {
  const data = await localJson<{ tokens: TokenInfo[] }>("/local/v1/tokens");
  return data.tokens;
}

export const MODES = ["strict", "standard", "loose"] as const;
export type Mode = (typeof MODES)[number];
export function isMode(v: string): v is Mode {
  return (MODES as readonly string[]).includes(v);
}
export const TOOL_TIERS = ["allow", "ask", "block"] as const;
export type ToolTier = (typeof TOOL_TIERS)[number];
export function isToolTier(v: string): v is ToolTier {
  return (TOOL_TIERS as readonly string[]).includes(v);
}

export interface ProgressReport {
  token_id: string;
  project: string;
  progress: number;
  doing: string;
  purpose: string;
  at: string;
}

export interface PlanStep {
  title: string;
  status: "pending" | "in_progress" | "done";
}

export interface TaskCheckpoint {
  kind: string;
  ref?: string;
  undoable: boolean;
  note?: string;
}

export interface TaskInfo {
  id: string;
  token_id: string;
  project: string;
  workspace: string;
  plan: PlanStep[];
  current_step: number;
  doing: string;
  purpose: string;
  status: "running" | "done" | "paused" | "stopped" | "stalled" | "closeable" | "waiting";
  directives?: { text: string; at: string; source?: string }[];
  stall_feedback_count?: number;
  last_heartbeat_at?: string;
  heartbeat_phase?: string;
  heartbeat_detail?: string;
  heartbeat_files?: number;
  instruction?: string;
  waiting?: string;
  waiting_reason?: string;
  waiting_since?: string;
  waiting_auto_at?: string;
  auto_note?: string;
  warning?: string;
  checkpoint?: TaskCheckpoint;
  started_at: string;
  last_report_at: string;
  last_activity_at: string;
  finished_at?: string;
  paused_at?: string;
  paused_total_ms?: number;
}

export interface ActivityEvent {
  id: number;
  at: string;
  token_id: string;
  tool: string;
  target: string;
  bytes?: number;
  lines_added?: number;
  lines_removed?: number;
  duration_ms: number;
  status: string;
  highlight?: boolean;
  task_id?: string;
  category?: string;
  detail?: string;
  job_id?: string;
  output?: string;
  summary?: { conclusion: string; evidence: string[]; files: string[] };
  reason_code?: string;
  source?: string;
  next_step?: string;
  security?: boolean;
  policy?: string;
}

export interface ActivitySnapshot {
  mode: Mode;
  report_ttl_min: number;
  reports: ProgressReport[];
  events: ActivityEvent[];
  version: number;
  bytes_last_min: number;
  tasks: TaskInfo[];
  security_events?: ActivityEvent[];
}

export interface TaskChange {
  path: string;
  added: number;
  removed: number;
  new?: boolean;
}

export async function getTaskChanges(id: string): Promise<{
  undoable: boolean;
  note?: string;
  changes: TaskChange[];
  diff?: string;
}> {
  return await localJson<{
    undoable: boolean;
    note?: string;
    changes: TaskChange[];
    diff?: string;
  }>(`/local/v1/tasks/${id}/changes`);
}

export async function undoTask(id: string): Promise<{ note?: string }> {
  return await localJson<{
    note?: string;
  }>(`/local/v1/tasks/${id}/undo`, { method: "POST" });
}

export async function deleteTask(id: string): Promise<void> {
  await localJson<OkResponse>(`/local/v1/tasks/${id}/delete`, { method: "POST" });
}

export async function clearFinishedTasks(): Promise<number> {
  const data = await localJson<{ removed: number }>("/local/v1/tasks-clear-finished", {
    method: "POST",
  });
  return data.removed;
}

export async function retryCheckpoint(id: string): Promise<{ ok: boolean; note?: string }> {
  return await localJson<{ ok: boolean; note?: string }>(`/local/v1/tasks/${id}/checkpoint`, {
    method: "POST",
  });
}

export async function controlTask(
  id: string,
  action: "directive" | "directive-immediate" | "pause" | "resume" | "stop" | "approve-waiting",
  text = "",
): Promise<void> {
  await localJson<OkResponse>(`/local/v1/tasks/${id}/control`, {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ action, text }),
  });
}

export async function getActivity(): Promise<ActivitySnapshot> {
  return await localJson<ActivitySnapshot>("/local/v1/activity");
}

export interface GatewaySettings {
  mode: Mode;
  tiers: Record<string, ToolTier>;
}

export async function setMode(mode: Mode): Promise<GatewaySettings> {
  return localJson<GatewaySettings>("/local/v1/settings", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ mode }),
  });
}

export async function setToolTier(
  tool: string,
  tier: ToolTier,
): Promise<GatewaySettings> {
  return localJson<GatewaySettings>("/local/v1/settings", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ tool, tier }),
  });
}

// Console (local UI only, /local/v1/): run a command under a token
// picked by name, job history, audit log, file browsing, the 1MCP
// tool list, and connection details. The frontend never holds a
// token plaintext; exec submissions carry only the token id.
export interface JobView {
  job_id: string;
  token_id: string;
  mode: string;
  program: string;
  args: string[];
  command: string;
  cwd: string;
  root: string;
  timeout_sec: number;
  status: string;
  created_at: string;
  output: string;
  exit_code?: number;
  launcher_error: boolean;
}

export async function listJobs(): Promise<{
  jobs: JobView[];
  version: number;
  /* Present when live jobs exist but audit history could not be
   * read: the list is then missing pre-restart runs, and the UI
   * must say so instead of presenting a partial list as whole. */
  history_error?: string;
}> {
  return await localJson<{
    jobs: JobView[];
    version: number;
    history_error?: string;
  }>("/local/v1/jobs");
}

export interface AuditEntry {
  time: string;
  token_id: string;
  op: string;
  detail: string;
  result: string;
}

export async function getLogs(limit = 200): Promise<{
  entries: AuditEntry[];
  count: number;
}> {
  return await localJson<{
    entries: AuditEntry[];
    count: number;
  }>(`/local/v1/logs?limit=${limit}`);
}

export interface ToolInfo {
  name: string;
  group: string;
}

export interface GatewayTool {
  name: string;
  tier: ToolTier;
  locked?: boolean;
}

export async function listTools(): Promise<{
  gateway: GatewayTool[];
  total: number;
  groups: Record<string, number>;
  tools: ToolInfo[];
}> {
  return await localJson<{
    gateway: GatewayTool[];
    total: number;
    groups: Record<string, number>;
    tools: ToolInfo[];
  }>("/local/v1/tools");
}

export interface ConnectionInfo {
  gateway_addr: string;
  version: string;
  api_version: string;
  data_dir: string;
  roots: string[];
  mcp: {
    endpoint: string;
    reachable: boolean;
    tools?: number;
    error?: string;
  };
  easytier?: { addr: string; listening: boolean; paused: boolean };
}

export async function getConnection(): Promise<ConnectionInfo> {
  return await localJson<ConnectionInfo>("/local/v1/connection");
}

export interface OnboardStatus {
  done: boolean;
  easytier?: { addr: string; listening: boolean; paused: boolean };
  mcp: { reachable: boolean; tools: number; upgrade?: string };
  autostart: boolean;
  roots: string[];
}

export async function getOnboardStatus(): Promise<OnboardStatus> {
  return await localJson<OnboardStatus>("/local/v1/onboard/status");
}


