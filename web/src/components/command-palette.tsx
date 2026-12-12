import { useEffect, useState } from "react";
import { Command } from "cmdk";
import {
  UsersIcon,
  LayoutDashboardIcon,
  ListChecksIcon,
  ScrollTextIcon,
  SearchIcon,
  SettingsIcon,
  WrenchIcon,
} from "lucide-react";
import { Dialog, DialogContent, DialogTitle } from "@/components/ui/dialog";
import type { Page } from "@/App";

/* Ctrl+K command palette (Linear/Raycast style): fuzzy-search pages
 * and jump. Shortcuts are shown inline so the palette doubles as a
 * teacher. */
export function CommandPalette({
  open,
  onOpenChange,
  onNavigate,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  onNavigate: (page: Page) => void;
}) {
  const go = (page: Page) => {
    onNavigate(page);
    onOpenChange(false);
  };
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="overflow-hidden p-0 sm:max-w-lg" showCloseButton={false}>
        <DialogTitle className="sr-only">命令面板</DialogTitle>
        <Command className="[&_[cmdk-group-heading]]:px-3 [&_[cmdk-group-heading]]:py-2 [&_[cmdk-group-heading]]:text-xs [&_[cmdk-group-heading]]:font-medium [&_[cmdk-group-heading]]:text-muted-foreground">
          <div className="flex items-center gap-2 border-b px-3">
            <SearchIcon className="size-4 shrink-0 opacity-50" />
            <Command.Input
              placeholder="搜索页面、动作…" aria-label="搜索页面和动作"
              className="flex h-11 w-full bg-transparent text-sm outline-none placeholder:text-muted-foreground"
            />
          </div>
          <Command.List className="max-h-80 overflow-y-auto p-2">
            <Command.Empty className="py-6 text-center text-sm text-muted-foreground">
              没找到，换个词试试
            </Command.Empty>
            <Command.Group heading="页面">
              {(
                [
                  ["tasks", "任务", ListChecksIcon],
                  ["dashboard", "仪表盘", LayoutDashboardIcon],
                  ["accounts", "账号", UsersIcon],
                  ["tools", "工具", WrenchIcon],
                  ["logs", "日志", ScrollTextIcon],
                  ["settings", "设置", SettingsIcon],
                ] as const
              ).map(([page, label, Icon]) => (
                <Command.Item
                  key={page}
                  value={label}
                  onSelect={() => go(page)}
                  className="flex cursor-default items-center gap-2 rounded-md px-3 py-2 text-sm data-[selected=true]:bg-accent data-[selected=true]:text-accent-foreground"
                >
                  <Icon className="size-4" />
                  {label}
                </Command.Item>
              ))}
            </Command.Group>
          </Command.List>
        </Command>
      </DialogContent>
    </Dialog>
  );
}

export function useCommandPaletteShortcut(setOpen: (fn: (v: boolean) => boolean) => void) {
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === "k") {
        e.preventDefault();
        setOpen((v) => !v);
      }
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [setOpen]);
}

export function usePaletteState() {
  return useState(false);
}
