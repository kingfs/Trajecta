/*
 * The inspector response carries the same candidate slice twice:
 * result.candidates and plan.fallbacks_considered. These tests pin that the
 * page helper picks one list (never a merged duplicate) and turns it into the
 * grouped view: selected, selectable fallback order, filtered.
 */
import assert from "node:assert/strict";
import { describe, it } from "node:test";

import { groupInspectorCandidates, inspectorCandidates } from "../src/features/routing/inspector.ts";

const selected = {
  candidate_id: "primary",
  route_target_id: "primary",
  channel_id: "primary",
  execution_mode: "proxy_pass",
  upstream_endpoint: "responses",
  upstream_model: "gpt-5",
  weight: 2.5,
  priority: 200,
  selectable: true,
  reason: "selected",
  rank: 1,
  health_state: "healthy",
};

const backup = {
  candidate_id: "backup",
  route_target_id: "backup",
  channel_id: "backup",
  execution_mode: "proxy_pass",
  upstream_endpoint: "responses",
  upstream_model: "gpt-5",
  weight: 1.25,
  priority: 100,
  selectable: true,
  reason: "selected",
  rank: 2,
  health_state: "degraded",
};

const filtered = {
  candidate_id: "chat-only",
  route_target_id: "chat-only",
  channel_id: "chat-only",
  execution_mode: "proxy_pass",
  upstream_endpoint: "responses",
  upstream_model: "gpt-5",
  weight: 1,
  priority: 10,
  selectable: false,
  reason: "requires_responses",
  rank: 0,
  health_state: "healthy",
  model_health_state: "open",
  available_at: "2026-12-23T12:30:00Z",
};

describe("route inspector candidates", () => {
  it("returns the candidate list once when fallbacks_considered repeats it", () => {
    const candidates = [selected, backup, filtered];
    const result = { result: { plan: { fallbacks_considered: candidates }, candidates } };
    const got = inspectorCandidates(result);
    assert.equal(got, candidates);
    assert.equal(got.length, 3, "the same list must not be concatenated twice");
  });

  it("falls back to plan.fallbacks_considered when candidates is absent", () => {
    const result = { result: { plan: { fallbacks_considered: [selected, backup] } } };
    assert.deepEqual(inspectorCandidates(result), [selected, backup]);
    assert.deepEqual(inspectorCandidates({ result: { candidates: [], plan: { fallbacks_considered: [filtered] } } }), [filtered]);
  });

  it("prefers candidates over a divergent fallbacks_considered list", () => {
    const result = { result: { candidates: [selected], plan: { fallbacks_considered: [selected, backup] } } };
    assert.deepEqual(inspectorCandidates(result), [selected]);
  });

  it("returns no candidates for missing or malformed payloads", () => {
    assert.deepEqual(inspectorCandidates(null), []);
    assert.deepEqual(inspectorCandidates({}), []);
    assert.deepEqual(inspectorCandidates({ result: { plan: { fallbacks_considered: "nope" } } }), []);
  });
});

describe("route inspector candidate groups", () => {
  it("splits selected, selectable in rank order and filtered candidates", () => {
    const unranked = { ...backup, candidate_id: "unranked", rank: 0 };
    const groups = groupInspectorCandidates([filtered, selected, backup, unranked], "primary");
    assert.deepEqual(
      groups.selected.map((candidate) => candidate.candidate_id),
      ["primary"],
    );
    assert.deepEqual(
      groups.selectable.map((candidate) => candidate.candidate_id),
      ["backup", "unranked"],
      "selectable candidates follow fallback rank; unranked ones stay in backend order",
    );
    assert.deepEqual(
      groups.filtered.map((candidate) => candidate.candidate_id),
      ["chat-only"],
    );
  });

  it("keeps a selected-id candidate in filtered when it is not selectable", () => {
    const groups = groupInspectorCandidates([{ ...filtered, candidate_id: "primary" }], "primary");
    assert.deepEqual(groups.selected, []);
    assert.equal(groups.filtered.length, 1);
  });

  it("handles legacy candidates that omit weight, priority and health fields", () => {
    const legacy = {
      candidate_id: "legacy",
      route_target_id: "legacy",
      selectable: true,
      reason: "selected",
      rank: 1,
    };
    const groups = groupInspectorCandidates([legacy], "");
    assert.equal(groups.selectable.length, 1);
    assert.equal(groups.selectable[0].weight, undefined);
    assert.equal(groups.selectable[0].priority, undefined);
    assert.equal(groups.selectable[0].health_state, undefined);
    assert.equal(groups.selectable[0].available_at, undefined);
  });

  it("keeps a legitimate priority of 0 instead of treating it as missing", () => {
    const zeroPriority = { ...selected, candidate_id: "zero-priority", priority: 0 };
    const got = inspectorCandidates({ result: { candidates: [zeroPriority] } });
    assert.equal(got.length, 1);
    assert.equal(got[0].priority, 0);
    assert.notEqual(got[0].priority, undefined);
    const groups = groupInspectorCandidates(got, "zero-priority");
    assert.equal(groups.selected[0].priority, 0);
  });

  it("places a candidate with no selectable flag in the filtered group", () => {
    const groups = groupInspectorCandidates([{ candidate_id: "old", reason: "model_not_matched" }], "old");
    assert.deepEqual(groups.filtered.map((candidate) => candidate.candidate_id), ["old"]);
  });
});
