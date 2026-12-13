import { lazy, Suspense, useState } from "react";
import { useEffect } from "react";
import { cachedJson } from "./lib/api";
import { AnimatePresence, motion, useReducedMotion } from "motion/react";
import {
  KeyRoundIcon,
  MinusIcon,
  SquareIcon,
  XIcon,
  LayoutDashboardIcon,
  ListChecksIcon,
  ArrowLeftIcon,
  PanelLeftIcon,
  ScrollTextIcon,
  SettingsIcon,
  UsersIcon,
  WrenchIcon,
  type LucideIcon,
} from "lucide-react";
const Dashboard = lazy(() => import("./pages/Dashboard"));
import Tasks from "./pages/Tasks";
import Mini from "./pages/Mini";
const Logs = lazy(() => import("./pages/Logs"));
const Settings = lazy(() => import("./pages/Settings"));
const Accounts = lazy(() => import("./pages/Accounts"));
const Tools = lazy(() => import("./pages/Tools"));
const Access = lazy(() => import("./pages/Access"));
import { ThemeProvider, ThemeToggle } from "./theme";
import { StatusProvider, useStatus } from "@/lib/status";
import { Button } from "@/components/ui/button";
import { Skeleton } from "@/components/ui/skeleton";
import { cn } from "@/lib/utils";
import { Toaster } from "@/components/ui/sonner";
import { ConfirmProvider } from "@/components/confirm-dialog";
import { ErrorBoundary } from "@/components/error-boundary";
import logoUrl from "@/assets/logo.png";
import { TooltipProvider } from "@/components/ui/tooltip";

export type Page =
  | "tasks"
  | "dashboard"
  | "accounts"
  | "tools"
  | "access"
  | "logs"
  | "settings"
;

const NAV: { id: Page; label: string; icon: LucideIcon }[] = [
  { id: "tasks", label: "任务", icon: ListChecksIcon },
  { id: "dashboard", label: "仪表盘", icon: LayoutDashboardIcon },
  { id: "accounts", label: "账号", icon: UsersIcon },
  { id: "tools", label: "工具", icon: WrenchIcon },
  { id: "access", label: "接入配置", icon: KeyRoundIcon },
];

const NAV_TOP: { id: Page; label: string; icon: LucideIcon }[] = [
  { id: "logs", label: "日志", icon: ScrollTextIcon },
  { id: "settings", label: "设置", icon: SettingsIcon },
];

function Logo() {
  return <img src={logoUrl} alt="" className="size-6 shrink-0 rounded-md" draggable={false} />;
}

type MyGoWindow = {
  minimize: () => void;
  toggleMaximize: () => void;
  isMaximized: () => Promise<boolean> | boolean;
  close: () => void;
};

function mygoWindow(): MyGoWindow | null {
  const w = (window as unknown as { mygo?: { window?: MyGoWindow } }).mygo?.window;
  return w ?? null;
}

/* Window controls for the frameless shell. In a plain browser
 * there is no mygo runtime, so nothing renders. Close goes
 * through the shell's OnClose, which hides to the tray. */
function WindowControls() {
  const [maximized, setMaximized] = useState(false);
  const win = mygoWindow();
  if (!win) return null;
  const btn =
    "app-no-drag flex h-full w-[46px] items-center justify-center text-muted-foreground transition-colors hover:bg-accent hover:text-foreground";
  return (
    <div className="flex h-full items-stretch">
      <button className={btn} title="最小化" aria-label="最小化" onClick={() => win.minimize()}>
        <MinusIcon className="size-4" />
      </button>
      <button
        className={btn}
        title={maximized ? "还原" : "最大化"}
        aria-label={maximized ? "还原" : "最大化"}
        onClick={async () => {
          win.toggleMaximize();
          setMaximized(Boolean(await win.isMaximized()));
        }}
      >
        <SquareIcon className="size-3.5" />
      </button>
      <button
        className="app-no-drag flex h-full w-[46px] items-center justify-center text-muted-foreground transition-colors hover:bg-window-close hover:text-window-close-foreground"
        title="关闭（收进托盘）"
        aria-label="关闭（收进托盘）"
        onClick={() => win.close()}
      >
        <XIcon className="size-4" />
      </button>
    </div>
  );
}

