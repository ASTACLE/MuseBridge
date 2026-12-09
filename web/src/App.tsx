import { useState } from "react";
import { AnimatePresence, motion } from "motion/react";
import {
  KeyRoundIcon,
  LayoutDashboardIcon,
  ListChecksIcon,
  PanelLeftIcon,
  ScrollTextIcon,
  SearchIcon,
  SettingsIcon,
  UsersIcon,
  WrenchIcon,
  type LucideIcon,
} from "lucide-react";
import Dashboard from "./pages/Dashboard";
import Tasks from "./pages/Tasks";
import Mini from "./pages/Mini";
import Logs from "./pages/Logs";
import Settings from "./pages/Settings";
import Accounts from "./pages/Accounts";
import Tools from "./pages/Tools";
import Access from "./pages/Access";
import { ThemeProvider, ThemeToggle } from "./theme";
import { StatusProvider, useStatus } from "@/lib/status";
import { cn } from "@/lib/utils";
import { Toaster } from "@/components/ui/sonner";
import { TooltipProvider } from "@/components/ui/tooltip";
import {
  CommandPalette,
  useCommandPaletteShortcut,
} from "@/components/command-palette";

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

const NAV_BOTTOM: { id: Page; label: string; icon: LucideIcon }[] = [
  { id: "logs", label: "日志", icon: ScrollTextIcon },
  { id: "settings", label: "设置", icon: SettingsIcon },
];

const TITLES: Record<Page, string> = {
  tasks: "任务",
  dashboard: "仪表盘",
  accounts: "账号",
  tools: "工具",
  access: "接入配置",
  logs: "日志",
  settings: "设置",
};

