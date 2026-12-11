import { Skeleton } from "@/components/ui/skeleton";
import { useI18n } from "@/lib/i18n";
import { cn } from "@/lib/utils";

/*
 * Loading placeholders shaped like the thing that is loading.
 *
 * The console's only loading signal used to be a pill over a scrim, which tells
 * a reader that something is happening and nothing about what is about to
 * appear, and it covered the page they were reading. A skeleton holds the
 * layout instead: the panel does not move when the data lands, and the reader
 * can already see which regions are coming.
 *
 * Every preset is `aria-hidden` and is followed by one live region saying that
 * the page is loading, so a screen reader hears one sentence rather than a
 * description of grey boxes.
 */
function LoadingStatus() {
  const { t } = useI18n();
  return (
    <span className="sr-only" role="status">
      {t("common.loading")}
    </span>
  );
}

export function SkeletonText({ lines = 3, className }: { lines?: number; className?: string }) {
  return (
    <div className={cn("grid gap-2", className)}>
      {Array.from({ length: lines }, (_, index) => (
        // biome-ignore lint/suspicious/noArrayIndexKey: placeholders are identical and never reorder
        <Skeleton key={index} className={cn("h-3.5", index === lines - 1 ? "w-3/5" : "w-full")} />
      ))}
      <LoadingStatus />
    </div>
  );
}

export function SkeletonTable({ rows = 5, columns = 4, className }: { rows?: number; columns?: number; className?: string }) {
  const template = { gridTemplateColumns: `repeat(${columns}, minmax(0, 1fr))` };
  return (
    <div className={cn("grid gap-3 p-4", className)}>
      <div className="grid gap-3" style={template}>
        {Array.from({ length: columns }, (_, index) => (
          // biome-ignore lint/suspicious/noArrayIndexKey: placeholders are identical and never reorder
          <Skeleton key={index} className="h-3 w-2/3" />
        ))}
      </div>
      {Array.from({ length: rows }, (_, row) => (
        // biome-ignore lint/suspicious/noArrayIndexKey: placeholders are identical and never reorder
        <div key={row} className="grid gap-3" style={template}>
          {Array.from({ length: columns }, (_, column) => (
            // biome-ignore lint/suspicious/noArrayIndexKey: placeholders are identical and never reorder
            <Skeleton key={column} className="h-4" />
          ))}
        </div>
      ))}
      <LoadingStatus />
    </div>
  );
}

export function SkeletonList({ rows = 4, className }: { rows?: number; className?: string }) {
  return (
    <div className={cn("grid gap-3 p-4", className)}>
      {Array.from({ length: rows }, (_, index) => (
        // biome-ignore lint/suspicious/noArrayIndexKey: placeholders are identical and never reorder
        <div key={index} className="flex items-center gap-3">
          <Skeleton className="size-6 shrink-0 rounded-pill" />
          <div className="grid flex-1 gap-1.5">
            <Skeleton className="h-3.5 w-2/5" />
            <Skeleton className="h-3 w-4/5" />
          </div>
        </div>
      ))}
      <LoadingStatus />
    </div>
  );
}

export function SkeletonCard({ lines = 3, className }: { lines?: number; className?: string }) {
  return (
    <div className={cn("rounded-lg border border-border-subtle bg-card p-4", className)}>
      <Skeleton className="mb-3 h-3.5 w-1/3" />
      <SkeletonText lines={lines} />
    </div>
  );
}

export function SkeletonStatStrip({ count = 4, className }: { count?: number; className?: string }) {
  return (
    <div className={cn("grid gap-3 sm:grid-cols-2 xl:grid-cols-4", className)}>
      {Array.from({ length: count }, (_, index) => (
        // biome-ignore lint/suspicious/noArrayIndexKey: placeholders are identical and never reorder
        <div key={index} className="grid gap-2 rounded-lg border border-border-subtle bg-card p-4">
          <Skeleton className="h-3 w-1/2" />
          <Skeleton className="h-6 w-2/3" />
          <Skeleton className="h-3 w-3/4" />
        </div>
      ))}
      <LoadingStatus />
    </div>
  );
}
