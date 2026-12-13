import { ExpandIcon } from "lucide-react";
import { useStatus } from "@/lib/status";
import { TOOL_LABEL, formatRate } from "@/lib/format";
import { TaskCard, useNow } from "@/components/task-card";
import { Button } from "@/components/ui/button";
import { cn } from "@/lib/utils";
import { LoadError, StaleBanner } from "@/components/async-state";

/* The floating window (tray click, blur to hide): connection state,
 * the project's total progress, what Muse is doing right now and
 * why, the latest tool calls, transfer rate and file change size.
 * Expand opens the main window through the local backend. */
export default function Mini() {
  const { connection, activity, stale, connectionError, activityError, refresh } = useStatus();
  const now = useNow();
  const events = activity?.events ?? [];
  const lastWrite = events.find(
    (e) => e.tool === "write" && (e.lines_added || e.lines_removed),
  );

  const expand = () => {
    fetch("/local/v1/window/main", { method: "POST" }).catch(() => {});
  };

  return (
    <div className="flex h-full flex-col gap-3 bg-background p-4 text-foreground">
      <div className="flex items-center gap-2">
        <span className="flex size-6 items-center justify-center rounded-md border bg-card">
          <svg width="15" height="15" viewBox="0 0 100 100" aria-hidden>
            <path
              d="M22 74a28 28 0 0 1 56 0"
              fill="none"
              stroke="var(--primary)"
              strokeWidth="13"
              strokeLinecap="round"
            />
            <circle cx="22" cy="74" r="13" fill="var(--primary)" />
            <circle cx="78" cy="74" r="13" fill="var(--primary)" />
          </svg>
        </span>
        <span className="font-semibold">MuseBridge</span>
        <span
          className={cn(
            "size-2 rounded-full",
            !connection
              ? "bg-muted-foreground/40"
              : stale || !connection.mcp.reachable
                ? "bg-warn"
                : "bg-ok",
          )}
        />
        <span className="text-xs text-muted-foreground">
          {!connection
            ? connectionError ? "状态读取失败" : "连接中…"
            : connection.mcp.reachable
              ? `1MCP ${connection.mcp.tools ?? 0} 个工具`
              : "1MCP 未连接"}
        </span>
        <Button
          variant="ghost"
          size="icon-sm"
          className="ml-auto"
          title="打开主窗口"
          aria-label="打开主窗口"
          onClick={expand}
        >
          <ExpandIcon className="size-4" />
        </Button>
      </div>

      {!activity && activityError ? (
        <LoadError title="任务状态" error={activityError} onRetry={refresh} />
      ) : !activity ? (
        <p className="text-sm text-muted-foreground">正在加载任务状态…</p>
      ) : (activity.tasks).some((t) => t.status === "running" || t.status === "waiting") ? (
        <div className="flex flex-col gap-3 overflow-y-auto">
          {/* Waiting first: it is blocked on Xiaowen's confirmation,
              so it must not hide below (or behind) running tasks. */}
          {(activity?.tasks ?? [])
            .filter((t) => t.status === "running" || t.status === "waiting")
            .sort((a, b) => Number(b.status === "waiting") - Number(a.status === "waiting"))
            .map((task) => (
              <TaskCard key={task.id} task={task} now={now} events={[]} compact />
            ))}
        </div>
      ) : (
        <p className="text-sm text-muted-foreground">
          没有进行中的任务。Muse 开工时会先报计划领编号，这里就会显示它做到哪步、在干什么。
        </p>
      )}

      {activity && activityError && <StaleBanner error={activityError} onRetry={refresh} />}
      <div className="flex gap-4 text-sm tabular-nums">
        <span>
          <span className="text-muted-foreground">传输 </span>
          {formatRate(activity?.bytes_last_min ?? 0)}
        </span>
        {lastWrite && (
          <span>
            <span className="text-muted-foreground">最近改动 </span>
            <span className="text-ok-foreground">+{lastWrite.lines_added ?? 0}</span>{" "}
            <span className="text-bad-foreground">-{lastWrite.lines_removed ?? 0}</span>
          </span>
        )}
      </div>

      <div className="min-h-0 flex-1 overflow-y-auto">
        <div className="mb-1 text-xs font-medium text-muted-foreground">
          最近调用
        </div>
        {!activity ? (
          <p className="text-sm text-muted-foreground">{activityError ? "调用记录没读到。" : "正在加载…"}</p>
        ) : events.length === 0 ? (
          <p className="text-sm text-muted-foreground">还没有工具调用。</p>
        ) : (
          <div className="flex flex-col">
            {events.slice(0, 8).map((e) => (
              <div
                key={e.id}
                className={cn(
                  "flex items-center gap-2 rounded-md px-2 py-1 text-sm",
                  e.highlight && "bg-warn-bg/60",
                )}
              >
                <span
                  className={cn(
                    "size-1.5 shrink-0 rounded-full",
                    e.status === "ok"
                      ? "bg-ok"
                      : e.status === "blocked"
                        ? "bg-bad"
                        : "bg-warn",
                  )}
                />
                <span className="shrink-0">{TOOL_LABEL[e.tool] ?? e.tool}</span>
                <span className="min-w-0 flex-1 truncate font-mono text-xs text-muted-foreground">
                  {e.target}
                </span>
                {(e.lines_added || e.lines_removed) ? (
                  <span className="shrink-0 text-xs tabular-nums">
                    <span className="text-ok-foreground">+{e.lines_added ?? 0}</span>{" "}
                    <span className="text-bad-foreground">-{e.lines_removed ?? 0}</span>
                  </span>
                ) : null}
              </div>
            ))}
          </div>
        )}
      </div>
    </div>
  );
}
