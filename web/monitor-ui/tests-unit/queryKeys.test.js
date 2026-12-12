import assert from "node:assert/strict";
import { describe, it } from "node:test";

import { keyBelongsTo, queryKeys } from "../src/lib/queryKeys.ts";

describe("queryKeys", () => {
  it("keeps the key shape stable", () => {
    assert.deepEqual(queryKeys.traces.all, ["traces"]);
    assert.deepEqual(queryKeys.traces.detail("t1"), ["traces", "detail", "t1"]);
  });

  it("sorts filters so the same filters produce the same key", () => {
    assert.deepEqual(queryKeys.traces.list({ model: "gpt-5", status: "failed" }), queryKeys.traces.list({ status: "failed", model: "gpt-5" }));
  });

  it("drops empty filters", () => {
    assert.deepEqual(queryKeys.traces.list({ model: "", status: undefined, page: 1 }), ["traces", "list", { page: "1" }]);
  });

  it("joins array filters", () => {
    assert.deepEqual(queryKeys.traces.list({ harness: ["codex", "claude-code"] }), ["traces", "list", { harness: "codex,claude-code" }]);
  });

  it("recognises the resource of a key", () => {
    assert.equal(keyBelongsTo(queryKeys.traces.detail("t1"), "traces"), true);
    assert.equal(keyBelongsTo(queryKeys.sessions.list(), "traces"), false);
  });
});
