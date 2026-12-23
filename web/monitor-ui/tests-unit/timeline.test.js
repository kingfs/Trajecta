import assert from "node:assert/strict";
import { describe, it } from "node:test";

import {
  MIN_VIEWPORT,
  buildContextPoints,
  buildTimelineSpans,
  contextCurveGeometry,
  formatClock,
  layoutContextCurve,
  layoutTimeline,
  modeRemovesIdle,
  panViewport,
  projectSelection,
  selectionFromDrag,
  timelineMode,
  traceIDsInSelection,
  zoomViewport,
} from "../src/lib/timeline.ts";
import { turnAggregate, windowAggregate } from "../src/lib/sessionSteps.ts";

/*
 * The timeline is the one view where a wrong number is visible as a wrong
 * picture, so the geometry is asserted here rather than through the DOM: the
 * four duration modes, the idle compression, the selection surviving a zoom,
 * and the first-byte boundary staying inside its model span.
 */

function step(traceID, startedAt, { modelMs = 1000, ttftMs = 200, wait = null, status = 200 } = {}) {
  return {
    trace_id: traceID,
    status,
    model: "gpt-test",
    started_at: startedAt,
    ended_at: new Date(Date.parse(startedAt) + modelMs).toISOString(),
    timing: { model_ms: modelMs, ttft_ms: ttftMs, tool_wait_ms: wait, wall_ms: modelMs },
  };
}

const turns = [
  {
    index: 1,
    key: "t-a",
    trigger: { kind: "user", text: "hello" },
    steps: [step("a1", "2026-05-01T09:00:00.000Z", { wait: 500 }), step("a2", "2026-05-01T09:00:10.000Z")],
  },
  {
    index: 2,
    key: "t-b",
    trigger: { kind: "user", text: "later" },
    steps: [step("b1", "2026-05-01T09:05:00.000Z")],
  },
];

describe("spans", () => {
  it("gives every step an input marker and a model span, plus a tool span when one was measured", () => {
    const { spans } = buildTimelineSpans(turns);
    assert.deepEqual(
      spans.map((span) => `${span.traceID}:${span.lane}`),
      ["a1:input", "a1:model", "a1:tools", "a2:input", "a2:model", "b1:input", "b1:model"],
    );
    const model = spans.find((span) => span.key === "a1:model");
    assert.equal(model.ttft, 0.2);
    assert.equal(model.ttftMs, 200);
    const tool = spans.find((span) => span.lane === "tools");
    assert.equal(tool.end - tool.start, 500);
  });

  it("skips a step whose start cannot be parsed instead of inventing one", () => {
    const { spans } = buildTimelineSpans([{ index: 1, steps: [{ trace_id: "x", started_at: "not-a-date" }] }]);
    assert.equal(spans.length, 0);
  });
});

describe("modes", () => {
  it("maps the two switches to the four modes", () => {
    assert.equal(timelineMode({}), "sequence");
    assert.equal(timelineMode({ actualTime: true }), "time");
    assert.equal(timelineMode({ actualDuration: true }), "duration");
    assert.equal(timelineMode({ actualDuration: true, actualTime: true }), "actual");
    assert.equal(modeRemovesIdle("sequence"), true);
    assert.equal(modeRemovesIdle("duration"), true);
    assert.equal(modeRemovesIdle("time"), false);
    assert.equal(modeRemovesIdle("actual"), false);
  });
});

