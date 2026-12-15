import { useEffect, useRef, useState } from "react";
import type { TaskInfo } from "@/lib/api";
import { TASK_STATUS_DOT, TASK_STATUS_LABEL } from "@/lib/task-status";
import { Badge } from "@/components/ui/badge";
import { cn } from "@/lib/utils";

/* Shared status dot / chip （批5): pages used to hand-roll
 * size-2 rounded-full + bg-ok/warn/bad with drifting sizes and
 * pulse rules. One component: pulse only for a truly running
 * task (TASK_STATUS_DOT encodes that), sizes fixed sm/md. */
export type StatusTone = "ok" | "warn" | "bad" | "muted" | "primary";

const TONE: Record<StatusTone, string> = {
  ok: "bg-ok",
  warn: "bg-warn",
  bad: "bg-bad",
  muted: "bg-muted-foreground/50",
  primary: "bg-primary",
};

export function StatusDot({
  status,
  tone,
  size = "sm",
  ring = false,
  pulse = true,
  className,
}: {
  status?: TaskInfo["status"];
  tone?: StatusTone;
  size?: "xs" | "sm" | "md";
  ring?: boolean;
  pulse?: boolean;
  className?: string;
}) {
  const statusCls = status ? TASK_STATUS_DOT[status] : TONE[tone ?? "muted"];
  // One扩散环 when a task lands on done, colour crossfades
  // instead of snapping (silence warn likewise via transition).
  const prev = useRef(status);
  const [ringOnce, setRingOnce] = useState(false);
  useEffect(() => {
    if (prev.current !== status && status === "done") {
      setRingOnce(true);
      const t = setTimeout(() => setRingOnce(false), 450);
      prev.current = status;
      return () => { clearTimeout(t); setRingOnce(false); };
    }
    prev.current = status;
  }, [status]);
  return (
    <span
      aria-hidden="true"
      style={size === "xs" ? { width: 7, height: 7 } : undefined}
      className={cn(
        "block shrink-0 rounded-full mb-dot",
        ringOnce && "mb-anim-ring",
        size === "md" ? "size-2.5" : "size-2",
        pulse ? statusCls : statusCls.replace(" animate-pulse", ""),
        ring && "ring-2 ring-background",
        className,
      )}
    />
  );
}

const CHIP_VARIANT: Record<TaskInfo["status"], "ok" | "warn" | "bad" | "secondary"> = {
  running: "ok",
  done: "ok",
  paused: "warn",
  waiting: "warn",
  stalled: "warn",
  stopped: "bad",
  closeable: "secondary",
};

/* Status chip: label comes from the one vocabulary table
 * (TASK_STATUS_LABEL) so pages cannot invent synonyms. */
export function StatusChip({ status, className }: { status: TaskInfo["status"]; className?: string }) {
  return (
    <Badge variant={CHIP_VARIANT[status]} className={className}>
      {TASK_STATUS_LABEL[status]}
    </Badge>
  );
}
