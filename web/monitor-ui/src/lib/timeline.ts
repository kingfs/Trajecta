import type { JSONPayload } from "./api";
/*
 * The geometry behind the 轨迹 timeline.
 *
 * Three lanes - input, model, tools - and four duration modes, the same model
 * the DSH trajectory uses:
 *
 *   | 时长 | 实际时间 | mode     | x axis                  | span width |
 *   |------|----------|----------|-------------------------|------------|
 *   | off  | off      | sequence | operation index         | equal      |
 *   | off  | on       | time     | real timestamps         | a dot      |
 *   | on   | off      | duration | real timestamps, no idle| real       |
 *   | on   | on       | actual   | real timestamps         | real       |
 *
 * The proxy only knows per-exchange facts, so one step contributes three
 * spans: a zero-width marker when the request started (输入), the upstream
 * exchange (模型, with the first-byte boundary inside it), and the gap until
 * the next request (工具, which is where the client ran the tools).
 *
 * Everything here is pure: the component owns pointer state, this module owns
 * the numbers, and `tests-unit/timeline.test.js` checks the numbers.
 */

/** Lane order is also the intra-step paint order. */
export const TIMELINE_LANES = ["input", "model", "tools"];

/** The smallest span the layout will produce, as a fraction of the axis. */
const MIN_SPAN = 0.002;

/** The narrowest viewport zooming may reach, as a fraction of the domain. */
export const MIN_VIEWPORT = 0.02;

/** Mode from the two switches (see the table above). */
export function timelineMode({ actualDuration = false, actualTime = false } = {}) {
  if (actualDuration && actualTime) return "actual";
  if (actualDuration) return "duration";
  if (actualTime) return "time";
  return "sequence";
}

/** Whether a mode positions spans on a real clock. */
export function modeUsesTime(mode: JSONPayload) {
  return mode !== "sequence";
}

/** Whether a mode compresses the idle gaps between exchanges. */
export function modeRemovesIdle(mode: JSONPayload) {
  return mode === "sequence" || mode === "duration";
}

/**
 * Flatten the window into timeline spans.
 *
 * A step with no measurable gap contributes no tool span, and a step whose
 * start is unparseable contributes nothing at all: a fabricated timestamp
 * would put a span somewhere it never happened.
 */
export function buildTimelineSpans(turns: JSONPayload) {
  const spans: JSONPayload[] = [];
  const turnsOut: JSONPayload[] = [];
  for (const turn of turns || []) {
    const steps = Array.isArray(turn?.steps) ? turn.steps : [];
    let turnStart = null;
    for (const step of steps) {
      const start = Date.parse(step?.started_at);
      if (!Number.isFinite(start)) continue;
      const duration = Number(step?.timing?.model_ms ?? 0);
      const end = Math.max(start, Number.isFinite(Date.parse(step?.ended_at)) ? Date.parse(step.ended_at) : start + duration);
      const ttft = Number(step?.timing?.ttft_ms);
      const wait = Number(step?.timing?.tool_wait_ms);
      const base = {
        turnKey: turn.key || turn.index,
        traceID: step.trace_id,
        model: step.model,
        failed: Number(step.status || 0) >= 400,
        estimated: Array.isArray(step.estimated) ? step.estimated : [],
        step,
      };
      spans.push({
        ...base,
        key: `${step.trace_id}:input`,
        lane: "input",
        start,
        end: start,
      });
      spans.push({
        ...base,
        key: `${step.trace_id}:model`,
        lane: "model",
        start,
        end,
        // The first-byte boundary is a fraction of the model span, drawn inside
        // it; it is not a position on the axis.
        ttft: Number.isFinite(ttft) && ttft > 0 && duration > 0 ? Math.min(1, ttft / duration) : null,
        ttftMs: Number.isFinite(ttft) && ttft > 0 ? ttft : null,
      });
      if (Number.isFinite(wait) && wait > 0) {
        spans.push({
          ...base,
          key: `${step.trace_id}:tools`,
          lane: "tools",
          start: end,
          end: end + wait,
        });
      }
      if (turnStart === null) turnStart = start;
    }
    if (turnStart !== null) {
      turnsOut.push({ key: turn.key || turn.index, index: turn.index, label: turn.trigger?.text || "", start: turnStart });
    }
  }
  return { spans, turns: turnsOut };
}

