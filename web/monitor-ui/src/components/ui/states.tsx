import React from "react";
import { RotateCw } from "lucide-react";
import { cn } from "../../lib/utils";
import { Button } from "./button";
import { SkeletonRows } from "./skeleton";

/*
 * The three states every data region owes the reader.
 *
 * A region is never allowed to blank the page while it loads: the loading
 * state is a skeleton with the region's own shape, the empty state explains
 * what is missing and (optionally) the next step, and the error state puts the
 * failure in `text-danger` next to a retry button. The primitives carry no copy
 * of their own - the kit has no locale namespace, and hardcoded English inside
 * a translated console is worse than no component - so every word comes from the
 * caller.
 *
 * They are deliberately not `Surface`s: a panel already draws the border, and
 * a state inside one must not draw a second box.
 */

export type LoadingRegionProps = {
  /** Accessible name for the busy region, e.g. "Loading requests". */
  label?: string;
  rows?: number;
  columns?: number;
  rowHeight?: number;
  className?: string;
};

export function LoadingRegion({ label, rows = 6, columns = 4, rowHeight = 36, className }: LoadingRegionProps) {
  return (
    <div role="status" aria-busy="true" aria-label={label} className={cn("min-w-0 p-3", className)}>
      <SkeletonRows rows={rows} columns={columns} rowHeight={rowHeight} />
    </div>
  );
}

export type EmptyRegionProps = {
  title: React.ReactNode;
  detail?: React.ReactNode;
  /** One next step, typically a `Button`. */
  action?: React.ReactNode;
  icon?: React.ReactNode;
  compact?: boolean;
  className?: string;
};

export function EmptyRegion({ title, detail, action, icon, compact = false, className }: EmptyRegionProps) {
  return (
    <div
      className={cn(
        "flex min-w-0 flex-col items-center justify-center gap-2 text-center",
        compact ? "px-4 py-6" : "px-6 py-12",
        className,
      )}
    >
      {icon ? (
        <div aria-hidden="true" className="text-faint">
          {icon}
        </div>
      ) : null}
      <p className="max-w-md text-sm font-medium text-foreground">{title}</p>
      {detail ? <p className="max-w-md text-xs text-muted-foreground">{detail}</p> : null}
      {action ? <div className="mt-1">{action}</div> : null}
    </div>
  );
}

/*
 * A retry button is only meaningful with a label, and the label has to be
 * translated by the caller, so the two are a single unit: pass both or neither.
 * That keeps an English "Retry" from sneaking into a zh-CN page.
 */
type RetryAction =
  | { onRetry: () => void; retryLabel: React.ReactNode }
  | { onRetry?: undefined; retryLabel?: undefined };

export type ErrorRegionProps = {
  title: React.ReactNode;
  detail?: React.ReactNode;
  compact?: boolean;
  className?: string;
} & RetryAction;

export function ErrorRegion({ title, detail, onRetry, retryLabel, compact = false, className }: ErrorRegionProps) {
  return (
    <div
      role="alert"
      className={cn(
        "flex min-w-0 flex-col items-center justify-center gap-2 text-center",
        compact ? "px-4 py-6" : "px-6 py-12",
        className,
      )}
    >
      <p className="max-w-md text-sm font-medium text-danger">{title}</p>
      {detail ? <p className="max-w-md text-xs text-muted-foreground">{detail}</p> : null}
      {onRetry && retryLabel ? (
        <Button variant="default" size="sm" onClick={onRetry} className="mt-1">
          <RotateCw aria-hidden="true" className="size-3" />
          {retryLabel}
        </Button>
      ) : null}
    </div>
  );
}
