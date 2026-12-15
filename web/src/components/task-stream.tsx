import { useEffect, useRef, useState, type ReactNode } from "react";
import { CheckIcon, ChevronRightIcon, EyeIcon, FilePenIcon, SearchIcon, TerminalIcon, Undo2Icon, WrenchIcon } from "lucide-react";
import { controlTask, getTaskChanges, retryCheckpoint, undoTask, type ActivityEvent, type TaskChange, type TaskInfo } from "@/lib/api";
import { errorText } from "@/lib/errors";
import { formatBytes, timeAgo } from "@/lib/format";
import { Button } from "@/components/ui/button";
import { cn } from "@/lib/utils";
import { useConfirm } from "@/components/confirm-dialog";

/* Feedback stream (2026-12-09, Codex/Claude style): a task reads
 * as a narrative ledger, not a dashboard card. Header "已处理
 * X分Y秒", the agent's purpose reports as human sentences, action
 * groups folded into grey summary lines （已探索 N 个文件 / 已运行
 * N 条命令 / N 个文件已更改 +a -b), plan as a quiet checklist
 * section, and a steering bar at the bottom （纠偏 / 暂停 / 停止）. */

/* The same checkpoint-failure explanation on every task card
 * spams the stream (2026-12-13: the missing-directory note
 * repeated task after task). Report each distinct reason in
 * full once per session; later cards keep only the short fact. */
const checkpointNoteOwner = new Map<string, string>();
export function checkpointNoteOnce(note: string, taskId: string): string {
  const owner = checkpointNoteOwner.get(note);
  if (owner === undefined) checkpointNoteOwner.set(note, taskId);
  // The owning card keeps the full reason across re-renders;
  // every other card with the same reason shows only the fact.
  return owner === undefined || owner === taskId
    ? note
    : "未留存档点，改动不可撤销。";
}

export function useNow(intervalMs = 1000): number {
  const [now, setNow] = useState(() => Date.now());
  useEffect(() => {
    const t = setInterval(() => setNow(Date.now()), intervalMs);
    return () => clearInterval(t);
  }, [intervalMs]);
  return now;
}

// elapsedMs is the single source for task clock math (paused time
// excluded); elapsed/clockElapsed only format it differently.
export function elapsedMs(task: TaskInfo, toMs: number): number {
  let ms = toMs - new Date(task.started_at).getTime() - (task.paused_total_ms ?? 0);
  if (task.paused_at) ms -= toMs - new Date(task.paused_at).getTime();
  return Math.max(0, ms);
}

export function elapsed(task: TaskInfo, toMs: number): string {
  const sec = Math.floor(elapsedMs(task, toMs) / 1000);
  if (sec < 60) return `${sec} 秒`;
  const min = Math.floor(sec / 60);
  if (min < 60) return `${min} 分 ${sec % 60} 秒`;
  return `${Math.floor(min / 60)} 小时 ${min % 60} 分`;
}

const CATEGORY_ICON: Record<string, typeof EyeIcon> = {
  read: EyeIcon,
  search: SearchIcon,
  write: FilePenIcon,
  command: TerminalIcon,
  other: WrenchIcon,
  action: WrenchIcon,
};

function shortObject(e: ActivityEvent): string {
  const target = (e.target || "").trim();
  if (!target) return "未命名对象";
  // Relative path, not just basename: same-named files in
  // different folders must stay distinguishable.
  return target.replace(/\\/g, "/");
}

function eventLabel(e: ActivityEvent): string {
  const object = shortObject(e);
  if (e.category === "action") return object;
  if (e.category === "command") return `${e.status === "running" ? "正在运行" : "已运行"} ${object}`;
  if (e.category === "read") return e.tool === "list" ? `已列出目录 ${object}` : `已读取 ${object}`;
  if (e.category === "search") return `已搜索 ${object}`;
  if (e.category === "write") return e.tool === "mkdir" ? `已建目录 ${object}` : `已改 ${object}`;
  return `已调用 ${TOOL_CN[e.tool] ?? e.tool}${object ? ` ${object}` : ""}`;
}

/* One folded summary line per run of tool activity (Codex
 * style, Xiaowen approved 2026-12-13): counts only, never raw
 * command text or paths in the summary — details/diff appear
 * only after expanding. Segments in fixed order so the line
 * reads the same every time: commands, writes, reads, searches. */