/**
 * One measured step on the context curve.
 *
 * `context` is the step's prompt size (`usage.context`) and `cumulative` is the
 * turn's measured prompt sizes added up to and including this step. The two
 * are the same numbers `StepsStatsTable` shows under its latest and cumulative
 * context mode whenever a turn's last positive-context step has a parseable
 * `started_at`: that step's point carries the table's `latestContext` as its
 * `context` and the table's `context` sum as its `cumulative`; adding the
 * turns' cumulative values gives the table's window total.
 *
 * A step with a positive context but an unparseable `started_at` still counts
 * toward the turn's cumulative sum (the table counts it too) but gets no point
 * of its own. If that step is the turn's last or only measured step, the
 * turn's last drawn point can therefore be below the table's value, or the
 * turn can have no point at all.
 */
export type TimelineContextPoint = {
  traceID: string;
  turnKey: string | number;
  /** Epoch ms of the step start, the same anchor as its input span. */
  start: number;
  /** The step's own prompt size. */
  context: number;
  /** The turn's prompt sizes summed up to and including this step. */
  cumulative: number;
};

/** The two context readings, mirroring the statistics table's two modes. */
export type TimelineContextMode = "latest" | "cumulative";

/** A context point placed on the zoomed timeline axis (a fraction, not a %). */
export type TimelineContextSample = TimelineContextPoint & {
  /** Screen fraction of the cursor; may fall outside 0..1 when panned. */
  x: number;
  /** The value drawn in the selected mode. */
  value: number;
};

/** A context sample plus its 0..100 SVG coordinates. */
export type TimelineContextShape = TimelineContextSample & {
  xPercent: number;
  yPercent: number;
};

/**
 * One point per step that measured a positive `usage.context`.
 *
 * Steps without a measurement are skipped: the table treats a missing prompt
 * size as absent (it carries the last measured value for the turn's latest
 * column and adds nothing to the cumulative sum), so plotting a zero would
 * invent a crash the recorded numbers do not support. A step whose start
 * cannot be parsed still contributes to the turn's cumulative sum - the table
 * counts its context - but cannot be placed on the axis, so it only affects
 * the later points' cumulative value.
 *
 * `cumulative` restarts at each turn. When the turn's last positive-context
 * step has a parseable start, the last point's `context` is
 * `turnAggregate(turn).latestContext` and its `cumulative` is
 * `turnAggregate(turn).context`; if that final measured step's start is
 * unparseable, its context is only rolled into the points after it (if any),
 * so the last drawn point may be below the turn's table value, and a turn
 * whose only measured step has an unparseable start has no point.
 */
export function buildContextPoints(turns: JSONPayload): TimelineContextPoint[] {
  const points: TimelineContextPoint[] = [];
  for (const turn of turns || []) {
    const steps = Array.isArray(turn?.steps) ? turn.steps : [];
    let cumulative = 0;
    for (const step of steps) {
      const context = Number(step?.usage?.context);
      if (!Number.isFinite(context) || context <= 0) continue;
      cumulative += context;
      const start = Date.parse(step?.started_at);
      if (!Number.isFinite(start)) continue;
      points.push({
        traceID: step.trace_id,
        turnKey: turn?.key || turn?.index,
        start,
        context,
        cumulative,
      });
    }
  }
  return points;
}

/**
 * Place the context points on the same axis the timeline spans were laid out
 * on.
 *
 * Each point sits at its step's input marker (`domainLeft` of the `input`
 * span), so the curve moves with every duration mode, zoom and pan without a
 * second x model. `x` stays unclamped so a pan can hold the last value across
 * the viewport; the SVG clips the path.
 */
export function layoutContextCurve(
  points: TimelineContextPoint[],
  layoutSpans: JSONPayload[],
  { mode = "latest", viewport = { start: 0, end: 1 } }: JSONPayload = {},
) {
  const width = Math.max(0, viewport.end - viewport.start) || 1;
  const anchors = new Map();
  for (const span of layoutSpans || []) {
    if (span?.lane !== "input" || anchors.has(span.traceID)) continue;
    anchors.set(span.traceID, Number(span.domainLeft));
  }
  const samples: TimelineContextSample[] = [];
  for (const point of points || []) {
    const domainX = anchors.get(point.traceID);
    if (!Number.isFinite(domainX)) continue;
    samples.push({
      ...point,
      x: (domainX - viewport.start) / width,
      value: mode === "cumulative" ? point.cumulative : point.context,
    });
  }
  samples.sort((left, right) => left.x - right.x);
  const max = samples.reduce((peak, sample) => Math.max(peak, sample.value), 0);
  return { samples, max };
}

