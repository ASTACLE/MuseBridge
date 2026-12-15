import { useCallback, useEffect, useRef, useState } from "react";
import {
  ArrowUpIcon, CheckIcon, ChevronDownIcon, FolderIcon,
  PauseIcon, PlayIcon, PlusIcon, ShieldCheckIcon, SquareIcon, TimerIcon,
} from "lucide-react";
import { controlTask, getJson, postJson, type OkResponse, type TaskInfo } from "@/lib/api";
import { errorText } from "@/lib/errors";
import { cn } from "@/lib/utils";
import { useConfirm } from "@/components/confirm-dialog";
import { elapsedMs, useNow } from "@/components/task-stream";
import { TASK_STATUS_LABEL } from "@/lib/task-status";
import { StatusDot } from "@/components/status-dot";
import { Button } from "@/components/ui/button";
import { draftKey } from "@/lib/interaction";

/* Bottom control capsule, Muse form (2026-12-14 user final):
 * full-width filled input bar like Muse's composer — elapsed
 * clock left (where Muse has +), correction input middle,
 * stop / pause / auto-approve / workspace right. Typing hides
 * stop+pause and folds auto+workspace away, leaving send;
 * send queues for next report/tool call, long-press sends
 * immediately (cancels running commands). No centered chevron
 * above the bar: Muse mobile has none there (composer sits
 * directly above the bottom nav), so the capsule is resident;
 * old three-dot fold and the bare chevron are both gone.
 * Stop solid primary, pause outlined weak. Size/surface/
 * shadow come from the floating-capsule tokens in index.css
 * (--capsule-height/--capsule-btn/--float-surface/
 * --shadow-float, Muse web composer size), shared with the
 * bottom nav and the jump pill so edges align. */

function clockElapsed(task: TaskInfo, toMs: number): string {
  const sec = Math.floor(elapsedMs(task, toMs) / 1000);
  const h = Math.floor(sec / 3600), m = Math.floor((sec % 3600) / 60), ss = sec % 60;
  const mm = h > 0 ? String(m).padStart(2, "0") : String(m);
  return `${h > 0 ? h + ":" : ""}${mm}:${String(ss).padStart(2, "0")}`;
}