/* Reported actions arrive flattened to "动词 对象：结果" text
 * (category "action"). The verb is the real category — counting
 * them as "N 个动作" threw it away and read as filler. Classify
 * by verb into the same buckets as tool events so a run reads
 * one concrete line （已运行 2 条命令 · 已改 3 个文件 · 已验证
 * 2 项）; an unrecognized verb keeps its own word, never a
 * vague bucket. */
const ACTION_KINDS: [RegExp, string][] = [
  [/^已?(运行|跑|执行)/, "command"],
  [/^已?(修改|改|写入|写|编辑|更新|修复|重构|新增|删除|移除|补齐|接入)/, "write"],
  [/^已?(读取|读|查看|查阅|探索|核查|检查|确认|对照|定位|摸清|查)/, "read"],
  [/^已?(搜索|查找|搜)/, "search"],
  [/^已?(验证|测试|复验|实测|验收)/, "verify"],
  [/^已?(审查|评审)/, "review"],
  [/^已?(部署|发布|上线)/, "deploy"],
  [/^已?(提交)/, "commit"],
  [/^已?(推送|同步)/, "push"],
  [/^已?(构建|编译|打包)/, "build"],
  [/^已?(截图)/, "shot"],
  [/^已?(汇报)/, "report"],
  [/^已?(创建|新建|建)/, "create"],
  [/^已?(安装)/, "install"],
];

export function actionKind(e: ActivityEvent): { kind: string; verb: string; object: string } {
  const text = (e.target || "").trim();
  const verb = text.split(/[\s：:]/)[0] || "已处理";
  const object = text.slice(verb.length).trim().split(/[：:]/)[0].trim();
  for (const [re, kind] of ACTION_KINDS) if (re.test(text)) return { kind, verb, object };
  return { kind: `verb:${verb}`, verb, object };
}

export function groupLabel(_category: string, events: ActivityEvent[]): string {
  const by = (c: string) => events.filter((e) => (e.category ?? "other") === c);
  const uniq = (list: ActivityEvent[]) => new Set(list.map(shortObject)).size;
  const actions = by("action").map(actionKind);
  const actCount = (kind: string) => actions.filter((a) => a.kind === kind).length;
  const actUniq = (kind: string) => new Set(actions.filter((a) => a.kind === kind).map((a) => a.object)).size;
  const segments: string[] = [];
  const cmds = by("command");
  const runningCmds = cmds.filter((e) => e.status === "running").length;
  if (runningCmds) segments.push(`正在运行 ${runningCmds} 条命令`);
  const ranCmds = cmds.length - runningCmds + actCount("command");
  if (ranCmds) segments.push(`已运行 ${ranCmds} 条命令`);
  const writes = by("write").filter((e) => e.tool !== "mkdir");
  const writeCount = uniq(writes) + actUniq("write");
  if (writeCount) segments.push(`已改 ${writeCount} 个文件`);
  const mkdirs = by("write").filter((e) => e.tool === "mkdir");
  if (mkdirs.length) segments.push(`已建 ${mkdirs.length} 个目录`);
  const reads = by("read").filter((e) => e.tool !== "list");
  const readCount = uniq(reads) + actUniq("read");
  if (readCount) segments.push(`已探索 ${readCount} 个文件`);
  const lists = by("read").filter((e) => e.tool === "list");
  if (lists.length) segments.push(`已列 ${lists.length} 个目录`);
  const searches = by("search").length + actCount("search");
  if (searches) segments.push(`已搜索 ${searches} 次`);
  const verify = actCount("verify");
  if (verify) segments.push(`已验证 ${verify} 项`);
  const review = actCount("review");
  if (review) segments.push(`已审查 ${review} 项`);
  const build = actCount("build");
  if (build) segments.push(`已构建 ${build} 次`);
  const shot = actCount("shot");
  if (shot) segments.push(`已截图 ${shot} 张`);
  const create = actCount("create");
  if (create) segments.push(`已新建 ${create} 个`);
  const install = actCount("install");
  if (install) segments.push(`已安装 ${install} 个`);
  for (const [kind, word] of [["deploy", "已部署"], ["commit", "已提交"], ["push", "已推送"]] as const) {
    const n = actCount(kind);
    if (n === 1) segments.push(word);
    else if (n > 1) segments.push(`${word} ${n} 次`);
  }
  const reports = actCount("report");
  if (reports) segments.push(`已汇报 ${reports} 次`);
  // Unknown verbs keep their own word with a count.
  const seen = new Set<string>();
  for (const a of actions) {
    if (!a.kind.startsWith("verb:") || seen.has(a.kind)) continue;
    seen.add(a.kind);
    segments.push(`${a.verb} ${actCount(a.kind)} 次`);
  }
  const rest = events.length - cmds.length - by("write").length - by("read").length - by("search").length - by("action").length;
  if (rest > 0) segments.push(`已调用 ${rest} 个工具`);
  const failed = events.filter((e) => e.status === "error").length;
  if (failed) segments.push(`${failed} 个失败`);
  return segments.join(" · ");
}

