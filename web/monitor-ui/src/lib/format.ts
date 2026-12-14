/*
 * The console's single formatting vocabulary.
 *
 * Older formatters still live in `lib/monitor.ts` (legacy call sites) and in
 * `routes/system/format.tsx`, which is the system page's fixed-decimal display
 * layer (it deliberately renders two decimals and space-separated percents, so
 * it is not interchangeable with this module). New code formats through this
 * file only; the legacy call sites move here as their pages are touched.
 * Empty-value semantics are explicit per call: a missing value renders the
 * caller's fallback, never a silent `0`.
 */

const DASH = "—";

function missing(value: unknown): boolean {
  return value === null || value === undefined || (typeof value === "number" && Number.isNaN(value));
}

/** Counts with grouped thousands: 1234 -> "1,234". */
export function formatNumber(value: number | null | undefined, fallback = DASH): string {
  if (missing(value)) return fallback;
  return new Intl.NumberFormat("en-US").format(value as number);
}

/** A ratio in [0,1] as a percentage: 0.996 -> "99.6%". */
export function formatPercent(value: number | null | undefined, digits = 1, fallback = DASH): string {
  if (missing(value)) return fallback;
  return `${(Number(value) * 100).toFixed(digits)}%`;
}

/** Milliseconds as a compact duration: 950 -> "950ms", 1234 -> "1.23s". */
export function formatDuration(value: number | null | undefined, fallback = DASH): string {
  if (missing(value)) return fallback;
  const ms = Number(value);
  if (Math.abs(ms) < 1000) return `${Math.round(ms)}ms`;
  const seconds = ms / 1000;
  if (Math.abs(seconds) < 60) return `${seconds.toFixed(seconds < 10 ? 2 : 1)}s`;
  const minutes = Math.floor(seconds / 60);
  return `${minutes}m ${Math.round(seconds % 60)}s`;
}

/** Bytes as a binary-scaled size: 1536 -> "1.5 KiB". */
export function formatBytes(value: number | null | undefined, fallback = DASH): string {
  if (missing(value)) return fallback;
  const bytes = Number(value);
  const units = ["B", "KiB", "MiB", "GiB", "TiB"];
  let scaled = Math.abs(bytes);
  let index = 0;
  while (scaled >= 1024 && index < units.length - 1) {
    scaled /= 1024;
    index++;
  }
  const sign = bytes < 0 ? "-" : "";
  const digits = index === 0 ? 0 : scaled < 10 ? 1 : 0;
  return `${sign}${scaled.toFixed(digits)} ${units[index]}`;
}

/** Token counts in the compact form the lists use: 12345 -> "12.3K". */
export function formatTokens(value: number | null | undefined, fallback = DASH): string {
  if (missing(value)) return fallback;
  const count = Number(value);
  if (Math.abs(count) < 1000) return String(Math.round(count));
  if (Math.abs(count) < 1_000_000) return `${(count / 1000).toFixed(1)}K`;
  return `${(count / 1_000_000).toFixed(1)}M`;
}

/** An ISO timestamp as a local date-time; invalid input renders the fallback. */
export function formatDateTime(value: string | number | Date | null | undefined, fallback = DASH): string {
  if (value === null || value === undefined || value === "") return fallback;
  const date = value instanceof Date ? value : new Date(value);
  if (Number.isNaN(date.getTime())) return fallback;
  return date.toLocaleString();
}

/** "3 minutes ago" style, from a timestamp and an explicit clock for tests. */
export function formatRelative(value: string | number | Date | null | undefined, now: Date = new Date(), fallback = DASH): string {
  if (value === null || value === undefined || value === "") return fallback;
  const date = value instanceof Date ? value : new Date(value);
  if (Number.isNaN(date.getTime())) return fallback;
  const deltaSeconds = Math.round((now.getTime() - date.getTime()) / 1000);
  if (Math.abs(deltaSeconds) < 60) return "just now";
  const unit = (limit: number, divisor: number, name: Intl.RelativeTimeFormatUnit): boolean => {
    if (Math.abs(deltaSeconds) < limit) {
      return formatWithUnit(Math.round(deltaSeconds / divisor), name);
    }
    return false;
  };
  const formatWithUnit = (amount: number, name: Intl.RelativeTimeFormatUnit): boolean => {
    formatted = new Intl.RelativeTimeFormat("en").format(-amount, name);
    return true;
  };
  let formatted = "";
  if (unit(3600, 60, "minute")) return formatted;
  if (unit(86_400, 3600, "hour")) return formatted;
  if (unit(2_592_000, 86_400, "day")) return formatted;
  if (unit(31_536_000, 2_592_000, "month")) return formatted;
  return new Intl.RelativeTimeFormat("en").format(-Math.round(deltaSeconds / 31_536_000), "year");
}

/** Money from a minor-unit integer (cents): 1234 -> "$12.34". */
export function formatCurrency(value: number | null | undefined, currency = "USD", fallback = DASH): string {
  if (missing(value)) return fallback;
  return new Intl.NumberFormat("en-US", { style: "currency", currency }).format(Number(value) / 100);
}
