import assert from "node:assert/strict";
import { describe, it } from "node:test";

import {
  FINDING_TRIAGE_OPEN,
  applyFindingTriageOverlay,
  buildFindingTriageRequest,
  findingTriageStatus,
  summarizeFindingTriage,
  uniqueFindingFingerprints,
} from "../src/lib/findingGroups.js";
import { findingStepHref } from "../src/lib/findingLocate.js";

const finding = (over = {}) => ({
  id: "f1",
  trace_id: "trace-1",
  fingerprint: "fp-1",
  category: "credential_leak",
  severity: "high",
  title: "Credential: env.url_credential",
  description: "same rule",
  evidence_path: "$.input[1]",
  node_id: "node-1",
  detector: "credential",
  detector_version: "0.2.0",
  created_at: "2026-12-01T10:00:00Z",
  triage: null,
  ...over,
});

// The inbox is built from the cross-trace read: one row per occurrence, grouped
// by severity for reading (see findingGroups.test.js), with triage keyed by the
// server's group fingerprint.

describe("triage state", () => {
  it("reports open when the server stored no decision", () => {
    assert.equal(findingTriageStatus(finding()), FINDING_TRIAGE_OPEN);
    assert.equal(findingTriageStatus(finding({ triage: { status: "ignored" } })), "ignored");
  });

  it("collects unique non-empty fingerprints for one batch", () => {
    assert.deepEqual(
      uniqueFindingFingerprints([
        finding({ fingerprint: "a" }),
        finding({ fingerprint: "b" }),
        finding({ fingerprint: "a" }),
        finding({ fingerprint: "" }),
      ]),
      ["a", "b"],
    );
  });

  it("overlays a decision and removes it for open without touching other rows", () => {
    const items = [
      finding({ id: "a", fingerprint: "fp-a" }),
      finding({ id: "b", fingerprint: "fp-b" }),
    ];
    const marked = applyFindingTriageOverlay(items, { "fp-a": "read" });
    assert.equal(marked[0].triage.status, "read");
    assert.equal(marked[1].triage, null);
    const cleared = applyFindingTriageOverlay(marked, { "fp-a": FINDING_TRIAGE_OPEN });
    assert.equal(cleared[0].triage, null);
  });

  it("returns the same array when there is no overlay", () => {
    const items = [finding()];
    assert.equal(applyFindingTriageOverlay(items, {}), items);
  });

  it("summarizes the undecided count of a group", () => {
    const summary = summarizeFindingTriage([
      finding({ triage: null }),
      finding({ triage: { status: "read" } }),
      finding({ triage: { status: "ignored" } }),
      finding({ triage: { status: "suppressed" } }),
    ]);
    assert.deepEqual(summary, { total: 4, open: 1, read: 1, ignored: 1, suppressed: 1 });
  });
});

describe("buildFindingTriageRequest", () => {
  it("sends the contract shape the endpoint accepts", () => {
    assert.deepEqual(buildFindingTriageRequest(["fp-a", "fp-b"], "read"), {
      fingerprints: ["fp-a", "fp-b"],
      status: "read",
    });
  });

  it("folds duplicates and normalizes the status", () => {
    assert.deepEqual(buildFindingTriageRequest(["fp-a", "fp-a"], "IGNORED"), {
      fingerprints: ["fp-a"],
      status: "ignored",
    });
  });

  it("carries a trimmed note only when one was given", () => {
    assert.deepEqual(buildFindingTriageRequest(["fp-a"], "suppressed", "  false positive  "), {
      fingerprints: ["fp-a"],
      status: "suppressed",
      note: "false positive",
    });
    assert.equal("note" in buildFindingTriageRequest(["fp-a"], "suppressed", "   "), false);
  });

  it("accepts open, the write that clears a decision", () => {
    assert.equal(buildFindingTriageRequest(["fp-a"], "open").status, "open");
  });

  it("refuses a status the endpoint would reject with invalid_status", () => {
    assert.throws(() => buildFindingTriageRequest(["fp-a"], "archived"), /unsupported finding triage status/);
  });
});

// The jump from the inbox to the trace. The matched bytes must never travel in
// the URL, so the locator carries the step anchor only.
describe("findingStepHref", () => {
  it("addresses the trace on the resolved step without a highlight value", () => {
    const href = findingStepHref("trace-1", "node-3");
    assert.equal(href, "/traces/trace-1?view=quality&node=node-3");
    assert.equal(new URL(`http://x${href}`).searchParams.has("hl"), false);
  });

  it("keeps a usable trace link when the locate found no anchor", () => {
    assert.equal(findingStepHref("trace-1", ""), "/traces/trace-1?view=quality");
  });

  it("carries the opaque finding id so the trace can highlight the value", () => {
    // The id is what lets the trace page re-run the locate read; the matched
    // bytes never enter the URL, which is why `hl` is absent here.
    const href = findingStepHref("trace-1", "node-3", { findingID: "finding-b" });
    assert.equal(href, "/traces/trace-1?view=quality&finding=finding-b&node=node-3");
    assert.ok(!href.includes("hl="));
    assert.equal(findingStepHref("trace-1", "", { findingID: "" }), "/traces/trace-1?view=quality");
  });

  it("escapes the trace id", () => {
    assert.equal(findingStepHref("trace/1", "n"), "/traces/trace%2F1?view=quality&node=n");
  });

  it("yields no href without a trace", () => {
    assert.equal(findingStepHref("", "n"), "");
  });
});
