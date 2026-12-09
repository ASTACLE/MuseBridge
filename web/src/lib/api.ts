// api.ts: calls the local backend only. It never talks to 1MCP or
// Tailscale directly, and never stores a token in plaintext.
export interface Health {
  ok: boolean;
  version: string;
}

export async function getHealth(): Promise<Health> {
  const res = await fetch("/api/v1/health");
  if (!res.ok) {
    throw new Error(`health request failed: ${res.status}`);
  }
  return (await res.json()) as Health;
}

// Token management (local UI only, /local/v1/): the plaintext is
// returned only by create/rotate, shown once, and never stored.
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

export interface TokenCreated extends TokenInfo {
  plaintext: string;
  pairing?: string;
}

async function localJson(path: string, init?: RequestInit): Promise<unknown> {
  const res = await fetch(path, init);
  if (!res.ok) {
    const text = await res.text();
    throw new Error(`${res.status}: ${text || res.statusText}`);
  }
  return (await res.json()) as unknown;
}

export async function listTokens(): Promise<TokenInfo[]> {
  const data = (await localJson("/local/v1/tokens")) as { tokens: TokenInfo[] };
  return data.tokens;
}

export async function createToken(req: {
  name: string;
  scopes: TokenScopes;
  roots: string[];
}): Promise<TokenCreated> {
  return (await localJson("/local/v1/tokens", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({
      name: req.name,
      search: req.scopes.search,
      read: req.scopes.read,
      write: req.scopes.write,
      exec: req.scopes.exec,
      roots: req.roots,
    }),
  })) as TokenCreated;
}

export async function rotateToken(id: string): Promise<TokenCreated> {
  return (await localJson(`/local/v1/tokens/${id}/rotate`, {
    method: "POST",
  })) as TokenCreated;
}

export async function setTokenStatus(
  id: string,
  status: "active" | "disabled",
): Promise<TokenInfo> {
  const action = status === "disabled" ? "disable" : "enable";
  return (await localJson(`/local/v1/tokens/${id}/${action}`, {
    method: "POST",
  })) as TokenInfo;
}

export async function revokeToken(id: string): Promise<void> {
  await localJson(`/local/v1/tokens/${id}/revoke`, { method: "DELETE" });
}

// Activity (local UI only, /local/v1/): progress reports, the live
// event feed, strictness mode and per-tool tiers. Approval belongs
// to the Muse app; the gateway enforces report-or-no-call + tiers.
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
  status: "running" | "done" | "paused" | "stopped";
  directives?: { text: string; at: string }[];
  waiting?: string;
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
  await localJson(`/local/v1/tasks/${id}`, { method: "DELETE" });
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
  action: "directive" | "pause" | "resume" | "stop",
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

export async function getSettings(): Promise<GatewaySettings> {
  return (await localJson("/local/v1/settings")) as GatewaySettings;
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

export async function submitLocalExec(req: {
  token_id: string;
  root: string;
  cwd: string;
  mode: string;
  program: string;
  args: string[];
  command: string;
  timeout_sec: number;
  wait_ms: number;
}): Promise<ExecView> {
  return (await localJson("/local/v1/exec", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(req),
  })) as ExecView;
}

export async function getLocalExec(
  id: string,
  waitMs = 20000,
): Promise<ExecView> {
  return (await localJson(
    `/local/v1/exec/${id}?wait_ms=${waitMs}`,
  )) as ExecView;
}

export async function cancelLocalExec(
  id: string,
): Promise<{ ok: boolean; status: string }> {
  return (await localJson(`/local/v1/exec/${id}/cancel`, {
    method: "POST",
  })) as { ok: boolean; status: string };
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

export interface FileEntry {
  name: string;
  type: "file" | "dir";
  size?: number;
  mtime?: string;
}

export async function listFiles(
  root: string,
  path: string,
  withSizes = false,
): Promise<{ entries: FileEntry[]; truncated: boolean }> {
  const q = new URLSearchParams({ root, path });
  if (withSizes) q.set("with_sizes", "1");
  return (await localJson(`/local/v1/files/list?${q}`)) as {
    entries: FileEntry[];
    truncated: boolean;
  };
}

export async function readLocalFile(
  root: string,
  path: string,
): Promise<{
  content: string;
  edit_version: string;
  size: number;
  truncated: boolean;
}> {
  const q = new URLSearchParams({ root, path });
  return (await localJson(`/local/v1/files/read?${q}`)) as {
    content: string;
    edit_version: string;
    size: number;
    truncated: boolean;
  };
}

export interface SearchResult {
  path: string;
  name: string;
  size?: number;
  mtime?: string;
}

export async function searchLocalFiles(req: {
  root: string;
  path: string;
  name: string;
  extensions?: string[];
  limit?: number;
  cursor?: string;
  mode?: string;
}): Promise<{ results: SearchResult[]; cursor: string }> {
  return (await localJson("/local/v1/files/search", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(req),
  })) as { results: SearchResult[]; cursor: string };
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

export interface OnboardToken {
  token_id: string;
  name: string;
  gateway_url: string;
  text: string;
}

export async function onboardToken(name: string): Promise<OnboardToken> {
  const res = await fetch("/local/v1/onboard/token", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ name }),
  });
  if (!res.ok) {
    const body = await res.json().catch(() => ({}));
    throw new Error(body.error ?? "生成失败");
  }
  return res.json();
}

export interface OnboardVerify {
  reported: boolean;
  listed: boolean;
  connected: boolean;
}

export async function onboardVerify(tokenId: string): Promise<OnboardVerify> {
  const res = await fetch(
    `/local/v1/onboard/verify?token_id=${encodeURIComponent(tokenId)}`,
  );
  if (!res.ok) throw new Error("读取验证状态失败");
  return res.json();
}

export async function onboardAutostart(enabled: boolean): Promise<boolean> {
  const res = await fetch("/local/v1/onboard/autostart", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ enabled }),
  });
  if (!res.ok) throw new Error("设置开机自启失败");
  return (await res.json()).autostart;
}

export async function onboardDone(): Promise<void> {
  await fetch("/local/v1/onboard/done", { method: "POST" });
}
