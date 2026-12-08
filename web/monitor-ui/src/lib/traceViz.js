/*
 * The pure half of the two trace-evidence views: the latency waterfall and the
 * "which bytes left this machine" ledger.
 *
 * It lives in `src/lib` rather than beside the components because `tests-unit`
 * runs plain `node --test` over `src/lib` with no JSX transform (the same reason
 * `credentialMasks.js` is split the way it is). The components only render what
 * comes out of here.
 *
 * Two rules drive every function below, because the prelude evidence is only
 * worth having if the view never adds to it:
 *
 *  1. A number is either measured or absent. `phase_timings`/`transform` omit an
 *     unmeasured field instead of zero-filling it, and this module keeps that
 *     distinction (`null`) all the way to the wording. It never derives a phase
 *     from an event or interpolates one from the total.
 *  2. A masked original is never read by this module, let alone rendered. The
 *     transform ledger carries rule names and counts; the per-trace pairs are
 *     grouped by the stand-in, so grouping cannot smuggle the original in.
 */

const isObject = (value) => value !== null && typeof value === "object" && !Array.isArray(value);

/** A number that is a real measurement: present and not negative. */
function nonNegative(value) {
  if (value === null || value === undefined || value === "") {
    return null;
  }
  const number = Number(value);
  return Number.isFinite(number) && number >= 0 ? number : null;
}

/** A number that can be a denominator: a measurement strictly above zero. */
function positive(value) {
  const number = nonNegative(value);
  return number !== null && number > 0 ? number : null;
}

function groupDigits(value) {
  return String(Math.round(value)).replace(/\B(?=(\d{3})+(?!\d))/g, ",");
}

/**
 * Integer percentages of `total` for a list of milliseconds, rounded so the
 * spans that are drawn add up to the rounded covered share instead of each
 * rounding independently (largest remainder). A breakdown that does not cover
 * the whole window is not scaled up to 100%: the uncovered remainder stays
 * visible as the difference.
 */
export function sharesOfTotal(values, total) {
  const list = (Array.isArray(values) ? values : []).map((value) => nonNegative(value) ?? 0);
  if (!list.length) {
    return [];
  }
  const denominator = positive(total);
  if (denominator === null) {
    return list.map(() => 0);
  }

  const exact = list.map((value) => Math.min(100, (value / denominator) * 100));
  const covered = exact.reduce((sum, value) => sum + value, 0);
  const target = Math.max(0, Math.min(100, Math.round(covered)));
  const shares = exact.map((value) => Math.floor(value));
  let remainder = target - shares.reduce((sum, value) => sum + value, 0);
  const byFraction = exact
    .map((value, index) => ({ index, fraction: value - Math.floor(value) }))
    .sort((a, b) => b.fraction - a.fraction || a.index - b.index);

  for (const item of byFraction) {
    if (remainder <= 0) {
      break;
    }
    shares[item.index] += 1;
    remainder -= 1;
  }
  // Inconsistent evidence (a span wider than the window) must still read as a
  // percentage: take the extra points back from the least-covered spans.
  for (const item of [...byFraction].reverse()) {
    if (remainder >= 0) {
      break;
    }
    if (shares[item.index] > 0) {
      shares[item.index] -= 1;
      remainder += 1;
    }
  }
  return shares;
}

/**
 * A phase duration. Milliseconds up to a second, seconds above it: a 3 ms queue
 * wait and a 1.48 s stream are the same kind of fact and must be comparable at
 * a glance.
 */
export function formatPhaseMs(value) {
  const ms = nonNegative(value);
  if (ms === null) {
    return "—";
  }
  const rounded = Math.round(ms);
  if (rounded < 1000) {
    return `${rounded} ms`;
  }
  const seconds = rounded / 1000;
  const text = seconds >= 100 ? seconds.toFixed(0) : seconds >= 10 ? seconds.toFixed(1) : seconds.toFixed(2);
  // Drop the trailing zeros a fixed width introduced ("12.0" -> "12"), but never
  // touch an integer-only value: "100 s" must not become "1 s".
  return `${text.includes(".") ? text.replace(/\.?0+$/, "") : text} s`;
}

