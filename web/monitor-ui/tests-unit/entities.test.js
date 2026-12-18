import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { describe, it } from "node:test";

import { mobileLines, sessionsPath, TRACE_COLUMNS } from "../src/entities/trace/traceRowModel.ts";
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