function NavButton({
  item,
  active,
  badge,
  onClick,
  iconOnly = false,
}: {
  item: { id: Page; label: string; icon: LucideIcon };
  active: boolean;
  badge?: number;
  onClick: () => void;
  iconOnly?: boolean;
}) {
  const Icon = item.icon;
  const showBadge = badge !== undefined && badge > 0;
  const label = showBadge ? `${item.label}，${badge} 个任务等你确认` : item.label;
  return (
    <button
      onClick={onClick}
      title={label}
      aria-label={label}
      aria-current={active ? "page" : undefined}
      className={cn(
        "relative flex w-full items-center gap-3 rounded-full px-3 py-2 text-sm transition-colors",
        iconOnly && "flex-col justify-center gap-1 px-0 py-2",
        active
          ? "bg-sidebar-accent font-medium text-sidebar-accent-foreground"
          : "text-muted-foreground hover:bg-sidebar-accent/60 hover:text-sidebar-accent-foreground",
      )}
    >
      <Icon className="size-4 shrink-0" />
      {iconOnly ? <span className="text-xs leading-none">{item.label}</span> : item.label}
      {showBadge && (
        <span className={cn(
          "flex h-5 min-w-5 items-center justify-center rounded-full bg-destructive px-2 text-xs font-semibold text-destructive-foreground",
          iconOnly ? "absolute top-0 right-0 h-4 min-w-4 px-1" : "ml-auto",
        )}>
          {badge > 99 ? "99+" : badge}
        </span>
      )}
    </button>
  );
}

function StatusBar({ onNavigate }: { onNavigate: (p: Page) => void }) {
  const { connection, activity, stale, connectionError } = useStatus();
  const report = activity?.reports[0];
  const runningTasks = (activity?.tasks ?? []).filter((t) => t.status === "running");
  const mcp = connection?.mcp;
  return (
    <footer className="mb-statusbar flex h-8 shrink-0 items-center gap-4 overflow-hidden px-4 text-xs whitespace-nowrap text-muted-foreground tabular-nums">
      <span className="flex items-center gap-2">
        <span
          className={cn(
            "size-2 rounded-full",
            !connection ? "bg-muted-foreground/40" : stale ? "bg-warn" : "bg-ok",
          )}
        />
        {!connection ? (connectionError ? "状态读取失败" : "连接中…") : stale ? "状态可能已过期" : "已连接"}
      </span>
      <button
        className="mb-hit mb-hit-status flex items-center gap-2 self-stretch transition-colors hover:text-foreground"
        onClick={() => onNavigate("tools")}
      >
        <span className={cn("size-2 rounded-full", !mcp ? "bg-muted-foreground/40" : mcp.reachable ? "bg-ok" : "bg-bad")} />
        {!mcp
          ? connectionError ? "1MCP 状态读取失败" : "1MCP 检查中…"
          : mcp.reachable ? `1MCP ${mcp.tools ?? 0} 个工具` : "1MCP 未连接"}
      </button>
      <button
        className="mb-hit mb-hit-status hidden min-w-0 items-center gap-2 self-stretch transition-colors hover:text-foreground sm:flex"
        onClick={() => onNavigate("tasks")}
      >
        <span className={cn("size-2 shrink-0 rounded-full", report ? "bg-primary" : "bg-muted-foreground/40")} />
        {runningTasks.length > 0 ? (
          <span className="max-w-72 truncate">
            {runningTasks.length} 个任务进行中 · {runningTasks[0].doing}
          </span>
        ) : report ? (
          <span className="max-w-72 truncate">
            {report.project ? `${report.project} · ` : ""}
            {report.doing}
          </span>
        ) : (
          "Muse 还没汇报"
        )}
      </button>
      <span className="ml-auto">{connection?.version ?? ""}</span>
    </footer>
  );
}