describe("layout", () => {
  it("spreads the sequence mode evenly and ignores the clock", () => {
    const { spans } = buildTimelineSpans(turns);
    const { spans: placed } = layoutTimeline(spans, { mode: "sequence" });
    const total = placed.length;
    assert.equal(placed[0].left, 0);
    assert.equal(placed[0].width.toFixed(4), (1 / total).toFixed(4));
    for (let index = 1; index < placed.length; index += 1) {
      assert.ok(placed[index].left > placed[index - 1].left, "spans advance left to right");
    }
  });

  it("compresses the idle gap in duration mode but keeps it in actual mode", () => {
    const { spans } = buildTimelineSpans(turns);
    const duration = layoutTimeline(spans, { mode: "duration" });
    const actual = layoutTimeline(spans, { mode: "actual" });
    const last = (layout) => layout.spans[layout.spans.length - 1];
    // The five minutes between the turns dominate the real axis (the last span
    // lands at the very end) and are removed from the duration axis, where the
    // exchanges alone fill it.
    assert.ok(last(duration).left < 0.8, "without idle the last turn is not pushed to the edge");
    assert.ok(last(actual).left > 0.99, "the gap dominates the real axis");
    assert.ok(last(duration).left < last(actual).left - 0.2, "removing idle moves the last span left");
  });

  it("draws a dot in time mode, where the width carries no duration", () => {
    const { spans } = buildTimelineSpans(turns);
    const { spans: placed } = layoutTimeline(spans, { mode: "time" });
    const model = placed.find((span) => span.key === "a1:model");
    assert.ok(model.width <= 0.0021, "time mode does not scale width by duration");
  });

  it("keeps the first-byte boundary a fraction of the model span", () => {
    const { spans } = buildTimelineSpans(turns);
    const { spans: placed } = layoutTimeline(spans, { mode: "duration" });
    const model = placed.find((span) => span.key === "a1:model");
    assert.equal(model.ttft, 0.2);
  });

  it("returns an empty layout for an empty window", () => {
    assert.deepEqual(layoutTimeline([], { mode: "sequence" }).spans, []);
  });
});

describe("zoom and pan", () => {
  it("keeps the cursor anchored while zooming", () => {
    const base = { start: 0, end: 1 };
    const zoomed = zoomViewport(base, 0.5, 2);
    assert.equal(zoomed.end - zoomed.start, 0.5);
    assert.equal((zoomed.start + zoomed.end) / 2, 0.5, "the anchor stays at the middle");
  });

  it("never zooms past the floor or outside the domain", () => {
    let viewport = { start: 0, end: 1 };
    for (let index = 0; index < 100; index += 1) viewport = zoomViewport(viewport, 0, 2);
    assert.ok(Math.abs(viewport.end - viewport.start - MIN_VIEWPORT) < 1e-9);
    assert.ok(viewport.start >= 0 && viewport.end <= 1);

    const panned = panViewport({ start: 0.4, end: 0.6 }, -10);
    assert.equal(panned.start, 0);
    assert.ok(Math.abs(panned.end - 0.2) < 1e-9);
  });

  it("projects a span onto the zoomed viewport", () => {
    const { spans } = buildTimelineSpans(turns);
    const full = layoutTimeline(spans, { mode: "sequence" });
    const zoomed = layoutTimeline(spans, { mode: "sequence", viewport: { start: 0.5, end: 1 } });
    assert.equal(full.spans[0].visible, true);
    assert.equal(zoomed.spans[0].visible, false, "the first span falls out of a right-half viewport");
    assert.ok(zoomed.spans[zoomed.spans.length - 1].visible, "the last span stays in view");
  });
});

describe("selection", () => {
  it("normalizes a drag and ignores a click", () => {
    assert.deepEqual(selectionFromDrag(0.6, 0.2), { start: 0.2, end: 0.6 });
    assert.equal(selectionFromDrag(0.5, 0.5), null);
  });

  it("selects the steps the range touches", () => {
    const { spans } = buildTimelineSpans(turns);
    const layout = layoutTimeline(spans, { mode: "sequence" });
    const total = layout.spans.length;
    // The first three spans belong to the first step.
    const ids = traceIDsInSelection(layout, { start: 0, end: 3 / total });
    assert.deepEqual([...ids], ["a1"]);
  });

  it("keeps the selection anchored to the spans after a zoom", () => {
    const { spans } = buildTimelineSpans(turns);
    const layout = layoutTimeline(spans, { mode: "sequence" });
    const selection = { start: 0, end: 0.5 };
    const projectedFull = projectSelection(selection, { start: 0, end: 1 });
    const projectedZoom = projectSelection(selection, { start: 0.25, end: 0.75 });
    assert.equal(projectedFull.left, 0);
    assert.ok(projectedZoom.width >= 0);
    assert.ok(projectedZoom.left === 0 || projectedZoom.left <= 0.000001);
  });
});

describe("clock formatting", () => {
  it("prints a millisecond clock and refuses a missing value", () => {
    const value = Date.parse("2026-05-01T09:00:01.250Z");
    const printed = formatClock(value);
    assert.match(printed, /^\d{2}:\d{2}:\d{2}\.\d{3}$/);
    assert.equal(formatClock(Number.NaN), "—");
  });
});

