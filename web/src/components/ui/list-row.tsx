import * as React from "react";
import { cn } from "@/lib/utils";

/* Shared list row （批5): one pill row shape for every list
 * (dashboard activity/jobs, logs, access, task menu). Radius,
 * padding and hover live here only; callers pass content.
 * Interactive rows render a real <button> (keyboard reachable);
 * plain rows render a <div>. */
const rowCls =
  "flex w-full min-w-0 items-center gap-3 rounded-full px-3 py-2 text-left text-sm";

export function ListRow({
  className,
  highlight = false,
  ...props
}: React.ComponentProps<"div"> & { highlight?: boolean }) {
  return (
    <div
      data-slot="list-row"
      className={cn(rowCls, highlight && "bg-warn-bg/60", className)}
      {...props}
    />
  );
}

export function ListRowButton({
  className,
  highlight = false,
  type = "button",
  ...props
}: React.ComponentProps<"button"> & { highlight?: boolean }) {
  return (
    <button
      type={type}
      data-slot="list-row"
      className={cn(
        rowCls,
        "transition-colors hover:bg-accent/60",
        highlight && "bg-warn-bg/60",
        className,
      )}
      {...props}
    />
  );
}