export function formatByteCount(value, unit = "B") {
  const bytes = nonNegative(value);
  if (bytes === null) {
    return "—";
  }
  return `${groupDigits(bytes)} ${unit}`;
}

/**
 * The byte delta between the client body and the wire body. Equal-length
 * stand-ins and an unchanged body are both `0`, and the wording distinguishes
 * neither: the ledger's own entries say why the bytes differ.
 */
export function formatByteDelta(client, wire, unit = "B") {
  const from = nonNegative(client);
  const to = nonNegative(wire);
  if (from === null || to === null) {
    return { delta: null, text: "" };
  }
  const delta = Math.round(to) - Math.round(from);
  if (delta === 0) {
    return { delta: 0, text: `0 ${unit}` };
  }
  return { delta, text: `${delta > 0 ? "+" : "-"}${groupDigits(Math.abs(delta))} ${unit}` };
}

/** A digest is evidence, not a payload: the short form is enough to compare. */
export function shortDigest(value, length = 12) {
  const text = typeof value === "string" ? value.trim() : "";
  if (!text) {
    return "";
  }
  return text.length <= length ? text : `${text.slice(0, length)}…`;
}

function parseTimestampMs(value) {
  if (typeof value === "number") {
    // Go marshals time.Time as RFC3339; a bare number is epoch milliseconds
    // only when it is large enough to be one. A small number is a relative
    // offset and has no absolute position on the request clock.
    return Number.isFinite(value) && value >= 1e11 ? value : null;
  }
  if (typeof value !== "string") {
    return null;
  }
  const text = value.trim();
  if (!text) {
    return null;
  }
  if (/^-?\d+(\.\d+)?$/.test(text)) {
    return parseTimestampMs(Number(text));
  }
  // Go writes nanoseconds; Date.parse only understands milliseconds reliably, so
  // trim the fraction to three digits before parsing.
  const parsed = Date.parse(text.replace(/(\.\d{3})\d+/, "$1"));
  return Number.isFinite(parsed) ? parsed : null;
}

/**
 * The latency breakdown drawn from `header.phase_timings`, or the two facts an
 * old cassette still has (`ttft_ms` and `duration_ms`).
 *
 * `state`:
 *  - `measured`: at least one phase from `phase_timings` is present.
 *  - `legacy`:   no `phase_timings`, but `ttft_ms` and `duration_ms` exist; the
 *                view draws exactly those two spans and says the breakdown was
 *                not recorded.
 *  - `empty`:    there is no usable timing evidence at all.
 *
 * Segment positions are kept in `startMs` for the evidence rows, but the bar
 * itself stacks measured spans: an unmeasured gap between two spans is never
 * squeezed away or given a colour of its own, it is reported as
 * `uncoveredMs` in words.
 */
export function buildWaterfallModel(header) {
  const meta = isObject(header) ? header : null;
  const totalMs = positive(meta?.duration_ms);
  const ttftMs = nonNegative(meta?.ttft_ms);
  const phase = isObject(meta?.phase_timings) ? meta.phase_timings : null;

  const queue = nonNegative(phase?.queue_ms);
  const route = nonNegative(phase?.route_ms);
  const upstream = nonNegative(phase?.upstream_ms);
  const measuredFirstByte = nonNegative(phase?.first_byte_ms);
  const stream = nonNegative(phase?.stream_ms);
  const firstByteMs = measuredFirstByte ?? (ttftMs !== null && ttftMs > 0 ? ttftMs : null);
  const hasMeasuredPhase = [queue, route, upstream, measuredFirstByte, stream].some((value) => value !== null);

  if (totalMs === null) {
    return emptyWaterfall(null, Boolean(phase));
  }

  if (!hasMeasuredPhase) {
    // Two measured facts survive an old cassette: time to first byte and total
    // duration. Everything between them is unrecorded; the split is stated, not
    // invented.
    if (ttftMs === null) {
      return emptyWaterfall(totalMs, Boolean(phase));
    }
    const wait = Math.min(ttftMs, totalMs);
    const segments = [];
    if (wait > 0) {
      segments.push({ id: "waitFirstByte", startMs: 0, durationMs: wait });
    }
    if (totalMs - wait > 0) {
      segments.push({ id: "afterFirstByte", startMs: wait, durationMs: totalMs - wait });
    }
    return finishWaterfall("legacy", segments, totalMs, firstByteMs ?? ttftMs, Boolean(phase));
  }

  const segments = [];
  let cursor = 0;
  const push = (id, duration) => {
    const value = nonNegative(duration) ?? 0;
    if (value <= 0) {
      return;
    }
    segments.push({ id, startMs: cursor, durationMs: value });
    cursor += value;
  };
  // Pipeline order. An omitted phase is "not measured", not "zero": it gets no
  // span, while a measured 0 would get a zero-width one that the bar drops.
  push("queue", queue);
  push("route", route);
  push("upstream", upstream);
  // The stream phase starts at the measured first byte; the total is what the
  // bar fills against, so the client-write / transform gap between the upstream
  // span and the first byte shows up as uncovered time rather than as a
  // fabricated span.
  if (stream !== null && stream > 0 && firstByteMs !== null) {
    push("stream", stream);
  }

  if (!segments.length) {
    return emptyWaterfall(totalMs, Boolean(phase));
  }
  return finishWaterfall("measured", segments, totalMs, firstByteMs, Boolean(phase));
}

