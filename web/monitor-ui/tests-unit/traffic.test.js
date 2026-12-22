import assert from "node:assert/strict";
import { describe, it } from "node:test";

import {
  buildRequestRows,
  flattenRequestRows,
  previewText,
  sessionsPath,
  TRACE_COLUMN_LABEL_KEYS,
  TRACE_COLUMNS,
} from "../src/entities/trace/traceRowModel.ts";
import {
  SESSION_COLUMN_LABEL_KEYS,
  SESSION_COLUMNS,
  sessionOpenPath,
} from "../src/entities/session/sessionRowModel.ts";

function trace(overrides = {}) {
  return {
    id: "trace-1",
    recorded_at: "2026-12-21T00:00:00Z",
    model: "gpt-5",
    provider: "openai",
    operation: "chat.completions",
    endpoint: "/v1/chat/completions",
    method: "POST",
    url: "https://api.openai.example/v1/chat/completions",
    status_code: 200,
    duration_ms: 100,
    ttft_ms: 10,
    total_tokens: 10,
    prompt_tokens: 5,
    completion_tokens: 5,
    cached_tokens: 0,
    is_stream: false,
    observation: { status: "parsed" },
    ...overrides,
  };
}

describe("traffic row models", () => {
  it("declares the request and session column contracts", () => {
    assert.deepEqual([...TRACE_COLUMNS], ["time", "model_status", "session", "latency", "tokens", "route", "actions"]);
    assert.deepEqual(
      TRACE_COLUMNS.map((column) => TRACE_COLUMN_LABEL_KEYS[column]),
      ["common.time", "common.model", "common.session", "requests.speed", "common.tokens", "common.upstream", "common.actions"],
    );
    assert.deepEqual([...SESSION_COLUMNS], ["session", "requests", "health", "tokens", "actions"]);
    assert.deepEqual(
      SESSION_COLUMNS.map((column) => SESSION_COLUMN_LABEL_KEYS[column]),
      ["sessions.title", "common.requests", "sessions.health", "common.tokens", "common.actions"],
    );
  });

  it("renders the preview on one bounded line", () => {
    assert.equal(previewText({ request_preview: "  hello\n  world\t!" }), "hello world !");
    const long = previewText({ request_preview: "x".repeat(200) }, 20);
    assert.equal(long.length, 20);
    assert.ok(long.endsWith("…"));
    assert.equal(previewText({}), "");
    assert.equal(previewText({ request_preview: "   " }), "");
  });

  it("builds session and trace links with an encoded id", () => {
    assert.equal(sessionsPath({ session_id: "a/b" }), "/sessions/a%2Fb");
    assert.equal(sessionsPath({}), "");
    assert.equal(sessionOpenPath({ session_id: "sess 1" }), "/sessions/sess%201");
    assert.equal(sessionOpenPath({ session_id: "" }), "");
  });

  it("leaves every row in order when failure grouping is off", () => {
    const items = [trace({ id: "a", status_code: 500, session_id: "s" }), trace({ id: "b", status_code: 500, session_id: "s" })];
    assert.deepEqual(
      buildRequestRows(items, false).map((row) => (row.type === "item" ? row.item.id : row.key)),
      ["a", "b"],
    );
  });

  it("folds only repeated failures of the same session and status into a group", () => {
    const items = [
      trace({ id: "ok", session_id: "s", status_code: 200, recorded_at: "2026-12-21T00:00:00Z" }),
      trace({
        id: "f1",
        session_id: "s",
        status_code: 500,
        recorded_at: "2026-12-21T00:01:00Z",
        duration_ms: 100,
        total_tokens: 10,
        prompt_tokens: 4,
        completion_tokens: 6,
        cached_tokens: 1,
      }),
      trace({ id: "solo", session_id: "other", status_code: 500 }),
      trace({
        id: "f2",
        session_id: "s",
        status_code: 500,
        recorded_at: "2026-12-21T00:02:00Z",
        duration_ms: 300,
        total_tokens: 30,
        prompt_tokens: 10,
        completion_tokens: 20,
        cached_tokens: 3,
      }),
      trace({ id: "f3", session_id: "s", status_code: 502 }),
    ];
    const rows = buildRequestRows(items, true);
    assert.deepEqual(
      rows.map((row) => (row.type === "item" ? row.item.id : `group:${row.count}`)),
      ["ok", "group:2", "solo", "f3"],
    );
    const group = rows[1];
    assert.equal(group.type, "group");
    assert.equal(group.key, "failure-group:s:500");
    assert.equal(group.sessionID, "s");
    assert.equal(group.statusCode, 500);
    assert.equal(group.items.map((item) => item.id).join(","), "f1,f2");
    assert.equal(group.totalDuration, 400);
    assert.equal(group.avgDuration, 200);
    assert.equal(group.total_tokens, 40);
    assert.equal(group.prompt_tokens, 14);
    assert.equal(group.completion_tokens, 26);
    assert.equal(group.cached_tokens, 4);
    assert.equal(group.firstSeen, "2026-12-21T00:01:00Z");
    assert.equal(group.lastSeen, "2026-12-21T00:02:00Z");
  });

  it("expands an open failure group into its member rows in place", () => {
    const items = [
      trace({ id: "f1", session_id: "s", status_code: 500 }),
      trace({ id: "f2", session_id: "s", status_code: 500 }),
    ];
    const rows = buildRequestRows(items, true);
    const closed = flattenRequestRows(rows, new Set());
    assert.deepEqual(
      closed.map((row) => row.key),
      ["failure-group:s:500"],
    );
    const open = flattenRequestRows(rows, new Set(["failure-group:s:500"]));
    assert.deepEqual(
      open.map((row) => (row.kind === "group" ? `group:${row.isOpen}` : `${row.item.id}:${row.groupedChild}`)),
      ["group:true", "f1:true", "f2:true"],
    );
  });

  it("turns upstream calls into grouped child lines except in the routing view", () => {
    const child = trace({ id: "child" });
    const parent = trace({ id: "parent", upstream_calls: [child] });
    const rows = buildRequestRows([parent], false);
    const normal = flattenRequestRows(rows, new Set());
    assert.deepEqual(
      normal.map((row) => (row.kind === "item" ? `${row.item.id}:${row.groupedChild}:${row.childRole}` : row.key)),
      ["parent:false:", "child:true:upstream"],
    );
    const routing = flattenRequestRows(rows, new Set(), "routing");
    assert.deepEqual(
      routing.map((row) => (row.kind === "item" ? row.item.id : row.key)),
      ["parent"],
    );
  });

  it("keeps failure-group children and their upstream calls behind the open group", () => {
    const child = trace({ id: "child" });
    const items = [
      trace({ id: "f1", session_id: "s", status_code: 500, upstream_calls: [child] }),
      trace({ id: "f2", session_id: "s", status_code: 500 }),
    ];
    const flat = flattenRequestRows(buildRequestRows(items, true), new Set(["failure-group:s:500"]));
    assert.deepEqual(
      flat.map((row) => (row.kind === "item" ? row.key : row.key)),
      [
        "failure-group:s:500",
        "group:failure-group:s:500:f1",
        "group:failure-group:s:500:child:f1:child",
        "group:failure-group:s:500:f2",
      ],
    );
  });
});
