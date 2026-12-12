import type React from "react";
import { cn } from "@/lib/utils";

/*
 * The live console's surface.
 *
 * `Card` is the legacy primitive: a bordered box with uniform padding. A live
 * page is a stack of regions, not a stack of boxes, so these regions use
 * `Surface` (a flat region separated by a hairline) and `Panel` (a region with
 * an optional header row). Neither draws a shadow: on a near-black canvas a
 * shadow is invisible, and the border is the separation.
 */
/**
 * @deprecated A page is a stack of regions, not boxes; use `Panel` when the
 * region has a header and `Card` for an independent content block. `Surface` is
 * removed in Task 2.22 after the pages stop importing it.
 */
export function Surface({ className, as, ...props }: React.ComponentProps<"div"> & { as?: React.ElementType }) {
  const Tag: React.ElementType = as || "div";
  return <Tag data-slot="surface" className={cn("rounded-lg border border-border-subtle bg-card", className)} {...props} />;
}

export type PanelProps = React.ComponentProps<"section"> & {
  /** The header row. Omit it for a region that is only content. */
  header?: React.ReactNode;
  /** Where the header's secondary content sits. */
  actions?: React.ReactNode;
  /** Remove the body padding for regions that own their own layout. */
  flush?: boolean;
};

export function Panel({ className, header, actions, flush = false, children, ...props }: PanelProps) {
  return (
    <section data-slot="panel" className={cn("flex min-h-0 flex-col rounded-lg border border-border-subtle bg-card", className)} {...props}>
      {header || actions ? (
        // Below the desktop breakpoint a panel toolbar with five controls
        // reflows onto several lines inside the panel instead of forcing the
        // page wider than the viewport. From `xl` up the row is the original
        // `nowrap` header.
        <header className="flex shrink-0 items-center justify-between gap-3 border-b border-border-subtle px-4 py-2.5 max-xl:flex-wrap">
          <div className="min-w-0 text-sm font-semibold text-foreground">{header}</div>
          {actions ? (
            <div className="flex items-center justify-end gap-2 max-xl:min-w-0 max-xl:flex-wrap xl:shrink-0">{actions}</div>
          ) : null}
        </header>
      ) : null}
      <div data-slot="panel-body" data-flush={flush ? "true" : undefined} className={cn("min-h-0 flex-1", flush ? "" : "p-4")}>
        {children}
      </div>
    </section>
  );
}

/**
 * A one-line label above a value, used inside dense regions where a full panel
 * header would cost a whole row.
 */
export function FieldLabel({ className, ...props }: React.ComponentProps<"div">) {
  return <div className={cn("text-label font-semibold tracking-[0.08em] text-faint uppercase", className)} {...props} />;
}
