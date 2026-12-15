import { useEffect, useRef, useState } from "react";
import { ChevronDownIcon, ShieldAlertIcon } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { getJson, postJson, type OkResponse } from "@/lib/api";
import { useLoad } from "@/lib/use-load";
import { LoadError, StaleBanner } from "@/components/async-state";
import { toast } from "@/lib/toast";
import { sameKindCount } from "@/lib/interaction";

/* Approvals panel, Muse approval-card form + position
 * (2026-12-14, user: 批准卡不应该在顶部，完全学 Muse 显示在
 * 底部对话框胶囊上面): the card sits directly above the bottom
 * composer capsule inside the task view, never pinned at the top
 * of the stream. One card at a time like Muse; the rest queue
 * behind a count. One plain-language question as the title, the
 * exact payload in a small grey block, Allow / Deny as the only
 * two primary buttons. Scoped grants and the reject reason live
 * behind 更多选项， never spread open. The payload is still shown
 * in full (wrapped, scrollable) — what you see is exactly what
 * the approval hash binds. */

export type Approval = {
  id: string;
  full_text: string;
  status: string;
  expires_at: string;
  request: { tool: string; target?: string; dir?: string; task_id?: string };
  review_state?: string;
  review_reason?: string;
  decision: {
    verdict: string;
    level: string;
    reasons: string[];
    reversible: boolean;
    exfil?: boolean;
    perm_change?: boolean;
    rule?: string;
  };
};

