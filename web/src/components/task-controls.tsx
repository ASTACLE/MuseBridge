import { useState } from "react";
import { PauseIcon, PlayIcon, SquareIcon } from "lucide-react";
import { controlTask, type TaskInfo } from "@/lib/api";
import { useConfirm } from "@/components/confirm-dialog";
import { Button } from "@/components/ui/button";

/* Task controls only: pause/resume and stop side by side.
 * Global settings live in Settings (auto-approve) and Accounts
 * (workspace); status and elapsed live in the task list/plan. */
export function ControlBar({ task }: { task: TaskInfo }) {
  const confirm = useConfirm();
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
  return (
    <div className="flex shrink-0 flex-col items-center gap-1 self-center">
      <div className="flex items-center gap-2 rounded-full border border-border bg-card/85 p-2 shadow-panel backdrop-blur-xl">
        {waiting && !task.waiting_auto_at ? (
          <Button disabled={busy} onClick={() => void act("approve-waiting")} className="rounded-full">
            <PlayIcon className="size-3.5" />确认继续
          </Button>
        ) : paused ? (
          <Button disabled={busy} onClick={() => void act("resume")} className="rounded-full">
            <PlayIcon className="size-3.5" />恢复
          </Button>
        ) : waiting ? (
          <span className="px-3 text-sm text-muted-foreground">自动继续倒计时中</span>
        ) : (
          <>
            <Button variant="outline" disabled={busy} onClick={() => void act("pause")} className="rounded-full">
              <PauseIcon className="size-3.5" />暂停
            </Button>
            <Button disabled={busy} className="rounded-full"
              onClick={async () => {
                if (await confirm({ key: "stop-task", title: "停止这个任务？", description: "后续写文件/跑命令会被拒绝。", confirmLabel: "停止", destructive: true })) void act("stop");
              }}>
              <SquareIcon className="size-3 fill-current" />停止
            </Button>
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
