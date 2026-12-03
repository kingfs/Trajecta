import assert from "node:assert/strict";
import { describe, it } from "node:test";

import { groupFindings } from "../src/lib/findingGroups.js";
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