function emptyWaterfall(totalMs, phaseRecorded) {
  return {
    state: "empty",
    totalMs,
    firstByteMs: null,
    segments: [],
    coveredMs: 0,
    uncoveredMs: totalMs ?? 0,
    phaseRecorded,
  };
}

function finishWaterfall(state, segments, totalMs, firstByteMs, phaseRecorded) {
  const shares = sharesOfTotal(
    segments.map((segment) => segment.durationMs),
    totalMs,
  );
  const withShares = segments.map((segment, index) => ({ ...segment, share: shares[index] ?? 0 }));
  const coveredMs = withShares.reduce((sum, segment) => sum + segment.durationMs, 0);
  return {
    state,
    totalMs,
    firstByteMs: firstByteMs ?? null,
    segments: withShares,
    coveredMs,
    uncoveredMs: Math.max(0, totalMs - coveredMs),
    phaseRecorded,
  };
}

/**
 * Milestone ticks from the recorded events.
 *
 * These are secondary: a tick says "an event was recorded at this time", not
 * "this phase started here". The anchor is the request time the prelude records
 * (`header.time`), which is also what the synthesized `request`/`response`
 * events are built from. Events whose timestamp falls outside the measured
 * window, or that carry no timestamp at all, are skipped rather than clamped -
 * clamping would invent a position, which is exactly what this view must not do.
 *
 * Events at the same millisecond are merged, and the result is capped so a
 * retry storm cannot turn the rail into a solid block.
 */
export function buildEventTicks(events, header, totalMs, limit = 60) {
  const list = Array.isArray(events) ? events : [];
  const total = positive(totalMs);
  const anchor = parseTimestampMs(header?.time);
  if (total === null || anchor === null) {
    return { ticks: [], hidden: 0 };
  }

  const byOffset = new Map();
  for (const event of list) {
    if (!isObject(event)) {
      continue;
    }
    const at = parseTimestampMs(event.time ?? event.at ?? event.timestamp);
    if (at === null) {
      continue;
    }
    const offsetMs = at - anchor;
    // Strictly inside the window: the synthetic request/response events sit on
    // the two bounds and are the window itself, not milestones in it.
    if (offsetMs <= 0 || offsetMs >= total) {
      continue;
    }
    const rounded = Math.round(offsetMs);
    const type = String(event.type || "event");
    const existing = byOffset.get(rounded);
    if (existing) {
      if (!existing.types.includes(type)) {
        existing.types.push(type);
      }
    } else {
      byOffset.set(rounded, { offsetMs: rounded, types: [type] });
    }
  }

  const sorted = [...byOffset.values()].sort((a, b) => a.offsetMs - b.offsetMs);
  const ticks = sorted.slice(0, limit).map((tick) => ({ ...tick, pct: (tick.offsetMs / total) * 100 }));
  return { ticks, hidden: Math.max(0, sorted.length - ticks.length) };
}

