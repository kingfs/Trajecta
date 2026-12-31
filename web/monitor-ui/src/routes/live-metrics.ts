/*
 * The arithmetic behind the live page.
 *
 * The page shows shapes rather than only numbers - the latency histogram, the
 * p50/p95 strip, the per-row duration glyph - and all of it is derived from the
 * same recorded list rows the stream already renders. Keeping the derivations
 * here (instead of inline in the page) is what lets `node --test` pin them: a
 * wrong percentile or an invented glyph on a page that says "live" is worse
 * than a missing one.
 */

/** The recorded fields the page reads. Everything else on a row is irrelevant here. */
type TimingRow = {
  duration_ms?: unknown;
  ttft_ms?: unknown;
  status_code?: unknown;
  error?: unknown;
  recorded_at?: unknown;
};

type ChannelRow = { inflight?: unknown };

/*
 * A nearest-rank percentile over the non-negative samples, in the units the
 * callers pass (milliseconds here). The live page asks for the latest 20 rows,
 * so the sample is that page, not the window - callers label it that way.
 */
export function percentile(values: readonly unknown[] | null | undefined, ratio: number): number {
  const clean = (values ?? [])
    .map((value) => Number(value))
    .filter((value) => Number.isFinite(value) && value >= 0)
    .sort((a, b) => a - b);
  if (clean.length === 0) {
    return 0;
  }
  const clamped = Math.min(Math.max(Number(ratio) || 0, 0), 1);
  const index = Math.ceil(clamped * clean.length) - 1;
  return clean[Math.min(Math.max(index, 0), clean.length - 1)] ?? 0;
}

/** The p50/p95 pair the latency panel prints, plus the sample size it is over. */
export function durationStats(items: readonly TimingRow[] | null | undefined) {
  const durations = (items ?? []).map((item) => Number(item?.duration_ms));
  return {
    p50: percentile(durations, 0.5),
    p95: percentile(durations, 0.95),
    count: durations.filter((value) => Number.isFinite(value)).length,
  };
}

/*
 * Counts per bucket for a histogram: `edges` are the bucket boundaries in
 * milliseconds, ascending, and everything at or above the last edge falls in the
 * final bucket. The labels are the caller's, because they carry the unit.
 */
export function histogram(values: readonly unknown[] | null | undefined, edges: readonly number[] | null | undefined): number[] {
  const boundaries = edges ?? [];
  const counts: number[] = new Array(boundaries.length + 1).fill(0);
  for (const value of values ?? []) {
    const number = Number(value);
    if (!Number.isFinite(number) || number < 0) {
      continue;
    }
    const edgeIndex = boundaries.findIndex((edge) => number < edge);
    const slot = edgeIndex === -1 ? counts.length - 1 : edgeIndex;
    counts[slot] = (counts[slot] ?? 0) + 1;
  }
  return counts;
}

/*
 * One request's duration glyph: [time to first byte, generation time]. A stream
 * spends its first byte early and then streams, which is a visibly different
 * shape from a non-streamed request whose only byte is the last one; the number
 * beside it cannot show that difference, and an exporter of per-chunk timings
 * does not exist in the cassette. So the two recorded numbers are what the glyph
 * draws, and the cell's title says which is which.
 */
export function requestShape(item: TimingRow | null | undefined): number[] {
  const duration = Number(item?.duration_ms);
  if (!Number.isFinite(duration) || duration < 0) {
    return [];
  }
  const firstByte = Number(item?.ttft_ms);
  const wait = Number.isFinite(firstByte) && firstByte >= 0 ? Math.min(firstByte, duration) : duration;
  return [wait, duration - wait];
}

export function isFailedRow(item: TimingRow | null | undefined): boolean {
  const status = Number(item?.status_code);
  return Boolean(item?.error) || (Number.isFinite(status) && (status < 200 || status >= 300));
}

/** Proxy-wide in-flight requests: every channel's snapshot carries its own count. */
export function sumInflight(channels: readonly ChannelRow[] | null | undefined): number {
  return (channels ?? []).reduce((total, channel) => {
    const count = Number(channel?.inflight);
    return total + (Number.isFinite(count) && count > 0 ? count : 0);
  }, 0);
}

/*
 * `清空` drops what is currently on screen instead of muting the view: the rows
 * that arrived after the click are the ones worth watching, and the ones before
 * are already read. Recording the instant rather than the row ids keeps the
 * filter valid as the list refetches underneath it.
 */
export function rowsSince<T extends { recorded_at?: unknown }>(
  items: readonly T[] | null | undefined,
  isoInstant: string | null | undefined,
): T[] {
  const boundary = Date.parse(String(isoInstant ?? ""));
  if (!Number.isFinite(boundary)) {
    return items ? [...items] : [];
  }
  return (items ?? []).filter((item) => {
    const recorded = Date.parse(String(item?.recorded_at ?? ""));
    return Number.isFinite(recorded) ? recorded > boundary : true;
  });
}

const DANGER_CATEGORIES = new Set([
  "credential_leak",
  "pii_leak",
  "secret_leak",
  "dangerous_command",
  "tool_result_error",
  "model_refusal",
  "parse_failure",
]);

const WARNING_CATEGORIES = new Set(["rate_breach", "routing_failure"]);

/*
 * Event categories map onto status tones only where the category names a status:
 * a credential leak is a danger, a rate breach is a warning. The count beside the
 * label is what carries the number, so the colour is never the only signal.
 */
export type EventTone = "danger" | "warning" | "default";

export function eventCategoryTone(category: unknown): EventTone {
  const id = String(category ?? "").toLowerCase();
  if (DANGER_CATEGORIES.has(id)) {
    return "danger";
  }
  if (WARNING_CATEGORIES.has(id)) {
    return "warning";
  }
  return "default";
}
