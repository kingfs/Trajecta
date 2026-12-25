import assert from "node:assert/strict";
import { describe, it } from "node:test";

import { apiPaths } from "../src/lib/api.ts";
import {
  activeUsageFilters,
  buildUsageTrafficLink,
  buildUsageTrafficLinkForLabel,
  clearUsageFilters,
  EMPTY_USAGE_FILTERS,
  formatUsagePercent,
  removeUsageFilter,
  setUsageFilter,
  USAGE_PAGE_SIZE,
  usageFiltersActive,
  usageHotspotRows,
} from "../src/features/overview/usageQuality.ts";
import { usageQualitySchema } from "../src/lib/api/schemas.ts";

const NOW = "2026-12-25T14:28:25Z";

const summary = {
  request_count: 12,
  success_request: 11,
  failed_request: 1,
  success_rate: 91.67,
  total_tokens: 1200,
  avg_ttft_ms: 180,
  avg_duration_ms: 950,
  p95_ttft_ms: 400,
  p95_duration_ms: 1500,
  current_rpm: 2,
  current_tpm: 300,
  avg_rpm: 1.5,
  avg_tpm: 200,
  peak_rpm: 5,
  peak_tpm: 900,
  rates_sampled_at: NOW,
};

const item = {
  label: "/v1/chat/completions",
  request_count: 10,
  success_request: 9,
  failed_request: 1,
  success_rate: 90,
  total_tokens: 1000,
  avg_ttft_ms: 200,
  avg_duration_ms: 900,
  p95_ttft_ms: 400,
  p95_duration_ms: 1500,
  request_share: 83.33,
  token_share: 91,
};

const timelineItem = {
  time: "2026-12-25T14:00:00Z",
  request_count: 2,
  success_request: 2,
  failed_request: 0,
  success_rate: 100,
  total_tokens: 200,
  avg_ttft_ms: 150,
  avg_duration_ms: 800,
};

const hotspots = {
  requests: [{ label: "/v1/chat/completions", request_count: 10 }],
  tokens: [{ label: "/v1/chat/completions", total_tokens: 1000 }],
  failures: [{ label: "/v1/messages", failed_request: 2 }],
  latency: [{ label: "/v1/messages", p95_duration_ms: 2400 }],
};

function payload(overrides = {}) {
  return {
    dimension: "endpoint",
    window: "today",
    since: "2026-12-24T14:28:25Z",
    until: NOW,
    refreshed_at: NOW,
    filters: { model: "", provider: "", endpoint: "" },
    summary,
    items: [item],
    page: 1,
    page_size: 20,
    total: 1,
    total_pages: 1,
    has_more: false,
    timeline: [timelineItem],
    hotspots,
    ...overrides,
  };
}

describe("usage quality API schema", () => {
  it("parses the frozen contract response for all three dimensions", () => {
    for (const [dimension, path] of [
      ["endpoint", apiPaths.usageEndpoints],
      ["model", apiPaths.usageModels],
      ["provider", apiPaths.usageProviders],
    ]) {
      assert.match(path, /^\/api\/usage\/(endpoints|models|providers)$/);
      const parsed = usageQualitySchema.parse(payload({ dimension }));
      assert.equal(parsed.dimension, dimension);
      assert.equal(parsed.items[0].label, "/v1/chat/completions");
      assert.equal(parsed.hotspots.latency[0].p95_duration_ms, 2400);
      assert.equal(parsed.timeline[0].success_rate, 100);
    }
  });

  it("accepts an all-window response without since and without sampled rates", () => {
    const { since: _since, ...noSince } = payload({ window: "all" });
    const { rates_sampled_at: _sampledAt, ...summaryWithoutRates } = summary;
    const parsed = usageQualitySchema.parse({ ...noSince, summary: summaryWithoutRates });
    assert.equal(parsed.window, "all");
    assert.equal(parsed.since, undefined);
    assert.equal(parsed.summary.rates_sampled_at, undefined);
  });

  it("accepts empty items, timeline and hotspot lists", () => {
    const parsed = usageQualitySchema.parse(
      payload({
        items: [],
        timeline: [],
        total: 0,
        total_pages: 0,
        hotspots: { requests: [], tokens: [], failures: [], latency: [] },
      }),
    );
    assert.deepEqual(parsed.items, []);
    assert.equal(parsed.total_pages, 0);
  });

  it("rejects a wrong dimension, a missing item metric and a nullable items list", () => {
    assert.throws(() => usageQualitySchema.parse(payload({ dimension: "tenant" })));
    assert.throws(() => usageQualitySchema.parse(payload({ items: [{ ...item, request_count: "10" }] })));
    assert.throws(() => usageQualitySchema.parse(payload({ items: null })));
    assert.throws(() => usageQualitySchema.parse({ ...payload(), hotspots: { ...hotspots, latency: [{ label: "x" }] } }));
  });
});