/**
 * The transform ledger: what the forwarding path changed on the way out.
 *
 * `state`:
 *  - `recorded`: at least one change is named.
 *  - `clean`:    the ledger exists and names no change, and the byte counts
 *                agree - the request went out as it came in. This is a fact the
 *                ledger measured, not a fallback for missing evidence.
 *  - `partial`:  the ledger exists, names no change, but the byte counts differ;
 *                something changed that the ledger did not name.
 *  - `unrecorded`: no ledger at all (a cassette from before it existed), so
 *                whether the request was rewritten is unknown and must be said
 *                to be unknown.
 *
 * Never includes a masked value: `mask.rules` carries names only by contract.
 */
export function buildTransformLedger(header) {
  const meta = isObject(header) ? header : null;
  const ledger = isObject(meta?.transform) ? meta.transform : null;
  if (!ledger) {
    return { state: "unrecorded", entries: [], bytes: null, digest: "" };
  }

  const alias = isObject(ledger.alias) ? ledger.alias : null;
  const protocol = isObject(ledger.protocol) ? ledger.protocol : null;
  const mask = isObject(ledger.mask) ? ledger.mask : null;
  const entries = [];

  if (alias && alias.from && alias.to && String(alias.from) !== String(alias.to)) {
    entries.push({ id: "alias", from: String(alias.from), to: String(alias.to) });
  }
  if (protocol && protocol.from && protocol.to && String(protocol.from) !== String(protocol.to)) {
    entries.push({ id: "protocol", from: String(protocol.from), to: String(protocol.to) });
  }
  const rules = Array.isArray(mask?.rules) ? mask.rules.filter((rule) => typeof rule === "string" && rule) : [];
  const maskCount = nonNegative(mask?.count) ?? 0;
  if (maskCount > 0 || rules.length > 0) {
    entries.push({ id: "mask", count: Math.max(maskCount, rules.length), rules });
  }
  if (ledger.stream_options_injected === true) {
    entries.push({ id: "streamOptions", field: "stream_options.include_usage" });
  }

  const client = nonNegative(ledger.client_bytes);
  const wire = nonNegative(ledger.wire_bytes);
  const bytes =
    client !== null && wire !== null
      ? { client, wire, delta: Math.round(wire) - Math.round(client) }
      : null;
  const digest = typeof ledger.wire_sha256 === "string" ? ledger.wire_sha256.trim() : "";

  let state = "recorded";
  if (!entries.length) {
    state = bytes !== null && bytes.delta === 0 ? "clean" : "partial";
  }
  return { state, entries, bytes, digest };
}

/**
 * The per-trace credential-mask pairs, grouped one row per distinct replacement.
 *
 * The audit rows carry the original value, and this function deliberately never
 * reads it: rows are grouped by rule + stand-in + length. A stand-in is rendered
 * deterministically from the value it replaces, so the same pair groups
 * together, and there is no code path that could print the original by mistake.
 */
export function buildMaskPairRows(payload) {
  // Accept the rows themselves, the `{ items }` list payload, and a query
  // result that wraps either one; the page should not have to know which shape
  // its fetch hook produced.
  const source = isObject(payload) && "data" in payload ? payload.data : payload;
  const items = Array.isArray(source) ? source : Array.isArray(source?.items) ? source.items : [];
  const groups = new Map();
  for (const mask of items) {
    if (!isObject(mask)) {
      continue;
    }
    const rule = typeof mask?.rule === "string" ? mask.rule : "";
    const standIn = typeof mask?.stand_in === "string" ? mask.stand_in : "";
    if (!rule && !standIn) {
      continue;
    }
    const length = nonNegative(mask?.value_length) ?? standIn.length;
    const key = `${rule}\u0000${standIn}\u0000${length}`;
    let group = groups.get(key);
    if (!group) {
      group = {
        key,
        rule,
        standIn,
        length,
        confidence: typeof mask?.confidence === "string" ? mask.confidence : "",
        offsets: [],
      };
      groups.set(key, group);
    }
    const start = nonNegative(mask?.start);
    const end = nonNegative(mask?.end);
    if (start !== null && end !== null) {
      group.offsets.push({ start, end });
    }
  }
  return [...groups.values()].sort((a, b) => {
    const left = a.offsets[0]?.start ?? Number.MAX_SAFE_INTEGER;
    const right = b.offsets[0]?.start ?? Number.MAX_SAFE_INTEGER;
    return left - right;
  });
}
