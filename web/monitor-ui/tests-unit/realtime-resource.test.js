import assert from "node:assert/strict";
import { describe, it } from "node:test";

import { matchingResourceKeys, resourceURLPrefix } from "../src/lib/realtime.ts";

describe("record-scoped realtime invalidation", () => {
  it("maps a kind and id to the detail URL prefix", () => {
    assert.equal(resourceURLPrefix("trace", "t-1"), "/api/traces/t-1");
    assert.equal(resourceURLPrefix("session", "s 1"), "/api/sessions/s%201");
    assert.equal(resourceURLPrefix("model", "gpt-5"), "/api/models/gpt-5");
    assert.equal(resourceURLPrefix("channel", "c-1"), "/api/channels/c-1");
  });

  it("is empty for an unknown kind or a missing id", () => {
    assert.equal(resourceURLPrefix("widget", "1"), "");
    assert.equal(resourceURLPrefix("trace", ""), "");
    assert.equal(resourceURLPrefix("", "1"), "");
  });

  it("matches only the exact detail key, not its sub-resources", () => {
    const keys = [
      ["GET", "/api/traces/t-1", "t-1"],
      ["GET", "/api/traces/t-1/steps", "t-1"],
      ["GET", "/api/traces/t-2", "t-2"],
      ["GET", "/api/traces?limit=50", "traces"],
      ["POST", "/api/traces/t-1/reparse"],
    ];
    assert.deepEqual(matchingResourceKeys(keys, "trace", "t-1"), [["GET", "/api/traces/t-1", "t-1"]]);
  });

  it("ignores query strings and trailing slashes", () => {
    assert.deepEqual(matchingResourceKeys([["GET", "/api/traces/t-1?window=7d", "t-1"]], "trace", "t-1"), [
      ["GET", "/api/traces/t-1?window=7d", "t-1"],
    ]);
    assert.deepEqual(matchingResourceKeys([["GET", "/api/traces/t-1/", "t-1"]], "trace", "t-1"), [
      ["GET", "/api/traces/t-1/", "t-1"],
    ]);
  });

  it("returns nothing for a topic-only change", () => {
    assert.deepEqual(matchingResourceKeys([["GET", "/api/traces/t-1", "t-1"]], "", ""), []);
  });
});
