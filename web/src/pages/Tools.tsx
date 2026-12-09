import { useCallback, useEffect, useMemo, useState } from "react";
import { toast } from "sonner";
import {
  AppWindowIcon, BookOpenIcon, BrainIcon, ClockIcon, CodeIcon,
  DatabaseIcon, FolderOpenIcon, GitBranchIcon, GlobeIcon,
  ListOrderedIcon, MonitorIcon, PuzzleIcon, SearchIcon,
  type LucideIcon,
} from "lucide-react";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent } from "@/components/ui/card";
import {
  Dialog, DialogContent, DialogDescription, DialogFooter,
  DialogHeader, DialogTitle,
} from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { Skeleton } from "@/components/ui/skeleton";
import { Switch } from "@/components/ui/switch";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { cn } from "@/lib/utils";
import { useConfirm } from "@/components/confirm-dialog";

/* 插件市场（抄 MCPDock/MCPHub 形状）：卡片目录 → 搜索筛选 →
 * 安装/启用/停用/卸载 → 点开看工具清单 → 一键测试。
 * 已安装 = 现有工具按来源分组；发现 = 精选目录。 */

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
  category: string; enabled: boolean; status: string; open_note?: string; tools: MarketTool[];
};
type EnvField = { key: string; label: string; secret: boolean; required: boolean };
type CatalogItem = {
  id: string; name: string; description: string; command: string;
  args: string[]; installed: boolean; enabled: boolean; custom?: boolean;
  category?: string; icon?: string; env_fields?: EnvField[];
};
type Market = { groups: Group[]; catalog: CatalogItem[]; total: number; exposed: number; connected: boolean };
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

async function post(url: string, body: unknown) {
  const r = await fetch(url, {
    method: "POST", headers: { "Content-Type": "application/json" },
    body: JSON.stringify(body),
  });
  if (!r.ok) throw new Error(await r.text());
  return r.json().catch(() => ({}));
}

