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
import { formatDuration, formatRawDuration, formatRawNumber, formatTokenCount } from "../../lib/monitor";

const INLINE_TAG_TONES = {
  default: "border-border-subtle bg-muted/50 text-muted-foreground",
  accent: "border-indigo-500/40 bg-indigo-500/10 text-indigo-700 dark:text-indigo-300",
  blue: "border-sky-500/40 bg-sky-500/10 text-sky-700 dark:text-sky-300",
  sky: "border-sky-500/40 bg-sky-500/10 text-sky-700 dark:text-sky-300",
  green: "border-emerald-500/40 bg-emerald-500/10 text-emerald-700 dark:text-emerald-300",
  gold: "border-amber-500/45 bg-amber-500/10 text-amber-700 dark:text-amber-300",
  danger: "border-rose-500/45 bg-rose-500/10 text-rose-700 dark:text-rose-300",
  violet: "border-violet-500/40 bg-violet-500/10 text-violet-700 dark:text-violet-300",
};

export function InlineTag({ children, tone = "default", title, className = "" }) {
  return (
    <span className={`inline-tag inline-tag-${tone} font-mono ${INLINE_TAG_TONES[tone] || INLINE_TAG_TONES.default}${className ? ` ${className}` : ""}`} title={title}>
      {children}
    </span>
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
    <span className={`metric metric-${tone} ${className}`.trim()} title={tooltip}>
      <span className="metric-icon-wrap">
        <MetricIcon type={icon} />
      </span>
      <strong className="font-mono">{value}</strong>
    </span>
  );
}

export function MiniToken({ metric, value, raw = "", tone = "default", icon = "total" }) {
  const displayValue = typeof value === "number" ? formatTokenCount(value) : value || 0;
  const rawValue = raw || (typeof value === "number" ? formatRawNumber(value) : "");
  return <Metric icon={icon} label={metric} raw={rawValue} value={displayValue} tone={tone} className="mini-token" />;
}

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
  return <Metric icon={icon} label={label} raw={rawValue} value={displayValue} className={`token-badge ${accent}`} />;
}

export function LatencyMetric({ label, value, icon = "duration", raw = "", title = "" }) {
  return <Metric icon={icon} label={label} raw={raw || title} value={value} className="latency-metric" />;
}

export function DetailMetaPill({ label, value, mono = false, title = "" }) {
  return (
    <span
      className={`detail-meta-pill inline-flex items-baseline gap-1.5 border-l border-border-subtle py-0.5 pl-2.5 pr-1 font-mono text-[11px] leading-5 first:border-l-0 first:pl-0 ${mono ? "mono" : ""}`.trim()}
      title={title || undefined}
    >
      <span className="detail-meta-label text-[10px] font-medium uppercase tracking-wider text-muted-foreground">{label}</span>
      <strong className="font-mono font-semibold text-foreground">{value}</strong>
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

function IconFrame({ children }) {
  return <span className="icon-frame">{children}</span>;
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