describe("usage quality formatting and filters", () => {
  it("formats percentages with one decimal and a safe zero", () => {
    assert.equal(formatUsagePercent(90), "90.0%");
    assert.equal(formatUsagePercent(83.33), "83.3%");
    assert.equal(formatUsagePercent(0), "0.0%");
    assert.equal(formatUsagePercent(undefined), "0.0%");
    assert.equal(formatUsagePercent("not a number"), "0.0%");
  });

  it("lists active filters in a stable order and trims values", () => {
    const filters = { model: " gpt-5 ", provider: "", endpoint: "/v1/chat/completions" };
    assert.equal(usageFiltersActive(filters), true);
    assert.deepEqual(activeUsageFilters(filters), [
      { dimension: "endpoint", value: "/v1/chat/completions" },
      { dimension: "model", value: "gpt-5" },
    ]);
    assert.equal(usageFiltersActive(EMPTY_USAGE_FILTERS), false);
  });

  it("sets, toggles and clears a dimension filter", () => {
    let filters = clearUsageFilters();
    filters = setUsageFilter(filters, "endpoint", " /v1/chat/completions ");
    assert.deepEqual(filters, { model: "", provider: "", endpoint: "/v1/chat/completions" });
    // A blank label cannot be isolated by the API, so it is a no-op.
    assert.deepEqual(setUsageFilter(filters, "model", "  "), filters);
    // Clicking the active value toggles the filter off.
    assert.deepEqual(setUsageFilter(filters, "endpoint", "/v1/chat/completions"), EMPTY_USAGE_FILTERS);
    filters = setUsageFilter(filters, "model", "gpt-5");
    assert.deepEqual(removeUsageFilter(filters, "endpoint"), { model: "gpt-5", provider: "", endpoint: "" });
    assert.deepEqual(clearUsageFilters(), EMPTY_USAGE_FILTERS);
    // Clearing returns a fresh object rather than the shared empty constant.
    assert.notEqual(clearUsageFilters(), EMPTY_USAGE_FILTERS);
  });

  it("builds traffic links with the same slice and omits the default window", () => {
    assert.equal(USAGE_PAGE_SIZE, 20);
    assert.equal(buildUsageTrafficLink({}), "/traces");
    assert.equal(buildUsageTrafficLink({ endpoint: "/v1/chat/completions" }), "/traces?q=%2Fv1%2Fchat%2Fcompletions");
    assert.equal(buildUsageTrafficLink({ model: "gpt-5", provider: "openai" }), "/traces?model=gpt-5&provider=openai");
    assert.equal(
      buildUsageTrafficLink({ endpoint: "/v1/messages", model: "claude-sonnet-4-5", provider: "anthropic" }, "7d"),
      "/traces?q=%2Fv1%2Fmessages&model=claude-sonnet-4-5&provider=anthropic&window=7d",
    );
    assert.equal(buildUsageTrafficLink({ provider: "openai" }, "all"), "/traces?provider=openai&window=all");
    assert.equal(buildUsageTrafficLink({ provider: "openai" }, "today"), "/traces?provider=openai");
    assert.equal(buildUsageTrafficLinkForLabel("provider", " openai ", "30d"), "/traces?provider=openai&window=30d");
    assert.equal(buildUsageTrafficLinkForLabel("endpoint", "   ", "7d"), "/traces?window=7d");
  });

  it("normalises each hotspot list to its own metric", () => {
    assert.deepEqual(usageHotspotRows("requests", hotspots), [{ label: "/v1/chat/completions", value: 10 }]);
    assert.deepEqual(usageHotspotRows("tokens", hotspots), [{ label: "/v1/chat/completions", value: 1000 }]);
    assert.deepEqual(usageHotspotRows("failures", hotspots), [{ label: "/v1/messages", value: 2 }]);
    assert.deepEqual(usageHotspotRows("latency", hotspots), [{ label: "/v1/messages", value: 2400 }]);
  });
});
