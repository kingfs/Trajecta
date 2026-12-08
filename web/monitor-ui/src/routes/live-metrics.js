/*
 * The arithmetic behind the live page.
 *
 * The page shows shapes rather than only numbers - the latency histogram, the
 * p50/p95 strip, the per-row duration glyph - and all of it is derived from the
 * same recorded list rows the stream already renders. Keeping the derivations
 * here (instead of inline in the `.jsx`) is what lets `node --test` pin them: the
 * page itself is not type-checked, and an invented number on a page that says
 * "live" is worse than a missing one.
 */

/*
 * A nearest-rank percentile over the non-negative samples, in the units the
 * callers pass (milliseconds here). The list handlers cap a page at 100 rows, so
 * the sample is the page, not the window - callers label it that way.
 */
export function percentile(values, ratio) {
  const clean = (values || []).map(Number).filter((value) => Number.isFinite(value) && value >= 0).sort((a, b) => a - b);
  if (clean.length === 0) {
    return 0;
  }
  const clamped = Math.min(Math.max(Number(ratio) || 0, 0), 1);
  const index = Math.ceil(clamped * clean.length) - 1;
  return clean[Math.min(Math.max(index, 0), clean.length - 1)];
}

/** The p50/p95 pair the latency panel prints, plus the sample size it is over. */
export function durationStats(items) {
  const durations = (items || []).map((item) => Number(item?.duration_ms));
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
export function histogram(values, edges) {
  const counts = new Array((edges?.length || 0) + 1).fill(0);
  for (const value of values || []) {
    const number = Number(value);
    if (!Number.isFinite(number) || number < 0) {
      continue;
    }
    const edgeIndex = (edges || []).findIndex((edge) => number < edge);
    counts[edgeIndex === -1 ? counts.length - 1 : edgeIndex] += 1;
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
export function requestShape(item) {
  const duration = Number(item?.duration_ms);
  if (!Number.isFinite(duration) || duration < 0) {
    return [];
  }
  const firstByte = Number(item?.ttft_ms);
  const wait = Number.isFinite(firstByte) && firstByte >= 0 ? Math.min(firstByte, duration) : duration;
  return [wait, duration - wait];
}

export function isFailedRow(item) {
  const status = Number(item?.status_code);
  return item?.error ? true : Number.isFinite(status) && (status < 200 || status >= 300);
}

/** Proxy-wide in-flight requests: every channel's snapshot carries its own count. */
export function sumInflight(channels) {
  return (channels || []).reduce((total, channel) => {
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
export function rowsSince(items, isoInstant) {
  const boundary = Date.parse(isoInstant || "");
  if (!Number.isFinite(boundary)) {
    return items || [];
  }
  return (items || []).filter((item) => {
    const recorded = Date.parse(item?.recorded_at || "");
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
export function eventCategoryTone(category) {
  const id = String(category || "").toLowerCase();
  if (DANGER_CATEGORIES.has(id)) {
    return "danger";
  }
  if (WARNING_CATEGORIES.has(id)) {
    return "warning";
  }
  return "default";
}
