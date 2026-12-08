import React from "react";
import { cn } from "../../lib/utils";
import { DATA_TONE_BG, DEFAULT_FORMAT_VALUE, type DataTone } from "./chart-tone";

/*
 * A segmented horizontal bar: one bar, several named spans.
 *
 * It is the shape the console keeps needing and never had - where a request
 * spent its latency (queue / route / upstream / stream), which channels an
 * Explain run ruled out, how a session split across turns. A recharts stacked
 * bar would bring an axis, a legend and a tooltip the caller has to fight; this
 * is a flex track whose flex children are widths.
 *
 * The track is decorative; the legend is the accessible representation, which
 * is why it is on by default. A caller that renders its own legend can pass
 * `legend={false}` and still supply `ariaLabel` for the whole figure.
 */
export type WaterfallTone = DataTone | "neutral" | "muted";

export type WaterfallSegment = {
  id?: string;
  label: React.ReactNode;
  value: number;
  tone?: WaterfallTone;
};

export type WaterfallBarProps = {
  segments: WaterfallSegment[];
  /**
   * Denominator for the widths. Defaults to the sum, which makes a full bar.
   * Pass a budget (a timeout, a total) to leave the remainder visibly empty.
   */
  total?: number;
  height?: "sm" | "md";
  /** Render the label/value list under the bar. */
  legend?: boolean;
  formatValue?: (value: number) => React.ReactNode;
  /** Names the bar for assistive technology when the legend is not enough. */
  ariaLabel?: string;
  className?: string;
};

const TONE_BG: Record<WaterfallTone, string> = {
  ...DATA_TONE_BG,
  // The neutral end of the scale is for a span that is not one of the measured
  // series (a gap, a remainder, a ruled-out candidate).
  neutral: "bg-border-strong",
  muted: "bg-border",
};

const HEIGHT_CLASS = {
  sm: "h-1.5",
  md: "h-2.5",
} as const;

export function WaterfallBar({
  segments,
  total,
  height = "md",
  legend = true,
  formatValue = DEFAULT_FORMAT_VALUE,
  ariaLabel,
  className,
}: WaterfallBarProps) {
  const sum = segments.reduce((acc, segment) => acc + Math.max(0, segment.value), 0);
  const denominator = Math.max(total ?? 0, sum, 1);

  return (
    <div className={cn("flex min-w-0 flex-col gap-2", className)}>
      <div
        role={ariaLabel ? "img" : undefined}
        aria-label={ariaLabel}
        aria-hidden={ariaLabel ? undefined : true}
        className={cn("flex w-full overflow-hidden rounded-pill bg-secondary", HEIGHT_CLASS[height])}
      >
        {segments.map((segment, index) => {
          const value = Math.max(0, segment.value);
          if (value === 0) return null;
          return (
            <span
              key={segment.id ?? index}
              className={cn("h-full shrink-0", TONE_BG[segment.tone ?? "data-1"])}
              style={{ width: `${(value / denominator) * 100}%` }}
            />
          );
        })}
      </div>

      {legend ? (
        <ul className="flex flex-wrap items-center gap-x-3 gap-y-1">
          {segments.map((segment, index) => (
            <li key={segment.id ?? index} className="flex min-w-0 items-center gap-1.5">
              <span
                aria-hidden="true"
                className={cn("size-2 shrink-0 rounded-xs", TONE_BG[segment.tone ?? "data-1"])}
              />
              <span className="truncate text-xs text-muted-foreground">{segment.label}</span>
              <span className="text-xs tabular-nums text-faint">{formatValue(segment.value)}</span>
            </li>
          ))}
        </ul>
      ) : null}
    </div>
  );
}