/* Finish aggregation (2026-12-13质感整改）: evidence/files/hash
 * detail folds into one grey summary line; the full list only
 * appears after expanding. The line only claims what the
 * summary actually says （验证通过 needs evidence, test count
 * and 已部署 are extracted, never invented). */
export function finishSummary(e: ActivityEvent): { conclusion: string; line: string; details: string[] } {
  const sum = e.summary;
  const conclusion = sum?.conclusion || e.target || "已完成";
  const evidence = sum?.evidence ?? [];
  const files = sum?.files ?? [];
  const hay = `${conclusion} ${evidence.join(" ")}`;
  const segments: string[] = [];
  if (evidence.length) segments.push("验证通过");
  const testMatch = hay.match(/(\d+)\s*(?:个|项)?\s*(?:测试|用例)/) || hay.match(/(?:测试|用例)[^\d]{0,8}(\d+)/);
  if (testMatch) segments.push(`${testMatch[1]} 个测试`);
  if (/已部署|部署(成功|完成|通过)|health ok/i.test(hay)) segments.push("已部署");
  if (files.length) segments.push(`改动 ${files.length} 个文件`);
  const details = [
    ...evidence.map((ev) => `验证：${ev}`),
    ...(files.length ? [`改动文件：${files.join("、")}`] : []),
  ];
  return { conclusion, line: segments.join(" · "), details };
}

function normalizeText(s: string): string {
  return s.replace(/[\s，。：:；;、·\-_/（）()【】「」]/g, "").toLowerCase();
}

/* Same-saying-twice check: containment or high bigram overlap.
 * Used so the finish line does not restate the narration that
 * immediately preceded it (the backend records both). */
export function saysSame(a: string, b: string): boolean {
  const na = normalizeText(a);
  const nb = normalizeText(b);
  if (!na || !nb) return false;
  // Containment only counts when lengths are comparable: a
  // short conclusion inside a long narration must not delete
  // the narration's extra information.
  if ((na.includes(nb) || nb.includes(na)) && Math.min(na.length, nb.length) / Math.max(na.length, nb.length) > 0.5) return true;
  const grams = (s: string) => new Set(Array.from({ length: Math.max(0, s.length - 1) }, (_, i) => s.slice(i, i + 2)));
  const ga = grams(na);
  const gb = grams(nb);
  if (!ga.size || !gb.size) return false;
  let hit = 0;
  for (const g of ga) if (gb.has(g)) hit++;
  return hit / Math.min(ga.size, gb.size) > 0.72;
}

function durationWord(ms: number): string {
  const sec = Math.max(0, Math.round(ms / 1000));
  if (sec < 60) return `${sec} 秒`;
  return `${Math.floor(sec / 60)} 分 ${sec % 60} 秒`;
}

export type ToolGroup = { category: string; events: ActivityEvent[] };
type StreamItem =
  | { kind: "narration"; key: string; text: string; detail?: string; at: string; groups: ToolGroup[] }
  | { kind: "directive"; key: string; text: string; at: string }
  | { kind: "system"; key: string; text: string; count: number; at: string }
  | { kind: "finish"; key: string; e: ActivityEvent; at: string; groups: ToolGroup[] }
  | { kind: "auto-continue"; key: string; text: string; at: string }
  | { kind: "blocked"; key: string; e: ActivityEvent; count: number };

/* Who produced a directive event. New events carry source
 * (user/system/stall-feedback) — root fix in the backend.
 * Legacy events have no source: classify by their known system
 * phrasing so old auto-feedback yellow cards fold into one grey
 * system line, while anything unrecognized stays a user
 * instruction card (never hide a real correction). */
