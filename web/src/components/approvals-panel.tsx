import { useEffect, useState } from "react";
import { ShieldAlertIcon } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Card, CardContent } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { getJson, postJson } from "@/lib/api";
import { toast } from "@/lib/toast";

/* Approvals panel (items 2/5/6): ask-tier requests park here with
 * the FULL command/target (never truncated), why it needs approval,
 * and whether it can be undone. Reject carries a reason back to the
 * agent. Approve can mint a scoped grant (this task / this dir,
 * TTL-bound) so repeats stop nagging. Security anchors (rejections,
 * 403s, sensitive paths) pin above the stream, never folded. */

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

export type SecurityEvent = {
  id: number;
  at: string;
  tool: string;
  target: string;
  detail?: string;
  security?: boolean;
};

const LEVEL_LABEL: Record<string, string> = {
  readonly: "只读",
  reversible: "可回滚",
  sensitive: "敏感",
  critical: "高危",
};

export function ApprovalsPanel({ securityEvents }: { securityEvents?: SecurityEvent[] }) {
  const [pending, setPending] = useState<Approval[]>([]);
  const [reasons, setReasons] = useState<Record<string, string>>({});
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

  if (pending.length === 0 && !(securityEvents && securityEvents.length > 0)) return null;
  return (
    <div className="flex shrink-0 flex-col gap-2">
      {pending.map((a) => (
        <Card key={a.id} className="border-warn-foreground/40">
          <CardContent className="flex flex-col gap-2 text-sm">
            <div className="flex items-center gap-2 font-medium">
              <ShieldAlertIcon className="size-4" />
              等你审批 · {LEVEL_LABEL[a.decision.level] ?? a.decision.level}
              {a.decision.exfil ? " · 要联网/外发" : ""}
              {a.decision.perm_change ? " · 改权限" : ""}
            </div>
            <p className="text-muted-foreground">{a.decision.reasons.join("；")}</p>
            {/* Full payload, wrapped, never truncated: what you see
                is exactly what the hash binds. */}
            <pre className="max-h-40 overflow-auto rounded-lg bg-muted p-2 font-mono text-xs whitespace-pre-wrap break-all">
              {a.full_text}
            </pre>
            {(a.request.target || a.request.dir) && (
              <p className="text-xs text-muted-foreground break-all">
                目标：{a.request.target || a.request.dir}
              </p>
            )}
            <p className="text-xs text-muted-foreground">
              {a.decision.reversible ? "能撤销：可通过任务撤销回滚。" : "不能撤销：执行后找不回来，确认再点。"}
              审批绑定这条完整载荷，改一个字都要重新批；10 分钟内有效，只能用一次。
            </p>
            <Input
              placeholder="拒绝理由（可选，会回传给 Muse）"
              aria-label="拒绝理由"
              value={reasons[a.id] ?? ""}
              onChange={(e) => setReasons((p) => ({ ...p, [a.id]: e.target.value }))}
            />
            <div className="flex flex-wrap gap-2">
              <Button size="sm" onClick={() => void decide(a, true)}>批准这一次</Button>
              <Button size="sm" variant="outline" onClick={() => void decide(a, true, "task")}>
                本任务内同类都批（2 小时）
              </Button>
              <Button size="sm" variant="outline" onClick={() => void decide(a, true, "dir")}>
                本目录同类都批（2 小时）
              </Button>
              <Button size="sm" variant="destructive-outline" onClick={() => void decide(a, false)}>拒绝</Button>
            </div>
          </CardContent>
        </Card>
      ))}
      {securityEvents && securityEvents.length > 0 && (
        <Card>
          <CardContent className="flex flex-col gap-1 text-xs">
            <div className="font-medium">安全事件（置顶，不折叠）</div>
            {securityEvents.slice(0, 5).map((e) => (
              <p key={e.id} className="break-all text-muted-foreground">
                {new Date(e.at).toLocaleTimeString()} · {e.detail || e.target}
              </p>
            ))}
          </CardContent>
        </Card>
      )}
    </div>
  );
}