function Shell() {
  const [page, setPage] = useState<Page>(() => {
    const h = location.hash.replace("#", "");
    if (h === "tokens") return "accounts";
    if (h.startsWith("tools")) return "tools";
    if (h.startsWith("accounts")) return "accounts";
    return (["tasks","dashboard","accounts","tools","access","logs","settings"].includes(h) ? h : "tasks") as Page;
  });
  const [history, setHistory] = useState<Page[]>([]);
  const goPage = (p: Page) => { if (p !== page) { setHistory(h => [...h.slice(-20), page]); setPage(p); window.history.replaceState(null, "", `#${p}`); } };
  const goBack = () => { const prev = history[history.length-1]; if (prev) { setHistory(h => h.slice(0,-1)); setPage(prev); window.history.replaceState(null, "", `#${prev}`); } };
  useEffect(() => {
    const onHash = () => {
      const h = location.hash.replace("#", "");
      if ((["tasks","dashboard","accounts","tools","access","logs","settings"] as string[]).includes(h)) setPage(h as Page);
    };
    window.addEventListener("hashchange", onHash);
    return () => window.removeEventListener("hashchange", onHash);
  }, []);
  // Default follows the same 767px breakpoint as the narrow
  // shell: wide windows start expanded, narrow start folded
  // (bottom nav). A manual toggle is stored and wins over the
  // breakpoint on every later load.
  const [collapsed, setCollapsed] = useState(() => {
    const pref = localStorage.getItem("mb-sidebar-collapsed");
    if (pref !== null) return pref === "1";
    return window.matchMedia("(max-width: 767px)").matches;
  });
  const toggleSidebar = () =>
    setCollapsed((v) => {
      localStorage.setItem("mb-sidebar-collapsed", v ? "0" : "1");
      return !v;
    });
  const { connection, activity, stale, connectionError } = useStatus();
  const reduceMotion = useReducedMotion();
  const waitingCount = (activity?.tasks ?? []).filter((t) => t.status === "waiting").length;

  return (
    <div className="flex h-full flex-col bg-sidebar">
      {/* Integrated title bar: full width, drag on blank areas only. */}
      <header className="mb-titlebar flex h-10 shrink-0 items-stretch select-none">
        <div className="app-drag flex items-center gap-2 pl-3">
          <Logo />
          <span className="mb-brand text-sm font-semibold tracking-tight">MuseBridge</span>
        </div>
        <div className="flex items-center pl-1">
          <button
            onClick={toggleSidebar}
            title={collapsed ? "展开侧栏" : "收起侧栏"}
            aria-label={collapsed ? "展开侧栏" : "收起侧栏"}
            aria-expanded={!collapsed}
            className="mb-drawer-btn mb-hit mb-hit-6 app-no-drag flex size-8 shrink-0 items-center justify-center rounded-md text-muted-foreground transition-colors hover:bg-accent hover:text-foreground"
          >
            <PanelLeftIcon className="size-4" />
          </button>
        </div>
        {history.length>0 && <div className="flex items-center"><Button variant="ghost" size="icon-sm" onClick={goBack} title="返回" aria-label="返回" className="mb-hit mb-hit-6 app-no-drag text-muted-foreground"><ArrowLeftIcon className="size-4" /></Button></div>}
        <div className="app-drag flex min-w-0 flex-1 items-center gap-3 px-3">
          {(!connection && connectionError) || (connection && stale) ? (
            <span className="mb-narrow-alert rounded-md bg-warn-bg px-2 py-1 text-xs font-medium text-warn-foreground">
              {!connection ? "状态读取失败" : "状态可能已过期"}
            </span>
          ) : null}
          {connection && !connection.mcp.reachable && (
            <span className="rounded-md bg-bad-bg px-2 py-1 text-xs font-medium text-bad-foreground">
              1MCP 未连接，文件和工具暂时不可用
            </span>
          )}
        </div>
        <div className="app-no-drag flex items-center gap-1 pr-2 pl-1">
          <div className="mb-top-actions items-center gap-1">
          {NAV_TOP.map((item) => {
            const Icon = item.icon;
            const active = page === item.id;
            return (
              <button key={item.id} onClick={() => goPage(item.id)} title={item.label} aria-label={item.label} aria-current={active ? "page" : undefined} className={cn("mb-hit mb-hit-6 flex size-8 shrink-0 items-center justify-center rounded-md transition-colors", active ? "bg-sidebar-accent text-sidebar-accent-foreground" : "text-muted-foreground hover:bg-accent hover:text-foreground")}>
                <Icon className="size-4" />
              </button>
            );
          })}
          </div>
          <ThemeToggle />
        </div>
        <WindowControls />
      </header>

      <div className="flex min-h-0 flex-1">
        <aside className={cn("mb-sidebar flex shrink-0 flex-col px-3 pb-3 pt-1 text-sidebar-foreground transition-[width] duration-200", collapsed ? "w-16 px-2" : "w-52")}>
          <nav className="flex flex-col gap-1">
            {NAV.map((item) => (
              <NavButton
                key={item.id}
                item={item}
                active={page === item.id}
                badge={item.id === "tasks" ? waitingCount : undefined}
                iconOnly={collapsed}
                onClick={() => goPage(item.id)}
              />
            ))}
          </nav>
          <div className="flex-1" />
          <nav className="flex flex-col gap-1">
            {NAV_TOP.map((item) => (
              <NavButton
                key={item.id}
                item={item}
                active={page === item.id}
                iconOnly={collapsed}
                onClick={() => goPage(item.id)}
              />
            ))}
          </nav>
        </aside>

        <div className="mb-content-wrap flex min-w-0 flex-1 flex-col pb-2 pr-2">
          <div className="flex min-h-0 flex-1 flex-col overflow-hidden rounded-xl border bg-background shadow-panel">
            <main className={cn("min-h-0 flex-1", page === "tasks" ? "overflow-hidden" : "overflow-y-auto")}>
              {/* mode="wait": old page leaves before new enters,
                  so the two never stack in layout （叠排）.
                  Reduced-motion is honored in JS too, not only CSS. */}
              <AnimatePresence mode="wait" initial={false}>
                <motion.div
                  key={page}
                  initial={reduceMotion ? { opacity: 0 } : { opacity: 0, y: 6 }}
                  animate={{ opacity: 1, y: 0 }}
                  exit={{ opacity: 0 }}
                  transition={{ duration: reduceMotion ? 0 : 0.2, ease: [0.2, 0, 0, 1] }}
                  className={cn("mb-page mx-auto w-full px-6", page === "tasks" ? "h-full max-w-none py-4" : "max-w-6xl py-6")}
                >
                  <ErrorBoundary key={page}>
                  {page === "tasks" && <Tasks />}
                  {page === "dashboard" && <Suspense fallback={<PageSkeleton />}><Dashboard onNavigate={goPage} /></Suspense>}
                  {page === "accounts" && <Suspense fallback={<PageSkeleton />}><Accounts /></Suspense>}
                  {page === "tools" && <Suspense fallback={<PageSkeleton />}><Tools /></Suspense>}
                  {page === "access" && <Suspense fallback={<PageSkeleton />}><Access /></Suspense>}
                  {page === "logs" && <Suspense fallback={<PageSkeleton />}><Logs /></Suspense>}
                  {page === "settings" && <Suspense fallback={<PageSkeleton />}><Settings /></Suspense>}
                  </ErrorBoundary>
                </motion.div>
              </AnimatePresence>
            </main>
          </div>
        </div>
      </div>
      <nav className="mb-bottom-nav" aria-label="主导航">
        {NAV.map((item) => {
          const Icon = item.icon;
          const active = page === item.id;
          const badge = item.id === "tasks" ? waitingCount : 0;
          const label = badge > 0 ? `${item.label}，${badge} 个任务等你确认` : item.label;
          return (
            <button key={item.id} onClick={() => goPage(item.id)} aria-label={label} title={label} aria-current={active ? "page" : undefined} className={cn("mb-bottom-item", active && "mb-bottom-active")}>
              <span className="mb-bottom-pill relative">
                <Icon className="size-5" />
                {badge > 0 && (
                  <span className="absolute -top-2 -right-3 flex h-4 min-w-4 items-center justify-center rounded-full bg-destructive px-1 text-xs font-semibold text-destructive-foreground">
                    {badge > 99 ? "99+" : badge}
                  </span>
                )}
              </span>
              <span className="mb-bottom-label">{item.label}</span>
            </button>
          );
        })}
      </nav>
      <StatusBar onNavigate={goPage} />
      <Toaster />
    </div>
  );
}

function PageSkeleton() {
  return <div className="flex flex-col gap-3" aria-label="加载中"><Skeleton className="h-8 w-48" /><Skeleton className="h-4 w-72" /><Skeleton className="h-40 w-full" /></div>;
}

export default function App() {
  useEffect(() => { const id = setTimeout(() => { void cachedJson("/local/v1/market").catch(()=>{}); void cachedJson("/local/v1/tools").catch(()=>{}); }, 800); return () => clearTimeout(id); }, []); // mb-prefetch
  const mini = new URLSearchParams(window.location.search).has("mini");
  return (
    <ThemeProvider>
      <StatusProvider>
        <TooltipProvider><ConfirmProvider>{mini ? <Mini /> : <Shell />}</ConfirmProvider></TooltipProvider>
      </StatusProvider>
    </ThemeProvider>
  );
}
