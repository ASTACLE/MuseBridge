import { useCallback, useEffect, useLayoutEffect, useRef, useState } from "react";
import {
  CheckIcon, ChevronDownIcon, FolderIcon, MoreHorizontalIcon,
  ArrowUpIcon, PauseIcon, PlayIcon, PlusIcon, SquareIcon, TimerIcon,
} from "lucide-react";
import { controlTask, getJson, postJson, type TaskInfo } from "@/lib/api";
import { cn } from "@/lib/utils";
import { useConfirm } from "@/components/confirm-dialog";
import { elapsedMs, useNow } from "@/components/task-stream";
import { TASK_STATUS_LABEL } from "@/lib/task-status";
import { StatusDot } from "@/components/status-dot";
import { Button } from "@/components/ui/button";
import { Switch } from "@/components/ui/switch";

/* Bottom control capsule, B design (user-selected, anchor
 * corrected 2026-12-13 after real-device feedback):
 * icon-only h-11 pill holding
 * status dot + elapsed clock, pause/play as a bare icon, stop
 * as a solid bridge-blue round button with a white square, and
 * the three-dot anchor. The anchor is ONE element pinned to the
 * panel's bottom-right corner (12px from the right edge, 12px
 * above the panel bottom where the nav bar begins); it never
 * moves between folded and expanded. Folded it is the 44px
 * white round button in the corner with the status dot at its
 * top-right; tapping grows the capsule LEFTWARD from the corner
 * (right edge fixed), so the expanded capsule ends at the
 * corner instead of centering — centering was the root cause of
 * the folded dot floating right-of-center, which the user
 * rejected on device. Folded tap = expand; expanded tap =
 * overflow menu (auto-approve / workspace); folding is
 * tap-elsewhere / scroll (batch 2 timing, in task-card). */
/* Shared floating round-button language: the three-dot anchor
 * and the jump-to-bottom arrow are the same 44px white circle
 * (border + float shadow), so they read as one control family
 * stacked in the bottom-right corner. */
export const FLOAT_ROUND_BTN =
  "inline-flex size-11 shrink-0 items-center justify-center rounded-full border bg-card text-muted-foreground shadow-float transition hover:text-foreground active:scale-95";

function clockElapsed(task: TaskInfo, toMs: number): string {
  const sec = Math.floor(elapsedMs(task, toMs) / 1000);
  const h = Math.floor(sec / 3600), m = Math.floor((sec % 3600) / 60), ss = sec % 60;
  const mm = h > 0 ? String(m).padStart(2, "0") : String(m);
  return `${h > 0 ? h + ":" : ""}${mm}:${String(ss).padStart(2, "0")}`;
}

