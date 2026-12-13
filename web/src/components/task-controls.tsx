import { useCallback, useEffect, useLayoutEffect, useRef, useState } from "react";
import {
  CheckIcon, ChevronDownIcon, FolderIcon, MoreHorizontalIcon,
  PauseIcon, PlayIcon, PlusIcon, SquareIcon,
} from "lucide-react";
import { controlTask, getJson, postJson, type TaskInfo } from "@/lib/api";
import { cn } from "@/lib/utils";
import { useConfirm } from "@/components/confirm-dialog";
import { elapsedMs, useNow } from "@/components/task-stream";
import { TASK_STATUS_DOT } from "@/lib/task-status";
import { Button } from "@/components/ui/button";
import { Switch } from "@/components/ui/switch";

/* Bottom control pill: one frosted floating pill holding status
 * dot + word + clock, pause as a quiet segment, stop as the accent
 * button. The overflow menu (restored 2026-12-13 from the pre-
 * layout-rework pill, commit cad99bd) manages auto-approve and the
 * task account's workspace, applying immediately. */

function clockElapsed(task: TaskInfo, toMs: number): string {
  const sec = Math.floor(elapsedMs(task, toMs) / 1000);
  const h = Math.floor(sec / 3600), m = Math.floor((sec % 3600) / 60), ss = sec % 60;
  const mm = h > 0 ? String(m).padStart(2, "0") : String(m);
  return `${h > 0 ? h + ":" : ""}${mm}:${String(ss).padStart(2, "0")}`;
}