/**
 * The step-after path through the samples, in a 0..100 box.
 *
 * Context is a per-step reading, so the line holds a value until the next step
 * starts rather than interpolating between them; the first point starts the
 * line and a sentinel extends the last value to 200% so panning past the final
 * step still draws it. `top` is the headroom (in percent of the height) above
 * the peak, so the highest point and its dot are not clipped. The area fill
 * shares the same path down to the baseline.
 */
export function contextCurveGeometry(samples: TimelineContextSample[], maxValue: JSONPayload, { top = 8 } = {}) {
  if (!Array.isArray(samples) || !samples.length || !(Number(maxValue) > 0)) {
    return { line: "", area: "", points: [] as TimelineContextShape[] };
  }
  const peak = Number(maxValue);
  const round = (value: JSONPayload) => Number(Number(value).toFixed(3));
  const points: TimelineContextShape[] = samples.map((sample) => {
    const ratio = Math.max(0, Math.min(1, Number(sample.value) / peak));
    return {
      ...sample,
      xPercent: round(sample.x * 100),
      yPercent: round(top + (1 - ratio) * (100 - top)),
    };
  });
  const segments: string[] = [];
  for (let index = 1; index < points.length; index += 1) {
    const previous = points[index - 1];
    const current = points[index];
    if (!previous || !current) continue;
    segments.push(`L ${current.xPercent} ${previous.yPercent}`);
    segments.push(`L ${current.xPercent} ${current.yPercent}`);
  }
  const first = points[0];
  const last = points[points.length - 1];
  if (!first || !last) return { line: "", area: "", points: [] as TimelineContextShape[] };
  const body = segments.length ? ` ${segments.join(" ")}` : "";
  const tail = ` L 200 ${last.yPercent}`;
  const line = `M ${first.xPercent} ${first.yPercent}${body}${tail}`;
  const area = `M ${first.xPercent} 100 L ${first.xPercent} ${first.yPercent}${body}${tail} L 200 100 Z`;
  return { line, area, points };
}

/**
 * Place the spans for one mode and viewport.
 *
 * `left`/`width` are the on-screen fractions (0..1, already zoomed and panned);
 * `domainLeft`/`domainRight` are the fractions of the unzoomed axis, which is
 * the space a selection lives in so zooming does not move it.
 */
export function layoutTimeline(spans: JSONPayload, { mode = "sequence", viewport = { start: 0, end: 1 } } = {}) {
  if (!spans.length) return { spans: [], domain: { start: 0, end: 0 } };
  if (!modeUsesTime(mode)) {
    const total = spans.length;
    return {
      spans: spans.map((span: JSONPayload, index: JSONPayload) => {
        const domainLeft = index / total;
        const domainRight = (index + 1) / total;
        return withViewport(span, domainLeft, domainRight, domainRight, viewport);
      }),
      domain: { start: 0, end: 0 },
    };
  }

  const ordered = [...spans].sort(compareSpans);
  const adjusted = modeRemovesIdle(mode) ? removeIdle(ordered) : ordered;
  const domainStart = Math.min(...adjusted.map((span: JSONPayload) => span.start));
  const domainEnd = Math.max(...adjusted.map((span: JSONPayload) => span.end), domainStart + 1);
  const span = domainEnd - domainStart || 1;
  const layout = adjusted.map((item: JSONPayload) => {
    const domainLeft = clamp01((item.start - domainStart) / span);
    const domainRight = clamp01((item.end - domainStart) / span);
    const width = mode === "time" ? MIN_SPAN : Math.max(MIN_SPAN, domainRight - domainLeft);
    return withViewport(item, domainLeft, Math.min(1, domainLeft + width), domainRight, viewport);
  });
  return { spans: layout, domain: { start: domainStart, end: domainEnd } };
}

/**
 * Map one span onto the current viewport. `left`/`right` are the drawn edges
 * (the width of a `time`-mode dot is forced to MIN_SPAN), while
 * `domainLeft`/`domainRight` keep the span's true extent so a selection covers
 * exactly the steps it touches.
 */