function contextStep(traceID, startedAt, context, wait = null) {
  return {
    trace_id: traceID,
    status: 200,
    model: "gpt-test",
    started_at: startedAt,
    ended_at: new Date(Date.parse(startedAt) + 1000).toISOString(),
    usage: { context },
    timing: { model_ms: 1000, ttft_ms: 200, tool_wait_ms: wait, wall_ms: 1000 },
  };
}

// Three turns with measured prompt sizes; the second turn also carries an
// unmeasured step, which the table counts as 0 and shows as the previous
// latest value.
const contextTurns = [
  {
    index: 1,
    key: "t-1",
    trigger: { kind: "user", text: "one" },
    steps: [contextStep("c1", "2026-05-01T09:00:00.000Z", 100, 500), contextStep("c2", "2026-05-01T09:00:02.000Z", 250)],
  },
  {
    index: 2,
    key: "t-2",
    trigger: { kind: "tool_result", text: "two" },
    steps: [
      contextStep("c3", "2026-05-01T09:01:00.000Z", 400, 500),
      contextStep("c4", "2026-05-01T09:01:03.000Z", 0),
      contextStep("c5", "2026-05-01T09:01:05.000Z", 520),
    ],
  },
  {
    index: 3,
    key: "t-3",
    trigger: { kind: "user", text: "three" },
    steps: [contextStep("c6", "2026-05-01T09:02:00.000Z", 700)],
  },
];

