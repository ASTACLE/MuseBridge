import { useEffect, useState } from "react";
import { ChevronDownIcon, ShieldAlertIcon } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Card, CardContent } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { getJson, postJson } from "@/lib/api";
import { toast } from "@/lib/toast";

/* Approvals panel, Muse approval-card form (2026-12-14, user
 * approved the Muse reference screenshots): one plain-language
 * question as the title, the exact payload in a small grey block,
 * Allow / Deny as the only two primary buttons. Scoped grants and
 * the reject reason live behind 更多选项， never spread open.
 * The payload is still shown in full (wrapped, scrollable) —
 * what you see is exactly what the approval hash binds. */

export type Approval = {
  id: string;
  full_text: string;
  status: string;
  expires_at: string;
  request: { tool: string; target?: string; dir?: string; task_id?: string };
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

export function ApprovalsPanel() {
  const [pending, setPending] = useState<Approval[]>([]);
  const [reasons, setReasons] = useState<Record<string, string>>({});
  const [moreOpen, setMoreOpen] = useState<Record<string, boolean>>({});
  const [rejectArmed, setRejectArmed] = useState<Record<string, boolean>>({});
  const load = () =>
    getJson<{ pending: Approval[] }>("/local/v1/approvals")
      .then((d) => setPending(d.pending ?? []))
      .catch(() => {});
  useEffect(() => {
    void load();
    const t = setInterval(() => void load(), 5000);
    return () => clearInterval(t);
  }, []);

  const decide = async (a: Approval, approve: boolean, grantScope = "") => {
    try {
      await postJson(`/local/v1/approvals/${a.id}/${approve ? "approve" : "reject"}`, {
        reason: reasons[a.id] ?? "",
        grant_scope: grantScope,
        grant_ttl_min: 120,
      });
      toast.success(approve ? "已批准，Muse 原样重试就会执行" : "已拒绝，理由已回传给 Muse");
      void load();
    } catch {
      toast.error("处理失败，可能已过期，刷新看看");
      void load();
    }
  };

  if (pending.length === 0) return null;
  return (
    <div className="flex shrink-0 flex-col gap-2">
      {pending.map((a) => (
        <Card key={a.id}>
          <CardContent className="flex flex-col gap-2 text-sm">
            <div className="flex items-center gap-2">
              <span className="flex size-7 shrink-0 items-center justify-center rounded-lg bg-muted">
                <ShieldAlertIcon className="size-4" />
              </span>
              <span className="font-semibold">{approvalTitle(a)}</span>
            </div>
            {/* Full payload, wrapped, never truncated. */}
            <pre className="max-h-28 overflow-auto rounded-lg bg-muted px-3 py-2 font-mono text-xs whitespace-pre-wrap break-all">
              {a.full_text}
            </pre>
            <p className="text-xs text-muted-foreground">
              {LEVEL_LABEL[a.decision.level] ?? a.decision.level}
              {a.decision.reasons.length > 0 && ` · ${a.decision.reasons.join("；")}`} ·{" "}
              {a.decision.reversible ? "能撤销" : "不能撤销"} · {expiryText(a.expires_at)} ·
              改一个字都要重新批
              {a.request.dir ? (
                <span className="break-all"> · 在 {a.request.dir}</span>
              ) : a.request.target ? (
                <span className="break-all"> · 目标：{a.request.target}</span>
              ) : null}
            </p>
            <div className="flex flex-col gap-2">
              <Button className="w-full" onClick={() => void decide(a, true)}>
                批准
              </Button>
              <Button
                variant="secondary"
                className="w-full"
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
            </div>
            <Button
              variant="ghost"
              size="sm"
              className="self-start px-1 text-xs text-muted-foreground"
              aria-expanded={!!moreOpen[a.id]}
              onClick={() => setMoreOpen((p) => ({ ...p, [a.id]: !p[a.id] }))}
            >
              更多选项
              <ChevronDownIcon
                className={`size-3.5 transition-transform ${moreOpen[a.id] ? "rotate-180" : ""}`}
              />
            </Button>
            {moreOpen[a.id] && (
              <div className="flex flex-col gap-2">
                <div className="flex flex-wrap gap-2">
                  <Button size="sm" variant="outline" onClick={() => void decide(a, true, "task")}>
                    本任务内同类都批（2 小时）
                  </Button>
                  <Button size="sm" variant="outline" onClick={() => void decide(a, true, "dir")}>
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
          </CardContent>
        </Card>
      ))}
    </div>
  );
}