export function ControlBar({ task, collapsed = false, areaW = 0, onExpand }: { task: TaskInfo; collapsed?: boolean; areaW?: number; onExpand?: () => void }) {
  // Morph measurement: the shell animates its width between the
  // 44px round button and its natural width, right edge pinned
  // 12px from the panel's right edge in both states, so growth
  // is purely leftward from the corner anchor and the anchor
  // never moves. Expanded width is capped to the area minus
  // 24px of margins.
  const contentRef = useRef<HTMLDivElement>(null);
  const [naturalW, setNaturalW] = useState(0);
  const lastW = useRef(0);
  // Measure after EVERY render, not via ResizeObserver: the row is
  // w-full under the width cap, so its box does not change when
  // content does (pause->resume swaps one button for two) and RO
  // never fires — the shell kept the stale width and clipped
  // buttons (independent review). Summing children is cheap.
  // Measure after every render (clock/status swaps change width);
  // guarded by lastW so it cannot loop.
  // eslint-disable-next-line react-hooks/exhaustive-deps
  useLayoutEffect(() => {
    const el = contentRef.current;
    if (!el) return;
    // The content row is w-max and right-anchored inside the
    // clipping shell, so its offsetWidth IS the natural width,
    // independent of the shell's animated width. (Summing
    // children of a flex-1 row fed back into itself and drifted
    // the anchor 4px per fold cycle — geometry caught it.)
    const w = el.offsetWidth;
    if (w && w !== lastW.current) {
      lastW.current = w;
      setNaturalW(w);
    }
  });
  const confirm = useConfirm();
  const now = useNow(1000);
  const [busy, setBusy] = useState(false);
  const [msg, setMsg] = useState("");
  const [menu, setMenu] = useState(false);
  const [draft, setDraft] = useState("");
  const [correctFocus, setCorrectFocus] = useState(false);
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
  const sendCorrection = async () => {
    const text = draft.trim();
    if (!text || busy) return;
    setBusy(true); setMsg("");
    try {
      await controlTask(task.id, "directive", text);
      setDraft("");
      flash("纠偏已排队，它下次汇报或调用工具时强制送达");
    } catch (err) { flash(err instanceof Error ? err.message : "纠偏发送失败，草稿还在"); }
    finally { setBusy(false); }
  };
  const toggleAuto = async () => {
    if (auto === null) return;
    const next = !auto;
    try { await postJson("/local/v1/settings", { auto_continue: next }); setAuto(next); flash(next ? "自动审批已开" : "自动审批已关，等你确认都要你点头"); }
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
  const statusWord = TASK_STATUS_LABEL[task.status];
  const clock = clockElapsed(task, waiting && task.waiting_since ? new Date(task.waiting_since).getTime() : now);
  // Anchor geometry: right edge pinned to the corner (12px
  // margin) folded or expanded, so the three dots never jump
  // and never float mid-panel. The menu opens above the
  // capsule, right-aligned to the same corner.
  const expandedW = Math.min(naturalW || 44, Math.max(44, areaW - 24));
  // Correction field width: shrunk 76 (icon+纠偏), grows with
  // text (~14px/char), capped so the whole capsule fits the
  // area (other capsule parts ~196px); overflow scrolls inside
  // the input. Send button adds its slot when text exists.
  const correctMax = Math.max(64, Math.min(280, areaW > 0 ? areaW - 24 - 192 : 280));
  const correctW = Math.min(correctMax, Math.max(correctFocus || draft ? 120 : 64, 64 + draft.length * 14 + (draft.trim() ? 36 : 0)));
  const shellRight = 12;
  const centerX = areaW > 0 ? areaW - 12 - expandedW / 2 : 0;
  const menuLeft = areaW > 0 ? Math.max(8, areaW - 12 - 256) : 8;
  const iconBtn = "mb-hit inline-flex size-9 shrink-0 items-center justify-center rounded-full text-muted-foreground transition hover:text-foreground active:scale-95 disabled:opacity-50";
  const stopButton = (
    <button type="button" disabled={busy} aria-label="停止" title="停止"
      className="mb-hit mb-hit-6 inline-flex size-8 shrink-0 items-center justify-center rounded-full bg-primary text-primary-foreground transition hover:bg-primary/90 active:scale-95 disabled:opacity-50"
      onClick={async () => {
        if (await confirm({ key: "stop-task", title: "停止这个任务？", description: "后续写文件/跑命令会被拒绝，正在跑的命令会被取消。任务记录保留。", confirmLabel: "停止", destructive: true })) void act("stop");
      }}>
      <SquareIcon className="size-3 fill-current" />
    </button>
  );
  const menuItem = "h-auto w-full justify-start gap-2 rounded-full px-3 py-2 text-left font-normal";
  return (
    <div className="pointer-events-none relative h-11 w-full">
      {menuOpen && (
        <>
          <div data-mb-pill-menu-overlay="" className="pointer-events-auto fixed inset-0 z-40" onClick={() => { setMenu(false); setWsOpen(false); }} />
          <div data-mb-pill-menu="" style={{ left: menuLeft }} className="animate-pop-in pointer-events-auto absolute bottom-full z-50 mb-2 w-64 overflow-hidden rounded-xl border bg-background py-1 shadow-panel">
            <div className="flex items-center gap-2 px-3 py-2"
              title="已授权工作区的等你确认自动放行；删除/公开/凭据类仍要人工">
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
      <div
        data-mb-pill-shell=""
        style={{ width: collapsed ? 44 : expandedW, right: shellRight }}
        className="drop-shadow-float pointer-events-auto absolute bottom-0 h-11 overflow-hidden rounded-full transition-[width] duration-200 focus-within:ring-2 focus-within:ring-ring motion-reduce:transition-none"
      >
        <div data-mb-pill-row="" className="absolute right-0 bottom-0 h-11 w-full rounded-full bg-secondary" />
        <div
          ref={contentRef}
          aria-hidden={collapsed || undefined}
          inert={collapsed}
          style={{ paddingRight: 48 }}
          className={cn(
            "absolute right-0 bottom-0 flex h-11 w-max items-center gap-1 pl-3 transition-opacity duration-200 motion-reduce:transition-none",
            collapsed ? "pointer-events-none opacity-0" : "opacity-100",
          )}
        >
          <span className="flex items-center gap-2" title={`${statusWord} ${clock}`} aria-label={`${statusWord}，已用时 ${clock}`}>
            <StatusDot status={task.status} />
            <span className="text-sm font-medium whitespace-nowrap tabular-nums">{clock}</span>
          </span>
          {/* Inline correction field (community-style, user-finalized):
              filled light-grey pill, no inner border/icon, just 纠偏;
              focus ring wraps the whole capsule (shell focus-within);
              typing widens it, capsule grows leftward, anchor fixed;
              up-arrow send appears only with text. */}
          <span data-mb-correct-field="" className="flex h-9 shrink-0 items-center gap-1 rounded-full bg-card pr-1 pl-3"
            style={{ width: correctW }}>
            <input data-mb-correct-input="" value={draft} disabled={busy}
              onChange={(e) => setDraft(e.target.value)}
              onFocus={() => setCorrectFocus(true)} onBlur={() => setCorrectFocus(false)}
              onKeyDown={(e) => {
                if (e.key === "Enter" && !e.shiftKey && !e.nativeEvent.isComposing && e.keyCode !== 229) void sendCorrection();
              }}
              placeholder="纠偏" aria-label="纠偏指令" title="纠偏：给它发一条指令，发送后进反馈流"
              className={cn("min-w-0 flex-1 bg-transparent text-sm outline-none placeholder:text-muted-foreground focus-visible:outline-none", draft ? "text-left" : "text-center")} />
            {draft.trim() && (
              <Button type="button" variant="ghost" disabled={busy} onClick={() => void sendCorrection()}
                aria-label="发送纠偏" title="发送纠偏"
                className="inline-flex size-7 shrink-0 items-center justify-center rounded-full bg-primary p-0 text-primary-foreground transition hover:bg-primary/90 hover:text-primary-foreground active:scale-95 disabled:opacity-50">
                <ArrowUpIcon className="size-4" />
              </Button>
            )}
          </span>
          {waiting && !task.waiting_auto_at ? (
            <button type="button" disabled={busy} onClick={() => void act("approve-waiting")}
              aria-label="确认继续" title="确认继续" className={cn(iconBtn, "text-primary hover:text-primary")}>
              <PlayIcon className="size-4 fill-current" />
            </button>
          ) : paused ? (
            <button type="button" disabled={busy} onClick={() => void act("resume")}
              aria-label="恢复" title="恢复" className={cn(iconBtn, "text-primary hover:text-primary")}>
              <PlayIcon className="size-4 fill-current" />
            </button>
          ) : waiting ? (
            <span className="inline-flex size-9 shrink-0 items-center justify-center text-muted-foreground"
              title="自动审批已开，倒计时结束自动继续" aria-label="自动审批倒计时中">
              <TimerIcon className="size-4" />
            </span>
          ) : (
            <button type="button" disabled={busy} onClick={() => void act("pause")}
              aria-label="暂停" title="暂停" className={iconBtn}>
              <PauseIcon className="size-4" />
            </button>
          )}
          {stopButton}
        </div>
      </div>
      <Button
        ref={menuBtnRef}
        type="button"
        variant="ghost"
        data-mb-pill-anchor=""
        aria-label={collapsed ? "展开控制胶囊" : "自动审批和工作区"}
        title={collapsed ? "展开控制胶囊" : "自动审批 / 工作区"}
        aria-expanded={collapsed ? false : menuOpen}
        aria-haspopup={collapsed ? undefined : "menu"}
        onClick={() => {
          if (collapsed) { onExpand?.(); return; }
          setMenu(!menu); if (menu) setWsOpen(false);
        }}
        style={{ right: 12 }}
        className={cn(
          "mb-hit pointer-events-auto absolute bottom-0 z-30 shrink-0 p-0 transition-colors",
          collapsed ? FLOAT_ROUND_BTN : "size-11 rounded-full active:scale-95",
          menuOpen && "bg-muted text-foreground",
        )}
      >
        <MoreHorizontalIcon className="size-5" />
        <StatusDot status={task.status} ring pulse={false}
          className={cn("absolute top-0 right-0 transition-opacity duration-200", collapsed ? "opacity-100" : "opacity-0")} />
      </Button>
      {!menuOpen && msg && (
        <p style={{ left: centerX }} className="absolute bottom-full mb-1 w-max max-w-xs -translate-x-1/2 text-center text-xs text-muted-foreground">{msg}</p>
      )}
      {(task.directives?.filter((d) => d.source !== "stall-feedback").length ?? 0) > 0 && (
        <p style={{ left: centerX }} className="absolute bottom-full mb-1 w-max max-w-xs -translate-x-1/2 text-center text-xs text-warn-foreground">
          有 {task.directives!.filter((d) => d.source !== "stall-feedback").length} 条纠偏待送达——等它下次汇报或调用工具时强制送达，它现在还没看到
        </p>
      )}
    </div>
  );
}
