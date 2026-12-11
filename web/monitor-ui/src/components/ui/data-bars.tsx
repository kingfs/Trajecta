import type React from "react";
import { cn } from "@/lib/utils";

/*
 * Two small bar charts the pages need instead of another recharts wrapper.
 *
 * `DataBars` is the distribution shape: one labelled row per bucket, a value
 * column and a proportional track. It reads like a table, so a 20-bucket
 * latency histogram stays legible at row height.
 *
 * `GroupedBars` is the categorical shape: N groups of M series, drawn as
 * columns with the group label under each. It stops at two or three series;
 * anything wider wants a real chart with an axis.
 *
 * Both are CSS, not SVG, because a bar is a rectangle and CSS already knows how
 * to size one. The tracks are decorative and `aria-hidden`; labels and values
 * are real text beside them, so the information survives a screen reader.
 */

/*
 * A series colour comes from the console's chart tokens, never from a status
 * hue or a raw palette: the same page already uses success/warning/danger for
 * verdicts, and a bucket that borrowed one would read as a judgement.
 */
export type DataTone = "data-1" | "data-2" | "data-3" | "data-4";

const DATA_TONE_BG: Record<DataTone, string> = {
  "data-1": "bg-chart-1",
  "data-2": "bg-chart-2",
  "data-3": "bg-chart-3",
  "data-4": "bg-chart-4",
};

const DEFAULT_FORMAT_VALUE = (value: number): string => (Number.isInteger(value) ? String(value) : value.toFixed(1));

export type DataBarItem = {
  id?: string;
  label: React.ReactNode;
  value: number;
  tone?: DataTone;
};

export type DataBarsProps = {
  items: DataBarItem[];
  /** Denominator for the tracks; defaults to the largest value. */
  max?: number;
  /** Default series colour for items that do not name one. */
  tone?: DataTone;
  formatValue?: (value: number) => React.ReactNode;
  ariaLabel?: string;
  className?: string;
};

export function DataBars({ items, max, tone = "data-1", formatValue = DEFAULT_FORMAT_VALUE, ariaLabel, className }: DataBarsProps) {
  const largest = Math.max(0, ...items.map((item) => item.value));
  const denominator = Math.max(max ?? 0, largest, 1);

  return (
    <ul aria-label={ariaLabel} className={cn("flex min-w-0 flex-col gap-1.5", className)}>
      {items.map((item, index) => {
        const width = Math.max(0, item.value) / denominator;
        return (
          <li key={item.id ?? index} className="grid min-w-0 grid-cols-[minmax(0,10rem)_minmax(0,1fr)_auto] items-center gap-2">
            <span className="truncate text-xs text-muted-foreground">{item.label}</span>
            <span aria-hidden="true" className="h-1.5 overflow-hidden rounded-pill bg-secondary">
              <span className={cn("block h-full rounded-pill", DATA_TONE_BG[item.tone ?? tone])} style={{ width: `${width * 100}%` }} />
            </span>
            <span className="text-xs tabular-nums text-foreground">{formatValue(item.value)}</span>
          </li>
        );
      })}
    </ul>
  );
}

export type DataBarSeries = {
  id: string;
  label?: React.ReactNode;
  tone?: DataTone;
};

export type DataBarGroup = {
  id?: string;
  label: React.ReactNode;
  /** One value per series, in `series` order. Missing entries draw nothing. */
  values: number[];
};

export type GroupedBarsProps = {
  groups: DataBarGroup[];
  series: DataBarSeries[];
  /** Denominator for the columns; defaults to the largest value. */
  max?: number;
  /** Height of the plot area in px. */
  height?: number;
  ariaLabel?: string;
  className?: string;
};

export function GroupedBars({ groups, series, max, height = 64, ariaLabel, className }: GroupedBarsProps) {
  const largest = Math.max(0, ...groups.flatMap((group) => group.values));
  const denominator = Math.max(max ?? 0, largest, 1);

  return (
    <figure className={cn("flex min-w-0 flex-col gap-2", className)}>
      <div role="img" aria-label={ariaLabel} aria-hidden={ariaLabel ? undefined : true} className="flex items-end gap-3">
        {groups.map((group, groupIndex) => (
          <div key={group.id ?? groupIndex} className="flex min-w-0 flex-1 flex-col gap-1">
            <div className="flex items-end justify-center gap-0.5" style={{ height }}>
              {series.map((entry, seriesIndex) => (
                <span
                  key={entry.id}
                  className={cn("w-2 rounded-t-xs", DATA_TONE_BG[entry.tone ?? "data-1"])}
                  style={{ height: `${(Math.max(0, group.values[seriesIndex] ?? 0) / denominator) * 100}%` }}
                />
              ))}
            </div>
            <span className="truncate text-center text-[10px] text-faint">{group.label}</span>
          </div>
        ))}
      </div>

      {series.some((entry) => entry.label) ? (
        <figcaption className="flex flex-wrap items-center gap-x-3 gap-y-1">
          {series.map((entry) => (
            <span key={entry.id} className="flex items-center gap-1.5">
              <span aria-hidden="true" className={cn("size-2 shrink-0 rounded-xs", DATA_TONE_BG[entry.tone ?? "data-1"])} />
              <span className="text-xs text-muted-foreground">{entry.label ?? entry.id}</span>
            </span>
          ))}
        </figcaption>
      ) : null}
    </figure>
  );
}
