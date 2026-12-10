import type React from "react";
import { cn } from "@/lib/utils";
import { Sparkline, type SparklineTone } from "./sparkline";

/*
 * The live console's KPI tile.
 *
 * A legacy `Stat` is a label, a number and a line of text. A tile in a live
 * console also has to answer "is this normal?" without a second read, so the
 * shape is: label, the number, a trend, and one comparison line. `emphasis` is
 * the single tile a page allows to be louder than the rest.
 */
export type MetricTileProps = {
  label: string;
  value: React.ReactNode;
  /** The comparison under the number: a baseline, a p95, a delta. */
  detail?: React.ReactNode;
  /** The trend. Omit it for a value that has no history. */
  spark?: number[];
  tone?: "default" | "success" | "warning" | "danger" | "accent";
  emphasis?: boolean;
  title?: string;
  className?: string;
};

const VALUE_TONE = {
  default: "text-foreground",
  success: "text-success",
  warning: "text-warning",
  danger: "text-danger",
  accent: "text-brand",
} as const;

const SPARK_TONE: Record<NonNullable<MetricTileProps["tone"]>, SparklineTone> = {
  default: "data",
  success: "success",
  warning: "warning",
  danger: "danger",
  accent: "accent",
};

export function MetricTile({ label, value, detail, spark, tone = "default", emphasis = false, title, className }: MetricTileProps) {
  return (
    <article
      title={title}
      className={cn(
        "group relative flex min-w-0 flex-col gap-1 rounded-lg border border-border-subtle bg-card px-4 py-3",
        emphasis && "border-brand-border bg-brand-soft/40",
        className,
      )}
    >
      <span className="truncate text-label font-semibold tracking-[0.08em] text-faint uppercase">{label}</span>
      <div className="flex items-end justify-between gap-2">
        <strong className={cn("font-sans text-xl leading-none font-semibold tabular-nums", VALUE_TONE[tone])}>{value}</strong>
        {spark && spark.length > 1 ? <Sparkline values={spark} tone={SPARK_TONE[tone]} width={72} height={20} /> : null}
      </div>
      {detail ? <span className="truncate text-xs text-muted-foreground tabular-nums">{detail}</span> : null}
    </article>
  );
}
