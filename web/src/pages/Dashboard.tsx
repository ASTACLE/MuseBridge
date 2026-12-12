import { useEffect, useState } from "react";
import { AnimatePresence, motion } from "motion/react";
import { useStatus } from "@/lib/status";
import { CheckCheckIcon } from "lucide-react";
import { listJobs, listTokens, type JobView, type TokenInfo } from "@/lib/api";
import {
  MODE_LABEL,
  TOOL_LABEL,
  formatRate,
  jobCommand,
  jobStatusLabel,
  timeAgo,
} from "@/lib/format";
import type { Page } from "@/App";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent } from "@/components/ui/card";
import {
  Sheet,
  SheetContent,
  SheetDescription,
  SheetHeader,
  SheetTitle,
} from "@/components/ui/sheet";
import { Skeleton } from "@/components/ui/skeleton";
import { cn } from "@/lib/utils";

import { PageHeader } from "@/components/page-header";

/* Dashboard: one-line summary, the current progress report with its
 * progress bar, four stat cards, the live activity feed, and recent
 * runs with a peek detail. Approval lives in the Muse app; this
 * page shows what Muse reported and what the gateway recorded. */
export default function Dashboard({
  onNavigate,
}: {
  onNavigate: (p: Page) => void;
}) {
  const { connection, activity } = useStatus();
  const [tokens, setTokens] = useState<TokenInfo[] | null>(null);
  const [jobs, setJobs] = useState<JobView[] | null>(null);
  const [peek, setPeek] = useState<JobView | null>(null);

  useEffect(() => {
    let alive = true;
    const load = () => {
      listTokens()
        .then((t) => alive && setTokens(t))
        .catch(() => alive && setTokens((prev) => prev ?? []));
      listJobs()
        .then((r) => alive && setJobs(r.jobs.slice(0, 6)))
        .catch(() => alive && setJobs((prev) => prev ?? []));
    };
    load();
    const id = setInterval(load, 15000);
    return () => {
      alive = false;
      clearInterval(id);
    };
  }, []);

  const report = activity?.reports[0];
  const events = activity?.events ?? [];
  const activeTokens = tokens?.filter((t) => t.status === "active") ?? [];
  const tokenName = (id: string) =>
    tokens?.find((t) => t.id === id)?.name ?? id;

  const summary = !connection
    ? "正在连接本地网关…"
    : !connection.mcp.reachable
      ? "网关在运行，但 1MCP 没连上，文件和工具暂时不可用。"
      : (activity?.tasks ?? []).some((t) => t.status === "running")
        ? `${(activity?.tasks ?? []).filter((t) => t.status === "running").length} 个任务进行中，详情看「任务」页。`
        : report
          ? `${report.project ? report.project + "：" : ""}${report.doing}。`
        : "一切正常，1MCP 已连接。Muse 还没汇报，开始干活时它会先汇报。";

  return (
    <div className="flex flex-col gap-6">
      <PageHeader title="仪表盘" description="连接与活动一览。" />
      <p className="text-base leading-relaxed">{summary}</p>

      {(() => {
        const bad = (activity?.tasks ?? []).filter((t) => t.status === "waiting" || t.status === "stalled");
        if (!bad.length && connection?.mcp.reachable) return null;
        return (
          <Button variant="outline" onClick={() => onNavigate(connection?.mcp.reachable ? "tasks" : "tools")}
            className="h-auto justify-start rounded-xl border-warn/50 bg-warn-bg px-4 py-3 text-left text-sm whitespace-normal text-warn hover:bg-warn-bg">
            {!connection?.mcp.reachable
              ? "异常：1MCP 未连接，点这里去工具页看。"
              : `异常：${bad.length} 个任务${bad.some((t) => t.status === "waiting") ? "等你确认" : "已停滞"}，点这里去任务页处理。`}
          </Button>
        );
      })()}

      <div className="grid grid-cols-2 gap-3 lg:grid-cols-4">
        <StatCard
          label="网关"
          value={connection ? "运行中" : "连接中"}
          sub={connection?.gateway_addr ?? ""}
          ok={!!connection}
          onClick={() => onNavigate("settings")}
        />
        <StatCard
          label="1MCP 工具"
          value={
            connection?.mcp.reachable
              ? `${connection.mcp.tools ?? 0} 个`
              : "未连接"
          }
          sub={
            connection?.mcp.reachable
              ? "本地文件与桌面能力"
              : (connection?.mcp.error ?? "")
          }
          ok={!!connection?.mcp.reachable}
          onClick={() => onNavigate("tools")}
        />
        <StatCard
          label="账号"
          value={tokens ? `${activeTokens.length} 个启用` : "…"}
          sub={
            activeTokens.length
              ? activeTokens.map((t) => t.name).join("、")
              : "还没有账号，去添加一个"
          }
          ok={activeTokens.length > 0}
          onClick={() => onNavigate("accounts")}
        />
        <StatCard
          label="模式"
          value={activity ? MODE_LABEL[activity.mode] : "…"}
          sub={
            activity
              ? `汇报 ${activity.report_ttl_min} 分钟过期 · 传输 ${formatRate(activity.bytes_last_min)}`
              : ""
          }
          ok
          onClick={() => onNavigate("tools")}
        />
      </div>

      <section className="flex flex-col gap-2">
        <h2 className="text-sm font-semibold">实时活动</h2>
        {events.length === 0 ? (
          <Card>
            <CardContent className="flex items-center gap-3 pt-4 text-sm text-muted-foreground">
              <CheckCheckIcon className="size-4" />
              还没有工具调用。Muse 汇报后开始干活，调用会出现在这里。
            </CardContent>
          </Card>
        ) : (
          <Card className="py-1">
            <CardContent className="flex flex-col px-2 py-1">
              <AnimatePresence initial={false}>
                {events.slice(0, 10).map((e) => (
                  <motion.div
                    key={e.id}
                    layout
                    initial={{ opacity: 0, y: -4 }}
                    animate={{ opacity: 1, y: 0 }}
                    className={cn(
                      "flex items-center gap-3 rounded-lg px-2 py-2 text-sm",
                      e.highlight && "bg-warn-bg/60",
                    )}
                  >
                    <span
                      className={cn(
                        "size-2 shrink-0 rounded-full",
                        e.status === "ok"
                          ? "bg-ok"
                          : e.status === "blocked"
                            ? "bg-bad"
                            : "bg-warn",
                      )}
                    />
                    <span className="shrink-0 font-medium">
                      {TOOL_LABEL[e.tool] ?? e.tool}
                    </span>
                    <span className="min-w-0 flex-1 truncate font-mono text-sm text-muted-foreground">
                      {e.target}
                    </span>
                    {(e.lines_added || e.lines_removed) ? (
                      <span className="shrink-0 tabular-nums text-xs">
                        <span className="text-ok">+{e.lines_added ?? 0}</span>{" "}
                        <span className="text-bad">-{e.lines_removed ?? 0}</span>
                      </span>
                    ) : null}
                    <span className="shrink-0 text-xs text-muted-foreground tabular-nums">
                      {e.duration_ms}ms · {timeAgo(e.at)}
                    </span>
                  </motion.div>
                ))}
              </AnimatePresence>
            </CardContent>
          </Card>
        )}
      </section>

      <section className="flex flex-col gap-2">
        <div className="flex items-center">
          <h2 className="text-sm font-semibold">最近运行</h2>
        </div>
        {jobs === null ? (
          <div className="flex flex-col gap-2">
            <Skeleton className="h-10 w-full" />
            <Skeleton className="h-10 w-full" />
          </div>
        ) : jobs.length === 0 ? (
          <Card>
            <CardContent className="pt-4 text-sm text-muted-foreground">
              还没有运行记录。Muse 账号跑的命令会出现在这里。
            </CardContent>
          </Card>
        ) : (
          <Card className="py-1">
            <CardContent className="flex flex-col px-2 py-1">
              {jobs.map((j) => (
                <button
                  key={j.job_id}
                  onClick={() => setPeek(j)}
                  className="flex items-center gap-3 rounded-lg px-2 py-2 text-left text-sm transition-colors hover:bg-accent/60"
                >
                  <span
                    className={cn(
                      "size-2 shrink-0 rounded-full",
                      j.status === "done"
                        ? "bg-ok"
                        : j.status === "failed" || j.status === "timeout"
                          ? "bg-bad"
                          : "bg-warn",
                    )}
                  />
                  <span className="min-w-0 flex-1 truncate font-mono text-sm">
                    {jobCommand(j)}
                  </span>
                  <span className="shrink-0 text-xs text-muted-foreground">
                    {tokenName(j.token_id)}
                  </span>
                  <Badge variant="secondary">{jobStatusLabel(j.status)}</Badge>
                  <span className="shrink-0 text-xs text-muted-foreground">
                    {timeAgo(j.created_at)}
                  </span>
                </button>
              ))}
            </CardContent>
          </Card>
        )}
      </section>

      <Sheet open={peek !== null} onOpenChange={(o) => !o && setPeek(null)}>
        <SheetContent className="w-[480px] max-w-[90vw]">
          {peek && (
            <>
              <SheetHeader>
                <SheetTitle className="font-mono text-sm break-all">
                  {jobCommand(peek)}
                </SheetTitle>
                <SheetDescription>
                  {tokenName(peek.token_id)} · {jobStatusLabel(peek.status)}
                  {peek.exit_code !== undefined &&
                    ` · 退出码 ${peek.exit_code}`}{" "}
                  · {timeAgo(peek.created_at)}
                </SheetDescription>
              </SheetHeader>
              <div className="flex flex-col gap-2 px-4 pb-4">
                <div className="font-mono text-xs break-all text-muted-foreground">
                  {peek.cwd}
                </div>
                <pre className="max-h-[60vh] overflow-auto rounded-lg bg-terminal p-3 font-mono text-sm whitespace-pre-wrap text-terminal-foreground">
                  {peek.output || "（没有输出）"}
                </pre>
              </div>
            </>
          )}
        </SheetContent>
      </Sheet>
    </div>
  );
}

function StatCard({
  label,
  value,
  sub,
  ok,
  onClick,
}: {
  label: string;
  value: string;
  sub: string;
  ok: boolean;
  onClick: () => void;
}) {
  return (
    <button onClick={onClick} className="text-left">
      <Card className="h-full transition-colors hover:bg-accent/40">
        <CardContent className="flex flex-col gap-1 pt-4">
          <span className="flex items-center gap-2 text-xs text-muted-foreground">
            <span
              className={cn("size-2 rounded-full", ok ? "bg-ok" : "bg-bad")}
            />
            {label}
          </span>
          <span className="text-xl font-semibold tabular-nums">{value}</span>
          <span className="truncate text-xs text-muted-foreground">{sub}</span>
        </CardContent>
      </Card>
    </button>
  );
}
