import { useCallback, useEffect, useMemo, useState } from "react";
import { CACHE_ERROR_EVENT, CACHE_UPDATED_EVENT, cachedJson, getJson, postJson } from "../lib/api";
import { useLoad } from "@/lib/use-load";
import { LoadError, LoadSkeleton, StaleBanner } from "@/components/async-state";
import { toast } from "@/lib/toast";
import {
  AppWindowIcon, BookOpenIcon, BrainIcon, ClockIcon, CodeIcon,
  DatabaseIcon, FolderOpenIcon, GitBranchIcon, GlobeIcon,
  ListOrderedIcon, MonitorIcon, PuzzleIcon, RefreshCwIcon, SearchIcon,
  type LucideIcon,
} from "lucide-react";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import {
  Dialog, DialogContent, DialogDescription,
  DialogHeader, DialogTitle,
} from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { Switch } from "@/components/ui/switch";
import { cn } from "@/lib/utils";
import { useConfirm } from "@/components/confirm-dialog";

/* 已装工具管理：分组开关、单个工具开关、真测试、卸载。市场已砍（2026-12-12）。 */

const ICONS: Record<string, LucideIcon> = {
  monitor: MonitorIcon, folder: FolderOpenIcon, "app-window": AppWindowIcon,
  "git-branch": GitBranchIcon, code: CodeIcon, book: BookOpenIcon,
  brain: BrainIcon, globe: GlobeIcon, clock: ClockIcon,
  database: DatabaseIcon, search: SearchIcon, "list-ordered": ListOrderedIcon,
  puzzle: PuzzleIcon, github: GitBranchIcon,
};

type MarketTool = { name: string; description: string; enabled: boolean; restricted?: boolean; danger?: string };
type Group = {
  id: string; name: string; description: string; icon: string;
  category: string; enabled: boolean; status: string; open_note?: string; removable?: boolean; tools: MarketTool[];
};
const TILE = ["bg-tile-1/15 text-tile-1","bg-tile-2/15 text-tile-2","bg-tile-3/15 text-tile-3","bg-tile-4/15 text-tile-4","bg-tile-5/15 text-tile-5","bg-tile-6/15 text-tile-6"];
const tile = (k:string)=>TILE[[...k].reduce((a,c)=>a+c.charCodeAt(0),0)%TILE.length];
type Market = { groups: Group[]; total: number; exposed: number; connected: boolean };
type OneMCP = { settings: { auto_update: boolean; status: string; message: string; last_check?: string; last_update?: string; versions?: Record<string,string>; managed: boolean; embedded?: boolean; pid?: number }; installer: boolean; runtime: string };
type GitHubSync = {
  logged_in: boolean; phase: string; message: string; repo: string;
  last_sync_at: string; last_sync_result: string; mirror_ready: boolean;
};