export default function Tools() {
  const confirm = useConfirm();
  const [market, setMarket] = useState<Market | null>(null);
  const [query, setQuery] = useState("");
  const [cat, setCat] = useState("全部");
  const [detail, setDetail] = useState<Group | null>(null);
  const [installing, setInstalling] = useState<CatalogItem | null>(null);
  const [envVals, setEnvVals] = useState<Record<string, string>>({});
  const [testing, setTesting] = useState("");
  const [custom, setCustom] = useState({ name: "", command: "", args: "" });
  const [tab, setTab] = useState(location.hash.includes("discover") ? "discover" : "installed");
  const [gh, setGh] = useState<GitHubSync | null>(null);

  const load = useCallback(() => {
    fetch("/local/v1/market").then((r) => r.json()).then(setMarket).catch(() => {});
    fetch("/local/v1/github-sync").then((r) => r.json()).then(setGh).catch(() => {});
  }, []);
  useEffect(() => {
    load();
    if (location.hash === "#tools-detail") {
      fetch("/local/v1/market").then((r) => r.json()).then((m) => setDetail(m.groups?.[1] ?? m.groups?.[0] ?? null)).catch(() => {});
    }
    const id = setInterval(load, 5000);
    return () => clearInterval(id);
  }, [load]);
  useEffect(() => {
    if (gh?.phase !== "waiting") return;
    const id = setInterval(load, 2000);
    return () => clearInterval(id);
  }, [gh?.phase, load]);

  const cats = useMemo(() => {
    const s = new Set<string>(["全部"]);
    if (tab === "installed") market?.groups.forEach((g) => s.add(g.category));
    else market?.catalog.forEach((c) => c.category && s.add(c.category));
    return [...s];
  }, [market, tab]);

  const match = (name: string, desc: string, category: string) =>
    (cat === "全部" || category === cat) &&
    (name + desc).toLowerCase().includes(query.trim().toLowerCase());

  const switchGroup = async (g: Group, enabled: boolean) => {
    try {
      await post("/local/v1/market/switch", { group: g.id, enabled });
      toast.success(enabled ? `「${g.name}」已启用，已同步到 1MCP` : `「${g.name}」已停用，已同步到 1MCP，Muse 看不到也调不了`);
      load();
    } catch { toast.error("开关失败"); }
  };
  const switchTool = async (tool: string, enabled: boolean) => {
    try {
      await post("/local/v1/market/switch", { tool, enabled });
      load();
    } catch { toast.error("开关失败"); }
  };
  const test = async (g: Group) => {
    setTesting(g.id);
    try {
      const r = await post("/local/v1/market/test", { group: g.id });
      if (r.ok) toast.success(`${g.name}：${r.message}（${r.ms} 毫秒）`);
      else toast.error(`${g.name}：${r.message}`);
    } catch { toast.error("测试失败"); }
    setTesting("");
  };
  const install = async (item: CatalogItem, env?: Record<string, string>) => {
    try {
      await post("/local/v1/plugins/install", { id: item.id, env });
      toast.success(`「${item.name}」已安装，正在等 1MCP 加载它的工具…`);
      setInstalling(null);
      setTimeout(load, 3000);
      load();
    } catch { toast.error("安装失败"); }
  };
  const uninstall = async (item: CatalogItem) => {
    try {
      await post("/local/v1/plugins/remove", { id: item.id });
      toast.success(`「${item.name}」已卸载`);
      load();
    } catch { toast.error("卸载失败"); }
  };

  if (!market) return <Skeleton className="h-64 w-full" />;
  const q = query.trim().toLowerCase();
  const groups = market.groups.filter((g) =>
    (cat === "全部" || g.category === cat) &&
    (!q || (g.name + g.description).toLowerCase().includes(q) ||
      g.tools.some((t) => (t.name + toolDesc(t.name)).toLowerCase().includes(q))));
  const catalog = market.catalog.filter((c) => match(c.name, c.description, c.category ?? ""));
  const detailGroup = detail ? market.groups.find((g) => g.id === detail.id) ?? detail : null;

  const ghInstall = async () => {
    try {
      const r = await post("/local/v1/github-sync/install", {});
      toast.success(r.message ?? "浏览器会打开 GitHub 登录页");
      load();
    } catch { toast.error("没能打开登录窗口，再试一次"); }
  };
  const ghSyncNow = async () => {
    try {
      const r = await post("/local/v1/github-sync/sync", {});
      if (r.ok) toast.success(r.message); else toast.error(r.message);
      load();
    } catch { toast.error("同步没启动，再试一次"); }
  };
  const ghDisconnect = async () => {
    if (!(await confirm({ key: "github-disconnect", title: "断开 GitHub 同步？", description: "这台电脑上存的 GitHub 登录凭据会被删除，之后自动同步会停。", confirmLabel: "断开", destructive: true }))) return;
    try {
      const r = await post("/local/v1/github-sync/disconnect", {});
      toast.success(r.message);
      load();
    } catch { toast.error("断开失败"); }
  };
  const ghCard = gh && (
    <Card>
      <CardContent className="flex flex-col gap-2 pt-4">
        <div className="flex items-start gap-3">
          <span className="flex size-10 shrink-0 items-center justify-center rounded-xl bg-muted">
            <GitBranchIcon className="size-5" />
          </span>
          <div className="min-w-0 flex-1">
            <div className="flex items-center gap-2 font-medium">
              GitHub 同步
              <Badge variant={gh.logged_in ? "ok" : "secondary"}>
                {gh.phase === "waiting" ? "等待登录…" : gh.logged_in ? "已登录" : "未登录"}
              </Badge>
            </div>
            <div className="text-sm text-muted-foreground">让 MuseBridge 把代码自动推到你的 GitHub 仓库，版本管理正规化。</div>
            <div className="pt-0.5 text-xs text-muted-foreground">
              开发 · 同步{gh.repo ? ` · 仓库 ${gh.repo}` : ""}
              {gh.last_sync_at ? ` · 上次同步 ${gh.last_sync_at.replace("T", " ")} ${gh.last_sync_result}` : " · 还没同步过"}
            </div>
            {gh.message && gh.phase !== "idle" && (
              <div className={cn("pt-1 text-xs", gh.phase === "error" ? "text-destructive" : "text-muted-foreground")}>{gh.message}</div>
            )}
          </div>
        </div>
        <div className="flex gap-2 pt-1">
          {!gh.logged_in ? (
            <Button size="sm" disabled={gh.phase === "waiting"} onClick={ghInstall}>
              {gh.phase === "waiting" ? "等你在浏览器登录…" : "安装（网页登录 GitHub）"}
            </Button>
          ) : (
            <>
              <Button size="sm" variant="outline" disabled={gh.phase === "waiting"} onClick={ghSyncNow}>立即同步</Button>
              <Button size="sm" variant="destructive" onClick={ghDisconnect}>断开</Button>
            </>
          )}
        </div>
      </CardContent>
    </Card>
  );
  const ghMatches = match("GitHub 同步", "把代码自动推到 GitHub 仓库", "开发");

  return (
    <div className="flex flex-col gap-4">
      <div className="flex flex-wrap items-center gap-3">
        <div className="min-w-48 flex-1">
          <div className="text-base font-semibold">插件市场</div>
          <div className="text-sm text-muted-foreground">
            {market.connected
              ? `1MCP 已加载 ${market.total} 个工具，其中对 Muse 开放 ${market.exposed} 个（其余被连接器白名单拦）。关掉的插件会同步到 1MCP，Muse 那边直接看不到也调不了。`
              : "1MCP 没连上，工具状态暂时看不到。"}
          </div>
        </div>
        <div className="relative w-60">
          <SearchIcon className="absolute top-1/2 left-2.5 size-4 -translate-y-1/2 text-muted-foreground" />
          <Input value={query} onChange={(e) => setQuery(e.target.value)} placeholder="搜索插件…" className="pl-8" />
        </div>
      </div>
      <div className="flex flex-wrap gap-1.5">
        {cats.map((c) => (
          <button key={c} onClick={() => setCat(c)}
            className={cn("rounded-full border px-3 py-1 text-[13px] transition-colors",
              cat === c ? "bg-primary text-primary-foreground" : "text-muted-foreground hover:text-foreground")}>
            {c}
          </button>
        ))}
      </div>

      <Tabs value={tab} onValueChange={(v) => { setTab(v); setCat("全部"); }}>
        <TabsList>
          <TabsTrigger value="installed">已安装（{market.groups.length}）</TabsTrigger>
          <TabsTrigger value="discover">发现</TabsTrigger>
        </TabsList>
        <TabsContent value="installed">
          <div className="grid gap-3 pt-3 sm:grid-cols-2 xl:grid-cols-3">
            {gh?.logged_in && ghMatches && ghCard}
            {groups.map((g) => {
              const Icon = ICONS[g.icon] ?? PuzzleIcon;
              return (
                <Card key={g.id} className={cn(!g.enabled && "opacity-60")}>
                  <CardContent className="flex flex-col gap-2 pt-4">
                    <div className="flex items-start gap-3">
                      <span className="flex size-10 shrink-0 items-center justify-center rounded-xl bg-muted">
                        <Icon className="size-5" />
                      </span>
                      <div className="min-w-0 flex-1">
                        <div className="flex items-center gap-2 font-medium">
                          {g.name}
                          <Badge variant={g.status === "运行中" ? "ok" : g.status === "出错" ? "destructive" : "secondary"}>{g.status}</Badge>
                        </div>
                        <div className="text-sm text-muted-foreground">{g.description}</div>
                        <div className="pt-0.5 text-xs text-muted-foreground">{g.category} · {g.tools.length} 个工具</div>
                        {g.open_note && <div className="pt-0.5 text-xs text-muted-foreground">{g.open_note}</div>}
                      </div>
                      <Switch checked={g.enabled} onCheckedChange={(v) => switchGroup(g, v)} aria-label={`${g.name}开关`} />
                    </div>
                    <div className="flex gap-2 pt-1">
                      <Button size="sm" variant="outline" onClick={() => setDetail(g)}>看工具</Button>
                      <Button size="sm" variant="outline" disabled={testing === g.id} onClick={() => test(g)}>
                        {testing === g.id ? "测试中…" : "一键测试"}
                      </Button>
                    </div>
                  </CardContent>
                </Card>
              );
            })}
          </div>
          {groups.length === 0 && <p className="pt-3 text-sm text-muted-foreground">没找到匹配的插件，换个词试试。</p>}
        </TabsContent>
        <TabsContent value="discover">
          <p className="pt-3 text-sm text-muted-foreground">精选目录（本地内置，来源为官方 MCP 服务器清单）。点安装就写进 1MCP 配置并自动加载。</p>
          <div className="grid gap-3 pt-3 sm:grid-cols-2 xl:grid-cols-3">
            {gh && !gh.logged_in && ghMatches && ghCard}
            {catalog.map((c) => {
              const Icon = ICONS[c.icon ?? ""] ?? PuzzleIcon;
              return (
                <Card key={c.id}>
                  <CardContent className="flex flex-col gap-2 pt-4">
                    <div className="flex items-start gap-3">
                      <span className="flex size-10 shrink-0 items-center justify-center rounded-xl bg-muted">
                        <Icon className="size-5" />
                      </span>
                      <div className="min-w-0 flex-1">
                        <div className="flex items-center gap-2 font-medium">
                          {c.name}
                          {c.installed && <Badge variant={c.enabled ? "ok" : "secondary"}>{c.enabled ? "已安装" : "已停用"}</Badge>}
                        </div>
                        <div className="text-sm text-muted-foreground">{c.description}</div>
                        <div className="pt-0.5 text-xs text-muted-foreground">
                          {c.category ?? "插件"}{c.env_fields?.length ? " · 需要填密钥" : " · 无需密钥"}
                        </div>
                      </div>
                    </div>
                    <div className="flex gap-2 pt-1">
                      {!c.installed ? (
                        <Button size="sm" onClick={() => {
                          if (c.env_fields?.length) { setEnvVals({}); setInstalling(c); }
                          else install(c);
                        }}>安装</Button>
                      ) : (
                        <Button size="sm" variant="destructive" onClick={async () => { if (await confirm({ key: "uninstall-plugin", title: `卸载「${c.name}」？`, description: "它的工具会从 1MCP 移除，Muse 立刻调不了。", confirmLabel: "卸载", destructive: true })) uninstall(c); }}>卸载</Button>
                      )}
                    </div>
                  </CardContent>
                </Card>
              );
            })}
          </div>
          <Card className="mt-4">
            <CardContent className="flex flex-wrap gap-2 pt-4">
              <div className="w-full text-sm font-medium">添加自定义插件</div>
              <Input placeholder="名字" className="w-36" value={custom.name} onChange={(e) => setCustom({ ...custom, name: e.target.value })} />
              <Input placeholder="启动命令，如 npx" className="w-36" value={custom.command} onChange={(e) => setCustom({ ...custom, command: e.target.value })} />
              <Input placeholder="参数，空格分隔" className="min-w-52 flex-1" value={custom.args} onChange={(e) => setCustom({ ...custom, args: e.target.value })} />
              <Button size="sm" variant="outline" onClick={async () => {
                if (!(await confirm({ key: "custom-plugin", title: "添加自定义插件？", description: "它会以你的权限在电脑上跑命令，只添加你信任来源的插件。", confirmLabel: "继续" }))) return;
                try {
                  await post("/local/v1/plugins/install", { name: custom.name, description: "自定义插件", command: custom.command, args: custom.args.split(/\s+/).filter(Boolean) });
                  toast.success("已添加，等 1MCP 加载");
                  load();
                } catch { toast.error("添加失败"); }
              }}>添加</Button>
            </CardContent>
          </Card>
        </TabsContent>
      </Tabs>

      <Dialog open={!!detailGroup} onOpenChange={(o) => !o && setDetail(null)}>
        <DialogContent className="max-h-[80vh] overflow-y-auto sm:max-w-lg">
          <DialogHeader>
            <DialogTitle>{detailGroup?.name}</DialogTitle>
            <DialogDescription>{detailGroup?.description} · {detailGroup?.tools.length} 个工具，单个工具也能关。</DialogDescription>
          </DialogHeader>
          <div className="flex flex-col">
            {detailGroup?.tools.map((t) => (
              <div key={t.name} className="flex items-start gap-3 border-b py-2.5 last:border-0">
                <div className="min-w-0 flex-1">
                  <div className="flex flex-wrap items-center gap-1.5 text-sm font-medium">
                    {toolDesc(t.name)}
                    {t.danger && <Badge variant="destructive">{t.danger}</Badge>}
                    {t.restricted && <Badge variant="secondary">连接器白名单拦，Muse 调不了</Badge>}
                  </div>
                  <div className="font-mono text-xs text-muted-foreground">{t.name}</div>
                </div>
                <Switch checked={t.enabled} onCheckedChange={(v) => switchTool(t.name, v)} aria-label={`${t.name}开关`} />
              </div>
            ))}
            {detailGroup?.tools.length === 0 && <p className="text-sm text-muted-foreground">还没有加载出工具，可能要重启 1MCP。</p>}
          </div>
        </DialogContent>
      </Dialog>

      <Dialog open={!!installing} onOpenChange={(o) => !o && setInstalling(null)}>
        <DialogContent className="sm:max-w-md">
          <DialogHeader>
            <DialogTitle>安装「{installing?.name}」</DialogTitle>
            <DialogDescription>需要填下面这些，只存在你电脑本地配置里，不会显示在界面上。</DialogDescription>
          </DialogHeader>
          <div className="flex flex-col gap-3">
            {installing?.env_fields?.map((f) => (
              <label key={f.key} className="flex flex-col gap-1 text-sm">
                {f.label}
                <Input type={f.secret ? "password" : "text"} value={envVals[f.key] ?? ""}
                  onChange={(e) => setEnvVals({ ...envVals, [f.key]: e.target.value })} placeholder="粘贴到这里" />
              </label>
            ))}
          </div>
          <DialogFooter>
            <Button variant="outline" onClick={() => setInstalling(null)}>取消</Button>
            <Button disabled={installing?.env_fields?.some((f) => f.required && !(envVals[f.key] ?? "").trim())} onClick={() => installing && install(installing, envVals)}>安装</Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </div>
  );
}
