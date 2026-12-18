import assert from "node:assert/strict";
import { describe, it } from "node:test";

import { ApiError, apiErrorFromResponse } from "../src/lib/api/errors.ts";

describe("apiErrorFromResponse", () => {
  it("keeps a legacy string error as the message", () => {
    const error = apiErrorFromResponse(400, { error: "invalid channel payload" });
    assert.equal(error.message, "invalid channel payload");
    assert.equal(error.code, "unknown");
    assert.equal(error.status, 400);
  });

  it("reads the structured envelope", () => {
    const error = apiErrorFromResponse(413, {
      error: { code: "request_body_too_large", message: "too large", details: { limit_bytes: 10 } },
    });
    assert.equal(error.code, "request_body_too_large");
    assert.equal(error.message, "too large");
    assert.deepEqual(error.details, { limit_bytes: 10 });
  });

  it("reads the transitional top-level code", () => {
    const error = apiErrorFromResponse(404, { error: "no such trace", code: "not_found" });
    assert.equal(error.code, "not_found");
    assert.equal(error.message, "no such trace");
  });

  it("falls back to error_text", () => {
    const error = apiErrorFromResponse(500, { error_text: "boom" });
    assert.equal(error.message, "boom");
  });

  it("never has an empty message", () => {
    const error = apiErrorFromResponse(503, {});
    assert.equal(error.message, "request failed: 503");
  });

  it("is a real Error with payload and status", () => {
    const payload = { error: { code: "forbidden", message: "no" } };
    const error = apiErrorFromResponse(403, payload);
    assert.ok(error instanceof Error);
    assert.ok(error instanceof ApiError);
    assert.equal(error.status, 403);
    assert.equal(error.payload, payload);
  });
});
