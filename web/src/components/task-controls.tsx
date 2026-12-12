import { useCallback, useEffect, useState } from "react";
import { CheckIcon, ChevronDownIcon, FolderIcon, MoreHorizontalIcon, PauseIcon, PlayIcon, PlusIcon, SquareIcon } from "lucide-react";
import { controlTask, type TaskInfo } from "@/lib/api";
import { cn } from "@/lib/utils";
import { useConfirm } from "@/components/confirm-dialog";
import { useNow } from "@/components/task-stream";

type Scopes = { search: boolean; read: boolean; write: boolean; exec: boolean };

function clockElapsed(task: TaskInfo, toMs: number): string {
  let ms = toMs - new Date(task.started_at).getTime() - (task.paused_total_ms ?? 0);
  if (task.paused_at) ms -= toMs - new Date(task.paused_at).getTime();
  const sec = Math.max(0, Math.floor(ms / 1000));
  const h = Math.floor(sec / 3600), m = Math.floor((sec % 3600) / 60), ss = sec % 60;
  const mm = h > 0 ? String(m).padStart(2, "0") : String(m);
  return `${h > 0 ? h + ":" : ""}${mm}:${String(ss).padStart(2, "0")}`;
}

export function ControlBar({ task }: { task: TaskInfo }) {
  const confirm = useConfirm();
  const now = useNow(1000);
  const [busy, setBusy] = useState(false);
  const [menu, setMenu] = useState(false);
  const [wsOpen, setWsOpen] = useState(false);
  const [auto, setAuto] = useState<boolean | null>(null);
  const [account, setAccount] = useState<{ name: string; scopes: Scopes; roots: string[] } | null>(null);
  const [folders, setFolders] = useState<string[]>([]);
  const [workspaceBase, setWorkspaceBase] = useState("");
  const [msg, setMsg] = useState("");

  const load = useCallback(() => {
    fetch("/local/v1/settings").then((r) => r.json()).then((d) => setAuto(!!d.auto_continue)).catch(() => {});
    fetch("/local/v1/accounts").then((r) => r.json()).then((d) => {
      const a = (d.accounts ?? []).find((x: { id: string }) => x.id === task.token_id);
      if (a) setAccount({ name: a.name, scopes: a.scopes, roots: a.roots ?? [] });
      setWorkspaceBase(d.workspace ?? "");
    }).catch(() => {});
    fetch("/local/v1/workspaces").then((r) => r.json()).then((d) => setFolders(d.folders ?? [])).catch(() => {});
  }, [task.token_id]);
  useEffect(() => { if (menu) load(); }, [menu, load]);

  if (task.status === "done" || task.status === "stopped" || task.status === "stalled" || task.status === "closeable") return null;

  const post = async (url: string, body: unknown) => {
    const r = await fetch(url, { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify(body) });
    if (!r.ok) throw new Error((await r.text()).trim() || "保存失败");
    return r.json().catch(() => ({}));
  };
  const flash = (m: string) => { setMsg(m); setTimeout(() => setMsg(""), 2500); };
  const act = async (action: "pause" | "resume" | "stop" | "approve-waiting") => {
    setBusy(true); setMsg("");
    try { await controlTask(task.id, action, ""); setMenu(false); }
    catch (err) { flash(err instanceof Error ? err.message : "操作失败"); }
    finally { setBusy(false); }
  };
  const toggleAuto = async () => {
    const next = !auto;
    try { await post("/local/v1/settings", { auto_continue: next }); setAuto(next); flash(next ? "自动审批已开" : "自动审批已关，等待确认都要你点头"); }
    catch (e) { flash((e as Error).message); }
  };
  const setWorkspace = async (rel: string) => {
    try {
      await post(`/local/v1/accounts/${task.token_id}/update`, { roots: rel ? [rel] : [] });
      flash(rel ? `工作区已切到 ${rel}` : "工作区已切到全部项目");
      setWsOpen(false); load();
    } catch (e) { flash((e as Error).message); }
  };
  const pickFolder = async () => {
    flash("已弹出文件夹选择框…");
    try {
      const d = await post("/local/v1/workspaces/pick", {});
      if (d.cancelled) { flash("没选文件夹"); return; }
      await setWorkspace(d.workspace ?? "");
    } catch (e) { flash((e as Error).message); }
  };
  const rootLabel = (() => {
    if (!account || account.roots.length === 0) return "全部项目";
    return account.roots.map((r) => {
      const norm = r.replace(/[\\/]+$/, "");
      if (workspaceBase && norm.toLowerCase() === workspaceBase.replace(/[\\/]+$/, "").toLowerCase()) return "全部项目";
      return norm.split(/[\\/]/).pop() || norm;
    }).join("、");
  })();

  const waiting = task.status === "waiting";
  const paused = task.status === "paused";
  const statusWord = waiting ? "等你确认" : paused ? "已暂停" : "运行中";
  const dot = waiting ? "bg-warn" : paused ? "bg-muted-foreground/50" : "bg-ok";
  const menuItem = "flex w-full items-center gap-2 px-4 py-3 text-left text-sm hover:bg-muted/60 disabled:opacity-50";

  return (
    <div className="relative flex shrink-0 flex-col items-center gap-1 self-center">
      {menu && (
        <>
          <div className="fixed inset-0 z-40" onClick={() => { setMenu(false); setWsOpen(false); }} />
          <div className="absolute right-0 bottom-full z-50 mb-2 w-64 overflow-hidden rounded-xl border bg-background py-1 shadow-panel">
            {paused ? (
              <button type="button" className={menuItem} disabled={busy} onClick={() => void act("resume")}>
                <PlayIcon className="size-4 shrink-0 text-muted-foreground" />恢复任务
              </button>
            ) : waiting ? null : (
              <button type="button" className={menuItem} disabled={busy} onClick={() => void act("pause")}>
                <PauseIcon className="size-4 shrink-0 text-muted-foreground" />暂停任务
              </button>
            )}
            <button type="button" role="switch" aria-checked={!!auto} className={menuItem} onClick={toggleAuto}
              title="已授权工作区的等待确认自动放行；删除/公开/凭据类仍要人工">
              <span className={cn("flex-1", auto && "font-medium text-primary")}>自动审批：{auto ? "开" : "关"}</span>
              <span className={cn("relative h-4 w-7 shrink-0 rounded-full transition-colors", auto ? "bg-primary" : "bg-muted-foreground/30")}>
                <span className={cn("absolute top-0.5 size-3 rounded-full bg-background shadow-sm transition-all", auto ? "left-[14px]" : "left-0.5")} />
              </span>
            </button>
            <button type="button" className={menuItem} onClick={() => setWsOpen(!wsOpen)}
              title="它只能在选中的项目文件夹里干活">
              <FolderIcon className="size-4 shrink-0 text-muted-foreground" />
              <span className="min-w-0 flex-1 truncate">工作区：{rootLabel}</span>
              <ChevronDownIcon className={cn("size-3.5 shrink-0 opacity-60 transition-transform", wsOpen && "rotate-180")} />
            </button>
            {wsOpen && (
              <div className="max-h-56 overflow-auto border-t bg-muted/30 py-1">
                <button type="button" className={menuItem} onClick={() => setWorkspace("")}>
                  <FolderIcon className="size-4 shrink-0 text-muted-foreground" /><span className="flex-1">全部项目</span>
                  {rootLabel === "全部项目" && <CheckIcon className="size-4 text-primary" />}
                </button>
                {folders.map((f) => (
                  <button key={f} type="button" className={menuItem} onClick={() => setWorkspace(f)} title={f}>
                    <FolderIcon className="size-4 shrink-0 text-muted-foreground" />
                    <span className="min-w-0 flex-1 truncate">{f}</span>
                    {rootLabel === f && <CheckIcon className="size-4 shrink-0 text-primary" />}
                  </button>
                ))}
                <button type="button" className={menuItem} onClick={pickFolder}>
                  <PlusIcon className="size-4 shrink-0" />添加工作区…
                </button>
              </div>
            )}
            {msg && <p className="border-t px-4 py-2 text-xs text-muted-foreground">{msg}</p>}
          </div>
        </>
      )}
      <div className="flex items-center gap-2 rounded-full border border-border bg-card/85 py-2 pr-2 pl-4 shadow-panel backdrop-blur-xl">
        <span className={cn("size-2 shrink-0 rounded-full", dot, !paused && !waiting && "animate-pulse")} />
        <span className="text-sm font-medium whitespace-nowrap tabular-nums">{statusWord} {clockElapsed(task, waiting && task.waiting_since ? new Date(task.waiting_since).getTime() : now)}</span>
        {waiting && !task.waiting_auto_at ? (
          <button type="button" disabled={busy} onClick={() => void act("approve-waiting")}
            className="inline-flex items-center gap-2 rounded-full bg-foreground px-4 py-2 text-sm font-medium text-background transition active:scale-95 disabled:opacity-50">
            <PlayIcon className="size-3.5" />确认继续
          </button>
        ) : paused ? (
          <button type="button" disabled={busy} onClick={() => void act("resume")}
            className="inline-flex items-center gap-2 rounded-full bg-foreground px-4 py-2 text-sm font-medium text-background transition active:scale-95 disabled:opacity-50">
            <PlayIcon className="size-3.5" />恢复
          </button>
        ) : waiting ? null : (
          <button type="button" disabled={busy}
            onClick={async () => {
              if (await confirm({ key: "stop-task", title: "停止这个任务？", description: "后续写文件/跑命令会被拒绝。", confirmLabel: "停止", destructive: true })) void act("stop");
            }}
            className="inline-flex items-center gap-2 rounded-full bg-primary px-4 py-2 text-sm font-medium text-primary-foreground transition hover:bg-primary/90 active:scale-95 disabled:opacity-50">
            <SquareIcon className="size-3 fill-current" />停止
          </button>
        )}
        <button type="button" aria-label="更多控制" title="暂停 / 自动审批 / 工作区"
          onClick={() => { setMenu(!menu); if (menu) setWsOpen(false); }}
          className={cn("inline-flex size-8 items-center justify-center rounded-full transition active:scale-95", menu ? "bg-muted text-foreground" : "text-muted-foreground hover:bg-muted/60")}>
          <MoreHorizontalIcon className="size-5" />
        </button>
      </div>
      {!menu && msg && <p className="text-xs text-muted-foreground">{msg}</p>}
      {(task.directives?.length ?? 0) > 0 && (
        <p className="text-xs text-warn">
          有 {task.directives!.length} 条纠偏待送达——等它下次汇报或调用工具时强制送达，它现在还没看到
        </p>
      )}
    </div>
  );
}

