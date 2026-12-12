import { useState } from "react";
import { PauseIcon, PlayIcon, SquareIcon } from "lucide-react";
import { controlTask, type TaskInfo } from "@/lib/api";
import { cn } from "@/lib/utils";
import { useConfirm } from "@/components/confirm-dialog";
import { useNow } from "@/components/task-stream";

/* Bottom control pill (original pill style chosen by the user):
 * one frosted pill holding status dot + word + clock, pause as a
 * quiet segment inside the same pill, stop as the accent button.
 * Global settings live in Settings (auto-approve) and Accounts
 * (workspace), not in this pill. */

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
  const [msg, setMsg] = useState("");
  if (["done", "stopped", "stalled", "closeable"].includes(task.status)) return null;
  const act = async (action: "pause" | "resume" | "stop" | "approve-waiting") => {
    setBusy(true); setMsg("");
    try { await controlTask(task.id, action, ""); }
    catch (err) { setMsg(err instanceof Error ? err.message : "操作失败"); }
    finally { setBusy(false); }
  };
  const waiting = task.status === "waiting";
  const paused = task.status === "paused";
  const statusWord = waiting ? "等你确认" : paused ? "已暂停" : "运行中";
  const dot = waiting ? "bg-warn" : paused ? "bg-muted-foreground/50" : "bg-ok";
  const accentBtn = "inline-flex items-center gap-2 whitespace-nowrap rounded-full bg-primary px-4 py-2 text-sm font-medium text-primary-foreground transition hover:bg-primary/90 active:scale-95 disabled:opacity-50";
  return (
    <div className="flex shrink-0 flex-col items-center gap-1 self-center">
      <div className="flex items-center gap-2 rounded-full border border-border bg-card/85 py-2 pr-2 pl-4 shadow-float backdrop-blur-xl">
        <span className={cn("size-2 shrink-0 rounded-full", dot, !paused && !waiting && "animate-pulse")} />
        <span className="text-sm font-medium whitespace-nowrap tabular-nums">
          {statusWord} {clockElapsed(task, waiting && task.waiting_since ? new Date(task.waiting_since).getTime() : now)}
        </span>
        {waiting && !task.waiting_auto_at ? (
          <button type="button" disabled={busy} onClick={() => void act("approve-waiting")} className={accentBtn}>
            <PlayIcon className="size-3.5" />确认继续
          </button>
        ) : paused ? (
          <button type="button" disabled={busy} onClick={() => void act("resume")} className={accentBtn}>
            <PlayIcon className="size-3.5" />恢复
          </button>
        ) : waiting ? (
          <span className="px-2 text-sm text-muted-foreground">自动继续倒计时中</span>
        ) : (
          <>
            <button type="button" disabled={busy} onClick={() => void act("pause")} title="暂停任务"
              className="inline-flex items-center gap-1 whitespace-nowrap rounded-full px-3 py-2 text-sm text-muted-foreground transition hover:bg-muted/60 hover:text-foreground active:scale-95 disabled:opacity-50">
              <PauseIcon className="size-3.5" />暂停
            </button>
            <button type="button" disabled={busy} className={accentBtn}
              onClick={async () => {
                if (await confirm({ key: "stop-task", title: "停止这个任务？", description: "后续写文件/跑命令会被拒绝。", confirmLabel: "停止", destructive: true })) void act("stop");
              }}>
              <SquareIcon className="size-3 fill-current" />停止
            </button>
          </>
        )}
      </div>
      {msg && <p className="text-xs text-muted-foreground">{msg}</p>}
      {(task.directives?.length ?? 0) > 0 && (
        <p className="text-xs text-warn">
          有 {task.directives!.length} 条纠偏待送达——等它下次汇报或调用工具时强制送达，它现在还没看到
        </p>
      )}
    </div>
  );
}
