import { cn } from "@/lib/utils";

/*
 * A dependency-free sparkline.
 *
 * Recharts is the right tool for an axis, a legend and a tooltip. A 60x18 trend
 * inside a table row needs none of that, and pulling the chart chunk in for
 * every row is how a list page ends up slower than the data it draws. This is an
 * SVG path with no axes and no interaction; the caller supplies the accessible
 * text.
 */
export type SparklineTone = "accent" | "success" | "warning" | "danger" | "info" | "data" | "live";

type SparklineProps = {
  values: number[];
  width?: number;
  height?: number;
  className?: string;
  /** Stroke colour; defaults to the accent. */
  tone?: SparklineTone;
  /** Fill the area under the line. */
  area?: boolean;
};

const TONE_CLASS: Record<SparklineTone, string> = {
  accent: "text-brand",
  success: "text-success",
  warning: "text-warning",
  danger: "text-danger",
  info: "text-info",
  data: "text-chart-1",
  live: "text-live-solid",
};

export function Sparkline({ values, width = 64, height = 18, className, tone = "accent", area = false }: SparklineProps) {
  const clean = values.filter((value) => Number.isFinite(value));
  if (clean.length < 2) {
    return <svg width={width} height={height} aria-hidden="true" className={cn(TONE_CLASS[tone], className)} />;
  }
  const max = Math.max(...clean);
  const min = Math.min(...clean);
  const span = max - min || 1;
  const step = width / (clean.length - 1);
  const points = clean.map((value, index) => {
    const x = index * step;
    const y = height - 2 - ((value - min) / span) * (height - 4);
    return [x, y] as const;
  });
  const line = points.map(([x, y], index) => `${index === 0 ? "M" : "L"}${x.toFixed(2)},${y.toFixed(2)}`).join(" ");
  const fill = `${line} L${width},${height} L0,${height} Z`;

  return (
    <svg
      width={width}
      height={height}
      viewBox={`0 0 ${width} ${height}`}
      aria-hidden="true"
      className={cn("shrink-0 overflow-visible", TONE_CLASS[tone], className)}
    >
      {area ? <path d={fill} fill="currentColor" opacity={0.16} /> : null}
      <path d={line} fill="none" stroke="currentColor" strokeWidth={1.25} strokeLinecap="round" strokeLinejoin="round" />
    </svg>
  );
}