export function directiveSource(e: ActivityEvent): "user" | "system" {
  if (e.source === "user") return "user";
  if (e.source) return "system";
  const t = e.target || "";
  if (
    t.startsWith("已向 Muse 反馈") ||
    t.startsWith("系统已向 Muse 反馈") ||
    t.startsWith("你在 MuseBridge 点了") ||
    t.startsWith("你暂停了这个任务") ||
    t.startsWith("你恢复了这个任务") ||
    t.startsWith("你停止了这个任务") ||
    t.startsWith("等待确认（将自动继续）")
  ) return "system";
  return "user";
}

export function buildStream(events: ActivityEvent[]): StreamItem[] {
  // Sort by effective time (at), id only as tiebreak: an
  // auto-continue release is recorded when the backend sweep
  // next runs, but stamped with the countdown expiry it took
  // effect at — id order would park it after later events
  // instead of where it belongs in the flow (2026-12-15).
  const chronological = [...events].sort((a, b) => {
    const ta = Date.parse(a.at), tb = Date.parse(b.at);
    if (Number.isFinite(ta) && Number.isFinite(tb) && ta !== tb) return ta - tb;
    return a.id - b.id;
  });
  const items: StreamItem[] = [];
  for (const e of chronological) {
    if (e.category === "finish" || e.tool === "finish") {
      // The finish report is recorded twice upstream: once as
      // narration, once as finish. The finish line keeps only
      // the conclusion, so drop the narration that already said
      // the same thing (search back past the action group).
      const { conclusion } = finishSummary(e);
      let carried: ToolGroup[] = [];
      for (let i = items.length - 1; i >= 0; i--) {
        const it = items[i];
        if (it.kind === "narration" && (saysSame(it.text, e.target) || saysSame(it.text, conclusion))) {
          carried = it.groups;
          items.splice(i, 1);
        }
        break;
      }
      items.push({ kind: "finish", key: String(e.id), e, at: e.at, groups: carried });
      continue;
    }
    if (e.category === "directive" || e.tool === "directive") {
      // Stall feedback lives only in the banner counter
      // (2026-12-13定版）: never a stream line, not even grey.
      if (e.source === "stall-feedback" || (!e.source && ((e.target || "").startsWith("已向 Muse 反馈") || (e.target || "").startsWith("系统已向 Muse 反馈")))) continue;
      if (directiveSource(e) === "system") {
        // Auto/system feedback never becomes a big card: merge
        // consecutive ones into one grey line with a count.
        const last = items[items.length - 1];
        if (last?.kind === "system") { last.count++; last.at = e.at; }
        else items.push({ kind: "system", key: String(e.id), text: e.target, count: 1, at: e.at });
      } else {
        items.push({ kind: "directive", key: String(e.id), text: e.target, at: e.at });
      }
      continue;
    }
    if (e.category === "auto-continue" || e.tool === "auto-continue") {
      // Auto-continue release: its own in-stream note at the
      // effective-time position, never pinned above the stream
      // and never merged away (each release keeps its place).
      items.push({ kind: "auto-continue", key: String(e.id), text: e.target, at: e.at });
      continue;
    }
    if (e.category === "auto-review" || e.tool === "auto-review") {
      // Auto-approve outcomes: one weak system line, never a card.
      const last = items[items.length - 1];
      if (last?.kind === "system" && last.text === e.target) { last.count++; last.at = e.at; }
      else items.push({ kind: "system", key: String(e.id), text: e.target, count: 1, at: e.at });
      continue;
    }
    if (e.tool === "report") {
      // Semantic in-place update: a repeated narration replaces
      // the previous line instead of stacking duplicates.
      const last = items[items.length - 1];
      if (last?.kind === "narration" && last.text === e.target) {
        last.at = e.at; last.detail = e.detail;
      } else {
        items.push({ kind: "narration", key: String(e.id), text: e.target, detail: e.detail, at: e.at, groups: [] });
      }
      continue;
    }
    if (e.status === "blocked") {
      const last = items[items.length - 1];
      if (last?.kind === "blocked" && blockedText(last.e) === blockedText(e)) last.count++;
      else items.push({ kind: "blocked", key: String(e.id), e, count: 1 });
      continue;
    }
    const category = e.category ?? "other";
    // Tool activity lives INSIDE the assistant bubble (方案1,
    // 2026-12-14): folded small line at the bubble bottom,
    // never a bare row under the bubble. Attach to the latest
    // assistant bubble; with none yet, open a tool-only bubble.
    let host = items[items.length - 1];
    if (!host || (host.kind !== "narration" && host.kind !== "finish")) {
      host = { kind: "narration", key: `tools-${e.id}`, text: "", at: e.at, groups: [] };
      items.push(host);
    }
    const lastGroup = host.groups[host.groups.length - 1];
    // Consecutive tool activity folds into ONE summary line even
    // across categories; a narration in between starts a new
    // bubble, so groups within one bubble only split on
    // system/directive/blocked items recorded between runs.
    if (lastGroup) {
      lastGroup.events.push(e);
      if (lastGroup.category !== category) lastGroup.category = "mixed";
    } else {
      host.groups.push({ category, events: [e] });
    }
  }
  return items;
}