export function ControlBar({ task, collapsed = false, maxWidth, onNaturalWidth }: { task: TaskInfo; collapsed?: boolean; maxWidth?: number; onNaturalWidth?: (w: number) => void }) {
  // Morph measurement: the pill row animates its width between
  // the 36px round button and its natural width. Size/shape
  // match the top task tab (h-9, rounded-full, bg-secondary,
  // text-sm) plus the floating shadow. The expanded capsule
  // sits centered; the folded round button stays at the
  // bottom right, overlapping the expanded capsule's bottom
  // line (2026-12-13 Xiaowen correction). The parent positions
  // the shell from the natural width reported here.
  const contentRef = useRef<HTMLDivElement>(null);
  const [naturalW, setNaturalW] = useState(0);
  const lastW = useRef(0);
  // Measure after EVERY render, not via ResizeObserver: the row is
  // w-full under the width cap, so its box does not change when
  // content does (pause->resume swaps one button for two) and RO
  // never fires — the shell kept the stale width and clipped
  // buttons (independent review). Summing children is cheap.
  useLayoutEffect(() => {
    const el = contentRef.current;
    if (!el) return;
    const measure = () => {
      // 自然宽逐个子元素实测求和：封顶时状态文字会截断，容器
      // offsetWidth/scrollWidth 都不再是自然宽；文字按 scrollWidth
      // （完整文本宽）算，按钮按实际宽算，再加间距和左右内边距。
      const kids = [...el.children] as HTMLElement[];
      const gap = 8; // gap-2
      const w = kids.reduce((sum, k) => sum + Math.max(k.offsetWidth, k.scrollWidth), 0)
        + gap * Math.max(0, kids.length - 1) + 12 + 8; // pl-3 + pr-2
      if (w !== lastW.current) {
        lastW.current = w;
        setNaturalW(w);
        onNaturalWidth?.(w);
      }
    };
    measure();
  });
  const confirm = useConfirm();
  const now = useNow(1000);
  const [busy, setBusy] = useState(false);
  const [msg, setMsg] = useState("");
  const [menu, setMenu] = useState(false);
  const [wsOpen, setWsOpen] = useState(false);
  const [auto, setAuto] = useState<boolean | null>(null);
  const [roots, setRoots] = useState<string[] | null>(null);
  const [folders, setFolders] = useState<string[] | null>(null);
  const [workspaceBase, setWorkspaceBase] = useState("");
  const [loadError, setLoadError] = useState("");

  // Unknown must not render as 关 / 全部项目 / no folders, and the
  // switch stays disabled until the real value arrives.
  const load = useCallback(() => {
    getJson<{ auto_continue?: boolean }>("/local/v1/settings")
      .then((d) => { setAuto(!!d.auto_continue); setLoadError(""); })
      .catch((e: Error) => setLoadError(`自动审批状态没读到：${e.message}`));
    getJson<{ accounts?: { id: string; roots?: string[] }[]; workspace_base?: string }>("/local/v1/accounts")
      .then((d) => {
        const a = (d.accounts ?? []).find((x) => x.id === task.token_id);
        setRoots(a?.roots ?? []);
        if (d.workspace_base) setWorkspaceBase(d.workspace_base);
      })
      .catch((e: Error) => setLoadError(`工作区没读到：${e.message}`));
    getJson<{ folders?: string[] }>("/local/v1/workspaces")
      .then((d) => setFolders(d.folders ?? []))
      .catch((e: Error) => setLoadError(`项目文件夹没读到：${e.message}`));
  }, [task.token_id]);
  useEffect(() => { if (menu) load(); }, [menu, load]);
  const menuBtnRef = useRef<HTMLButtonElement>(null);
  useEffect(() => {
    if (!menu) return;
    const onKey = (e: KeyboardEvent) => {
      if (e.key === "Escape") { setMenu(false); setWsOpen(false); menuBtnRef.current?.focus(); }
    };
    document.addEventListener("keydown", onKey);
    return () => document.removeEventListener("keydown", onKey);
  }, [menu]);

  if (["done", "stopped", "stalled", "closeable"].includes(task.status)) return null;

  const flash = (m: string) => { setMsg(m); setTimeout(() => setMsg(""), 2500); };
  const act = async (action: "pause" | "resume" | "stop" | "approve-waiting") => {
    setBusy(true); setMsg("");
    try { await controlTask(task.id, action, ""); }
    catch (err) { flash(err instanceof Error ? err.message : "操作失败"); }
    finally { setBusy(false); }
  };
  const toggleAuto = async () => {
    if (auto === null) return;
    const next = !auto;
    try { await postJson("/local/v1/settings", { auto_continue: next }); setAuto(next); flash(next ? "自动审批已开" : "自动审批已关，等待确认都要你点头"); }
    catch (e) { flash((e as Error).message); }
  };
  const setWorkspace = async (rel: string) => {
    try {
      await postJson(`/local/v1/accounts/${task.token_id}/update`, { roots: rel ? [rel] : [] });
      flash(rel ? `这个账号的工作区已切到 ${rel}` : "这个账号的工作区已切到全部项目");
      setWsOpen(false); load();
    } catch (e) { flash((e as Error).message); }
  };
  const pickFolder = async () => {
    flash("已弹出文件夹选择框…");
    try {
      const d = await postJson("/local/v1/workspaces/pick", {});
      if (d.cancelled) { flash("没选文件夹"); return; }
      await setWorkspace(d.workspace ?? "");
    } catch (e) { flash((e as Error).message); }
  };
  const rootLabel = roots === null
    ? loadError ? "读取失败" : "加载中…"
    : roots.length === 0 ? "全部项目" : roots.map((r) => {
    const norm = r.replace(/[\\/]+$/, "");
    if (workspaceBase && norm.toLowerCase() === workspaceBase.replace(/[\\/]+$/, "").toLowerCase()) return "全部项目";
    return norm.split(/[\\/]/).pop() || norm;
  }).join("、");

  // Collapse really closes the menu state (not just hides it):
  // deriving menuOpen alone left menu=true, so re-expanding after
  // a wide/narrow switch resurrected the menu (independent review).
  if (collapsed && (menu || wsOpen)) { setMenu(false); setWsOpen(false); }
  const menuOpen = menu && !collapsed;
  const waiting = task.status === "waiting";
  const paused = task.status === "paused";
  const statusWord = waiting ? "等你确认" : paused ? "已暂停" : "运行中";
  const dot = TASK_STATUS_DOT[task.status].replace(" animate-pulse", "");
  const accentBtn = "mb-hit mb-hit-y8 inline-flex h-7 shrink-0 items-center gap-2 whitespace-nowrap rounded-full bg-primary px-3 text-sm font-medium text-primary-foreground transition hover:bg-primary/90 active:scale-95 disabled:opacity-50";
  // Stop is downgraded to outline/light-red （批3）: it must not
  // compete with the primary action, but stays visible in every
  // non-finished state including waiting/paused.
  const stopBtn = "mb-hit mb-hit-y8 inline-flex h-7 shrink-0 items-center gap-1 whitespace-nowrap rounded-full border border-bad/40 bg-bad-bg/60 px-3 text-sm text-bad-foreground transition hover:bg-bad-bg active:scale-95 disabled:opacity-50";
  const stopButton = (
    <button type="button" disabled={busy} className={stopBtn}
      onClick={async () => {
        if (await confirm({ key: "stop-task", title: "停止这个任务？", description: "后续写文件/跑命令会被拒绝，正在跑的命令会被取消。任务记录保留。", confirmLabel: "停止", destructive: true })) void act("stop");
      }}>
      <SquareIcon className="size-3 fill-current" />停止
    </button>
  );
  const menuItem = "h-auto w-full justify-start gap-2 rounded-lg px-3 py-2 text-left font-normal";
  return (
    <div className="relative flex shrink-0 flex-col items-center gap-1 self-center">
      {menuOpen && (
        <>
          <div data-mb-pill-menu-overlay="" className="fixed inset-0 z-40" onClick={() => { setMenu(false); setWsOpen(false); }} />
          <div data-mb-pill-menu="" className="absolute bottom-full left-1/2 z-50 mb-2 w-64 -translate-x-1/2 overflow-hidden rounded-xl border bg-background py-1 shadow-panel">
            <div className="flex items-center gap-2 px-3 py-2"
              title="已授权工作区的等待确认自动放行；删除/公开/凭据类仍要人工">
              <span className={cn("flex-1 text-sm", auto && "font-medium text-primary")}>
                自动审批：{auto === null ? (loadError ? "读取失败" : "加载中…") : auto ? "开" : "关"}
              </span>
              <Switch aria-label="自动审批" checked={!!auto} disabled={auto === null} onCheckedChange={() => void toggleAuto()} />
            </div>
            <Button type="button" variant="ghost" className={menuItem} disabled={roots === null} onClick={() => setWsOpen(!wsOpen)}
              title="只对这个账号生效：它只能在选中的项目文件夹里干活，不影响其他账号">
              <FolderIcon className="size-4 shrink-0 text-muted-foreground" />
              <span className="min-w-0 flex-1 truncate">工作区：{rootLabel}</span>
              <ChevronDownIcon className={cn("size-3.5 shrink-0 opacity-60 transition-transform", wsOpen && "rotate-180")} />
            </Button>
            {wsOpen && (
              <div className="max-h-56 overflow-auto border-t bg-muted/30 py-1">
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
                  <PlusIcon className="size-4 shrink-0" />添加工作区（只对这个账号生效）…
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
      <div
        data-mb-pill-shell=""
        style={{ width: collapsed ? 36 : Math.min(naturalW || 36, maxWidth || naturalW || 36) }}
        className="flex h-11 items-center overflow-hidden transition-all duration-200 motion-reduce:transition-none"
      >
        <div
          data-mb-pill-row=""
          ref={contentRef}
          aria-hidden={collapsed || undefined}
          inert={collapsed}
          className={cn(
            "flex h-9 w-full min-w-0 items-center gap-2 rounded-full bg-secondary pr-2 pl-3 shadow-float transition-all duration-200 motion-reduce:transition-none",
            collapsed ? "pointer-events-none scale-95 opacity-0" : "scale-100 opacity-100",
          )}
        >
        <span className={cn("size-2 shrink-0 rounded-full", dot, !paused && !waiting && "animate-pulse")} />
        <span className="min-w-0 flex-1 truncate text-sm font-medium whitespace-nowrap tabular-nums">
          {statusWord} {clockElapsed(task, waiting && task.waiting_since ? new Date(task.waiting_since).getTime() : now)}
        </span>
        {waiting && !task.waiting_auto_at ? (
          <>
            <button type="button" disabled={busy} onClick={() => void act("approve-waiting")} className={accentBtn}>
              <PlayIcon className="size-3.5" />确认继续
            </button>
            {stopButton}
          </>
        ) : paused ? (
          <>
            <button type="button" disabled={busy} onClick={() => void act("resume")} className={accentBtn}>
              <PlayIcon className="size-3.5" />恢复
            </button>
            {stopButton}
          </>
        ) : waiting ? (
          <>
            <span className="px-2 text-sm text-muted-foreground">自动继续倒计时中</span>
            {stopButton}
          </>
        ) : (
          <>
            <button type="button" disabled={busy} onClick={() => void act("pause")} title="暂停任务"
              className="mb-hit mb-hit-y8 inline-flex h-7 shrink-0 items-center gap-1 whitespace-nowrap rounded-full px-3 text-sm text-muted-foreground transition hover:bg-muted/60 hover:text-foreground active:scale-95 disabled:opacity-50">
              <PauseIcon className="size-3.5" />暂停
            </button>
            {stopButton}
          </>
        )}
        <Button ref={menuBtnRef} type="button" variant="ghost" size="icon-sm" aria-label="自动审批和工作区" title="自动审批 / 工作区"
          aria-expanded={menuOpen}
          onClick={() => { setMenu(!menu); if (menu) setWsOpen(false); }}
          className={cn("mb-hit mb-hit-6 size-8 shrink-0 rounded-full", menuOpen && "bg-muted text-foreground")}>
          <MoreHorizontalIcon className="size-5" />
        </Button>
        </div>
      </div>
      {!menuOpen && msg && <p className="absolute bottom-full left-1/2 mb-1 w-max max-w-xs -translate-x-1/2 text-center text-xs text-muted-foreground">{msg}</p>}
      {(task.directives?.filter((d) => d.source !== "stall-feedback").length ?? 0) > 0 && (
        <p className="absolute bottom-full left-1/2 mb-1 w-max max-w-xs -translate-x-1/2 text-center text-xs text-warn-foreground">
          有 {task.directives!.filter((d) => d.source !== "stall-feedback").length} 条纠偏待送达——等它下次汇报或调用工具时强制送达，它现在还没看到
        </p>
      )}
    </div>
  );
}