function withViewport(span: JSONPayload, drawnLeft: JSONPayload, drawnRight: JSONPayload, extentRight: JSONPayload, viewport: JSONPayload) {
  const width = Math.max(0, viewport.end - viewport.start) || 1;
  const project = (value: JSONPayload) => (value - viewport.start) / width;
  const left = project(drawnLeft);
  const right = project(drawnRight);
  const visible = right >= 0 && left <= 1;
  return {
    ...span,
    domainLeft: drawnLeft,
    domainRight: extentRight,
    left: clamp01(left),
    right: clamp01(right),
    width: Math.max(0, Math.min(1, right) - Math.max(0, left)),
    visible,
  };
}

/** Shift spans left by the idle time before them, so gaps do not dominate. */
function removeIdle(spans: JSONPayload) {
  let removed = 0;
  let coveredUntil = spans[0]?.start ?? 0;
  return spans.map((span: JSONPayload) => {
    if (span.start > coveredUntil) removed += span.start - coveredUntil;
    const shifted = { ...span, start: span.start - removed, end: Math.max(span.start - removed, span.end - removed) };
    coveredUntil = Math.max(coveredUntil, span.end);
    return shifted;
  });
}

function compareSpans(left: JSONPayload, right: JSONPayload) {
  if (left.start !== right.start) return left.start - right.start;
  const laneDelta = TIMELINE_LANES.indexOf(left.lane) - TIMELINE_LANES.indexOf(right.lane);
  if (laneDelta !== 0) return laneDelta;
  return String(left.key).localeCompare(String(right.key));
}

/** Zoom around a cursor position given as a fraction of the visible area. */
export function zoomViewport(viewport: JSONPayload, anchor: JSONPayload, factor: JSONPayload, minSpan = MIN_VIEWPORT) {
  const span = Math.max(0, viewport.end - viewport.start) || 1;
  const nextSpan = clamp(span / factor, Math.min(minSpan, 1), 1);
  const position = viewport.start + clamp01(anchor) * span;
  const start = clamp(position - clamp01(anchor) * nextSpan, 0, 1 - nextSpan);
  return { start, end: start + nextSpan };
}

/** Pan the viewport by a fraction of its own width. */
export function panViewport(viewport: JSONPayload, delta: JSONPayload) {
  const span = Math.max(0, viewport.end - viewport.start) || 1;
  const start = clamp(viewport.start + delta * span, 0, 1 - span);
  return { start, end: start + span };
}

/** Normalize a drag into a domain-space selection, larger coordinate second. */
export function selectionFromDrag(left: JSONPayload, right: JSONPayload) {
  const start = clamp01(Math.min(left, right));
  const end = clamp01(Math.max(left, right));
  if (end - start < 0.0005) return null;
  return { start, end };
}

/** The steps a selection covers, in domain space. */
export function traceIDsInSelection(layout: JSONPayload, selection: JSONPayload) {
  if (!selection) return null;
  const ids = new Set<JSONPayload>();
  for (const span of layout.spans || []) {
    if (span.domainRight <= selection.start || span.domainLeft >= selection.end) continue;
    if (span.traceID) ids.add(span.traceID);
  }
  return ids;
}

/** A span's domain range converted to screen fractions. */
export function projectSelection(selection: JSONPayload, viewport: JSONPayload) {
  if (!selection) return null;
  const width = Math.max(0, viewport.end - viewport.start) || 1;
  const left = clamp01((selection.start - viewport.start) / width);
  const right = clamp01((selection.end - viewport.start) / width);
  return { left, width: Math.max(0, right - left) };
}

/** `HH:MM:SS.mmm`, the format a timeline tooltip needs. */
export function formatClock(ms: JSONPayload) {
  if (!Number.isFinite(ms)) return "—";
  const date = new Date(ms);
  const pad = (value: JSONPayload, size = 2) => String(value).padStart(size, "0");
  return `${pad(date.getHours())}:${pad(date.getMinutes())}:${pad(date.getSeconds())}.${pad(date.getMilliseconds(), 3)}`;
}

function clamp(value: JSONPayload, min: JSONPayload, max: JSONPayload) {
  return Math.min(max, Math.max(min, value));
}

function clamp01(value: JSONPayload) {
  return clamp(Number.isFinite(value) ? value : 0, 0, 1);
}