/* Single semantic bubble renderer (2026-12-14): narration, tool
 * groups, finish evidence and the change summary all render
 * INSIDE one assistant bubble — nothing hangs under it. Radius
 * is explicit 24px on all corners (Muse mobile sample); width
 * floors when the bubble carries folded rows so the summary
 * label can never be squeezed into vertical text. */
export function AssistantBubble({ children, wide = false, className }: { children: ReactNode; wide?: boolean; className?: string }) {
  return (
    <div data-mb-assistant-bubble="" className={cn(
      "mr-auto max-w-3/4 rounded-xl mb-assistant-bubble px-4 py-3 text-sm leading-relaxed sm:max-w-md",
      wide ? "w-full" : "w-fit", className,
    )}>{children}</div>
  );
}

/* Path labels break after "/" first (wbr), only falling back to
 * anywhere-wrap for a single over-long segment — never one
 * character per line. */
function BreakablePath({ text }: { text: string }) {
  const parts = text.split("/");
  return <>{parts.map((p, i) => <span key={i}>{p}{i < parts.length - 1 ? <>/<wbr /></> : null}</span>)}</>;
}

function EventDetail({ e }: { e: ActivityEvent }) {
  return (
    <div className="py-1">
      {/* Narrow bubbles: stats are unshrinkable, so the row wraps
          and the whole stats group drops to a second right-aligned
          line instead of squeezing the label into vertical text
          (same fix the group summary line already had). */}
      <div data-mb-detail-row="" className="flex flex-wrap items-start gap-x-2 gap-y-1 text-sm">
        <span
          className={cn(
            "mt-2 size-1.5 shrink-0 rounded-full",
            e.status === "ok" ? "bg-ok" : e.status === "running" ? "bg-primary animate-pulse" : "bg-bad",
          )}
        />
        <span data-mb-detail-label="" className="min-w-32 flex-1 text-xs [overflow-wrap:anywhere] text-muted-foreground" title={e.detail || e.target}>
          <span className="font-medium text-foreground/80"><BreakablePath text={eventLabel(e)} /></span>
          {e.detail && e.detail !== e.target ? <span>{` · `}<BreakablePath text={e.detail} /></span> : null}
        </span>
        <span data-mb-detail-stats="" className="ml-auto flex max-w-full flex-wrap justify-end gap-x-2 gap-y-1">
          {(e.lines_added || e.lines_removed) ? (
            <span className="text-xs whitespace-nowrap tabular-nums">
              <span className="text-ok-foreground">+{e.lines_added ?? 0}</span>{" "}
              <span className="text-bad-foreground">-{e.lines_removed ?? 0}</span>
            </span>
          ) : null}
          {e.bytes !== undefined && e.bytes > 0 && <span className="text-xs whitespace-nowrap tabular-nums text-muted-foreground">{formatBytes(e.bytes)}{e.duration_ms > 0 ? <span data-mb-detail-rate="" className="hidden sm:inline">{` · ${formatBytes(e.bytes / (e.duration_ms / 1000))}/s`}</span> : null}</span>}
          {e.duration_ms > 0 && <span className="text-xs whitespace-nowrap tabular-nums text-muted-foreground">{durationWord(e.duration_ms)}</span>}
          <span className="text-xs whitespace-nowrap text-muted-foreground">{timeAgo(e.at)}</span>
        </span>
      </div>
      {e.output && (
        <pre className="mt-1 ml-4 max-h-48 overflow-auto rounded-lg bg-muted/60 p-2 font-mono text-xs leading-relaxed whitespace-pre-wrap">
          {e.output}
        </pre>
      )}
    </div>
  );
}

