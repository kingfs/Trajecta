/*
 * The live page's derived numbers.
 *
 * The page is called 实时, so a wrong percentile or an invented glyph is a false
 * reading of a running system. These tests pin the small pieces of arithmetic:
 * they must handle an empty page (a quiet proxy is normal), a single sample, the
 * boundary of a histogram bucket, and a row whose timings were not recorded.
 */
import assert from "node:assert/strict";
import { describe, it } from "node:test";

import {
  durationStats,
  eventCategoryTone,
  histogram,
  isFailedRow,
  percentile,
  requestShape,
  rowsSince,
  sumInflight,
} from "../src/routes/live-metrics.ts";

describe("percentile", () => {
  it("returns zero for an empty or unusable sample instead of NaN", () => {
    assert.equal(percentile([], 0.5), 0);
    assert.equal(percentile([null, undefined, "x", -4, Number.NaN], 0.95), 0);
  });

  it("uses nearest rank over the sorted sample", () => {
    assert.equal(percentile([100], 0.5), 100);
    assert.equal(percentile([100], 0.95), 100);
    assert.equal(percentile([1, 2, 3, 4], 0.5), 2);
    assert.equal(percentile([1, 2, 3, 4], 0.95), 4);
    // Unsorted input must be sorted, not trusted.
    assert.equal(percentile([400, 100, 300, 200], 0.25), 100);
  });

  it("clamps a ratio outside 0..1", () => {
    assert.equal(percentile([10, 20], -1), 10);
    assert.equal(percentile([10, 20], 4), 20);
  });
});

describe("durationStats", () => {
  it("reports p50, p95 and the sample size the strip is over", () => {
    const stats = durationStats([
      { duration_ms: 100 },
      { duration_ms: 200 },
      { duration_ms: 300 },
      { duration_ms: 400 },
      { duration_ms: undefined },
    ]);
    assert.equal(stats.p50, 200);
    assert.equal(stats.p95, 400);
    assert.equal(stats.count, 4);
  });

  it("is zeroed for a page with no traffic", () => {
    assert.deepEqual(durationStats([]), { p50: 0, p95: 0, count: 0 });
  });
});

describe("histogram", () => {
  it("counts each value into the bucket it falls in", () => {
    const counts = histogram([0, 199, 200, 499, 500, 8000], [200, 500, 1000, 2000, 5000]);
    // <200, <500, <1000, <2000, <5000, >=5000
    assert.deepEqual(counts, [2, 2, 1, 0, 0, 1]);
  });

  it("ignores values that are not measured, rather than counting them as fast", () => {
    const counts = histogram([Number.NaN, -1, undefined, 250], [200, 1000]);
    assert.deepEqual(counts, [0, 1, 0]);
  });
});

describe("requestShape", () => {
  it("splits a streamed request into wait and generation", () => {
    assert.deepEqual(requestShape({ duration_ms: 1200, ttft_ms: 200 }), [200, 1000]);
  });

  it("draws a non-streamed request as one late byte", () => {
    assert.deepEqual(requestShape({ duration_ms: 300, ttft_ms: 300 }), [300, 0]);
    // A missing ttft is not zero: the whole duration was the wait.
    assert.deepEqual(requestShape({ duration_ms: 300 }), [300, 0]);
  });

  it("never draws negative time when ttft once exceeded the rounded duration", () => {
    assert.deepEqual(requestShape({ duration_ms: 100, ttft_ms: 140 }), [100, 0]);
  });

  it("has no shape for an unmeasured row", () => {
    assert.deepEqual(requestShape({}), []);
  });
});

describe("failure and in-flight helpers", () => {
  it("counts a non-2xx status and a recorded error text as a failure", () => {
    assert.equal(isFailedRow({ status_code: 200 }), false);
    assert.equal(isFailedRow({ status_code: 429 }), true);
    assert.equal(isFailedRow({ status_code: 200, error: "stream broke" }), true);
    assert.equal(isFailedRow({}), false);
  });

  it("sums channel in-flight counts and ignores unusable ones", () => {
    assert.equal(sumInflight([{ inflight: 2 }, { inflight: 3 }, { inflight: "4" }, {}, { inflight: -1 }]), 9);
    assert.equal(sumInflight([]), 0);
    assert.equal(sumInflight(null), 0);
  });
});

describe("clearing the stream", () => {
  const items = [
    { recorded_at: "2026-12-08T03:00:00Z" },
    { recorded_at: "2026-12-08T03:00:05Z" },
    { recorded_at: "2026-12-08T03:00:10Z" },
  ];

  it("drops rows recorded before the clear and keeps the rest", () => {
    assert.deepEqual(rowsSince(items, "2026-12-08T03:00:05Z"), [{ recorded_at: "2026-12-08T03:00:10Z" }]);
  });

  it("shows everything when the instant is unusable", () => {
    assert.deepEqual(rowsSince(items, ""), items);
    assert.deepEqual(rowsSince(items, "not a date"), items);
  });
});

describe("event category tone", () => {
  it("treats exposure categories as danger and pressure categories as warning", () => {
    assert.equal(eventCategoryTone("credential_leak"), "danger");
    assert.equal(eventCategoryTone("rate_breach"), "warning");
    assert.equal(eventCategoryTone("routing_failure"), "warning");
    assert.equal(eventCategoryTone("rate_breach"), "warning");
    assert.equal(eventCategoryTone("something_else"), "default");
    assert.equal(eventCategoryTone(""), "default");
  });
});
