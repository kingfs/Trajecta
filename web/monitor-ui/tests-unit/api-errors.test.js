import assert from "node:assert/strict";
import { describe, it } from "node:test";

import { ApiError, apiErrorFromResponse } from "../src/lib/api/errors.ts";
import { downloadBlob, requestJSON } from "../src/lib/api.ts";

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

describe("requestJSON", () => {
  it("throws the normalised ApiError while keeping payload and status", async (t) => {
    const payload = { error: { code: "not_found", message: "no such trace", details: { trace_id: "abc" } } };
    t.mock.method(globalThis, "fetch", async () => ({
      ok: false,
      status: 404,
      json: async () => payload,
    }));
    await assert.rejects(requestJSON("/api/traces/abc"), (error) => {
      assert.ok(error instanceof ApiError);
      assert.equal(error.code, "not_found");
      assert.equal(error.message, "no such trace");
      assert.equal(error.status, 404);
      assert.deepEqual(error.details, { trace_id: "abc" });
      assert.equal(error.payload, payload);
      return true;
    });
  });

  it("still accepts the legacy string error envelope", async (t) => {
    t.mock.method(globalThis, "fetch", async () => ({
      ok: false,
      status: 400,
      json: async () => ({ error: "bad request" }),
    }));
    await assert.rejects(requestJSON("/api/anything"), { name: "ApiError", message: "bad request", status: 400, code: "unknown" });
  });
});

describe("downloadBlob", () => {
  it("throws the normalised ApiError for a failed download", async (t) => {
    const payload = { error: { code: "not_found", message: "no such trace", details: { trace_id: "abc" } } };
    t.mock.method(globalThis, "fetch", async () => ({
      ok: false,
      status: 404,
      json: async () => payload,
    }));
    await assert.rejects(downloadBlob("/api/traces/abc/download"), (error) => {
      assert.ok(error instanceof ApiError);
      assert.equal(error.code, "not_found");
      assert.equal(error.message, "no such trace");
      assert.equal(error.status, 404);
      assert.deepEqual(error.details, { trace_id: "abc" });
      assert.equal(error.payload, payload);
      return true;
    });
  });

  it("keeps the legacy string error message", async (t) => {
    t.mock.method(globalThis, "fetch", async () => ({
      ok: false,
      status: 500,
      json: async () => ({ error: "download failed" }),
    }));
    await assert.rejects(downloadBlob("/api/traces/abc/download"), {
      name: "ApiError",
      message: "download failed",
      status: 500,
      code: "unknown",
    });
  });
});
