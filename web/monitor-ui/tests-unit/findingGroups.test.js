import assert from "node:assert/strict";
import { describe, it } from "node:test";

import { findingRowKey, groupFindings, groupFindingsBySeverity } from "../src/lib/findingGroups.js";
import { groupCredentialMasks } from "../src/lib/credentialMasks.js";

const finding = (over = {}) => ({
  id: "f1",
  category: "credential_leak",
  severity: "high",
  title: "Credential: env.url_credential",
  description: "same rule",
  evidence_path: "$.input[1]",
  evidence_excerpt: "…[redacted]…",
  node_id: "node-1",
  detector: "credential",
  detector_version: "0.2.0",
  source: "analyzer",
  ...over,
});

// The server owns the grouping: it has the keyed match fingerprint, the two
// projection path vocabularies and the analyzer/XIR duplicate rule. The client
// only shapes the payload, so these tests pin the adapter contract rather than
// a second implementation of the same rules.
describe("groupFindings", () => {
  it("keeps the server's locations and count", () => {
    const groups = groupFindings([
      finding({
        id: "a",
        occurrence_count: 2,
        locations: [
          { finding_id: "a", node_id: "n1", node_path: "$.input[1]", source: "analyzer" },
          { finding_id: "b", node_id: "n2", node_path: "$.input[2]", source: "analyzer" },
        ],
      }),
    ]);
    assert.equal(groups.length, 1);
    assert.equal(groups[0].occurrence_count, 2);
    assert.deepEqual(
      groups[0].locations.map((location) => location.finding_id),
      ["a", "b"],
    );
    // A grouped location is located by id; the card already holds the excerpt.
    assert.deepEqual(groups[0].locations[0].finding, { id: "a" });
  });

  it("does not merge two cards the server kept apart", () => {
    const groups = groupFindings([
      finding({ id: "a", match_hash: "h" }),
      finding({ id: "b", match_hash: "h", evidence_path: "$.input[9]" }),
    ]);
    assert.equal(groups.length, 2);
  });

  it("treats an item without locations as one occurrence", () => {
    const groups = groupFindings([finding({ id: "only" })]);
    assert.equal(groups.length, 1);
    assert.equal(groups[0].occurrence_count, 1);
    assert.equal(groups[0].locations.length, 1);
    assert.equal(groups[0].locations[0].finding_id, "only");
    // The single-location card locates through the full row it already has.
    assert.equal(groups[0].locations[0].finding.id, "only");
  });

  it("survives an empty or missing payload", () => {
    assert.deepEqual(groupFindings(undefined), []);
    assert.deepEqual(groupFindings(null), []);
    assert.deepEqual(groupFindings([]), []);
  });

  it("keys a card by its representative id", () => {
    const groups = groupFindings([finding({ id: "abc" })]);
    assert.equal(groups[0].key, "abc");
  });
});

describe("groupCredentialMasks", () => {
  it("groups replacements of the same original value", () => {
    const groups = groupCredentialMasks([
      { id: "m1", rule: "env.url_credential", start: 10, end: 20, value_hash: "v" },
      { id: "m2", rule: "env.url_credential", start: 30, end: 40, value_hash: "v" },
      { id: "m3", rule: "env.secret_assignment", start: 50, end: 60, value_hash: "v" },
    ]);
    assert.equal(groups.length, 1);
    assert.equal(groups[0].count, 3);
    assert.equal(groups[0].representative.id, "m1");
  });

  it("keeps different originals apart", () => {
    const groups = groupCredentialMasks([
      { id: "m1", rule: "env.url_credential", start: 10, end: 20, value_hash: "v1" },
      { id: "m2", rule: "env.url_credential", start: 30, end: 40, value_hash: "v2" },
    ]);
    assert.equal(groups.length, 2);
  });
});

// The 质量 inbox reads the cross-trace list (one row per occurrence) and groups
// it by severity, which is a different job from the server-grouped trace cards
// above: the server has already decided which rows are the same issue, so this
// grouping only decides the reading order.
describe("groupFindingsBySeverity", () => {
  it("orders groups critical to info and drops empty ones", () => {
    const groups = groupFindingsBySeverity([
      finding({ id: "a", severity: "low" }),
      finding({ id: "b", severity: "critical" }),
      finding({ id: "c", severity: "high" }),
      finding({ id: "d", severity: "info" }),
    ]);
    assert.deepEqual(
      groups.map((group) => group.severity),
      ["critical", "high", "low", "info"],
    );
    assert.deepEqual(
      groups.map((group) => group.count),
      [1, 1, 1, 1],
    );
  });

  it("sorts newest first inside a group even when the page arrives out of order", () => {
    const groups = groupFindingsBySeverity([
      finding({ id: "old", created_at: "2026-01-01T00:00:00Z" }),
      finding({ id: "new", created_at: "2026-12-01T00:00:00Z" }),
      finding({ id: "mid", created_at: "2026-06-01T00:00:00Z" }),
    ]);
    assert.equal(groups.length, 1);
    assert.deepEqual(
      groups[0].items.map((item) => item.id),
      ["new", "mid", "old"],
    );
  });

  it("normalizes case, treats a missing severity as info and sorts an unknown one last", () => {
    const grouped = groupFindingsBySeverity([
      finding({ id: "a", severity: "CRITICAL" }),
      finding({ id: "b", severity: "" }),
      finding({ id: "c", severity: "bogus" }),
      finding({ id: "d", severity: "low" }),
    ]);
    assert.deepEqual(
      grouped.map((group) => group.severity),
      ["critical", "low", "info", "bogus"],
    );
  });

  it("keys a cross-trace row by trace and finding id", () => {
    assert.equal(findingRowKey({ trace_id: "t1", id: "f1" }), "t1-f1");
    assert.equal(findingRowKey({ trace_id: "t2", id: "f1" }), "t2-f1");
    assert.equal(findingRowKey({ trace_id: "t1" }, 3), "finding-3");
  });

  it("survives an empty payload", () => {
    assert.deepEqual(groupFindingsBySeverity(undefined), []);
    assert.deepEqual(groupFindingsBySeverity([]), []);
  });
});