export function ControlBar({ task, onSent }: { task: TaskInfo; onSent?: () => void }) {
  const confirm = useConfirm();
  const now = useNow(1000);
  const [busy, setBusy] = useState(false);
  const [msg, setMsg] = useState("");
  const [menu, setMenu] = useState(false);
  const [wsOpen, setWsOpen] = useState(false);
  const [mode, setMode] = useState<"ask" | "auto" | "full" | null>(null);
  const [roots, setRoots] = useState<string[] | null>(null);
  const [folders, setFolders] = useState<string[] | null>(null);
  const [workspaceBase, setWorkspaceBase] = useState("");
  const [loadError, setLoadError] = useState("");
  const [text, setText] = useState(() => { try { return localStorage.getItem(draftKey(task.id)) ?? ""; } catch { return ""; } }); // 草稿保存切页不丢
  const longPress = useRef<number | null>(null);
  const longFired = useRef(false);
  /* A pointer press is handled on pointerup (or by the long-press
   * timer); the click the browser fires right after must not send
   * a second time. Keyboard / assistive-tech activation produces
   * only a click, so onClick is the keyboard path and this flag
   * tells the two apart. Cleared on any keydown on the button so
   * a pointer press released outside can never eat a later
   * keyboard activation. */
  const suppressClick = useRef(false);
  useEffect(() => () => {
    if (longPress.current) window.clearTimeout(longPress.current);
  }, []);

  const load = useCallback(() => {
    getJson<{ approval_mode?: string; auto_continue?: boolean }>("/local/v1/settings")
      .then((d) => {
        setMode(d.approval_mode === "auto" || d.approval_mode === "full" ? d.approval_mode : d.auto_continue ? "auto" : "ask");
        setLoadError("");
      })
      .catch((e: unknown) => setLoadError(`审批档位没读到：${errorText(e)}`));
    getJson<{ accounts?: { id: string; roots?: string[] }[]; workspace_base?: string }>("/local/v1/accounts")
      .then((d) => {
        const a = (d.accounts ?? []).find((x) => x.id === task.token_id);
        setRoots(a?.roots ?? []);
        if (d.workspace_base) setWorkspaceBase(d.workspace_base);
      })
      .catch((e: unknown) => setLoadError(`工作区没读到：${errorText(e)}`));
    getJson<{ folders?: string[] }>("/local/v1/workspaces")
      .then((d) => setFolders(d.folders ?? []))
      .catch((e: unknown) => setLoadError(`项目文件夹没读到：${errorText(e)}`));
  }, [task.token_id]);
  useEffect(() => { load(); }, [load]);
  useEffect(() => { if (menu) load(); }, [menu, load]);
  useEffect(() => {
    if (!menu) return;
    const onKey = (e: KeyboardEvent) => {
      if (e.key === "Escape") { setMenu(false); setWsOpen(false); }
    };
    document.addEventListener("keydown", onKey);
    return () => document.removeEventListener("keydown", onKey);
  }, [menu]);

  const finished = ["done", "stopped", "stalled", "closeable"].includes(task.status);

  const flash = (m: string) => { setMsg(m); setTimeout(() => setMsg(""), 2500); };
  const act = async (action: "pause" | "resume" | "stop" | "approve-waiting") => {
    setBusy(true); setMsg(action === "pause" ? "正在暂停，进度保留…" : action === "stop" ? "正在停止，已改文件保留…" : action === "resume" ? "正在恢复…" : "");
    try { await controlTask(task.id, action, ""); }
    catch (err) { flash(errorText(err, "操作失败")); }
    finally { setBusy(false); setTimeout(() => setMsg(""), 2500); }
  };
  const send = async (immediate: boolean) => {
    const t = text.trim();
    if (!t || busy || (finished && task.status !== "done")) return;
    setBusy(true);
    try {
      await controlTask(task.id, immediate ? "directive-immediate" : "directive", t);
      setText((cur) => { if (cur.trim() === t) { try { localStorage.removeItem(draftKey(task.id)); } catch { /* ignore */ } return ""; } return cur; }); onSent?.();
      flash(finished ? "后续指令已排队，Muse 下次汇报时送达" : immediate ? "已立即纠偏，正在跑的命令已取消" : "纠偏已排队，Muse 下次汇报或调工具时送达");
    } catch (err) { flash(errorText(err, "发送失败")); }
    finally { setBusy(false); }
  };
  const setApprovalMode = async (next: "ask" | "auto" | "full") => {
    if (mode === null || next === mode) return;
    if (next === "full" && !(await confirm({
      key: "full-access",
      title: "开启完全允许？",
      description: "多数动作不问直接放行，包括删除和联网发数据；仍弹卡问你：读受保护路径、越界、跨节点。deny 硬线直接拒绝，沙箱开关独立不变。随时可切回。",
      confirmLabel: "开启完全允许", destructive: true,
    }))) return;
    try {
      await postJson<OkResponse>("/local/v1/settings", { approval_mode: next });
      setMode(next);
      flash(next === "full" ? "完全允许已开：多数不问；读受保护路径/越界/跨节点仍弹卡，deny 硬线直接拒绝"
        : next === "auto" ? "自动审查：明确安全直接批，灰区独立审查，敏感等你"
        : "默认审批：越界都问你");
    } catch (e) { flash(errorText(e)); }
  };
  const setWorkspace = async (rel: string) => {
    try {
      await postJson<OkResponse>(`/local/v1/accounts/${task.token_id}/update`, { roots: rel ? [rel] : [] });
      flash(rel ? `这个账号的工作区已切到 ${rel}` : "这个账号的工作区已切到全部项目");
      setWsOpen(false); load();
    } catch (e) { flash(errorText(e)); }
  };
  const pickFolder = async () => {
    flash("已弹出文件夹选择框…");
    try {
      const d = await postJson<{ cancelled?: boolean; workspace?: string }>("/local/v1/workspaces/pick", {});
      if (d.cancelled) { flash("没选文件夹"); return; }
      await setWorkspace(d.workspace ?? "");
    } catch (e) { flash(errorText(e)); }
  };
  const rootLabel = roots === null
    ? loadError ? "读取失败" : "加载中…"
    : roots.length === 0 ? "全部项目" : roots.map((r) => {
    const norm = r.replace(/[\\/]+$/, "");
    if (workspaceBase && norm.toLowerCase() === workspaceBase.replace(/[\\/]+$/, "").toLowerCase()) return "全部项目";
    return norm.split(/[\\/]/).pop() || norm;
  }).join("、");

  const pendingDirectives = task.directives?.filter((d) => d.source !== "stall-feedback").length ?? 0;
  const waiting = task.status === "waiting";
  const paused = task.status === "paused";
  const statusWord = TASK_STATUS_LABEL[task.status];
  const clock = clockElapsed(task, finished && task.finished_at ? new Date(task.finished_at).getTime() : waiting && task.waiting_since ? new Date(task.waiting_since).getTime() : now);
  const typing = text.trim().length > 0 && !(finished && task.status !== "done");
  const iconBtn = "mb-capsule-btn mb-hit mb-hit-6 inline-flex shrink-0 items-center justify-center rounded-full text-muted-foreground transition hover:text-foreground mb-press disabled:opacity-50";
  const menuItem = "h-auto w-full justify-start gap-2 rounded-full px-3 py-2 text-left font-normal";

  return (
    <div className="pointer-events-none relative w-full">
      {!menu && msg && (
        <p className="pointer-events-none absolute -top-6 left-1/2 w-max max-w-xs -translate-x-1/2 text-center text-xs text-muted-foreground">{msg}</p>
      )}
      {pendingDirectives > 0 && (
        <p className="pointer-events-none absolute -top-6 left-1/2 w-max max-w-xs -translate-x-1/2 text-center text-xs text-warn-foreground">
          有 {pendingDirectives} 条{finished ? "后续指令" : "纠偏"}待送达
        </p>
      )}
      <div
        data-mb-capsule-bar=""
        className="mb-capsule-bar pointer-events-auto relative flex items-center gap-1 rounded-full pr-2 pl-4"
      >
        <span className="flex shrink-0 items-center gap-2" title={`${statusWord} ${clock}`} aria-label={`${statusWord}，已用时 ${clock}`}>
          <StatusDot status={task.status} />
          <span className="mb-capsule-clock-text text-sm font-medium whitespace-nowrap tabular-nums">{clock}</span>
        </span>
        <input
          value={text}
          onChange={(e) => { setText(e.target.value); try { localStorage.setItem(draftKey(task.id), e.target.value); } catch { /* ignore */ } }}
          onKeyDown={(e) => {
            if (e.key === "Enter" && !e.nativeEvent.isComposing) {
              e.preventDefault();
              void send(false);
            }
          }}
          placeholder={finished ? (task.status === "done" ? "后续指令…" : "任务已结束") : "纠偏…"} disabled={finished && task.status !== "done"}
          aria-label={finished ? "后续指令输入" : "纠偏输入"}
          className="h-full min-w-0 flex-1 bg-transparent px-2 text-sm outline-none placeholder:text-muted-foreground"
        />
        {typing ? (
          <button
            type="button"
            disabled={busy}
            aria-label={finished ? "发送后续指令" : "发送纠偏（长按或按住 Shift 激活立即发送）"}
            title={finished ? "发送后续指令（排队送达）" : "发送（排队送达）；长按或 Shift+回车立即纠偏"}
            className="mb-anim-control mb-capsule-btn mb-hit mb-hit-6 inline-flex shrink-0 items-center justify-center rounded-full bg-primary text-primary-foreground transition hover:bg-primary/90 mb-press disabled:opacity-50"
            onKeyDown={() => { suppressClick.current = false; }}
            onClick={(e) => {
              /* Keyboard Enter/Space and assistive tech land here
               * (native button activation); pointer presses were
               * already handled on pointerup / long-press and set
               * suppressClick. Shift is the keyboard equivalent of
               * long-press: send immediately instead of queueing.
               * Focus ring comes from the global :focus-visible
               * rule in index.css, shared by capsule buttons. */
              if (suppressClick.current) { suppressClick.current = false; return; }
              void send(e.shiftKey && !finished);
            }}
            onPointerDown={() => {
              longFired.current = false;
              suppressClick.current = false;
              longPress.current = window.setTimeout(() => {
                longFired.current = true;
                void send(true);
              }, 550);
            }}
            onPointerUp={() => {
              if (longPress.current) window.clearTimeout(longPress.current);
              suppressClick.current = true;
              if (!longFired.current) void send(false);
            }}
            onPointerCancel={() => {
              if (longPress.current) window.clearTimeout(longPress.current);
              longFired.current = false;
            }}
            onPointerLeave={() => {
              if (longPress.current) window.clearTimeout(longPress.current);
            }}
          >
            <ArrowUpIcon className="size-4" />
          </button>
        ) : (
          <span key="controls" className="mb-anim-control flex shrink-0 items-center gap-1">
            {!finished && (<>
            <button
              type="button" disabled={busy} aria-label="停止" title="停止"
              className="mb-capsule-btn mb-hit mb-hit-6 inline-flex shrink-0 items-center justify-center rounded-full bg-primary text-primary-foreground transition hover:bg-primary/90 mb-press disabled:opacity-50"
              onClick={async () => {
                if (await confirm({ key: "stop-task", title: "停止这个任务？", description: "不可逆：后续写文件/跑命令会被拒绝，正在跑的命令会被取消。保留：已改文件和任务记录不动。", confirmLabel: "停止", destructive: true })) void act("stop");
              }}
            >
              <SquareIcon className="size-3 fill-current" />
            </button>
            {waiting && !task.waiting_auto_at ? (
              <button type="button" disabled={busy} onClick={() => void act("approve-waiting")}
                aria-label="确认继续" title="确认继续" className={cn(iconBtn, "border text-primary hover:text-primary")}>
                <PlayIcon className="size-4 fill-current" />
              </button>
            ) : paused ? (
              <button type="button" disabled={busy} onClick={() => void act("resume")}
                aria-label="恢复" title="恢复" className={cn(iconBtn, "border text-primary hover:text-primary")}>
                <PlayIcon className="size-4 fill-current" />
              </button>
            ) : waiting ? (
              <span className="mb-capsule-btn inline-flex shrink-0 items-center justify-center text-muted-foreground"
                title="自动审批已开，倒计时结束自动继续" aria-label="自动审批倒计时中">
                <TimerIcon className="size-4" />
              </span>
            ) : (
              <button type="button" disabled={busy} onClick={() => void act("pause")}
                aria-label="暂停" title="暂停" className={cn(iconBtn, "border")}>
                <PauseIcon className="size-4" />
              </button>
            )}
            </>)}
            {!finished && (<>
            <button
              type="button"
              aria-label="审批档位和工作区"
              title={mode === "full" ? "完全允许已开：多数不问；读受保护路径/越界/跨节点仍弹卡，deny 硬线直接拒绝" : "审批档位 / 工作区"}
              aria-expanded={menu}
              aria-haspopup="menu"
              onClick={() => { setMenu(!menu); if (menu) setWsOpen(false); if (!menu) load(); }}
              className={cn(iconBtn, menu && "bg-muted text-foreground", mode === "full" && "bg-warn-bg text-warn-foreground hover:text-warn-foreground")}
            >
              <ShieldCheckIcon className="size-4" />
            </button>
            <button
              type="button"
              aria-label="工作区"
              title="工作区"
              onClick={() => { setMenu(true); setWsOpen(true); load(); }}
              className={iconBtn}
            >
              <FolderIcon className="size-4" />
            </button>
            </>)}
          </span>
        )}
        {menu && (
          <>
            <div data-mb-pill-menu-overlay="" className="pointer-events-auto fixed inset-0 z-40" onClick={() => { setMenu(false); setWsOpen(false); }} />
            <div data-mb-pill-menu="" className="animate-pop-in pointer-events-auto absolute right-0 bottom-full z-50 mb-2 w-64 overflow-hidden rounded-xl border bg-background py-1 shadow-panel">
              <div className="flex flex-col px-1 py-1" role="radiogroup" aria-label="审批档位">
                {([
                  ["ask", "默认审批", "越界问你"],
                  ["auto", "自动审查", "规则+独立 Muse 审查"],
                  ["full", "完全允许", "多数不问；读受保护路径/越界/跨节点仍弹卡，deny 硬线直接拒绝"],
                ] as const).map(([value, label, desc]) => (
                  <Button key={value} type="button" variant="ghost" role="radio" aria-checked={mode === value}
                    className={menuItem} disabled={mode === null}
                    onClick={() => void setApprovalMode(value)}>
                    <ShieldCheckIcon className={cn("size-4 shrink-0", value === "full" ? "text-warn-foreground" : "text-muted-foreground")} />
                    <span className="min-w-0 flex-1">
                      <span className={cn("block text-sm", mode === value && "font-medium", value === "full" && "text-warn-foreground")}>{label}</span>
                      <span className="block text-xs leading-snug text-muted-foreground">{desc}</span>
                    </span>
                    {mode === value && <CheckIcon className="size-4 shrink-0 text-primary" />}
                  </Button>
                ))}
                {mode === null && <p className="px-3 py-1 text-xs text-muted-foreground">{loadError ? "审批档位读取失败" : "加载中…"}</p>}
              </div>
              <Button type="button" variant="ghost" className={menuItem} disabled={roots === null} onClick={() => setWsOpen(!wsOpen)}
                title="只对这个账号生效：它只能在选中的项目文件夹里干活，不影响其他账号">
                <FolderIcon className="size-4 shrink-0 text-muted-foreground" />
                <span className="min-w-0 flex-1 truncate">工作区：{rootLabel}</span>
                <ChevronDownIcon className={cn("size-3.5 shrink-0 opacity-60 transition-transform", wsOpen && "rotate-180")} />
              </Button>
              {wsOpen && (
                <div className="animate-pop-in max-h-56 overflow-auto border-t bg-muted/30 py-1">
                  <Button type="button" variant="ghost" className={menuItem} onClick={() => void setWorkspace("")}>
                    <FolderIcon className="size-4 shrink-0 text-muted-foreground" /><span className="flex-1">全部项目</span>
                    {rootLabel === "全部项目" && <CheckIcon className="size-4 text-primary" />}
                  </Button>
                  {folders === null && (
                    <p className="px-3 py-2 text-sm text-muted-foreground">
                      {loadError ? "项目文件夹没读到，点下面重试。" : "正在加载项目文件夹…"}
                    </p>
                  )}
                  {(folders ?? []).map((f) => (
                    <Button key={f} type="button" variant="ghost" className={menuItem} onClick={() => void setWorkspace(f)} title={f}>
                      <FolderIcon className="size-4 shrink-0 text-muted-foreground" />
                      <span className="min-w-0 flex-1 truncate">{f}</span>
                      {rootLabel === f && <CheckIcon className="size-4 shrink-0 text-primary" />}
                    </Button>
                  ))}
                  <Button type="button" variant="ghost" className={menuItem} onClick={() => void pickFolder()}>
                    <PlusIcon className="size-4 shrink-0" /><span className="min-w-0 flex-1 truncate" title="添加工作区（只对这个账号生效）">添加工作区…</span>
                  </Button>
                </div>
              )}
              {loadError && (
                <div className="flex items-center gap-2 border-t px-3 py-2">
                  <p className="flex-1 text-xs text-bad-foreground">{loadError}</p>
                  <Button type="button" size="sm" variant="outline" onClick={load}>重试</Button>
                </div>
              )}
              {msg && <p className="border-t px-3 py-2 text-xs text-muted-foreground">{msg}</p>}
            </div>
          </>
        )}
      </div>
  </div>
  );
}