// 工具说明中文化：按名字关键词给人话说明，不露英文原文。
function toolDesc(name: string): string {
  const map: [string, string][] = [
    ["append", "往文件末尾追加内容"], ["copy", "复制文件"], ["move", "移动或改名"],
    ["create_directory", "新建文件夹"], ["directory_tree", "看文件夹结构树"],
    ["edit", "改文件内容"], ["get_file_info", "看文件大小和修改时间"],
    ["list_allowed", "看授权了哪些目录"], ["list_directory", "列文件夹里的东西"],
    ["read", "读文件内容"], ["search", "搜索文件"], ["write", "写文件"],
    ["start_process", "启动程序或命令"], ["read_process_output", "看命令输出"],
    ["kill", "停掉进程"], ["list_processes", "看正在跑的进程"],
    ["status", "看仓库状态"], ["log", "看提交记录"], ["diff", "看改动差异"],
    ["commit", "提交改动"], ["branch", "看或切分支"], ["checkout", "切换分支"],
    ["snapshot", "看屏幕截图"], ["click", "点鼠标"], ["type", "打字输入"],
    ["key", "按键盘"], ["scroll", "滚动页面"], ["resolve", "查库的文档编号"],
    ["query", "查文档内容"], ["symbol", "按符号找代码"], ["reference", "找引用位置"],
    ["get_current_time", "看当前时间"], ["convert_time", "换算时区"],
    ["force_terminate", "强制停掉进程"], ["interact_with_process", "给运行中的命令发输入"],
    ["get_config", "看桌面控制的配置"], ["set_config", "改桌面控制的配置"],
    ["get_usage", "看使用统计"], ["get_recent", "看最近的调用记录"],
    ["give_feedback", "给桌面控制提反馈"], ["start_search", "开始搜索文件内容"],
    ["stop_search", "停下搜索"], ["list_searches", "看搜索进度"],
    ["list_sessions", "看命令会话"], ["write_pdf", "生成 PDF 文件"],
    ["read_media", "读图片等媒体文件"], ["list_directory_with_sizes", "列文件夹并看大小"],
    ["git_add", "把改动加入暂存"], ["git_create_branch", "新建分支"],
    ["git_diff_staged", "看已暂存的改动"], ["git_diff_unstaged", "看未暂存的改动"],
    ["git_merge", "合并分支"], ["git_remote", "看远程仓库"], ["git_reset", "撤销暂存或提交"],
    ["git_show", "看某次提交详情"], ["activate_project", "激活要分析的项目"],
    ["initial_instructions", "读代码理解的使用说明"], ["serena_repl", "运行代码分析命令"],
    ["App", "打开或切换应用"], ["Click", "点鼠标"], ["Clipboard", "读写剪贴板"],
    ["FileSystem", "操作文件"], ["Move", "移动鼠标"], ["MultiEdit", "批量改文件"],
    ["MultiSelect", "多选操作"], ["Notification", "发桌面通知"], ["PowerShell", "跑 PowerShell 命令"],
    ["Process", "看或管进程"], ["Registry", "读写注册表"], ["Scrape", "抓网页内容"],
    ["Scroll", "滚动"], ["Shortcut", "按快捷键"], ["Snapshot", "看屏幕截图"],
    ["Type", "打字输入"], ["Wait", "等待一会儿"],
  ];
  for (const [k, v] of map) if (name.includes(k)) return v;
  return "暂无中文说明（英文原名在下方小字）";
}


