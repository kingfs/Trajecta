import React from "react";
import { cn } from "../../lib/utils";

/**
 * shadcn/ui's Skeleton. It is the first primitive in the Monitor written with
 * Tailwind utilities instead of a hand-written class in components.css, which
 * relies on tailwind.css importing every earlier sheet into a `legacy` layer
 * below `utilities`.
 */
export function Skeleton({ className, ...props }: React.ComponentProps<"div">) {
  return <div aria-hidden="true" className={cn("animate-pulse rounded-md bg-muted", className)} {...props} />;
}

/*
 * A table-shaped skeleton, so a loading region keeps the page's layout instead
 * of blanking it: the caller's panel stays exactly as tall as the rows that are
 * about to arrive. The bars are `aria-hidden`; the busy state belongs on the
 * region wrapper (`LoadingRegion` in `states.tsx`), which owns the accessible
 * name and `aria-busy`.
 */
const CELL_WIDTH = ["w-1/2", "w-3/4", "w-2/3", "w-1/3"] as const;

export type SkeletonRowsProps = {
  rows?: number;
  columns?: number;
  rowHeight?: number;
  /** Draw the darker header band above the rows. */
  showHeader?: boolean;
  className?: string;
};

export function SkeletonRows({
  rows = 6,
  columns = 4,
  rowHeight = 36,
  showHeader = true,
  className,
}: SkeletonRowsProps) {
  const template = `repeat(${columns}, minmax(0, 1fr))`;
  return (
    <div className={cn("flex min-w-0 flex-col", className)}>
      {showHeader ? (
        <div
          className="grid items-center gap-3 border-b border-border-subtle bg-secondary/50 px-3"
          style={{ gridTemplateColumns: template, height: 34 }}
        >
          {Array.from({ length: columns }, (_, column) => (
            <Skeleton key={column} className="h-2 w-1/2" />
          ))}
        </div>
      ) : null}
      {Array.from({ length: rows }, (_, row) => (
        <div
          key={row}
          className="grid items-center gap-3 border-b border-border-subtle px-3"
          style={{ gridTemplateColumns: template, height: rowHeight }}
        >
          {Array.from({ length: columns }, (_, column) => (
            <Skeleton key={column} className={cn("h-2.5", CELL_WIDTH[column % CELL_WIDTH.length])} />
          ))}
        </div>
      ))}
    </div>
  );
}
