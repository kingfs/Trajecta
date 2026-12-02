import assert from "node:assert/strict";
import { describe, it } from "node:test";

import {
  findingGroupKey,
  findingRule,
  groupFindings,
  normalizeFindingPath,
} from "../src/lib/findingGroups.js";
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

describe("findingGroups", () => {
  it("normalizes the analyzer and XIR path vocabularies", () => {
    assert.equal(normalizeFindingPath("$.messages[17].parts[0]"), "$.input[17]");
    assert.equal(
      normalizeFindingPath("trace#t#node#n#path#$.messages[17].parts[0]"),
      "$.input[17]",
    );
    assert.equal(normalizeFindingPath("$.messages[17].content"), "$.messages[17].content");
  });

  it("normalizes the analyzer and XIR PII rule names", () => {
    assert.equal(findingRule("Personal data: chinese_id"), "pii.chinese_id");
    assert.equal(findingRule("Personal data: mobile"), "pii.cn_mobile");
    assert.equal(findingRule("Sensitive data: pii.chinese_id"), "pii.chinese_id");
  });

  it("groups the same value found in several nodes", () => {
    const groups = groupFindings([
      finding({ id: "f1", node_id: "n1", evidence_path: "$.input[1]", match_hash: "h" }),
      finding({ id: "f2", node_id: "n2", evidence_path: "$.input[2]", match_hash: "h" }),
      finding({ id: "f3", node_id: "n3", evidence_path: "$.input[3]", match_hash: "h" }),
    ]);
    assert.equal(groups.length, 1);
    assert.equal(groups[0].occurrence_count, 3);
    assert.deepEqual(
      groups[0].locations.map((location) => location.finding_id),
      ["f1", "f2", "f3"],
    );
  });

  it("keeps different values apart even when the rule matches", () => {
    const groups = groupFindings([
      finding({ id: "f1", match_hash: "h1" }),
      finding({ id: "f2", match_hash: "h2" }),
    ]);
    assert.equal(groups.length, 2);
  });

  it("merges an analyzer row and an XIR row for the same value", () => {
    const groups = groupFindings([
      finding({ id: "a", source: "analyzer", match_hash: "h" }),
      finding({
        id: "x",
        source: "xir",
        category: "secret_leak",
        title: "Sensitive data: env.url_credential",
        evidence_path: "$.messages[1].parts[0]",
        match_hash: "h",
      }),
    ]);
    assert.equal(groups.length, 1);
    assert.equal(groups[0].source, "analyzer");
    assert.equal(groups[0].occurrence_count, 2);
    assert.deepEqual(
      groups[0].locations.map((location) => location.source),
      ["analyzer", "xir"],
    );
  });

  it("falls back to path and excerpt when match_hash is absent", () => {
    const groups = groupFindings([
      finding({ id: "f1", match_hash: "" }),
      finding({ id: "f2", match_hash: "" }),
      finding({ id: "f3", match_hash: "", evidence_excerpt: "…different…" }),
    ]);
    assert.equal(groups.length, 2);
    assert.equal(groups[0].occurrence_count, 2);
  });

  it("uses the backend grouping when locations are already present", () => {
    const groups = groupFindings([
      finding({
        id: "a",
        match_hash: "h",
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
  });

  it("builds a stable key from category, rule and hash", () => {
    const a = finding({ id: "a", match_hash: "h" });
    const b = finding({ id: "b", match_hash: "h", evidence_path: "$.input[9]" });
    assert.equal(findingGroupKey(a), findingGroupKey(b));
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
