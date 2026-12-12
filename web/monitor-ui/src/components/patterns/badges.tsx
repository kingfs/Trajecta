import type { VariantProps } from "class-variance-authority";
import {
  ArrowLeftToLine,
  ArrowRightFromLine,
  CircleAlert,
  Clock,
  ClockArrowUp,
  Gauge,
  Layers,
  type LucideIcon,
  Menu,
  Percent,
  Sigma,
  Sparkles,
  Timer,
  Zap,
} from "lucide-react";
import type React from "react";
import { Badge, type badgeVariants } from "@/components/ui/badge";
import { formatDuration, formatRawDuration, formatRawNumber, formatTokenCount } from "@/lib/monitor";
import { cn } from "@/lib/utils";

/*
 * The small read-only chips: a tag, a metric, a token count, a metadata pill.
 *
 * They replace the retired components/common/Badges.jsx with the same
 * export names and the same props, so a page can move its import without
 * changing a call site. The class names stay because the smoke suite queries
 * them (`inline-tag`, `metric`, `token-badge`, `latency-metric`,
 * `detail-meta-pill`) and because the pages that are still `.jsx` address the
 * chips by class in their own stylesheets.
 */

type BadgeVariant = NonNullable<VariantProps<typeof badgeVariants>["variant"]>;

export type InlineTagTone =
  | "default"
  | "green"
  | "danger"
  | "gold"
  | "accent"
  | "blue"
  | "user"
  | "reasoning"
  | "tool"
  | "assistant"
  | "mask"
  | "live";

/*
 * The legacy tone names are the ones 150 call sites already pass, so they are
 * kept and mapped onto the Badge primitive's variants. `blue` and `accent` are
 * the same chip - the legacy sheet styled them from one rule - and both land on
 * the brand tint.
 */
const TAG_VARIANT: Record<InlineTagTone, BadgeVariant> = {
  default: "default",
  green: "success",
  danger: "danger",
  gold: "warning",
  accent: "brand",
  blue: "brand",
  user: "agent-user",
  reasoning: "agent-reasoning",
  tool: "agent-tool",
  assistant: "agent-assistant",
  mask: "agent-mask",
  live: "live",
};

export type InlineTagProps = {
  children?: React.ReactNode;
  tone?: InlineTagTone;
  title?: string;
  className?: string;
};

/**
 * @deprecated Use `Badge` from `@/components/ui/badge`; `InlineTag` only
 * survives until the pages are migrated (Task 2.23).
 */
export function InlineTag({ children, tone = "default", title, className = "" }: InlineTagProps) {
  return (
    <Badge variant={TAG_VARIANT[tone]} className={cn("inline-tag", className)} title={title}>
      {children}
    </Badge>
  );
}

/**
 * The shared read-only metric chip: an icon plus the already-formatted value.
 *
 * The human label and the unformatted value live in the tooltip instead of the
 * row, because a trace row carries up to nine of these and a visible label on
 * each one is what pushes the table past the viewport. `raw` is the author's
 * exact number, so hovering answers "how long really" without a second lookup.
 */
export type MetricIcon =
  | "duration"
  | "ttft"
  | "pp"
  | "tg"
  | "rate"
  | "avg"
  | "input"
  | "output"
  | "cached"
  | "total"
  | "percent"
  | "failed";

export type MetricTone = "default" | "accent" | "green" | "gold" | "danger";

export type MetricProps = {
  icon?: MetricIcon;
  label?: string;
  value: React.ReactNode;
  raw?: string;
  tone?: MetricTone;
  className?: string;
};

/*
 * A chip carries an icon and a number only, so the icon tint is what separates
 * an input count from an output count at a glance. The hues (not the `-strong`
 * steps) are what the legacy rule used: the icon is not text, and the chip's
 * own background is `secondary`, one step from the surface it sits on.
 */
const METRIC_TONE: Record<MetricTone, string> = {
  default: "text-faint",
  accent: "text-brand",
  green: "text-success",
  gold: "text-warning",
  danger: "text-danger",
};

/**
 * @deprecated Use `StatStrip`/`MetricTile`; a single metric tile carries the
 * same tone vocabulary and the same accessibility label.
 */
export function Metric({ icon = "total", label = "", value, raw = "", tone = "default", className = "" }: MetricProps) {
  const tooltip = [label, raw].filter((part) => part !== "" && part !== undefined && part !== null).join(" · ");
  return (
    <span
      className={cn(
        "metric inline-flex min-h-[26px] items-center gap-2 rounded-pill border border-border-subtle bg-secondary px-3 font-sans text-xs leading-none font-medium whitespace-nowrap text-muted-foreground",
        `metric-${tone}`,
        className,
      )}
      title={tooltip}
    >
      <span className={cn("metric-icon-wrap inline-grid place-items-center", METRIC_TONE[tone])}>
        <MetricIcon type={icon} />
      </span>
      <strong className="font-sans text-sm tabular-nums text-foreground">{value}</strong>
    </span>
  );
}

export type MiniTokenProps = {
  /** The human label; it lives in the tooltip, not in the chip. */
  metric: string;
  value: number | string;
  raw?: string;
  tone?: MetricTone;
  icon?: MetricIcon;
};