export function GroupLine({ category, events, now, defaultOpen = false, bare = false }: { category: string; events: ActivityEvent[]; now?: number; defaultOpen?: boolean; bare?: boolean }) {
  const running = events.some((e) => e.status === "running");
  const hasError = events.some((e) => e.status === "error");
  const [open, setOpen] = useState(defaultOpen);
  const shown = open;
  const Icon = CATEGORY_ICON[category] ?? (events.some((e) => e.category === "command") ? TerminalIcon : WrenchIcon);
  const totalBytes = events.reduce((sum, e) => sum + (e.bytes ?? 0), 0);
  const totalMs = events.reduce((sum, e) => sum + (e.duration_ms ?? 0), 0);
  const added = events.reduce((sum, e) => sum + (e.lines_added ?? 0), 0);
  const removed = events.reduce((sum, e) => sum + (e.lines_removed ?? 0), 0);
  const runningSince = running ? Math.min(...events.filter((e) => e.status === "running").map((e) => new Date(e.at).getTime())) : 0;
  const runningMs = running && now ? Math.max(0, now - runningSince) : 0;
  return (
    <div data-mb-bubble-tools="" className={bare ? "" : "mt-2 border-t border-foreground/10 pt-2"}>
      <button
        className="flex w-full flex-wrap items-start gap-x-2 gap-y-1 rounded-lg px-1 py-1 text-left text-xs leading-relaxed text-muted-foreground hover:text-foreground"
        onClick={() => setOpen((v) => !v)}
        aria-expanded={shown}
      >
        <Icon className={cn("mt-1 size-3.5 shrink-0", running && "animate-pulse", hasError && !running && "text-bad-foreground")} />
        <span data-mb-tool-label="" className={cn("min-w-40 flex-1 [overflow-wrap:anywhere]", running && "text-foreground/80")}>{groupLabel(category, events)}</span>
        {(added > 0 || removed > 0) && (
          <span className="shrink-0 text-xs tabular-nums"><span className="text-ok-foreground">+{added}</span> <span className="text-bad-foreground">-{removed}</span></span>
        )}
        {runningMs > 0 && <span className="shrink-0 text-xs tabular-nums">已运行 {durationWord(runningMs)}</span>}
        {!running && events.some((e) => e.category === "command") && totalMs > 0 && <span className="shrink-0 text-xs tabular-nums">{durationWord(totalMs)}</span>}
        {totalBytes > 0 && <span className="shrink-0 text-xs tabular-nums">{formatBytes(totalBytes)}{running ? " · 传输中" : ""}</span>}
        <ChevronRightIcon className={cn("mt-1 size-3.5 shrink-0 transition-transform", shown && "rotate-90")} />
      </button>
      {shown && (
        <div className="mb-anim-fade ml-2 border-l pl-3">
          {events.map((e) => (
            <EventDetail key={e.id} e={e} />
          ))}
        </div>
      )}
    </div>
  );
}

/* Finish reads like Codex/Claude: one conclusion sentence in
 * the narrative flow (no big card), then one grey summary line
 * （验证通过 · N 个测试 · 已部署 · 改动 N 个文件） that expands
 * to the evidence/file detail on click. */
