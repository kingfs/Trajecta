import { RotateCw } from "lucide-react";
import type React from "react";
import { EmptyState } from "@/components/patterns/empty-state";
import { SkeletonTable } from "@/components/patterns/skeleton";
import { cn } from "@/lib/utils";
import { Button } from "./button";

/*
 * The three states every data region owes the reader.
 *
 * A region is never allowed to blank the page while it loads: the loading
 * state is a skeleton with the region's own shape, the empty state explains
 * what is missing and (optionally) the next step, and the error state puts the
 * failure in `text-danger` next to a retry button. The primitives carry no copy
 * of their own - every word comes from the caller - so an English string cannot
 * sneak into a translated page.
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

export function LoadingRegion({ label, rows = 6, columns = 4, className }: LoadingRegionProps) {
  return (
    <div role="status" aria-busy="true" aria-label={label} className={cn("min-w-0", className)}>
      <SkeletonTable rows={rows} columns={columns} />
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
    <EmptyState
      title={title}
      detail={detail}
      action={action}
      icon={icon === undefined ? null : icon}
      compact={compact}
      className={className}
    />
  );
}

/*
 * A retry button is only meaningful with a label, and the label has to be
 * translated by the caller, so the two are a single unit: pass both or neither.
 */
type RetryAction = { onRetry: () => void; retryLabel: React.ReactNode } | { onRetry?: undefined; retryLabel?: undefined };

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
      className={cn("flex min-w-0 flex-col items-center justify-center gap-2 text-center", compact ? "px-4 py-6" : "px-6 py-12", className)}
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