function Logo() {
  return (
    <span className="flex size-7 items-center justify-center rounded-[9px] border bg-white shadow-xs">
      <svg width="18" height="18" viewBox="0 0 100 100" aria-hidden>
        <path
          d="M22 74a28 28 0 0 1 56 0"
          fill="none"
          stroke="#0a64d8"
          strokeWidth="13"
          strokeLinecap="round"
        />
        <circle cx="22" cy="74" r="13" fill="#0a64d8" />
        <circle cx="78" cy="74" r="13" fill="#0a64d8" />
      </svg>
    </span>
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
  return (
    <button
      onClick={onClick}
      title={item.label}
      aria-label={item.label}
      className={cn(
        "relative flex w-full items-center gap-2.5 rounded-lg px-2.5 py-2 text-sm transition-colors",
        iconOnly && "flex-col justify-center gap-0.5 px-0 py-1.5",
        active
          ? "bg-sidebar-accent font-medium text-sidebar-accent-foreground"
          : "text-muted-foreground hover:bg-sidebar-accent/60 hover:text-sidebar-accent-foreground",
      )}
    >
      <Icon className="size-4 shrink-0" />
      {iconOnly ? <span className="text-[10px] leading-none">{item.label}</span> : item.label}
      {badge !== undefined && badge > 0 && (
        <span className="ml-auto flex h-5 min-w-5 items-center justify-center rounded-full bg-destructive px-1.5 text-xs font-semibold text-white">
          {badge}
        </span>
      )}
    </button>
  );
}

function StatusBar({ onNavigate }: { onNavigate: (p: Page) => void }) {
  const { connection, activity, stale } = useStatus();
  const report = activity?.reports[0];
  const runningTasks = (activity?.tasks ?? []).filter((t) => t.status === "running");
  const mcp = connection?.mcp;
  return (
    <footer className="flex h-8 shrink-0 items-center gap-5 px-4 text-xs text-muted-foreground tabular-nums">
      <span className="flex items-center gap-1.5">
        <span
          className={cn(
            "size-2 rounded-full",
            !connection ? "bg-muted-foreground/40" : stale ? "bg-warn" : "bg-ok",
          )}
        />
        {!connection ? "连接中…" : stale ? "状态可能已过期" : "已连接"}
      </span>
      <button
        className="flex items-center gap-1.5 transition-colors hover:text-foreground"
        onClick={() => onNavigate("tools")}
      >
        <span className={cn("size-2 rounded-full", mcp?.reachable ? "bg-ok" : "bg-bad")} />
        {mcp?.reachable ? `1MCP ${mcp.tools ?? 0} 个工具` : "1MCP 未连接"}
      </button>
      <button
        className="flex min-w-0 items-center gap-1.5 transition-colors hover:text-foreground"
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
    return (["tasks","dashboard","accounts","access","logs","settings"].includes(h) ? h : "tasks") as Page;
  });
  const [paletteOpen, setPaletteOpen] = useState(false);
  const [collapsed, setCollapsed] = useState(
    () => localStorage.getItem("mb-sidebar-collapsed") === "1",
  );
  const toggleSidebar = () =>
    setCollapsed((v) => {
      localStorage.setItem("mb-sidebar-collapsed", v ? "0" : "1");
      return !v;
    });
  const { connection } = useStatus();
  useCommandPaletteShortcut(setPaletteOpen);

  const quiet = page === "tasks";
  return (
    <div className="flex h-full flex-col bg-sidebar">
      <div className="flex min-h-0 flex-1">
        <aside className={cn("flex shrink-0 flex-col px-3 py-4 text-sidebar-foreground transition-[width] duration-200", collapsed ? "w-16 px-2" : "w-52")}>
          <div className="flex items-center gap-2.5 px-2 pb-5">
            <Logo />
            {!collapsed && (
              <div className="leading-tight">
                <div className="text-sm font-semibold">MuseBridge</div>
                <div className="text-xs text-muted-foreground">把 Muse 连到这台电脑</div>
              </div>
            )}
          </div>
          <nav className="flex flex-col gap-0.5">
            {NAV.map((item) => (
              <NavButton
                key={item.id}
                item={item}
                active={page === item.id}
                iconOnly={collapsed}
                onClick={() => setPage(item.id)}
              />
            ))}
          </nav>
          <div className="flex-1" />
          <nav className="flex flex-col gap-0.5">
            {NAV_BOTTOM.map((item) => (
              <NavButton
                key={item.id}
                item={item}
                active={page === item.id}
                iconOnly={collapsed}
                onClick={() => setPage(item.id)}
              />
            ))}
          </nav>
        </aside>

        <div className="flex min-w-0 flex-1 flex-col py-2 pr-2">
          <div className="flex min-h-0 flex-1 flex-col overflow-hidden rounded-2xl border bg-background shadow-panel">
          <header className={cn("flex shrink-0 items-center gap-3 px-6", quiet ? "h-10" : "h-14 border-b")}>
            <button
              onClick={toggleSidebar}
              title={collapsed ? "展开侧栏" : "收起侧栏"}
              aria-label={collapsed ? "展开侧栏" : "收起侧栏"}
              aria-expanded={!collapsed}
              className="flex size-8 shrink-0 items-center justify-center rounded-lg text-muted-foreground transition-colors hover:bg-muted hover:text-foreground"
            >
              <PanelLeftIcon className="size-4.5" />
            </button>
            {!quiet && <h1 className="text-base font-semibold">{TITLES[page]}</h1>}
            {connection && !connection.mcp.reachable && (
              <span className="rounded-md bg-bad-bg px-2 py-1 text-xs font-medium text-bad">
                1MCP 未连接，文件和工具暂时不可用
              </span>
            )}
            <div className="flex-1" />
            {!quiet && (
            <button
              onClick={() => setPaletteOpen(true)}
              className="flex h-8 w-56 items-center gap-2 rounded-lg border bg-muted/50 px-2.5 text-sm text-muted-foreground transition-colors hover:bg-muted"
            >
              <SearchIcon className="size-4" />
              搜索或跳转
              <span className="ml-auto flex gap-1">
                <kbd className="rounded border bg-background px-1 text-[11px]">Ctrl</kbd>
                <kbd className="rounded border bg-background px-1 text-[11px]">K</kbd>
              </span>
            </button>
            )}
            <ThemeToggle />
          </header>

          <main className="min-h-0 flex-1 overflow-y-auto">
            <AnimatePresence mode="wait">
              <motion.div
                key={page}
                initial={{ opacity: 0, y: 6 }}
                animate={{ opacity: 1, y: 0 }}
                exit={{ opacity: 0, y: -4 }}
                transition={{ duration: 0.18, ease: [0.2, 0, 0, 1] }}
                className={cn("mx-auto w-full px-6 py-6", quiet ? "max-w-4xl" : "max-w-5xl")}
              >
                {page === "tasks" && <Tasks />}
                {page === "dashboard" && <Dashboard onNavigate={setPage} />}
                {page === "accounts" && <Accounts />}
                {page === "tools" && <Tools />}
                {page === "access" && <Access />}
                {page === "logs" && <Logs />}
                {page === "settings" && <Settings />}
              </motion.div>
            </AnimatePresence>
          </main>
          </div>
        </div>
      </div>
      {!quiet && <StatusBar onNavigate={setPage} />}
      <CommandPalette open={paletteOpen} onOpenChange={setPaletteOpen} onNavigate={setPage} />
      <Toaster />
    </div>
  );
}

export default function App() {
  const mini = new URLSearchParams(window.location.search).has("mini");
  return (
    <ThemeProvider>
      <StatusProvider>
        <TooltipProvider>{mini ? <Mini /> : <Shell />}</TooltipProvider>
      </StatusProvider>
    </ThemeProvider>
  );
}
