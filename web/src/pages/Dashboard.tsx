import { useState } from "react";
import { AnimatePresence, motion } from "motion/react";
import { useStatus } from "@/lib/status";
import { CheckCheckIcon } from "lucide-react";
import { getJson, listJobs, listTokens, type JobView, type TokenInfo } from "@/lib/api";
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
import { StatusDot } from "@/components/status-dot";
import { ListRowButton } from "@/components/ui/list-row";
import {
  Sheet,
  SheetContent,
  SheetDescription,
  SheetHeader,
  SheetTitle,
} from "@/components/ui/sheet";
import { useLoad } from "@/lib/use-load";
import { LoadError, LoadSkeleton, StaleBanner } from "@/components/async-state";
import { cn } from "@/lib/utils";


/* Dashboard: one-line summary, the current progress report with its
 * progress bar, four stat cards, the live activity feed, and recent
 * runs with a peek detail. Approval lives in the Muse app; this
 * page shows what Muse reported and what the gateway recorded. */
export default function Dashboard({
  onNavigate,
}: {
  onNavigate: (p: Page) => void;
}) {
  const { connection, activity, connectionError, activityError, refresh } = useStatus();
  const tokensLoad = useLoad<TokenInfo[]>(() => listTokens(), { pollMs: 15000 });
  const tokens = tokensLoad.data;
  const jobsLoad = useLoad<{ jobs: JobView[]; historyError?: string }>(
    () =>
      listJobs().then((r) => ({
        jobs: r.jobs.slice(0, 6),
        historyError: r.history_error,
      })),
    { pollMs: 15000 },
  );
  const jobs = jobsLoad.data?.jobs ?? null;
  const historyError = jobsLoad.data?.historyError;
  const [peek, setPeek] = useState<JobView | null>(null);
  const [showAllEvents, setShowAllEvents] = useState(false);
  const [openSecurity, setOpenSecurity] = useState<number | null>(null);
  const securityEvents = activity?.security_events ?? [];
  const autoLoad = useLoad<{ auto_records?: { at: string; kind: string; verdict: string; reason: string; full_text: string }[]; auto_paused?: boolean }>(
    () => getJson<{ auto_records?: { at: string; kind: string; verdict: string; reason: string; full_text: string }[]; auto_paused?: boolean }>("/local/v1/approvals"),
    { pollMs: 15000 },
  );
  const autoRecords = autoLoad.data?.auto_records ?? [];

  const report = activity?.reports[0];
  const events = activity?.events ?? [];
  const activeTokens = tokens?.filter((t) => t.status === "active") ?? [];
  const tokenName = (id: string) =>
    tokens?.find((t) => t.id === id)?.name ?? id;

  const summary = !connection && connectionError
    ? "连接状态加载失败，下面标了失败的地方可以重试；这不代表没有账号或没有任务。"
    : !connection
    ? "正在连接本地网关…"
    : !connection.mcp.reachable
      ? "网关在运行，下面有需要处理的事。"
      : (activity?.tasks ?? []).some((t) => t.status === "running")
        ? `${(activity?.tasks ?? []).filter((t) => t.status === "running").length} 个任务进行中，详情看「任务」页。`
        : report
          ? `${report.project ? report.project + "：" : ""}${report.doing}。`
        : "一切正常，1MCP 已连接。Muse 还没汇报，开始干活时它会先汇报。";

  return (
    <div className="flex flex-col gap-4">
      <p className="text-base leading-relaxed">{summary}</p>
      {!activity && activityError && (
        <LoadError title="活动状态" error={activityError} onRetry={refresh} />
      )}
      {activity && activityError && (
        <StaleBanner error={activityError} onRetry={refresh} />
      )}
      {connection && connectionError && (
        <StaleBanner error={connectionError} onRetry={refresh} />
      )}

      {(() => {
        const bad = (activity?.tasks ?? []).filter((t) => t.status === "waiting" || t.status === "stalled");
        if (!connection) return null; // unknown is not "1MCP 未连接"
        if (!bad.length && connection.mcp.reachable) return null;
        return (
          <Button variant="outline" onClick={() => onNavigate(connection?.mcp.reachable ? "tasks" : "tools")}
            className="h-auto justify-start rounded-xl border-warn/50 bg-warn-bg px-4 py-3 text-left text-sm whitespace-normal text-warn-foreground hover:bg-warn-bg">
            {!connection?.mcp.reachable
              ? "异常：1MCP 未连接，点这里去工具页看。"
              : `异常：${bad.length} 个任务${bad.some((t) => t.status === "waiting") ? "等你确认" : "已停滞"}，点这里去任务页处理。`}
          </Button>
        );
      })()}

      <div className="grid grid-cols-2 gap-4 lg:grid-cols-4">
        <StatCard
          label="网关"
          value={connection ? "已连接" : connectionError ? "读取失败" : "连接中"}
          sub={connection?.gateway_addr ?? (connectionError ? "点重试或去设置页看" : "")}
          state={!connection ? (connectionError ? "bad" : "unknown") : "ok"}
          onClick={() => onNavigate("settings")}
        />
        <StatCard
          label="1MCP 工具"
          value={
            !connection
              ? connectionError ? "读取失败" : "…"
              : connection.mcp.reachable
                ? `${connection.mcp.tools ?? 0} 个`
                : "未连接"
          }
          sub={
            !connection
              ? connectionError ? "状态没读到，不代表未连接" : "正在读取"
              : connection.mcp.reachable
                ? "本地文件与桌面能力"
                : (connection.mcp.error ?? "")
          }
          state={!connection ? "unknown" : connection.mcp.reachable ? "ok" : "bad"}
          onClick={() => onNavigate("tools")}
        />
        <StatCard
          label="账号"
          value={
            tokens
              ? `${activeTokens.length} 个启用`
              : tokensLoad.status === "error" ? "读取失败" : "…"
          }
          sub={
            tokens
              ? activeTokens.length
                ? activeTokens.map((t) => t.name).join("、")
                : "还没有账号，去添加一个"
              : tokensLoad.status === "error"
                ? "账号没读到，不代表还没有账号"
                : "正在读取账号"
          }
          state={!tokens ? "unknown" : activeTokens.length > 0 ? "ok" : "bad"}
          onClick={() => onNavigate("accounts")}
        />
        <StatCard
          label="模式"
          value={activity ? MODE_LABEL[activity.mode] : activityError ? "读取失败" : "…"}
          sub={
            activity
              ? `汇报 ${activity.report_ttl_min} 分钟过期 · 传输 ${formatRate(activity.bytes_last_min)}`
              : activityError ? "模式没读到" : "正在读取"
          }
          state={activity ? "ok" : "unknown"}
          onClick={() => onNavigate("access")}
        />
      </div>

      {securityEvents.length > 0 && (
        <section className="flex flex-col gap-2">
          <h2 className="text-sm font-semibold">安全事件</h2>
          <Card variant="list">
            <CardContent className="flex flex-col">
              {securityEvents.slice(0, 10).map((e) => (
                <div key={e.id} className="flex flex-col">
                  <ListRowButton
                    aria-expanded={openSecurity === e.id}
                    onClick={() => setOpenSecurity(openSecurity === e.id ? null : e.id)}
                  >
                    <StatusDot tone="bad" />
                    <span className="min-w-0 flex-1 truncate text-sm">
                      {e.detail || e.target}
                    </span>
                    <span className="shrink-0 text-xs text-muted-foreground tabular-nums">
                      {new Date(e.at).toLocaleTimeString()} · {timeAgo(e.at)}
                    </span>
                  </ListRowButton>
                  {openSecurity === e.id && (
                    <p className="px-3 pb-2 font-mono text-xs break-all text-muted-foreground">
                      {TOOL_LABEL[e.tool] ?? e.tool} · {e.target}
                    </p>
                  )}
                </div>
              ))}
            </CardContent>
          </Card>
        </section>
      )}

      {(autoRecords.length > 0 || autoLoad.data?.auto_paused) && (
        <section className="flex flex-col gap-2">
          <h2 className="text-sm font-semibold">自动审查记录</h2>
          {autoLoad.data?.auto_paused && (
            <p className="rounded-xl bg-warn-bg/50 px-4 py-3 text-xs text-warn-foreground">
              独立审查连续拒绝 3 次，自动审查已暂停，批准请求都等你。在设置页可恢复。
            </p>
          )}
          {autoRecords.length > 0 && (
            <Card variant="list">
              <CardContent className="flex flex-col">
                {autoRecords.slice(0, 10).map((r, i) => (
                  <div key={i} className="flex flex-col px-3 py-2">
                    <span className="min-w-0 truncate text-sm">
                      {r.verdict === "approved"
                        ? r.kind === "safe" ? "规则直批" : r.kind === "full" ? "完全允许放行" : "独立审查批准"
                        : "独立审查未通过，转你决定"}
                      {" · "}{r.full_text}
                    </span>
                    <span className="truncate text-xs text-muted-foreground">
                      {new Date(r.at).toLocaleTimeString()} · {r.reason}
                    </span>
                  </div>
                ))}
              </CardContent>
            </Card>
          )}
        </section>
      )}

      <section className="flex flex-col gap-2">
        <h2 className="text-sm font-semibold">实时活动</h2>
        {!activity ? (
          activityError ? null : <LoadSkeleton />
        ) : events.length === 0 ? (
          <Card>
            <CardContent className="flex items-center gap-3 text-sm text-muted-foreground">
              <CheckCheckIcon className="size-4" />
              还没有工具调用。Muse 汇报后开始干活，调用会出现在这里。
            </CardContent>
          </Card>
        ) : (
          <Card variant="list">
            <CardContent className="flex flex-col">
              <AnimatePresence initial={false}>
                {events.slice(0, showAllEvents ? 10 : 3).map((e) => (
                  <motion.div
                    key={e.id}
                    layout
                    initial={{ opacity: 0, y: -4 }}
                    animate={{ opacity: 1, y: 0 }}
                    exit={{ opacity: 0, height: 0, overflow: "hidden", transition: { duration: 0.15 } }}
                    transition={{ duration: 0.2, ease: [0.23, 1, 0.32, 1] }}
                    className={cn(
                      "flex items-center gap-3 rounded-full px-3 py-2 text-sm",
                      e.highlight && "bg-warn-bg/60",
                    )}
                  >
<StatusDot tone={e.status === "ok" ? "ok" : e.status === "blocked" ? "bad" : "warn"} />
                    <span className="shrink-0 font-medium">
                      {TOOL_LABEL[e.tool] ?? e.tool}
                    </span>
                    <span title={e.target} className="min-w-0 flex-1 truncate font-mono text-sm text-muted-foreground">
                      {e.target}
                    </span>
                    {(e.lines_added || e.lines_removed) ? (
                      <span className="shrink-0 tabular-nums text-xs">
                        <span className="text-ok-foreground">+{e.lines_added ?? 0}</span>{" "}
                        <span className="text-bad-foreground">-{e.lines_removed ?? 0}</span>
                      </span>
                    ) : null}
                    <span className="hidden shrink-0 text-xs text-muted-foreground tabular-nums sm:inline">
                      {e.duration_ms}ms · {timeAgo(e.at)}
                    </span>
                  </motion.div>
                ))}
              </AnimatePresence>
              {events.length > 3 && (
                <Button variant="ghost" size="sm" className="justify-start px-2 font-normal text-muted-foreground"
                  aria-expanded={showAllEvents} onClick={() => setShowAllEvents(!showAllEvents)}>
                  {showAllEvents ? "收起实时活动" : `展开全部 ${Math.min(events.length, 10)} 条（还有 ${Math.min(events.length, 10) - 3} 条没显示）`}
                </Button>
              )}
            </CardContent>
          </Card>
        )}
      </section>

      <section className="flex flex-col gap-2">
        <div className="flex items-center">
          <h2 className="text-sm font-semibold">最近运行</h2>
        </div>
        {jobsLoad.status === "stale" && (
          <StaleBanner error={jobsLoad.error} onRetry={() => jobsLoad.reload()} />
        )}
        {historyError && (
          <div
            role="alert"
            data-mb-history-error=""
            className="rounded-xl border border-warn/50 bg-warn-bg px-4 py-3 text-sm text-warn-foreground"
          >
            历史运行记录没读全：下面只显示本次启动后的运行，重启前的记录可能缺失。（{historyError}）
          </div>
        )}
        {tokensLoad.status === "stale" && (
          <StaleBanner error={tokensLoad.error} onRetry={() => tokensLoad.reload()} />
        )}
        {jobs === null ? (
          jobsLoad.status === "error" ? (
            <LoadError title="运行记录" error={jobsLoad.error} onRetry={() => jobsLoad.reload()} />
          ) : (
            <LoadSkeleton />
          )
        ) : jobs.length === 0 ? (
          <Card>
            <CardContent className="text-sm text-muted-foreground">
              还没有运行记录。Muse 账号跑的命令会出现在这里。
            </CardContent>
          </Card>
        ) : (
          <Card variant="list">
            <CardContent className="flex flex-col">
              <AnimatePresence initial={false}>
              {jobs.map((j) => (
                <motion.div key={j.job_id} layout initial={{ opacity: 0, y: 6 }} animate={{ opacity: 1, y: 0 }}
                  exit={{ opacity: 0, height: 0, overflow: "hidden", transition: { duration: 0.15 } }}
                  transition={{ duration: 0.2, ease: [0.23, 1, 0.32, 1] }}>
                <ListRowButton onClick={() => setPeek(j)}>
                  <StatusDot tone={j.status === "done" ? "ok" : j.status === "failed" || j.status === "timeout" ? "bad" : "warn"} />
                  <span title={jobCommand(j)} className="min-w-0 flex-1 truncate font-mono text-sm">
                    {jobCommand(j)}
                  </span>
                  <span className="hidden shrink-0 text-xs text-muted-foreground sm:inline">
                    {tokenName(j.token_id)}
                  </span>
                  <Badge variant="secondary">{jobStatusLabel(j.status)}</Badge>
                  {j.launcher_error && <Badge variant="secondary">启动器错误</Badge>}
                  <span className="hidden shrink-0 text-xs text-muted-foreground sm:inline">
                    {timeAgo(j.created_at)}
                  </span>
                </ListRowButton>
                </motion.div>
              ))}
              </AnimatePresence>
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
                  {peek.launcher_error ? " · 启动器错误（命令没真正跑起来）" : ""}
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
  state,
  onClick,
}: {
  label: string;
  value: string;
  sub: string;
  // Three states, never two: unknown (not read yet) is amber,
  // not red — red means known-bad only.
  state: "ok" | "unknown" | "bad";
  onClick: () => void;
}) {
  return (
    <button onClick={onClick} className="text-left">
      <Card className="h-full transition-colors hover:bg-accent/40">
        <CardContent className="flex flex-col gap-1">
          <span className="flex items-center gap-2 text-xs text-muted-foreground">
<StatusDot tone={state === "ok" ? "ok" : state === "unknown" ? "warn" : "bad"} />
            {label}
          </span>
          <span className="text-xl font-semibold tabular-nums">{value}</span>
          <span title={sub} className="truncate text-xs text-muted-foreground">{sub}</span>
        </CardContent>
      </Card>
    </button>
  );
}
