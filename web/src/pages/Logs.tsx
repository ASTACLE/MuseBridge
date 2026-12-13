import { useMemo, useState } from "react";
import { RefreshCwIcon, SearchIcon } from "lucide-react";
import { getLogs, type AuditEntry } from "@/lib/api";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import {
  Sheet,
  SheetContent,
  SheetDescription,
  SheetHeader,
  SheetTitle,
} from "@/components/ui/sheet";
import { useLoad } from "@/lib/use-load";
import { LoadError, LoadSkeleton, StaleBanner } from "@/components/async-state";

const RESULT_LABEL: Record<string, string> = {
  ok: "成功",
  refused: "已拒绝",
  unauthorized: "未授权",
  blocked: "已拦截",
  disabled: "已停用",
  active: "已启用",
  revoked: "已移除",
};
const resultLabel = (r: string) => RESULT_LABEL[r] ?? r;

const OP_LABEL: Record<string, string> = {
  read: "读文件",
  write: "写文件",
  exec: "跑命令",
  report: "汇报进度",
  token_auth: "账号验证",
  token_auth_fail: "验证失败",
  file_write: "写文件",
  exec_submit: "提交命令",
  exec_start: "命令开始",
  exec_end: "命令结束",
  exec_timeout: "命令超时",
  exec_cancel: "取消命令",
  progress_report: "汇报进度",
  tool_blocked: "工具被拦",
  token_disable: "停用账号",
  token_enable: "启用账号",
  token_revoke: "移除账号",
};

/* Audit log viewer (read-only): search-as-you-type, operation
 * filter, click a row to peek the full entry. */
export default function Logs() {
  const logsLoad = useLoad<AuditEntry[]>(() =>
    getLogs(200).then((r) => [...r.entries].reverse()),
  );
  const entries = logsLoad.data;
  const [query, setQuery] = useState("");
  const [op, setOp] = useState("all");
  const [peek, setPeek] = useState<AuditEntry | null>(null);

  const load = () => logsLoad.reload();

  const ops = useMemo(
    () => [...new Set((entries ?? []).map((e) => e.op))],
    [entries],
  );
  const filtered = (entries ?? []).filter(
    (e) =>
      (op === "all" || e.op === op) &&
      (e.detail + e.token_id + e.result + resultLabel(e.result) + e.op + (OP_LABEL[e.op] ?? ""))
        .toLowerCase()
        .includes(query.trim().toLowerCase()),
  );

  return (
    <div className="flex flex-col gap-4">
      <div className="flex flex-wrap items-center gap-2">
        <div className="relative w-64">
          <SearchIcon className="absolute top-1/2 left-2.5 size-4 -translate-y-1/2 text-muted-foreground" />
          <Input
            value={query}
            onChange={(e) => setQuery(e.target.value)}
            placeholder="搜索操作、详情、账号、结果…" aria-label="搜索日志"
            className="pl-8"
          />
        </div>
        <Select value={op} onValueChange={(v) => setOp(v ?? "all")}>
          <SelectTrigger className="w-40" aria-label="按操作筛选">
            <SelectValue>
              {(value: string | null) =>
                !value || value === "all" ? "全部操作" : (OP_LABEL[value] ?? value)}
            </SelectValue>
          </SelectTrigger>
          <SelectContent>
            <SelectItem value="all">全部操作</SelectItem>
            {ops.map((o) => (
              <SelectItem key={o} value={o}>
                {OP_LABEL[o] ?? o}
              </SelectItem>
            ))}
          </SelectContent>
        </Select>
        <Button variant="outline" onClick={load}>
          <RefreshCwIcon className="size-4" /> 刷新
        </Button>
        <span className="text-xs text-muted-foreground">
          {entries === null
            ? logsLoad.status === "error" ? "日志没读到" : "正在加载日志"
            : `最近 ${entries.length} 条，显示 ${filtered.length} 条 · 只读`}
        </span>
      </div>

      {logsLoad.status === "stale" && (
        <StaleBanner error={logsLoad.error} onRetry={load} />
      )}
      <Card className="py-1">
        <CardContent className="flex flex-col px-2 py-1">
          {entries === null ? (
            logsLoad.status === "error" ? (
              <div className="p-2">
                <LoadError title="日志" error={logsLoad.error} onRetry={load} />
              </div>
            ) : (
              <div className="p-2"><LoadSkeleton /></div>
            )
          ) : filtered.length === 0 ? (
            <div className="flex flex-col items-center gap-2 px-2 py-6 text-center text-sm text-muted-foreground">
              {entries.length === 0 ? (
                <p>还没有日志记录。Muse 开始干活后，操作会出现在这里。</p>
              ) : (
                <>
                  <p>没有匹配的日志（共 {entries.length} 条，被筛选挡住了）。</p>
                  <Button variant="outline" size="sm" onClick={() => { setQuery(""); setOp("all"); }}>
                    清除筛选，看全部
                  </Button>
                </>
              )}
            </div>
          ) : (
            filtered.map((e, i) => (
              <button
                key={`${e.time}-${i}`}
                onClick={() => setPeek(e)}
                className="flex items-center gap-3 rounded-lg px-2 py-2 text-left text-sm transition-colors hover:bg-accent/60"
              >
                <span title={new Date(e.time).toLocaleString("zh-CN", { hour12: false })}
                  className="shrink-0 text-xs text-muted-foreground tabular-nums">
                  {new Date(e.time).toLocaleString("zh-CN", {
                    month: "2-digit", day: "2-digit",
                    hour: "2-digit", minute: "2-digit", hour12: false,
                  })}
                </span>
                <Badge variant="secondary" className="shrink-0">
                  {OP_LABEL[e.op] ?? e.op}
                </Badge>
                <span title={e.detail} className="min-w-0 flex-1 truncate font-mono text-sm">
                  {e.detail}
                </span>
                <span className="hidden shrink-0 text-xs text-muted-foreground sm:inline">
                  {resultLabel(e.result)}
                </span>
              </button>
            ))
          )}
        </CardContent>
      </Card>

      <Sheet open={peek !== null} onOpenChange={(o) => !o && setPeek(null)}>
        <SheetContent className="w-[440px] max-w-[90vw]">
          {peek && (
            <>
              <SheetHeader>
                <SheetTitle>{OP_LABEL[peek.op] ?? peek.op}</SheetTitle>
                <SheetDescription>
                  {new Date(peek.time).toLocaleString("zh-CN", {
                    hour12: false,
                  })}
                </SheetDescription>
              </SheetHeader>
              <dl className="flex flex-col gap-2 px-4 pb-4 text-sm">
                <div>
                  <dt className="text-muted-foreground">详情</dt>
                  <dd className="font-mono break-all">{peek.detail}</dd>
                </div>
                <div>
                  <dt className="text-muted-foreground">账号</dt>
                  <dd className="font-mono break-all">
                    {peek.token_id || "（无）"}
                  </dd>
                </div>
                <div>
                  <dt className="text-muted-foreground">结果</dt>
                  <dd>{resultLabel(peek.result)}</dd>
                </div>
              </dl>
            </>
          )}
        </SheetContent>
      </Sheet>
    </div>
  );
}
