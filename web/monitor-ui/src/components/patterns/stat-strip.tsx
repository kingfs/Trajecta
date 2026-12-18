import type React from "react";
import { formatRawNumber } from "@/lib/monitor";
import { cn } from "@/lib/utils";
import { normalizeStatColumns, type StatColumns, statCellClass } from "./stat-strip-model";

/*
 * The readout strip: every group of stat cells is one frame, one row of equal
 * cells, hairline dividers, no per-cell shadow. The overview's six metrics, the
 * events' four, the traffic summary, provider/model totals and the detail metric
 * groups all use this same shape, so the number a reader glances at lives in the
 * same place on every page.
 *
 * This is the Tailwind rewrite of the `.hero-grid` / `.stat-card` pair in
 * styles/console.css. Both class names stay: `hero-grid` and `stat-card` are
 * what the smoke suite queries, and the pages that have not been migrated still
 * render the legacy pair beside these.
 *
 * `Stat` is a cell of a strip, not a card of its own: the strip owns the frame,
 * the radius and the background, and a cell owns nothing but its divider. A
 * `Stat` rendered outside a `StatStrip` therefore has no border and no fill -
 * that is deliberate, because a cell with its own frame inside a frame is the
 * card-in-card stack the console removed.
 *
 * Inside a card the strip sheds its own frame (the card is already the frame) and
 * the first and last cells lose their outer padding, so the numbers line up with
 * the card's own text. Those are the `[data-slot=card] .hero-grid` rules,
 * expressed as parent variants so they keep working wherever a strip lands.
 */
export type StatTone = "default" | "success" | "danger" | "warning" | "brand";

export type StatProps = {
  label: React.ReactNode;
  value: React.ReactNode;
  detail?: React.ReactNode;
  tone?: StatTone;
  title?: string;
  className?: string;
  /** A sparkline under the value (absorbed from the retired MetricTile). */
  spark?: React.ReactNode;
  /** Brand tint for the cell that carries the page's headline number. */
  emphasis?: boolean;
};

/*
 * `tone` colours the value and nothing else. A tinted cell would make the whole
 * tile carry a status it may not have - a red total next to a green one reads as
 * two alarms - and the label beside the value is what says what the number is.
 * The `-strong` steps are the ones the token tests hold to 4.5:1 on a tint, and
 * they clear the same bar on the plain cell by a wide margin in both themes.
 */
const TONE_VALUE: Record<StatTone, string> = {
  default: "text-foreground",
  success: "text-success-strong",
  danger: "text-danger-strong",
  warning: "text-warning-strong",
  brand: "text-brand-strong",
};

/*
 * A cell is separated from its neighbour by a one-pixel rule rather than by a
 * border of its own, so the strip reads as one surface. Below 900px the row
 * becomes two columns and the rules follow: the last two cells lose the bottom
 * rule, and every second cell loses the right one.
 */
const CELL = cn(
  "stat-card relative flex min-w-0 flex-col gap-0.5 border-0 border-r border-border-subtle bg-transparent px-4 py-3 shadow-none last:border-r-0",
  "max-[900px]:border-b max-[900px]:border-border-subtle max-[900px]:even:border-r-0 max-[900px]:nth-last-[-n+2]:border-b-0",
  "max-[900px]:px-3 max-[900px]:py-2.5",
  "[[data-slot=card]_&]:py-2.5 [[data-slot=card]_&]:first:pl-0 [[data-slot=card]_&]:last:pr-0",
);

export function Stat({ label, value, detail, tone = "default", title, className, spark, emphasis = false }: StatProps) {
  return (
    <article data-slot="stat" className={cn(CELL, statCellClass(emphasis), className)} title={title || rawValueTitle(value)}>
      <span
        className="truncate font-sans text-label font-medium tracking-[0.06em] uppercase text-faint"
        title={typeof label === "string" ? label : undefined}
      >
        {label}
      </span>
      <strong
        className={cn(
          "font-sans text-xl leading-[1.15] font-semibold tracking-[-0.02em] break-words tabular-nums",
          "max-[900px]:text-[1.375rem]",
          TONE_VALUE[tone],
        )}
      >
        {value}
      </strong>
      {detail ? <small className="stat-detail font-sans text-xs leading-[1.4] text-faint">{detail}</small> : null}
      {spark ? <span className="mt-1 block h-5 w-full">{spark}</span> : null}
    </article>
  );
}

/**
 * A scaled value ("824M") is a magnitude, not a count: the exact figure is what
 * the reader is hovering for, so a numeric value carries it in the tooltip
 * unless the caller wrote its own title.
 */
function rawValueTitle(value: React.ReactNode): string {
  return typeof value === "number" ? formatRawNumber(value) : "";
}

export type { StatColumns };

/*
 * The column classes are written out rather than interpolated: Tailwind reads
 * the source text to decide which utilities exist, so a template literal would
 * emit classes the stylesheet never heard of. Each entry also carries the
 * narrow-screen override, because `data-[columns=4]:grid-cols-4` outranks a bare
 * `max-[900px]:grid-cols-2` on specificity and the strip would stop wrapping.
 */
const COLUMNS: Record<StatColumns, string> = {
  4: "data-[columns=4]:grid-flow-row data-[columns=4]:grid-cols-4 data-[columns=4]:max-[900px]:grid-cols-2",
  5: "data-[columns=5]:grid-flow-row data-[columns=5]:grid-cols-5 data-[columns=5]:max-[900px]:grid-cols-2",
  6: "data-[columns=6]:grid-flow-row data-[columns=6]:grid-cols-6 data-[columns=6]:max-[900px]:grid-cols-2",
  8: "data-[columns=8]:grid-flow-row data-[columns=8]:grid-cols-8 data-[columns=8]:max-[900px]:grid-cols-2",
};

export type StatStripProps = React.ComponentProps<"section"> & {
  /**
   * Columns per row. Omitted, the strip is one row of as many equal cells as it
   * has children - the shape every page used before this component existed.
   */
  columns?: StatColumns;
};

/**
 * The frame around a row of `Stat` cells.
 *
 * It renders a `<section>` so the `aria-label` the pages already pass names a
 * region; a label on a `div` is announced by nothing. A strip that should not
 * carry the page rhythm below it passes `className="mb-0"` - the legacy
 * `hero-grid-compact` class is a stylesheet rule and cannot outrank a utility.
 */
export function StatStrip({ children, columns, className, ...props }: StatStripProps) {
  const effectiveColumns = columns ? normalizeStatColumns(columns, (message) => console.warn(message)) : undefined;
  return (
    <section
      data-slot="stat-strip"
      data-columns={effectiveColumns}
      className={cn(
        "hero-grid mb-4 grid grid-flow-col auto-cols-[minmax(0,1fr)] gap-0 overflow-hidden rounded-lg border border-border-subtle bg-card",
        "max-[900px]:grid-flow-row max-[900px]:grid-cols-2",
        "[[data-slot=card]_&]:mb-0 [[data-slot=card]_&]:overflow-visible [[data-slot=card]_&]:rounded-none [[data-slot=card]_&]:border-0 [[data-slot=card]_&]:bg-transparent",
        effectiveColumns ? COLUMNS[effectiveColumns] : null,
        className,
      )}
      {...props}
    >
      {children}
    </section>
  );
}