/** @deprecated Use `StatStrip`; removed with the inline-tag cleanup (Task 2.23). */
export function MiniToken({ metric, value, raw = "", tone = "default", icon = "total" }: MiniTokenProps) {
  const displayValue = typeof value === "number" ? formatTokenCount(value) : value || 0;
  const rawValue = raw || (typeof value === "number" ? formatRawNumber(value) : "");
  return <Metric icon={icon} label={metric} raw={rawValue} value={displayValue} tone={tone} className="mini-token" />;
}

export type TokenBadgeProps = {
  label: string;
  value: number | string;
  raw?: string;
  /** An extra class the caller wants on the chip (`token-badge-strong`). */
  accent?: string;
  icon?: MetricIcon;
  format?: "count" | "duration" | "text";
};

/** @deprecated Use `Badge` plus a value; removed in Task 2.23. */
export function TokenBadge({ label, value, raw = "", accent = "", icon = "total", format = "count" }: TokenBadgeProps) {
  // The caller states what kind of number this is: `count` and `duration` are
  // formatted here, while `text` is already formatted by the caller because its
  // value is not a scalar (a cache-hit percentage, for example). Passing an
  // already-formatted string through the count formatter is what turned
  // "99.6%" into "0" on the trace header: Number("99.6%") is NaN.
  const isDuration = format === "duration";
  const isText = format === "text";
  // The formatters coerce with `Number(value || 0)` themselves, so converting
  // here changes no result - it only lets a `number | string` prop reach a
  // `number` parameter without a cast.
  const displayValue = isText ? value || "-" : isDuration ? formatDuration(Number(value)) : formatTokenCount(Number(value));
  const rawValue = raw || (isText ? "" : isDuration ? formatRawDuration(Number(value)) : formatRawNumber(Number(value)));
  return <Metric icon={icon} label={label} raw={rawValue} value={displayValue} className={cn("token-badge", accent)} />;
}

export type LatencyMetricProps = {
  label: string;
  value: React.ReactNode;
  icon?: MetricIcon;
  raw?: string;
  /** A second name for the unformatted value; `raw` wins when both are given. */
  title?: string;
};

export function LatencyMetric({ label, value, icon = "duration", raw = "", title = "" }: LatencyMetricProps) {
  return <Metric icon={icon} label={label} raw={raw || title} value={value} className="latency-metric gap-1.5 px-2" />;
}

export type DetailMetaPillProps = {
  label: React.ReactNode;
  value: React.ReactNode;
  mono?: boolean;
  title?: string;
};

export function DetailMetaPill({ label, value, mono = false, title = "" }: DetailMetaPillProps) {
  return (
    <span
      className={cn(
        "detail-meta-pill inline-flex min-h-[26px] min-w-0 max-w-full items-center gap-2 rounded-pill border border-border-subtle bg-secondary px-3 font-sans text-xs leading-none font-medium text-muted-foreground",
        mono && "mono",
      )}
      title={title || undefined}
    >
      <span className="detail-meta-label font-sans text-label tracking-[0.06em] uppercase text-faint">{label}</span>
      {/* A pill can hold a base URL with no spaces, so the value wraps rather
          than widening the detail column past the viewport. */}
      <strong className="font-sans text-sm tabular-nums wrap-anywhere whitespace-normal text-foreground">{value}</strong>
    </span>
  );
}

/*
 * The metric glyphs come from lucide-react rather than from the twelve ad-hoc
 * 16x16 paths that used to live here. Each one keeps the meaning its
 * predecessor was drawn to carry, so the icon still tells the reader which
 * number it belongs to:
 *
 *   duration -> Clock            total wall time
 *   ttft     -> Timer            time to first token
 *   pp       -> Zap              prefill (prompt processing) speed
 *   tg       -> Sparkles         generation speed
 *   rate     -> Gauge            generic throughput
 *   avg      -> ClockArrowUp     mean over the rows above
 *   input    -> ArrowLeftToLine  prompt tokens going in
 *   output   -> ArrowRightFromLine completion tokens coming out
 *   cached   -> Layers           the part served from cache
 *   total    -> Sigma            the sum
 *   percent  -> Percent          a ratio
 *   failed   -> CircleAlert      requests that did not complete
 *
 * `size` is 13px because that is the width the metric row was designed around;
 * the chip measurements in the smoke suite depend on it.
 */
const METRIC_ICONS: Partial<Record<MetricIcon, LucideIcon>> = {
  duration: Clock,
  ttft: Timer,
  pp: Zap,
  tg: Sparkles,
  rate: Gauge,
  avg: ClockArrowUp,
  input: ArrowLeftToLine,
  output: ArrowRightFromLine,
  cached: Layers,
  total: Sigma,
  percent: Percent,
  failed: CircleAlert,
};

function MetricIcon({ type = "total" }: { type?: MetricIcon }) {
  // `Partial` and the fallback are for the `.jsx` callers, which are not type
  // checked: an unknown glyph name renders the generic menu mark rather than
  // throwing inside a table row.
  const Icon = METRIC_ICONS[type] ?? Menu;
  return <Icon size={13} aria-hidden="true" />;
}
