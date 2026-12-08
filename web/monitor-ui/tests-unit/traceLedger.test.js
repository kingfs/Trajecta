import assert from "node:assert/strict";
import { describe, it } from "node:test";

import {
  LEDGER_STEP_LIMIT,
  SLOW_STEP_MS,
  buildTraceLedger,
  defaultExpandedTurnKeys,
  hiddenTurnSteps,
  visibleTurnSteps,
} from "../src/routes/trace/ledger.js";

/*
 * The step ledger's grouping.
 *
 * The ledger is the page's index over a session, and the two things that make
 * it usable on a 1,107-step trace are asserted here: a turn is a group with a
 * stable key and its own failure/slow counts, and only one group is open at a
 * time - with a per-turn cap behind an explicit control - so the column cannot
 * mount the whole session.
 */

function step(overrides = {}) {
  const pick = (key, fallback) => (Object.prototype.hasOwnProperty.call(overrides, key) ? overrides[key] : fallback);
  return {
    trace_id: overrides.trace_id || "t1",
    global_index: overrides.global_index ?? 1,
    index: overrides.index ?? 1,
    model: overrides.model || "gpt-5",
    status: overrides.status ?? 200,
    is_stream: overrides.is_stream ?? false,
    estimated: overrides.estimated || [],
    usage: {
      context: pick("context", 100),
      output: pick("output", 10),
      cache_hit: pick("cache_hit", 0.5),
    },
    timing: {
      wall_ms: pick("wall_ms", 120),
      model_ms: pick("model_ms", 100),
      ttft_ms: pick("ttft_ms", 20),
      tool_wait_ms: pick("tool_wait_ms", 0),
    },
  };
}

function turn(index, steps, overrides = {}) {
  return {
    index,
    key: `turn-${index}`,
    wall_ms: overrides.wall_ms ?? 1000,
    trigger: overrides.trigger || { kind: "user", text: "hi" },
    steps,
  };
}

describe("buildTraceLedger", () => {
  it("groups steps under their turn and keeps the turn's own numbers", () => {
    const ledger = buildTraceLedger([
      turn(1, [step({ trace_id: "a", global_index: 1 }), step({ trace_id: "b", global_index: 2 })]),
      turn(2, [step({ trace_id: "c", global_index: 3 })]),
    ]);
    assert.equal(ledger.turns.length, 2);
    assert.equal(ledger.stepCount, 3);
    assert.equal(ledger.turns[0].stepCount, 2);
    assert.equal(ledger.turns[1].stepCount, 1);
    assert.equal(ledger.turns[0].key, "turn-1");
    assert.deepEqual(ledger.turns[0].range, { first: 1, last: 2 });
  });

  it("marks a failed step and counts it on the turn", () => {
    const ledger = buildTraceLedger([
      turn(1, [step({ trace_id: "a", status: 200 }), step({ trace_id: "b", status: 502 })]),
    ]);
    assert.equal(ledger.turns[0].steps[0].failed, false);
    assert.equal(ledger.turns[0].steps[1].failed, true);
    assert.equal(ledger.turns[0].failed, 1);
  });

  it("does not call an unrecorded status a failure", () => {
    const ledger = buildTraceLedger([turn(1, [step({ status: 0 })])]);
    assert.equal(ledger.turns[0].steps[0].failed, false);
    assert.equal(ledger.turns[0].failed, 0);
  });

  it("marks a step slower than the threshold", () => {
    const ledger = buildTraceLedger([
      turn(1, [step({ trace_id: "a", wall_ms: SLOW_STEP_MS - 1 }), step({ trace_id: "b", wall_ms: SLOW_STEP_MS })]),
    ]);
    assert.equal(ledger.turns[0].steps[0].slow, false);
    assert.equal(ledger.turns[0].steps[1].slow, true);
    assert.equal(ledger.turns[0].slow, 1);
  });

  it("keeps the two latencies a reader scans for", () => {
    const ledger = buildTraceLedger([turn(1, [step({ ttft_ms: 240, tool_wait_ms: 900 })])]);
    assert.equal(ledger.turns[0].steps[0].ttftMs, 240);
    assert.equal(ledger.turns[0].steps[0].toolWaitMs, 900);
  });

  it("keeps a missing measurement missing rather than zero", () => {
    const ledger = buildTraceLedger([
      turn(1, [step({ ttft_ms: null, tool_wait_ms: null, cache_hit: null })]),
    ]);
    assert.equal(ledger.turns[0].steps[0].ttftMs, null);
    assert.equal(ledger.turns[0].steps[0].toolWaitMs, null);
    assert.equal(ledger.turns[0].steps[0].cacheHit, null);
  });

  it("finds the turn and the step that are being read", () => {
    const ledger = buildTraceLedger(
      [
        turn(1, [step({ trace_id: "a" })]),
        turn(2, [step({ trace_id: "b" }), step({ trace_id: "c" })]),
      ],
      { activeTraceID: "c" },
    );
    assert.equal(ledger.activeTurnKey, "turn-2");
    assert.equal(ledger.selectedStepKey, "");
  });

  it("lets the selected step win over the active one", () => {
    const ledger = buildTraceLedger(
      [turn(1, [step({ trace_id: "a" })]), turn(2, [step({ trace_id: "b" })])],
      { activeTraceID: "a", selectedTraceID: "b" },
    );
    assert.equal(ledger.activeTurnKey, "turn-1");
    assert.equal(ledger.selectedStepKey, "b");
  });

  it("suppresses the ledger for a single-step trace", () => {
    assert.equal(buildTraceLedger([turn(1, [step()])]).singleStep, true);
    assert.equal(buildTraceLedger([turn(1, [step(), step({ trace_id: "b" })])]).singleStep, false);
    assert.equal(buildTraceLedger([]).singleStep, true);
  });

  it("survives a missing view", () => {
    const ledger = buildTraceLedger(undefined);
    assert.deepEqual(ledger.turns, []);
    assert.equal(ledger.stepCount, 0);
  });
});

describe("collapsing a long session", () => {
  const many = Array.from({ length: LEDGER_STEP_LIMIT + 12 }, (_, index) =>
    step({ trace_id: `t-${index}`, global_index: index + 1 }),
  );

  it("caps a turn at the step limit until it is expanded", () => {
    const group = buildTraceLedger([turn(1, many)]).turns[0];
    assert.equal(visibleTurnSteps(group).length, LEDGER_STEP_LIMIT);
    assert.equal(visibleTurnSteps(group, true).length, many.length);
    assert.equal(hiddenTurnSteps(group), 12);
    assert.equal(hiddenTurnSteps(group, true), 0);
  });

  it("opens exactly one turn by default", () => {
    const ledger = buildTraceLedger(
      [turn(1, [step({ trace_id: "a" })]), turn(2, [step({ trace_id: "b" })]), turn(3, [step({ trace_id: "c" })])],
      { activeTraceID: "b" },
    );
    const open = defaultExpandedTurnKeys(ledger);
    assert.deepEqual([...open], ["turn-2"]);
  });

  it("opens the newest turn when no step is being read", () => {
    const ledger = buildTraceLedger([turn(1, [step({ trace_id: "a" })]), turn(2, [step({ trace_id: "b" })])]);
    assert.deepEqual([...defaultExpandedTurnKeys(ledger)], ["turn-2"]);
  });

  it("opens nothing for an empty session", () => {
    assert.equal(defaultExpandedTurnKeys(buildTraceLedger([])).size, 0);
  });
});