export default function Tools() {
  const confirm = useConfirm();
  // Four-state loads: a failed first fetch is an error with retry,
  // never an endless skeleton; a failed refresh keeps old data
  // marked stale (see lib/use-load.ts).
  const marketLoad = useLoad<Market>(
    (fresh) => cachedJson<Market>("/local/v1/market", { fresh }),
    { pollMs: 15000, pollFresh: true },
  );
  const market = marketLoad.data;
  const [query, setQuery] = useState("");
  const [cat, setCat] = useState("全部");
  const [detail, setDetail] = useState<Group | null>(null);
  const [testing, setTesting] = useState("");
  const ghLoad = useLoad<GitHubSync>(() => getJson<GitHubSync>("/local/v1/github-sync"));
  const gh = ghLoad.data;
  const onemcpLoad = useLoad<OneMCP>(() => getJson<OneMCP>("/local/v1/onemcp/settings"));
  const onemcp = onemcpLoad.data;
  const [testResults, setTestResults] = useState<Record<string,{ok:boolean;message:string;ms:number}>>({});
  const [catOpen, setCatOpen] = useState(false);
  const [onemcpOpen, setOnemcpOpen] = useState(false);

  // fresh=true after a mutation (switch/uninstall): bypass the
  // stale cache copy so the control does not bounce back to the
  // pre-switch state. Plain load() paints from cache instantly and
  // the background refresh swaps new data in via the event below.
  const { reload: reloadMarket, setData: setMarket, markStale: markMarketStale } = marketLoad;
  const { reload: reloadGh } = ghLoad;
  const { reload: reloadOnemcp } = onemcpLoad;
  const load = useCallback((fresh = false) => {
    reloadMarket(fresh);
    reloadGh();
    reloadOnemcp();
  }, [reloadMarket, reloadGh, reloadOnemcp]);
  useEffect(() => {
    const onCache = (e: Event) => {
      const d = (e as CustomEvent<{ path: string; data: Market }>).detail;
      if (d?.path === "/local/v1/market") setMarket(d.data);
    };
    const onCacheError = (e: Event) => {
      const d = (e as CustomEvent<{ path: string; error: string }>).detail;
      if (d?.path === "/local/v1/market") markMarketStale(d.error);
    };
    window.addEventListener(CACHE_UPDATED_EVENT, onCache);
    window.addEventListener(CACHE_ERROR_EVENT, onCacheError);
    return () => {
      window.removeEventListener(CACHE_UPDATED_EVENT, onCache);
      window.removeEventListener(CACHE_ERROR_EVENT, onCacheError);
    };
  }, [setMarket, markMarketStale]);
  useEffect(() => {
    if (location.hash === "#tools-detail") {
      getJson<Market>("/local/v1/market").then((m) => setDetail(m.groups?.[1] ?? m.groups?.[0] ?? null)).catch(() => {});
    }
    const id = setInterval(() => { reloadGh(); reloadOnemcp(); }, 15000);
    return () => clearInterval(id);
  }, [reloadGh, reloadOnemcp]);
  useEffect(() => {
    if (gh?.phase !== "waiting") return;
    const id = setInterval(load, 2000);
    return () => clearInterval(id);
  }, [gh?.phase, load]);

  const cats = useMemo(() => {
    const s = new Set<string>(["全部"]);
    market?.groups.forEach((g) => s.add(g.category));
    return [...s];
  }, [market]);

  const match = (name: string, desc: string, category: string) =>
    (cat === "全部" || category === cat) &&
    (name + desc).toLowerCase().includes(query.trim().toLowerCase());

  const switchGroup = async (g: Group, enabled: boolean) => {
    const prev = market;
    // Optimistic: flip now, confirm with a fresh fetch after; a
    // stale-cache reload here used to bounce the switch back.
    setMarket((m) => m ? { ...m, groups: m.groups.map((x) => x.id === g.id ? { ...x, enabled } : x) } : m);
    try {
      await postJson("/local/v1/market/switch", { group: g.id, enabled });
      toast.success(enabled ? `「${g.name}」已启用，已同步到 1MCP` : `「${g.name}」已停用，已同步到 1MCP，Muse 看不到也调不了`);
      load(true);
    } catch { if (prev) setMarket(prev); toast.error("开关失败"); }
  };
  const switchTool = async (tool: string, enabled: boolean) => {
    const prev = market;
    setMarket((m) => m ? { ...m, groups: m.groups.map((x) => ({ ...x, tools: x.tools.map((t) => t.name === tool ? { ...t, enabled } : t) })) } : m);
    try {
      await postJson("/local/v1/market/switch", { tool, enabled });
      load(true);
    } catch { if (prev) setMarket(prev); toast.error("开关失败"); }
  };
  const test = async (g: Group) => {
    setTesting(g.id);
    try {
      const r = await postJson<{ ok: boolean; message: string; ms: number }>("/local/v1/market/test", { group: g.id });
      setTestResults((p)=>({...p,[g.id]:r}));
      if (r.ok) toast.success(`${g.name} 测试通过（${r.ms} 毫秒）`);
      else toast.error(`${g.name}：${r.message}`);
    } catch { toast.error("测试失败"); }
    setTesting("");
  };
  const uninstall = async (g: Group) => {
    try {
      await postJson("/local/v1/plugins/remove", { id: g.id });
      toast.success(`「${g.name}」已卸载`);
      setDetail(null); load(true);
    } catch { toast.error("卸载失败"); }
  };

  if (marketLoad.status === "loading") return <LoadSkeleton className="h-64" />;
  if (!market) return <LoadError title="工具列表" error={marketLoad.error} onRetry={() => load(true)} />;
  const q = query.trim().toLowerCase();
  const groups = market.groups.filter((g) =>
    (cat === "全部" || g.category === cat) &&
    (!q || (g.name + g.description).toLowerCase().includes(q) ||
      g.tools.some((t) => (t.name + toolDesc(t.name)).toLowerCase().includes(q))));
  const detailGroup = detail ? market.groups.find((g) => g.id === detail.id) ?? detail : null;

  const ghInstall = async () => {
    try {
      const r = await postJson("/local/v1/github-sync/install", {});
      toast.success(r.message ?? "浏览器会打开 GitHub 登录页");
      load(true);
    } catch { toast.error("没能打开登录窗口，再试一次"); }
  };
  const ghSyncNow = async () => {
    try {
      const r = await postJson("/local/v1/github-sync/sync", {});
      if (r.ok) toast.success(r.message); else toast.error(r.message);
      load(true);
    } catch { toast.error("同步没启动，再试一次"); }
  };
  const ghDisconnect = async () => {
    if (!(await confirm({ key: "github-disconnect", title: "断开 GitHub 同步？", description: "这台电脑上存的 GitHub 登录凭据会被删除，之后自动同步会停。", confirmLabel: "断开", destructive: true }))) return;
    try {
      const r = await postJson("/local/v1/github-sync/disconnect", {});
      toast.success(r.message);
      load(true);
    } catch { toast.error("断开失败"); }
  };
  const ghMatches = match("GitHub 同步", "把代码自动推到 GitHub 仓库", "开发");

  const appIcon = (Icon: LucideIcon, key: string) => (
    <span className={cn("relative flex size-11 shrink-0 items-center justify-center overflow-hidden rounded-xl", tile(key))}>
      <Icon className="size-6" />
    </span>);
  return (
    <div className="mx-auto flex w-full max-w-5xl flex-col pb-8">
      <div className="relative">
          <Button variant="ghost" size="icon" onClick={() => load(true)} aria-label="刷新" className="mb-hit mb-hit-6 absolute top-1/2 right-1 z-10 size-8 -translate-y-1/2"><RefreshCwIcon className="size-4"/></Button>
        <SearchIcon className="absolute top-1/2 left-4 size-5 -translate-y-1/2 text-muted-foreground" />
        <Input value={query} onChange={(e)=>setQuery(e.target.value)} placeholder="搜索工具" aria-label="搜索工具" className="h-12 rounded-full border-2 pr-12 pl-12 text-base shadow-none focus-visible:ring-0" />
      </div>
      <div className="flex flex-wrap gap-2 pt-4 pb-1">
        {(catOpen?cats:cats.slice(0,6)).map((c)=>(<Button key={c} variant={cat===c?"default":"secondary"} onClick={()=>setCat(c)} className={cn("shrink-0 rounded-full active:scale-95",cat===c&&"bg-foreground font-semibold text-background hover:bg-foreground/90")}>{c}</Button>))}
        {cats.length>6 && <Button variant="secondary" onClick={()=>setCatOpen(v=>!v)} className="shrink-0 rounded-full">{catOpen?"收起":"更多 ⌄"}</Button>}
      </div>
      <div className="flex flex-wrap gap-2 pt-2 text-xs"><Badge variant={market.connected?"ok":"destructive"}>{market.connected?"1MCP 已连接":"1MCP 未连接"}</Badge><Badge variant="secondary">已加载 {market.total} 个工具</Badge><Badge variant="secondary">开放 {market.exposed} 个</Badge></div>
      {marketLoad.status === "stale" && <StaleBanner className="mt-3" error={marketLoad.error} onRetry={() => load(true)} />}
      {onemcpLoad.status === "loading" && <div className="pt-6"><LoadSkeleton /></div>}
      {onemcpLoad.status === "error" && <LoadError className="mt-6" title="1MCP 设置" error={onemcpLoad.error} onRetry={() => onemcpLoad.reload()} />}
      {onemcpLoad.status === "stale" && <StaleBanner className="mt-6" error={onemcpLoad.error} onRetry={() => onemcpLoad.reload()} />}
      {ghLoad.status === "error" && <LoadError className="mt-3" title="GitHub 同步状态" error={ghLoad.error} onRetry={() => ghLoad.reload()} />}
      {ghLoad.status === "stale" && <StaleBanner className="mt-3" error={ghLoad.error} onRetry={() => ghLoad.reload()} />}

      <section className="pt-6"><div className="flex items-end justify-between"><h2 className="text-xl font-bold">已连接</h2><span className="text-xs text-muted-foreground">{groups.length} 个工具组</span></div>
          <div className="grid gap-x-8 sm:grid-cols-2">
            {gh && ghMatches && (
              <div className="flex min-w-0 items-center gap-3 py-3">
                <div className="flex min-w-0 flex-1 items-center gap-3">
                  {appIcon(GitBranchIcon, "github-sync")}
                  <span className="min-w-0"><span className="block truncate font-semibold">GitHub 同步</span><span className="block truncate text-sm text-muted-foreground">把代码自动推到你的 GitHub 仓库{gh.last_sync_at?` · 上次同步 ${gh.last_sync_at.replace("T"," ")} ${gh.last_sync_result}`:""}</span></span>
                </div>
                {gh.logged_in ? <span className="flex shrink-0 gap-1"><Button size="sm" variant="outline" disabled={gh.phase==="waiting"} onClick={ghSyncNow}>立即同步</Button><Button size="sm" variant="destructive" onClick={ghDisconnect}>断开</Button></span>
                : <Button variant="ghost" disabled={gh.phase==="waiting"} onClick={ghInstall} className="shrink-0 hover:text-primary">{gh.phase==="waiting"?"等登录…":"连接"}</Button>}
              </div>)}
            {groups.map((g) => { const Icon = ICONS[g.icon] ?? PuzzleIcon; return (
              <div key={g.id} className={cn("flex min-w-0 items-center gap-3 py-3", !g.enabled && "opacity-60")}>
                <button onClick={()=>setDetail(g)} className="flex min-w-0 flex-1 items-center gap-3 text-left">
                  {appIcon(Icon, g.id)}
                  <span className="min-w-0"><span className="block truncate font-semibold">{g.name}</span><span title={g.description} className="block truncate text-sm text-muted-foreground">{g.description}</span>
                  <span className="block truncate text-xs text-muted-foreground">{g.category} · {g.tools.length} 个工具 · {g.status}{g.open_note?` · ${g.open_note}`:""}</span></span>
                </button>
                <Switch checked={g.enabled} onCheckedChange={(v)=>switchGroup(g,v)} aria-label={`${g.name}开关`} />
              </div>); })}
          </div></section>
          {groups.length === 0 && <p className="pt-3 text-sm text-muted-foreground">没找到匹配的工具，换个词试试。</p>}
      {onemcp && <section className="pt-6">
        <div className="rounded-xl border px-4 py-3">
          <Button type="button" variant="ghost" aria-expanded={onemcpOpen} onClick={() => setOnemcpOpen(!onemcpOpen)}
            className="h-auto w-full justify-start px-0 text-left text-sm whitespace-normal">
            <span className="min-w-0 flex-1">
              <span aria-hidden="true">{onemcpOpen ? "▾ " : "▸ "}</span>
              <span className="font-semibold">1MCP 项目设置</span>
              <span className="text-muted-foreground"> · {onemcp.settings.embedded ? "内部运行中" : "内部未运行"} · 自动更新{onemcp.settings.auto_update ? "开" : "关"}{onemcp.settings.message ? ` · ${onemcp.settings.message}` : ""}</span>
            </span>
          </Button>
        {onemcpOpen && <div className="pt-3">
          <div className="flex flex-col gap-3 sm:flex-row sm:items-center">
            <div className="min-w-0 flex-1"><div className="font-semibold">自带安装器 · 自动拉最新</div>
            <div className="text-sm text-muted-foreground">1MCP 在 MuseBridge 内部运行：随软件启动、随软件关闭，不用外部服务。第一次初始化自动拉取最新版和各个工具，之后每天后台检查更新。{onemcp.settings.message}</div>
            <div className="pt-1 text-xs text-muted-foreground">{onemcp.installer ? "安装器已就绪" : "没找到安装器文件夹"} · {onemcp.settings.embedded ? `内部运行中${onemcp.settings.pid ? `（进程 ${onemcp.settings.pid}）` : ""}` : "内部 1MCP 未运行"}{onemcp.settings.last_update ? ` · 上次更新 ${onemcp.settings.last_update.replace("T"," ").slice(0,16)}` : ""}</div>
            {onemcp.settings.versions && <div className="pt-1 text-xs text-muted-foreground">{Object.entries(onemcp.settings.versions).map(([k,v])=>`${k} ${v}`).join(" · ")}</div>}
            </div>
            <div className="flex shrink-0 items-center gap-3"><label className="flex items-center gap-2 text-sm">自动更新<Switch checked={onemcp.settings.auto_update} aria-label="1MCP自动更新" onCheckedChange={async(v)=>{try{const r=await postJson("/local/v1/onemcp/settings",{auto_update:v});onemcpLoad.setData((p)=>p?{...p,settings:r.settings}:p);toast.success(v?"自动更新已开":"自动更新已关");}catch{toast.error("设置失败");}}} /></label>
            <Button size="sm" variant="outline" disabled={onemcp.settings.status==="updating"||onemcp.settings.status==="installing"} onClick={async()=>{try{const r=await postJson("/local/v1/onemcp/update",{});onemcpLoad.setData((p)=>p?{...p,settings:r.settings}:p);toast.success("开始拉取最新版，进度看这里");}catch{toast.error("更新没启动");}}}>立即更新</Button></div>
          </div>
        </div>}</div></section>}

      <Dialog open={!!detailGroup} onOpenChange={(o) => !o && setDetail(null)}>
        <DialogContent className="max-h-[80vh] overflow-y-auto sm:max-w-lg">
          <DialogHeader>
            <DialogTitle>{detailGroup?.name}</DialogTitle>
            <DialogDescription>{detailGroup?.description} · {detailGroup?.tools.length} 个工具，单个工具也能关。</DialogDescription>
          </DialogHeader>
          <div className="flex flex-col">
            {detailGroup?.tools.map((t) => (
              <div key={t.name} className="flex items-start gap-3 border-b py-3 last:border-0">
                <div className="min-w-0 flex-1">
                  <div className="flex flex-wrap items-center gap-2 text-sm font-medium">
                    {toolDesc(t.name)}
                    {t.danger && <Badge variant="destructive">{t.danger}</Badge>}
                    {t.restricted && <Badge variant="secondary">连接器白名单拦，Muse 调不了</Badge>}
                  </div>
                  <div className="font-mono text-xs text-muted-foreground">{t.name}</div>
                </div>
                {t.restricted ? (
                  <span className="max-w-44 text-right text-xs text-muted-foreground">开关不可用：连接器白名单拦着，打开了 Muse 也调不了</span>
                ) : (
                  <Switch checked={t.enabled} onCheckedChange={(v) => switchTool(t.name, v)} aria-label={`${t.name}开关`} />
                )}
              </div>
            ))}
            {detailGroup?.tools.length === 0 && <p className="text-sm text-muted-foreground">还没有加载出工具，可能要重启 1MCP。</p>}
            {detailGroup && testResults[detailGroup.id] && <div className={cn("mt-3 rounded-lg px-3 py-2 text-xs break-all", testResults[detailGroup.id].ok?"bg-ok-bg text-ok-foreground":"bg-bad-bg text-bad-foreground")}>{testResults[detailGroup.id].ok?"✓ ":"✗ "}{testResults[detailGroup.id].message}（{testResults[detailGroup.id].ms} 毫秒）</div>}
            {detailGroup && <div className="flex gap-2 pt-3"><Button size="sm" variant="outline" disabled={testing===detailGroup.id||!detailGroup.enabled} onClick={()=>test(detailGroup)}>{testing===detailGroup.id?"测试中…":"真测试"}</Button>
            {detailGroup.removable && <Button size="sm" variant="destructive" onClick={async()=>{ if(await confirm({key:"uninstall-plugin",title:`卸载「${detailGroup.name}」？`,description:"它的工具会从 1MCP 移除。",confirmLabel:"卸载",destructive:true})) uninstall(detailGroup); }}>卸载</Button>}</div>}
          </div>
        </DialogContent>
      </Dialog>

    </div>
  );
}
