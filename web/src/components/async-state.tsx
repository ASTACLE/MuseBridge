import { Button } from "@/components/ui/button";
import { Skeleton } from "@/components/ui/skeleton";
import { cn } from "@/lib/utils";

/* Shared rendering for the four load states (see lib/use-load.ts).
 * One look everywhere: failure is a bad-tinted box with a retry,
 * stale data gets a warn-tinted banner above the old content, and
 * neither is ever dressed up as an empty state. Text always uses
 * the *-foreground token paired with its *-bg tint. */

export function LoadError({
  title,
  error,
  onRetry,
  className,
}: {
  title: string;
  error?: string | null;
  onRetry: () => void;
  className?: string;
}) {
  return (
    <div
      role="alert"
      className={cn(
        "flex flex-wrap items-center gap-3 rounded-xl border border-bad/40 bg-bad-bg px-4 py-3 text-sm text-bad-foreground",
        className,
      )}
    >
      <span className="min-w-48 flex-1">
        {title}加载失败{error ? `：${error}` : ""}。这不是空的，是没读到，检查网关后重试。
      </span>
      <Button size="sm" variant="outline" onClick={onRetry}>
        重试
      </Button>
    </div>
  );
}

export function StaleBanner({
  error,
  onRetry,
  className,
}: {
  error?: string | null;
  onRetry: () => void;
  className?: string;
}) {
  return (
    <div
      role="alert"
      className={cn(
        "flex flex-wrap items-center gap-3 rounded-xl border border-warn/50 bg-warn-bg px-4 py-3 text-sm text-warn-foreground",
        className,
      )}
    >
      <span className="min-w-48 flex-1">
        下面是上次成功加载的数据，可能已经过期{error ? `（这次刷新失败：${error}）` : ""}。
      </span>
      <Button size="sm" variant="outline" onClick={onRetry}>
        重新加载
      </Button>
    </div>
  );
}

export function LoadSkeleton({ className }: { className?: string }) {
  return (
    <div role="status" aria-label="加载中" className="flex flex-col gap-2">
      <Skeleton className={cn("h-10 w-full", className)} />
      <Skeleton className="h-10 w-full" />
    </div>
  );
}
