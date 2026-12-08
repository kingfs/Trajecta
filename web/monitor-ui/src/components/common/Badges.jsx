import React from "react";
import {
  ArrowLeftToLine,
  ArrowRightFromLine,
  CircleAlert,
  Clock,
  ClockArrowUp,
  Download,
  Eye,
  Gauge,
  House,
  Layers,
  Layers3,
  Menu,
  Pencil,
  Percent,
  PlugZap,
  Plus,
  Radar,
  ScanSearch,
  Sigma,
  Sparkles,
  Timer,
  Trash2,
  Zap,
} from "lucide-react";
import { Badge } from "../ui/badge";
import { cn } from "../../lib/utils";
import { formatDuration, formatRawDuration, formatRawNumber, formatTokenCount } from "../../lib/monitor";

/*
 * The chip vocabulary, written as utilities so it is the same box everywhere.
 *
 * A chip is one line of muted surface with a hairline: an icon plus a number, a
 * label plus a value, or a single word. Nothing here is allowed to wrap, because
 * a metric that breaks across two lines stops being scannable as a column.
 */
const CHIP =
  "inline-flex min-w-0 items-center gap-1.5 rounded-pill border border-border-subtle bg-secondary font-sans text-xs leading-none font-medium text-muted-foreground whitespace-nowrap";
const CHIP_SIZE = "min-h-[26px] px-3";

// The icon tint is what separates an input count from an output count at a
// glance, so the tone paints the glyph and never the number.
const ICON_TONE = {
  accent: "text-brand",
  green: "text-success",
  gold: "text-warning",
  danger: "text-danger",
  default: "text-faint",
};

// The tag tones are the semantic tokens: a tag states a fact about a row, and
// the fact is a verdict or a category, never a raw hue. `gold`/`green`/`blue`
// are the historical spellings the pages pass; they map onto the kit's tone
// names so the two vocabularies cannot drift.
const TAG_TONES = {
  default: "default",
  accent: "accent",
  green: "success",
  gold: "warning",
  danger: "danger",
  blue: "info",
};

export function InlineTag({ children, tone = "default", title, className = "" }) {
  return (
    <Badge tone={TAG_TONES[tone] || "default"} title={title} className={cn("min-h-5 px-2 tracking-[0.02em]", className)}>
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
export function Metric({ icon = "total", label = "", value, raw = "", tone = "default", className = "" }) {
  const tooltip = [label, raw].filter((part) => part !== "" && part !== undefined && part !== null).join(" · ");
  return (
    <span className={cn(CHIP, CHIP_SIZE, className)} title={tooltip}>
      <span className={cn("inline-grid flex-none place-items-center", ICON_TONE[tone])} aria-hidden="true">
        <MetricIcon type={icon} />
      </span>
      <strong className="text-sm text-foreground tabular-nums">{value}</strong>
    </span>
  );
}

export function MiniToken({ metric, value, raw = "", tone = "default", icon = "total" }) {
  const displayValue = typeof value === "number" ? formatTokenCount(value) : value || 0;
  const rawValue = raw || (typeof value === "number" ? formatRawNumber(value) : "");
  // A mini token sits inside a table cell rather than in a toolbar, so it gives
  // up the pill radius and the full-height padding for a tighter rectangle.
  return <Metric icon={icon} label={metric} raw={rawValue} value={displayValue} tone={tone} className="min-h-6 gap-1.5 rounded-md px-2" />;
}

// The one token badge that has to stand out: the total, which is the number the
// reader came for, takes the brand tint. Every other token badge is a plain chip.
const TOKEN_ACCENTS = {
  "token-badge-strong": "border-brand-border bg-brand-soft",
};

export function TokenBadge({ label, value, raw = "", accent = "", icon = "total", format = "count" }) {
  // The caller states what kind of number this is: `count` and `duration` are
  // formatted here, while `text` is already formatted by the caller because its
  // value is not a scalar (a cache-hit percentage, for example). Passing an
  // already-formatted string through the count formatter is what turned
  // "99.6%" into "0" on the trace header: Number("99.6%") is NaN.
  const isDuration = format === "duration";
  const isText = format === "text";
  const displayValue = isText ? value || "-" : isDuration ? formatDuration(value) : formatTokenCount(value);
  const rawValue = raw || (isText ? "" : isDuration ? formatRawDuration(value) : formatRawNumber(value));
  return <Metric icon={icon} label={label} raw={rawValue} value={displayValue} className={TOKEN_ACCENTS[accent] || ""} />;
}

export function LatencyMetric({ label, value, icon = "duration", raw = "", title = "" }) {
  return <Metric icon={icon} label={label} raw={raw || title} value={value} className="text-foreground" />;
}

export function DetailMetaPill({ label, value, mono = false, title = "" }) {
  return (
    <span className={cn(CHIP, CHIP_SIZE, "max-w-full")} title={title || undefined}>
      <span className="text-label tracking-[0.06em] text-faint uppercase">{label}</span>
      <strong className={cn("truncate text-sm text-foreground tabular-nums", mono && "font-mono")}>{value}</strong>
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
const METRIC_ICONS = {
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

function MetricIcon({ type = "total" }) {
  const Icon = METRIC_ICONS[type] || Menu;
  return <Icon size={13} aria-hidden="true" />;
}

// The icon wrappers below exist so a caller can drop a glyph into a button
// without repeating the box. `[&_svg]` keeps the drawn size at 18px whatever
// `size` the caller asks for, which is what the toolbars were measured against.
function IconFrame({ children }) {
  return <span className="inline-grid size-[18px] place-items-center [&_svg]:size-[18px]">{children}</span>;
}

export function PlusIcon({ size = 16 } = {}) {
  return (
    <IconFrame>
      <Plus size={size} aria-hidden="true" />
    </IconFrame>
  );
}

export function EditIcon({ size = 16 } = {}) {
  return (
    <IconFrame>
      <Pencil size={size} aria-hidden="true" />
    </IconFrame>
  );
}

export function DeleteIcon({ size = 16 } = {}) {
  return (
    <IconFrame>
      <Trash2 size={size} aria-hidden="true" />
    </IconFrame>
  );
}

export function ProbeIcon({ size = 16 } = {}) {
  return (
    <IconFrame>
      <Radar size={size} aria-hidden="true" />
    </IconFrame>
  );
}

// The per-model connectivity test. Distinct from ProbeIcon on purpose: a probe
// discovers the channel's models and capabilities, while this sends one minimal
// request to one model's endpoints.
export function TestIcon({ size = 16 } = {}) {
  return (
    <IconFrame>
      <PlugZap size={size} aria-hidden="true" />
    </IconFrame>
  );
}

// Interface auto-detection: the scanner reads the model's protocol surfaces,
// unlike ProbeIcon which reads the channel's model list and capabilities.
export function DetectIcon({ size = 16 } = {}) {
  return (
    <IconFrame>
      <ScanSearch size={size} aria-hidden="true" />
    </IconFrame>
  );
}

export function ViewIcon({ size = 16 } = {}) {
  return (
    <IconFrame>
      <Eye size={size} aria-hidden="true" />
    </IconFrame>
  );
}

export function DownloadIcon({ size = 16 } = {}) {
  return (
    <IconFrame>
      <Download size={size} aria-hidden="true" />
    </IconFrame>
  );
}

export function HomeIcon({ size = 16 } = {}) {
  return (
    <IconFrame>
      <House size={size} aria-hidden="true" />
    </IconFrame>
  );
}

export function StackIcon({ size = 16 } = {}) {
  return (
    <IconFrame>
      <Layers3 size={size} aria-hidden="true" />
    </IconFrame>
  );
}
