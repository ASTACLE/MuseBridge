// api.ts: calls the local backend only. It never talks to 1MCP or
// Tailscale directly, and never stores a token in plaintext.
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

const inflight = new Map<string, Promise<unknown>>();
export async function cachedJson<T = unknown>(path: string): Promise<T> {
  try { const c = sessionStorage.getItem("mb-cache:" + path); if (c) { void fetch(path).then(r=>r.json()).then(d=>sessionStorage.setItem("mb-cache:"+path,JSON.stringify(d))).catch(()=>{}); return JSON.parse(c) as T; } } catch { /* cache unavailable */ }
  const d = await localJson(path);
  try { sessionStorage.setItem("mb-cache:" + path, JSON.stringify(d)); } catch { /* cache unavailable */ }
  return d as T;
}
// Backend errors all share one shape: {"error": msg, "code": stable}.
// Show the human message; fall back to raw text for anything else.
export async function errorMessage(res: Response): Promise<string> {
  const text = await res.text();
  try {
    const body = JSON.parse(text) as { error?: string };
    if (body.error) return body.error;
  } catch { /* not JSON, use raw text */ }
  return text.trim() || res.statusText;
}

async function localJson(path: string, init?: RequestInit): Promise<unknown> {
  if (!init?.method || init.method === "GET") {
    const hit = inflight.get(path); if (hit) return hit;
    const pr = (async () => { const res = await fetch(path, init); if (!res.ok) throw new Error(await errorMessage(res)); return res.json(); })();
    inflight.set(path, pr); try { return await pr; } finally { inflight.delete(path); }
  }
  const res = await fetch(path, init);
  if (!res.ok) throw new Error(await errorMessage(res));
  return (await res.json()) as unknown;
}

export async function listTokens(): Promise<TokenInfo[]> {
  const data = (await localJson("/local/v1/tokens")) as { tokens: TokenInfo[] };
  return data.tokens;
}

export type Mode = "strict" | "standard" | "loose";
export type ToolTier = "allow" | "ask" | "block";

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
  directives?: { text: string; at: string }[];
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
  next_step?: string;
}

export interface ActivitySnapshot {
  mode: Mode;
  report_ttl_min: number;
  reports: ProgressReport[];
  events: ActivityEvent[];
  version: number;
  bytes_last_min: number;
  tasks: TaskInfo[];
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
  return (await localJson(`/local/v1/tasks/${id}/changes`)) as {
    undoable: boolean;
    note?: string;
    changes: TaskChange[];
    diff?: string;
  };
}

export async function undoTask(id: string): Promise<void> {
  await localJson(`/local/v1/tasks/${id}/undo`, { method: "POST" });
}

export async function deleteTask(id: string): Promise<void> {
  await localJson(`/local/v1/tasks/${id}/delete`, { method: "POST" });
}

export async function clearFinishedTasks(): Promise<number> {
  const data = (await localJson("/local/v1/tasks-clear-finished", {
    method: "POST",
  })) as { removed: number };
  return data.removed;
}

export async function retryCheckpoint(id: string): Promise<{ ok: boolean; note?: string }> {
  return (await localJson(`/local/v1/tasks/${id}/checkpoint`, {
    method: "POST",
  })) as { ok: boolean; note?: string };
}

export async function controlTask(
  id: string,
  action: "directive" | "pause" | "resume" | "stop" | "approve-waiting",
  text = "",
): Promise<void> {
  await localJson(`/local/v1/tasks/${id}/control`, {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ action, text }),
  });
}

export async function getActivity(): Promise<ActivitySnapshot> {
  return (await localJson("/local/v1/activity")) as ActivitySnapshot;
}

export interface GatewaySettings {
  mode: Mode;
  tiers: Record<string, ToolTier>;
}

export async function setMode(mode: Mode): Promise<GatewaySettings> {
  return (await localJson("/local/v1/settings", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ mode }),
  })) as GatewaySettings;
}

export async function setToolTier(
  tool: string,
  tier: ToolTier,
): Promise<GatewaySettings> {
  return (await localJson("/local/v1/settings", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ tool, tier }),
  })) as GatewaySettings;
}

// Console (local UI only, /local/v1/): run a command under a token
// picked by name, job history, audit log, file browsing, the 1MCP
// tool list, and connection details. The frontend never holds a
// token plaintext; exec submissions carry only the token id.
export interface ExecView {
  job_id: string;
  status: string;
  output: string;
  exit_code?: number;
  launcher_error: boolean;
}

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
}> {
  return (await localJson("/local/v1/jobs")) as {
    jobs: JobView[];
    version: number;
  };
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
  return (await localJson(`/local/v1/logs?limit=${limit}`)) as {
    entries: AuditEntry[];
    count: number;
  };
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
  return (await localJson("/local/v1/tools")) as {
    gateway: GatewayTool[];
    total: number;
    groups: Record<string, number>;
    tools: ToolInfo[];
  };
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
}

export async function getConnection(): Promise<ConnectionInfo> {
  return (await localJson("/local/v1/connection")) as ConnectionInfo;
}

export interface OnboardStatus {
  done: boolean;
  easytier?: { addr: string; listening: boolean; paused: boolean };
  gateway_url?: string;
  tailscale: {
    installed: boolean;
    running: boolean;
    dns_name: string;
    serve_gateway: boolean;
    serve_mcp: boolean;
  };
  mcp: { reachable: boolean; tools: number; upgrade?: string };
  autostart: boolean;
  roots: string[];
}

export async function getOnboardStatus(): Promise<OnboardStatus> {
  const res = await fetch("/local/v1/onboard/status");
  if (!res.ok) throw new Error("读取引导状态失败");
  return res.json();
}

export async function onboardServe(): Promise<void> {
  const res = await fetch("/local/v1/onboard/serve", { method: "POST" });
  if (!res.ok) {
    const body = await res.json().catch(() => ({}));
    throw new Error(body.error ?? "挂内网映射失败");
  }
}

