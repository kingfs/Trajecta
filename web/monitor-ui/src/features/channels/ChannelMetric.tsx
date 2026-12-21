import type { ReactNode } from "react";
import { cn } from "@/lib/utils";

/*
 * The two metric cells the channel surfaces use.
 *
 * `MetaMetric` is the pill beside a probe report and in a list row's metric
 * strip (the legacy `detail-meta-pill` hook stays on it). `TileMetric` is the
 * boxed cell on a model card (`model-market-metric`). Both are plain read-only
 * cells: the label is visible, the value is tabular, and an optional detail
 * line carries the average or the missing-usage note.
 */

export type MetaMetricProps = {
  label: ReactNode;
  value: ReactNode;
  detail?: ReactNode;
};

export function MetaMetric({ label, value, detail = "" }: MetaMetricProps) {
  return (
    <span className="detail-meta-pill flex min-w-0 flex-col items-start gap-0.5 rounded-lg border border-border-subtle bg-card px-3 py-2 whitespace-normal">
      <span className="detail-meta-label text-label font-semibold tracking-[0.08em] uppercase text-faint">{label}</span>
      <strong className="text-sm font-semibold break-words tabular-nums text-foreground">{value}</strong>
      {detail ? <small className="text-xs leading-relaxed text-muted-foreground">{detail}</small> : null}
    </span>
  );
}

export type TileMetricProps = {
  label: ReactNode;
  value: ReactNode;
  detail?: ReactNode;
  danger?: boolean;
};

export function TileMetric({ label, value, detail = "", danger = false }: TileMetricProps) {
  return (
    <span
      className={cn(
        "model-market-metric grid min-w-0 gap-1.5 rounded-md border border-border-subtle bg-secondary px-3 py-2.5",
        danger && "model-market-metric-danger",
      )}
    >
      <span className="text-xs leading-relaxed text-muted-foreground">{label}</span>
      <strong className={cn("text-md leading-tight font-semibold", danger ? "text-danger" : "text-foreground")}>{value}</strong>
      {detail ? <small className="text-xs leading-relaxed text-faint">{detail}</small> : null}
    </span>
  );
}