export function FinishLine({ e, groups = [], now, children, className }: { e: ActivityEvent; groups?: ToolGroup[]; now?: number; children?: ReactNode; className?: string }) {
  const [open, setOpen] = useState(false);
  const { conclusion, line, details } = finishSummary(e);
  return (
    <AssistantBubble wide={groups.length > 0 || !!children} className={className}>
      <p className="flex items-start gap-2 text-sm leading-relaxed">
        <CheckIcon className="mt-1 size-4 shrink-0 text-ok-foreground" />
        <span className="min-w-0 flex-1">{conclusion}</span>
      </p>
      {line && (
        <Button
          variant="ghost"
          size="sm"
          className="mt-1 h-auto min-h-7 gap-1 px-2 py-1 text-left text-xs font-normal whitespace-normal text-muted-foreground"
          onClick={() => setOpen((v) => !v)}
          aria-expanded={open}
        >
          {line}
          {details.length > 0 && <ChevronRightIcon className={cn("size-3.5 shrink-0 transition-transform", open && "rotate-90")} />}
        </Button>
      )}
      {open && details.length > 0 && (
        <ul className="mb-anim-fade mt-1 ml-2 flex flex-col gap-1 border-l pl-3">
          {details.map((d) => (
            <li key={d} className="text-xs leading-relaxed [overflow-wrap:anywhere] text-muted-foreground">{d}</li>
          ))}
        </ul>
      )}
      {groups.map((g, i) => (
        <GroupLine key={i} category={g.category} events={g.events} now={now} />
      ))}
      {children}
    </AssistantBubble>
  );
}

const TOOL_CN: Record<string, string> = {
  write: "写入文件", mkdir: "建目录", exec: "运行命令",
  read: "读取文件", list: "列目录", search: "搜索", action: "动作", report: "汇报",
};

const BLOCKED_WHY: Record<string, string> = {
  no_task: "它还没报计划领任务",
  unknown_task: "任务编号不存在",
  wrong_token: "任务编号不是它的",
  stopped: "任务已被你停止",
  paused: "任务已被你暂停",
  waiting: "等你确认",
  waiting_auto: "在等自动放行倒计时",
  finished: "任务已经结束",
  plan_done_no_finish: "计划打满了但没报完成",
  plan_stale: "计划太久没更新",
  report_expired: "汇报过期了",
  directive: "先送达你的纠偏指令",
  file_claimed: "另一个任务正在写同一个文件",
  tool_blocked: "这个工具在设置里被关了",
};

export function blockedText(e: ActivityEvent): string {
  const what = TOOL_CN[e.tool] ?? "一次操作";
  const why = (e.reason_code && BLOCKED_WHY[e.reason_code]) || "不符合当前规则";
  const next = e.next_step ? `下一步：${e.next_step}。` : "";
  return `已拦下${what}：${why}。${next}`;
}

