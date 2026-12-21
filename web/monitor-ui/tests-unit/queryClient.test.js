/*
 * The QueryClient defaults are deliberate. Retry and staleTime are policies
 * rather than constants now, so they are asserted through the exported
 * functions as well as through the client the console actually installs: a
 * change to either shows up as a slow, retrying or flickering console rather
 * than as a failure, which is exactly the kind of regression that goes
 * unnoticed.
 */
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
    assert.equal(shouldRetry(0, undefined), false);
  });
});

describe("staleTime by domain", () => {
  it("keeps live samples fresh", () => {
    assert.equal(staleTimeForURL("/api/system/host?window=60"), 0);
    assert.equal(staleTimeForURL("/api/events?limit=20"), 0);
    assert.equal(staleTimeForURL("/api/analysis?limit=50"), 0);
  });

  it("treats the real overview read as a list window", () => {
    // OverviewPage, LivePage and the health panel all call `/api/overview`
    // with a window and section selection; it is pushed by the traffic topic,
    // so the default list window still deduplicates those mounts.
    assert.equal(staleTimeForURL("/api/overview?window=7d&sections=traffic"), 10_000);
    assert.equal(staleTimeForURL("/api/overview?window=all&sections=health"), 10_000);
    assert.equal(staleTimeForURL("/api/overview?live=0&window=7d"), 10_000);
  });

  it("reserves the realtime window for the planned overview live flag and drops the dead path", () => {
    // No current caller sends `live=1`; the live console reads the plain
    // windowed URL. The flag is reserved for the UI redesign's live mode.
    assert.equal(staleTimeForURL("/api/overview?live=1"), 0);
    assert.equal(staleTimeForURL("/api/overview?window=7d&sections=traffic&live=1"), 0);
    // The retired `/api/overview/live` path never existed; do not keep it
    // alive as a special case now that live mode is a query parameter.
    assert.equal(staleTimeForURL("/api/overview/live"), 10_000);
  });

  it("keeps the shared event summary deduplicated across mounts", () => {
    // The rail and the page both mount this URL; a zero window would let the
    // second mount issue the same request again. The events topic invalidates
    // it on a write, so no polling interval is lost by keeping the list window.
    assert.equal(staleTimeForURL("/api/events/summary?window=all"), 10_000);
  });

  it("lists are 10s and details 30s", () => {
    assert.equal(staleTimeForURL("/api/traces?limit=50"), 10_000);
    assert.equal(staleTimeForURL("/api/sessions?window=7d"), 10_000);
    assert.equal(staleTimeForURL("/api/traces/abc"), 30_000);
    assert.equal(staleTimeForURL("/api/sessions/abc/"), 30_000);
  });

  it("static catalogs are five minutes", () => {
    assert.equal(staleTimeForURL("/api/catalog/providers"), 300_000);
    assert.equal(staleTimeForURL("/api/plugins"), 300_000);
    assert.equal(staleTimeForURL("/api/about"), 300_000);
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

  it("keeps cached pages long enough to make navigating back instant", () => {
    const client = createQueryClient();
    const { staleTime, gcTime } = client.getDefaultOptions().queries;
    assert.equal(typeof staleTime, "function");
    assert.ok(gcTime > 0, "gcTime must be positive or remounting blanks the page");
  });
});
