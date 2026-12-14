import assert from "node:assert/strict";
import { describe, it } from "node:test";

import { createQueryClient, shouldRetry, staleTimeForURL } from "../src/lib/queryClient.ts";

describe("retry policy", () => {
  it("never retries a 4xx", () => {
    for (const status of [400, 401, 403, 404, 409, 413, 429]) {
      assert.equal(shouldRetry(0, { status }), false, `status ${status} must not retry`);
    }
  });

  it("retries a 5xx twice", () => {
    assert.equal(shouldRetry(0, { status: 500 }), true);
    assert.equal(shouldRetry(1, { status: 503 }), true);
    assert.equal(shouldRetry(2, { status: 503 }), false);
  });

  it("does not retry an error without a status", () => {
    assert.equal(shouldRetry(0, new Error("network")), false);
    assert.equal(shouldRetry(0, null), false);
  });
});

describe("staleTime by domain", () => {
  it("keeps live samples fresh", () => {
    assert.equal(staleTimeForURL("/api/system/host?window=60"), 0);
    assert.equal(staleTimeForURL("/api/events?limit=20"), 0);
  });

  it("lists are 10s and details 30s", () => {
    assert.equal(staleTimeForURL("/api/traces?limit=50"), 10_000);
    assert.equal(staleTimeForURL("/api/traces/abc"), 30_000);
    assert.equal(staleTimeForURL("/api/sessions/abc/"), 30_000);
  });

  it("static catalogs are five minutes", () => {
    assert.equal(staleTimeForURL("/api/catalog/providers"), 300_000);
    assert.equal(staleTimeForURL("/api/plugins"), 300_000);
  });
});

describe("query client defaults", () => {
  it("wires the policy into the client", () => {
    const client = createQueryClient();
    const defaults = client.getDefaultOptions().queries;
    assert.equal(defaults.retry, shouldRetry);
    assert.equal(typeof defaults.staleTime, "function");
    assert.equal(defaults.refetchOnWindowFocus, false);
  });
});
