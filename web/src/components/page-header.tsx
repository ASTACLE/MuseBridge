import type { ReactNode } from "react";

/* Unified page header (DESIGN.md): every page opens with the same
 * title scale and muted description; actions sit on the right. */
export function PageHeader({
  title,
  description,
  children,
}: {
  title: string;
  description?: string;
  children?: ReactNode;
}) {
  return (
    <div className="flex items-start justify-between gap-4">
      <div className="min-w-0">
        <h1 className="text-display font-bold tracking-tight">{title}</h1>
        {description && (
          <p className="pt-1 text-sm text-muted-foreground">{description}</p>
        )}
      </div>
      {children && (
        <div className="flex shrink-0 items-center gap-3 pt-2">{children}</div>
      )}
    </div>
  );
}