/** One plain-language question, Muse-card style. */
export function approvalTitle(a: Approval): string {
  const hosts = [...new Set(
    [...a.full_text.matchAll(/https?:\/\/([^/\s'"`);]+)/g)].map((m) => m[1]),
  )];
  switch (a.decision.rule) {
    case "ask.network":
      if (hosts.length === 1) return `允许 Muse 联网访问 ${hosts[0]} 吗`;
      if (hosts.length > 1) return `允许 Muse 联网访问 ${hosts[0]} 等 ${hosts.length} 个地址吗`;
      return "允许 Muse 联网或往外发数据吗";
    case "ask.git-push":
      return "允许 Muse 把代码推到远端仓库吗";
    case "ask.delete":
      return "允许 Muse 删除文件吗";
    case "ask.perm":
      return "允许 Muse 改文件权限吗";
    case "ask.install":
      return "允许 Muse 安装软件吗";
    case "ask.service":
      return "允许 Muse 注册服务或计划任务吗";
    case "ask.registry":
      return "允许 Muse 改注册表吗";
    case "ask.nested-shell":
      return "允许 Muse 套一层 shell 执行吗";
    case "ask.substitution":
      return "允许 Muse 执行这条藏了联网或删除的命令吗";
    case "ask.kill":
      return "允许 Muse 结束进程吗";
    default:
      return a.decision.exfil
        ? "允许 Muse 联网或往外发数据吗"
        : a.decision.perm_change
          ? "允许 Muse 改权限吗"
          : "允许 Muse 执行这条命令吗";
  }
}

const LEVEL_LABEL: Record<string, string> = {
  readonly: "只读", reversible: "可回滚", sensitive: "敏感", critical: "高危",
};

function expiryText(expiresAt: string): string {
  const ms = new Date(expiresAt).getTime() - Date.now();
  if (!Number.isFinite(ms) || ms <= 0) return "已过期";
  const min = Math.ceil(ms / 60000);
  return min <= 1 ? "1 分钟内有效" : `${min} 分钟内有效`;
}

export function ApprovalsPanel({
  taskId,
  onCountChange,
  onApprovalCountChange,
}: {
  /** Only this task's approvals (plus task-less ones) show here. */
  taskId?: string;
  onCountChange?: (n: number) => void;
  onApprovalCountChange?: (n: number) => void;
} = {}) {
  const [reasons, setReasons] = useState<Record<string, string>>({});
  const [moreOpen, setMoreOpen] = useState<Record<string, boolean>>({});
  const [rejectArmed, setRejectArmed] = useState<Record<string, boolean>>({});
  /* Four-state load, same as every page: the old hand-rolled poll
   * swallowed failures into the initial [], so a gateway that
   * stayed down looked exactly like "nothing to approve" and the
   * card simply never appeared. error = never read it, show
   * failure + retry; stale = refresh failed over older data, keep
   * showing it marked possibly out of date. */
  const { data, status, error, reload } = useLoad(
    () => getJson<{ pending: Approval[] }>("/local/v1/approvals")
      .then((d) => d.pending ?? []),
    { pollMs: 5000 },
  );
  const pending = data ?? [];
  const mine = taskId
    ? pending.filter((a) => !a.request.task_id || a.request.task_id === taskId)
    : pending;
  /* The parent uses this count to reserve room above the capsule.
   * When the list could not be read the honest count is "unknown",
   * not zero: report one occupied slot so the error banner gets
   * its room instead of overlapping the stream. */
  const slotCount = mine.length > 0
    ? mine.length
    : status === "error" || status === "stale" ? 1 : 0;
  useEffect(() => {
    onCountChange?.(slotCount);
    onApprovalCountChange?.(mine.length);
  }, [slotCount, mine.length, onCountChange, onApprovalCountChange]);

  const cardRef = useRef<HTMLDivElement>(null);
  const prevFocus = useRef<Element | null>(null);
  const headId = mine[0]?.id;
  useEffect(() => { // 审批焦点：用户不在输入中才移焦，防打字被打断
    if (!headId) return;
    const ae = document.activeElement;
    const typing = ae instanceof HTMLInputElement || ae instanceof HTMLTextAreaElement;
    if (!typing) { if (!prevFocus.current) prevFocus.current = ae; cardRef.current?.focus({ preventScroll: true }); }
    return () => { if (prevFocus.current instanceof HTMLElement && document.contains(prevFocus.current)) prevFocus.current.focus({ preventScroll: true }); prevFocus.current = null; };
  }, [headId]);
  const [decidingId, setDecidingId] = useState("");
  const deciding = decidingId === headId && headId !== undefined;
  const decide = async (a: Approval, approve: boolean, grantScope = "") => {
    if (decidingId === a.id) return;
    setDecidingId(a.id);
    try {
      await postJson<OkResponse>(`/local/v1/approvals/${a.id}/${approve ? "approve" : "reject"}`, {
        reason: reasons[a.id] ?? "",
        grant_scope: grantScope,
        grant_ttl_min: 120,
      });
      toast.success(approve ? "已批准，Muse 原样重试就会执行" : "已拒绝，理由已回传给 Muse");
      reload();
    } catch {
      toast.error("处理失败，可能已过期，刷新看看");
      setDecidingId("");
      reload();
    }
  };

  /* Never read the list: say so, with a retry. Rendering nothing
   * here is what made a dead gateway indistinguishable from
   * "no approvals waiting". */
  if (status === "error") {
    return (
      <LoadError
        title="待批准列表"
        error={error}
        onRetry={() => reload()}
        className="pointer-events-auto w-full shrink-0"
      />
    );
  }
  if (mine.length === 0) {
    /* Last successful read said empty, but refreshing has since
     * failed: new approvals may exist, so do not dress the old
     * empty result up as current. */
    if (status === "stale") {
      return (
        <div
          role="alert"
          className="pointer-events-auto flex w-full shrink-0 flex-wrap items-center gap-3 rounded-xl border border-warn/50 bg-warn-bg px-4 py-3 text-sm text-warn-foreground"
        >
          <span className="min-w-48 flex-1">
            待批准列表刷新失败{error ? `：${error}` : ""}。上次读到时没有待批准，但现在可能已经有了，别当成没有。
          </span>
          <Button size="sm" variant="outline" onClick={() => reload()}>
            重试
          </Button>
        </div>
      );
    }
    return null;
  }
  // Muse form: one approval card at a time above the composer;
  // further requests queue behind it instead of stacking up and
  // covering the stream.
  const a = mine[0];
  return (
    <div className="pointer-events-none flex w-full shrink-0 flex-col gap-2">
      {status === "stale" && (
        <StaleBanner
          error={error}
          onRetry={() => reload()}
          className="pointer-events-auto w-full shrink-0"
        />
      )}
    <div
      key={a.id}
      data-mb-approval-card="" ref={cardRef} tabIndex={-1}
      role="alertdialog"
      aria-label={approvalTitle(a)}
      className="mb-anim-card pointer-events-auto w-full max-w-full shrink-0 rounded-xl bg-card p-5 shadow-panel"
    >
      <div className="flex flex-col gap-3 text-sm">
        {/* Title owns its row (Muse card): the queue count used to
            sit beside it as a badge and squeezed the question into
            an ugly mid-phrase wrap at narrow widths; it now rides
            in the small-print line below. */}
        <div className="flex min-w-0 items-center gap-3">
          <span className="flex size-8 shrink-0 items-center justify-center rounded-lg bg-muted">
            <ShieldAlertIcon className="size-4" />
          </span>
          <span data-mb-approval-title="" className="min-w-0 flex-1 text-base leading-snug font-semibold">{approvalTitle(a)}</span>
        </div>
        {/* Full payload, wrapped, never truncated. */}
        <pre className="max-h-20 overflow-auto rounded-lg bg-muted p-3 font-mono text-xs leading-relaxed whitespace-pre-wrap break-all">
          {a.full_text}
        </pre>
        <p className="text-xs leading-relaxed text-muted-foreground">
          {mine.length > 1 && `1/${mine.length} · 排队 ${mine.length - 1}${sameKindCount(mine, a) > 1 ? `（同类 ${sameKindCount(mine, a)} 张，更多选项授权只覆盖后续同类，排队卡仍逐张批）` : ""}。`}
          {LEVEL_LABEL[a.decision.level] ?? a.decision.level}动作
          {a.decision.reasons.length > 0 && `，${a.decision.reasons.join("；")}`}，
          {a.decision.reversible ? "能撤销" : "不能撤销"}，{expiryText(a.expires_at)}；
          改一个字都要重新批。
          {a.request.dir ? (
            <span className="break-all">在 {a.request.dir}。</span>
          ) : a.request.target ? (
            <span className="break-all">目标：{a.request.target}。</span>
          ) : null}
        </p>
        {a.review_state === "queued" && (
          <p className="text-xs text-muted-foreground">已送独立审查，审查没通过就等你批，你也可以直接批。</p>
        )}
        {a.review_state === "rejected" && (
          <p className="text-xs text-warn-foreground">
            独立审查未通过，已转你决定{a.review_reason ? `：${a.review_reason}` : ""}
          </p>
        )}
        {/* Muse mobile Allow/Deny: side-by-side full-width
            pills h-11, quiet Deny left, fresh-blue Allow right. */}
        <div className="flex gap-3">
          <Button
            variant="secondary"
            size="lg"
            className="mb-hit mb-hit-y8 h-11 flex-1" disabled={deciding}
            onClick={() => {
              // First tap opens the reason box (never send an
              // empty-reason reject by accident); second confirms.
              if (!rejectArmed[a.id]) {
                setRejectArmed((p) => ({ ...p, [a.id]: true }));
                setMoreOpen((p) => ({ ...p, [a.id]: true }));
                requestAnimationFrame(() =>
                  document.getElementById(`reject-reason-${a.id}`)?.focus(),
                );
                return;
              }
              void decide(a, false);
            }}
          >
            {rejectArmed[a.id] ? "确认拒绝（理由可不填）" : "拒绝"}
          </Button>
          <Button size="lg" className="mb-hit mb-hit-y8 h-11 flex-1" disabled={deciding} onClick={() => void decide(a, true)}>
            批准
          </Button>
        </div>
        <Button
          variant="ghost"
          size="sm"
          className="mb-hit mb-hit-y8 self-start px-1 text-xs text-muted-foreground"
          aria-expanded={!!moreOpen[a.id]}
          onClick={() => setMoreOpen((p) => ({ ...p, [a.id]: !p[a.id] }))}
        >
          更多选项
          <ChevronDownIcon
            className={`size-3.5 transition-transform ${moreOpen[a.id] ? "rotate-180" : ""}`}
          />
        </Button>
        {moreOpen[a.id] && (
          <div className="mb-anim-fade flex flex-col gap-2">
            <div className="flex flex-wrap gap-2">
              <Button size="lg" variant="outline" className="mb-hit mb-hit-y8 h-11" disabled={deciding} onClick={() => void decide(a, true, "task")}>
                本任务内同类都批（2 小时）
              </Button>
              <Button size="lg" variant="outline" className="mb-hit mb-hit-y8 h-11" disabled={deciding} onClick={() => void decide(a, true, "dir")}>
                本目录同类都批（2 小时）
              </Button>
            </div>
            <Input
              id={`reject-reason-${a.id}`}
              placeholder="拒绝理由（可选，会回传给 Muse）"
              aria-label="拒绝理由"
              value={reasons[a.id] ?? ""}
              onChange={(e) => setReasons((p) => ({ ...p, [a.id]: e.target.value }))}
            />
          </div>
        )}
      </div>
    </div>
    </div>
  );
}
