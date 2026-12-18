import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { describe, it } from "node:test";

import { mobileLines, sessionsPath, TRACE_COLUMNS, traceFailed, traceFailureLabel } from "../src/entities/trace/traceRowModel.ts";
import { SESSION_COLUMNS, sessionMobileLines, sessionOpenPath } from "../src/entities/session/sessionRowModel.ts";

const traceSource = readFileSync(new URL("../src/entities/trace/TraceRow.tsx", import.meta.url), "utf8");
const sessionSource = readFileSync(new URL("../src/entities/session/SessionRow.tsx", import.meta.url), "utf8");

describe("TraceRow model", () => {
  it("has the seven desktop columns in order", () => {
    assert.deepEqual([...TRACE_COLUMNS], ["time", "model_status", "session", "latency", "tokens", "route", "actions"]);
  });

  it("renders two mobile lines", () => {
    const lines = mobileLines({ recorded_at: "2026-12-12T08:00:00Z", model: "gpt-5", status_code: 200, duration_ms: 1200, total_tokens: 42 });
    assert.equal(lines.length, 2);
    assert.match(lines[0], /gpt-5/);
    assert.match(lines[1], /1200ms/);
  });

  it("treats only non-2xx statuses as failures, and shows the failure once on mobile", () => {
    assert.equal(traceFailed({ status_code: 200 }), false);
    assert.equal(traceFailed({ status_code: 302 }), true);
    assert.equal(traceFailed({ status_code: 500 }), true);
    assert.equal(traceFailed({ status_code: 200, failure_reason: "route failed" }), true);
    assert.equal(traceFailed({ status_code: 200, error: "upstream error" }), true);
    assert.equal(mobileLines({ recorded_at: "t", model: "m", status_code: 200 })[0], "t · m");
    assert.equal(mobileLines({ recorded_at: "t", model: "m", status_code: 500 })[0], "t · m · HTTP 500");
    assert.equal(mobileLines({ recorded_at: "t", model: "m", status_code: 200, error: "upstream error" })[0], "t · m · upstream error");
    assert.equal(mobileLines({ recorded_at: "t", model: "m", status_code: 0 })[0], "t · m · failed");
    assert.equal(traceFailureLabel({ status_code: 200, error: "upstream error" }), "failed");
    assert.equal(traceFailureLabel({ status_code: 500 }), "HTTP 500");
    assert.equal(traceFailureLabel({ status_code: 0 }), "failed");
  });

  it("keeps a measured zero-token count on the metrics line", () => {
    assert.match(mobileLines({ total_tokens: 0 })[1], /0 tok/);
  });

  it("links the session only when there is one", () => {
    assert.equal(sessionsPath({ session_id: "s 1" }), "/sessions/s%201");
    assert.equal(sessionsPath({}), "");
  });

  it("is pure: no fetch, useJSON or URL state", () => {
    for (const forbidden of ["fetch(", "useJSON", "useSearchParams", "useState"]) {
      assert.ok(!traceSource.includes(forbidden), `TraceRow must not use ${forbidden}`);
    }
  });

  it("supports click and keyboard activation", () => {
    assert.match(traceSource, /onKeyDown/);
    assert.match(traceSource, /event\.key === "Enter"/);
    assert.match(traceSource, /event\.key === " "/);
  });

  it("hides the desktop cells below md and renders the token count once", () => {
    assert.match(traceSource, /hidden min-w-0 md:contents/);
    assert.doesNotMatch(traceSource, /\{tokens\} tok/);
  });
});

describe("SessionRow model", () => {
  it("has the five desktop columns", () => {
    assert.deepEqual([...SESSION_COLUMNS], ["session", "requests", "health", "tokens", "actions"]);
  });

  it("two mobile lines carry identity and counts", () => {
    const [first, second] = sessionMobileLines({ session_id: "s1", harness: "codex", request_count: 3, success_rate: 2 / 3 });
    assert.match(first, /s1/);
    assert.match(second, /3 req/);
  });

  it("does not link an empty session", () => {
    assert.equal(sessionOpenPath({}), "");
    assert.equal(sessionOpenPath({ session_id: "s1" }), "/sessions/s1");
  });

  it("is pure", () => {
    for (const forbidden of ["fetch(", "useJSON", "useSearchParams", "useState"]) {
      assert.ok(!sessionSource.includes(forbidden), `SessionRow must not use ${forbidden}`);
    }
  });

  it("supports keyboard activation", () => {
    assert.match(sessionSource, /onKeyDown/);
    assert.match(sessionSource, /event\.key === "Enter"/);
    assert.match(sessionSource, /event\.key === " "/);
  });
});