describe("context curve", () => {
  it("derives latest and per-turn cumulative values that agree with the table aggregations", () => {
    const points = buildContextPoints(contextTurns);
    assert.deepEqual(
      points.map((point) => `${point.traceID}:${point.context}/${point.cumulative}`),
      ["c1:100/100", "c2:250/350", "c3:400/400", "c5:520/920", "c6:700/700"],
    );
    // A turn's last measured point is what the table shows under both modes.
    for (const [index, turn] of contextTurns.entries()) {
      const aggregate = turnAggregate(turn);
      const turnPoints = points.filter((point) => point.turnKey === turn.key);
      const last = turnPoints[turnPoints.length - 1];
      assert.equal(last.cumulative, aggregate.context, `turn ${index + 1} cumulative`);
      assert.equal(last.context, aggregate.latestContext, `turn ${index + 1} latest`);
    }
    // Summing the measured steps is the table's window total.
    assert.equal(
      points.reduce((sum, point) => sum + point.context, 0),
      windowAggregate(contextTurns).context,
    );
  });

  it("places each point on its step's input marker in every mode and follows zoom and pan", () => {
    const { spans } = buildTimelineSpans(contextTurns);
    const points = buildContextPoints(contextTurns);
    for (const timeline of ["sequence", "duration", "actual"]) {
      const layout = layoutTimeline(spans, { mode: timeline });
      const { samples, max } = layoutContextCurve(points, layout.spans, { mode: "latest" });
      assert.equal(samples.length, 5, `${timeline}: one sample per measured step`);
      for (const sample of samples) {
        const input = layout.spans.find((span) => span.traceID === sample.traceID && span.lane === "input");
        assert.ok(input, `${timeline}: input span for ${sample.traceID}`);
        assert.equal(sample.x.toFixed(6), input.left.toFixed(6), `${timeline}: ${sample.traceID} x`);
      }
      assert.equal(max, 700, `${timeline}: latest peak`);
    }

    const layout = layoutTimeline(spans, { mode: "sequence" });
    const latest = layoutContextCurve(points, layout.spans, { mode: "latest" });
    const cumulative = layoutContextCurve(points, layout.spans, { mode: "cumulative" });
    assert.deepEqual(latest.samples.map((sample) => sample.value), [100, 250, 400, 520, 700]);
    assert.deepEqual(cumulative.samples.map((sample) => sample.value), [100, 350, 400, 920, 700]);
    assert.equal(cumulative.max, 920);
    assert.deepEqual(latest.samples.map((sample) => sample.x), cumulative.samples.map((sample) => sample.x));

    // Zoom and pan change x through the shared viewport; points outside it
    // stay unclamped so the path can hold its value across the edge.
    const viewport = { start: 0.5, end: 0.75 };
    const zoomed = layoutContextCurve(points, layout.spans, { mode: "latest", viewport });
    for (const sample of zoomed.samples) {
      const input = layout.spans.find((span) => span.traceID === sample.traceID && span.lane === "input");
      assert.equal(sample.x.toFixed(6), ((input.domainLeft - viewport.start) / (viewport.end - viewport.start)).toFixed(6));
    }
    assert.ok(zoomed.samples.some((sample) => sample.x < 0), "points left of the viewport are kept");
    assert.ok(zoomed.samples.some((sample) => sample.x > 1), "points right of the viewport are kept");
  });

  it("skips missing prompt sizes but still counts a measured step whose start cannot be placed", () => {
    const turns = [
      {
        index: 1,
        key: "t",
        steps: [
          { trace_id: "u1", started_at: "not-a-date", usage: { context: 30 } },
          { trace_id: "u2", started_at: "2026-05-01T09:00:00.000Z", usage: { context: 40 } },
          { trace_id: "u3", started_at: "2026-05-01T09:00:02.000Z", usage: {} },
        ],
      },
    ];
    const points = buildContextPoints(turns);
    assert.deepEqual(
      points.map((point) => `${point.traceID}:${point.context}/${point.cumulative}`),
      ["u2:40/70"],
    );
    assert.equal(points[0].cumulative, turnAggregate(turns[0]).context);
    const { spans } = buildTimelineSpans(turns);
    const { samples } = layoutContextCurve(points, layoutTimeline(spans, { mode: "sequence" }).spans);
    assert.equal(samples.length, 1);
    assert.equal(samples[0].traceID, "u2");
    assert.deepEqual(layoutContextCurve([], []), { samples: [], max: 0 });
  });

  it("lowers the last drawn point when the turn's last measured step has an unparseable start", () => {
    const turn = {
      index: 1,
      key: "t",
      steps: [
        { trace_id: "a", started_at: "2026-05-01T09:00:00.000Z", usage: { context: 100 } },
        { trace_id: "b", started_at: "bad-date", usage: { context: 300 } },
      ],
    };
    const points = buildContextPoints([turn]);
    assert.deepEqual(
      points.map((point) => `${point.traceID}:${point.context}/${point.cumulative}`),
      ["a:100/100"],
    );
    // The table still sees b's context; b has no place on the axis, so the
    // last drawn point is below the turn's latest and cumulative table values.
    const aggregate = turnAggregate(turn);
    assert.equal(aggregate.latestContext, 300);
    assert.equal(aggregate.context, 400);
    assert.ok(points[0].context < aggregate.latestContext);
    assert.ok(points[0].cumulative < aggregate.context);
  });

  it("leaves a turn with no point when its only measured step has an unparseable start", () => {
    const turn = {
      index: 1,
      key: "t",
      steps: [{ trace_id: "only", started_at: "not-a-date", usage: { context: 200 } }],
    };
    assert.deepEqual(buildContextPoints([turn]), []);
    const aggregate = turnAggregate(turn);
    assert.equal(aggregate.latestContext, 200);
    assert.equal(aggregate.context, 200);
    const { spans } = buildTimelineSpans([turn]);
    assert.equal(spans.length, 0);
    assert.deepEqual(layoutContextCurve(buildContextPoints([turn]), layoutTimeline(spans, { mode: "sequence" }).spans), {
      samples: [],
      max: 0,
    });
  });

  it("draws a step-after curve with headroom and holds the last value to the right", () => {
    const samples = [
      { traceID: "a", turnKey: 1, start: 0, context: 100, cumulative: 100, x: 0.2, value: 100 },
      { traceID: "b", turnKey: 1, start: 1, context: 300, cumulative: 400, x: 0.6, value: 300 },
      { traceID: "c", turnKey: 2, start: 2, context: 200, cumulative: 200, x: 0.9, value: 200 },
    ];
    const geometry = contextCurveGeometry(samples, 300, { top: 8 });
    assert.deepEqual(
      geometry.points.map((point) => [point.xPercent, point.yPercent]),
      [
        [20, 69.333],
        [60, 8],
        [90, 38.667],
      ],
    );
    // Step-after: hold the previous value to the next step's x, then jump.
    assert.equal(
      geometry.line,
      "M 20 69.333 L 60 69.333 L 60 8 L 90 8 L 90 38.667 L 200 38.667",
    );
    assert.equal(
      geometry.area,
      "M 20 100 L 20 69.333 L 60 69.333 L 60 8 L 90 8 L 90 38.667 L 200 38.667 L 200 100 Z",
    );
    assert.deepEqual(contextCurveGeometry([], 0), { line: "", area: "", points: [] });
  });
});
