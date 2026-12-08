/*
 * The left column's step ledger: one session read as a list of turns and steps.
 *
 * The ledger is the page's index, not a second detail view. It answers "where am
 * I in this session" while the middle column shows the exchange itself, so a
 * row carries only what a reader scans for - the step number, the time, the
 * status, the model, and the two latencies that say whether the step was slow
 * or the client was thinking (TTFT and tool time).
 *
 * A 1,107-step session must not mount 1,107 rows: the ledger renders one turn
 * open (the selected one) and caps a turn at LEDGER_STEP_LIMIT steps behind an
 * explicit "show all". The grouping is computed here, in plain JavaScript, so
 * the collapse rules can be asserted without a DOM.
 */

import { stepFailed, turnKey, turnRange } from "../../lib/sessionSteps.js";

/** A step slower than this is marked 慢 in the ledger. */
export const SLOW_STEP_MS = 5000;

/** How many steps of one turn the ledger mounts before the "show all" control. */
export const LEDGER_STEP_LIMIT = 50;

function stepRow(step) {
  const timing = step?.timing || {};
  const usage = step?.usage || {};
  const modelMs = Number(timing.model_ms || 0);
  const ttftMs = timing.ttft_ms === null || timing.ttft_ms === undefined ? null : Number(timing.ttft_ms);
  const toolWaitMs = timing.tool_wait_ms === null || timing.tool_wait_ms === undefined ? null : Number(timing.tool_wait_ms);
  const wallMs = Number(timing.wall_ms ?? timing.model_ms ?? 0);
  return {
    key: step?.trace_id || `step-${step?.global_index ?? 0}`,
    traceID: step?.trace_id || "",
    globalIndex: step?.global_index ?? null,
    index: step?.index ?? null,
    model: step?.model || "",
    status: Number(step?.status || 0),
    failed: stepFailed(step),
    slow: wallMs >= SLOW_STEP_MS,
    stream: Boolean(step?.is_stream),
    partial: Array.isArray(step?.estimated) && step.estimated.includes("content_pending"),
    retry: Array.isArray(step?.estimated) && step.estimated.includes("duplicate_request"),
    wallMs,
    modelMs,
    ttftMs,
    toolWaitMs,
    context: Number(usage.context || 0),
    output: Number(usage.output || 0),
    cacheHit: usage.cache_hit === null || usage.cache_hit === undefined ? null : Number(usage.cache_hit),
  };
}

/**
 * Group a session window into the ledger's turns.
 *
 * `selectedTraceID` is the step the reader picked (it may belong to another
 * trace than the one open, in which case the page navigates); `activeTraceID`
 * is the trace being read. The selected step wins when both are present, so a
 * click is visible before the navigation lands.
 */
export function buildTraceLedger(turns, { activeTraceID = "", selectedTraceID = "" } = {}) {
  const list = Array.isArray(turns) ? turns : [];
  const groups = [];
  let stepCount = 0;
  let activeTurnKey = "";
  let selectedStepKey = "";
  for (const turn of list) {
    const key = turnKey(turn);
    const steps = (Array.isArray(turn?.steps) ? turn.steps : []).map(stepRow);
    stepCount += steps.length;
    const failed = steps.filter((step) => step.failed).length;
    const slow = steps.filter((step) => step.slow).length;
    const range = turnRange(turn);
    const holdsActive = steps.some((step) => step.traceID === activeTraceID);
    const holdsSelected = steps.some((step) => step.traceID === selectedTraceID);
    if (holdsActive && !activeTurnKey) {
      activeTurnKey = key;
    }
    if (holdsSelected && !selectedStepKey) {
      selectedStepKey = steps.find((step) => step.traceID === selectedTraceID)?.key || "";
    }
    groups.push({
      key,
      index: turn?.index ?? groups.length + 1,
      steps,
      stepCount: steps.length,
      failed,
      slow,
      wallMs: Number(turn?.wall_ms || 0),
      range,
      trigger: turn?.trigger || {},
    });
  }
  return {
    turns: groups,
    stepCount,
    activeTurnKey,
    selectedStepKey,
    // A trace with one step has nothing to index: the ledger is not rendered at
    // all, and the middle column takes the whole width.
    singleStep: stepCount <= 1,
  };
}

/**
 * The steps of one turn the ledger mounts.
 *
 * The cap is per turn rather than per session because a session's turns are
 * uneven: one turn can hold three hundred steps while the other twenty hold one
 * each, and a global cap would hide the turn the reader opened.
 */
export function visibleTurnSteps(group, expanded = false) {
  const steps = Array.isArray(group?.steps) ? group.steps : [];
  return expanded ? steps : steps.slice(0, LEDGER_STEP_LIMIT);
}

/** Whether a turn has steps the ledger is holding back behind "show all". */
export function hiddenTurnSteps(group, expanded = false) {
  const steps = Array.isArray(group?.steps) ? group.steps : [];
  return expanded ? 0 : Math.max(0, steps.length - LEDGER_STEP_LIMIT);
}

/**
 * Which turns start expanded.
 *
 * Exactly one turn opens - the one holding the step being read - because the
 * ledger's job is to say where the reader is, and an all-open ledger on a long
 * session is the wall of rows the collapse exists to prevent. A session with no
 * active step (a trace opened from a link that names no step) opens the last
 * turn, which is the one a reader arriving at the newest exchange wants.
 */
export function defaultExpandedTurnKeys(ledger) {
  const turns = Array.isArray(ledger?.turns) ? ledger.turns : [];
  if (!turns.length) {
    return new Set();
  }
  if (ledger.activeTurnKey) {
    return new Set([ledger.activeTurnKey]);
  }
  return new Set([turns[turns.length - 1].key]);
}