function splitDiff(diff: string): { path: string; body: string }[] {
  if (!diff) return [];
  const parts = diff.split(/(?=^diff --git )/m).filter(Boolean);
  return parts.map((body) => {
    const m = body.match(/^diff --git a\/(.+?) b\//m);
    return { path: m ? m[1] : "diff", body };
  });
}

export function Changes({ task }: { task: TaskInfo }) {
  const confirm = useConfirm();
  const [changes, setChanges] = useState<TaskChange[] | null>(null);
  const [diff, setDiff] = useState("");
  const [open, setOpen] = useState(false);
  const [openFile, setOpenFile] = useState<string>("");
  const [busy, setBusy] = useState(false);
  const [msg, setMsg] = useState("");
  const loadedFor = useRef("");

  const load = async () => {
    setBusy(true);
    try {
      const res = await getTaskChanges(task.id);
      setChanges(res.changes);
      setDiff(res.diff ?? "");
    } catch (err) {
      setMsg(errorText(err, "读取改动失败"));
    } finally {
      setBusy(false);
    }
  };

  useEffect(() => {
    if (task.checkpoint?.undoable && loadedFor.current !== task.id + task.last_activity_at) {
      loadedFor.current = task.id + task.last_activity_at;
      void load();
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [task.id, task.last_activity_at, task.checkpoint?.undoable]);

  if (!task.checkpoint?.undoable) {
    // One quiet line, not a warning block: the note already says
    // why (usually the reported workspace is not a git repo on
    // this PC); repeating the full explanation every render
    //spammed the stream end. Details live in the title tooltip.
    return (
      <div data-mb-changes="" className="mt-2 flex flex-wrap items-center gap-x-2 gap-y-1 border-t border-foreground/10 pt-2">
        <p className="text-xs text-muted-foreground"
          title="现在补留的话，存档点是此刻的状态，之后撤销只退回补留这一刻，退不回任务开始前。">
          {checkpointNoteOnce(task.checkpoint?.note ?? "未留存档点，改动不可撤销。", task.id)}
        </p>
        <Button
          variant="ghost"
          size="sm"
          className="h-7 px-2 text-xs text-muted-foreground"
          disabled={busy}
          onClick={async () => {
            setBusy(true);
            try {
              const res = await retryCheckpoint(task.id);
              setMsg(res.ok ? "存档点补上了：撤销将退回补留这一刻（不是任务开始前）。" : res.note ?? "还是没留上，稍后再试。");
              if (res.ok) await load();
            } catch {
              setMsg("重试失败，稍后再试。");
            } finally {
              setBusy(false);
            }
          }}
        >
          现在补留存档点
        </Button>
        {msg && <p className="text-xs">{msg}</p>}
      </div>
    );
  }
  const added = (changes ?? []).reduce((a, c) => a + c.added, 0);
  const removed = (changes ?? []).reduce((a, c) => a + c.removed, 0);
  const files = splitDiff(diff);
  return (
    <div data-mb-changes="" className="mt-2 flex flex-col gap-1 border-t border-foreground/10 pt-2">
      <div className="flex flex-wrap items-center gap-2">
        <button
          className="inline-flex items-center gap-2 rounded-full px-2 py-1 text-xs text-muted-foreground hover:bg-muted/50"
          onClick={() => { setOpen((v) => !v); if (!open) void load(); }}
        >
          <FilePenIcon className="size-3.5" />
          {changes === null
            ? "查看文件改动"
            : changes.length === 0
              ? "暂无文件改动"
              : `${changes.length} 个文件已更改`}
          {changes && changes.length > 0 && (
            <span className="tabular-nums">
              <span className="text-ok-foreground">+{added}</span> <span className="text-bad-foreground">-{removed}</span>
            </span>
          )}
          <ChevronRightIcon className={cn("size-3 transition-transform", open && "rotate-90")} />
        </button>
        {changes !== null && changes.length > 0 && (
        <Button
          variant="ghost"
          size="sm"
          disabled={busy}
          onClick={async () => {
            const active = task.status === "running" || task.status === "paused";
            const ok = await confirm({
              key: "undo-task",
              title: active ? "任务还在运行，确定撤销？" : "把文件退回任务开始前的状态？",
              description: active
                ? "撤销会先停止这个任务，再把文件退回任务开始前。撤销前的状态会先备份到仓库的 .git 目录里，退错了能找回。"
                : "撤销前的状态会先备份到仓库的 .git 目录里，退错了能找回。",
              confirmLabel: "撤销",
              destructive: true,
            });
            if (!ok) return;
            setBusy(true);
            try {
              if (active) await controlTask(task.id, "stop");
              const res = await undoTask(task.id);
              setMsg(res.note ?? "已退回任务开始前。");
              await load();
            } catch (err) {
              setMsg(errorText(err, "撤销失败"));
            } finally {
              setBusy(false);
            }
          }}
        >
          <Undo2Icon className="size-3.5" /> 撤销
        </Button>
        )}
      </div>
      {msg && <p className="text-xs">{msg}</p>}
      {open && changes && (
        <div className="flex flex-col">
          {changes.map((c) => {
            const fileDiff = files.find((f) => f.path === c.path || f.path.endsWith(c.path));
            return (
              <div key={c.path}>
                <button
                  className="flex w-full items-center gap-2 px-1 py-1 text-left text-sm hover:bg-muted/50"
                  onClick={() => setOpenFile(openFile === c.path ? "" : c.path)}
                >
                  <span className="min-w-0 flex-1 truncate font-mono text-xs">{c.path}</span>
                  {c.new && <span className="text-xs text-ok-foreground">新建</span>}
                  <span className="text-xs tabular-nums">
                    <span className="text-ok-foreground">+{c.added}</span> <span className="text-bad-foreground">-{c.removed}</span>
                  </span>
                </button>
                {openFile === c.path && fileDiff && (
                  <pre className="max-h-80 overflow-auto rounded-lg bg-muted/60 p-2 font-mono text-xs leading-relaxed whitespace-pre-wrap">
                    {fileDiff.body}
                  </pre>
                )}
              </div>
            );
          })}
        </div>
      )}
    </div>
  );
}

/* Bottom control pill (2026-12-12, scheme C, Cursor-style,
 * Xiaowen picked): state-driven small pill — only status + stop
 * stay resident; pause / auto-approve / workspace live in the
 * overflow menu (progressive disclosure). Idle/finished tasks
 * show no pill at all. */
