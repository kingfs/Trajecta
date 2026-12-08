/*
 * Unit tests for the channel pages' projections.
 *
 * The card grid and the dry-run funnel are pure derivations over two payloads
 * (`/api/channels` + `/api/upstreams`, and `/api/routing/inspect`). These tests
 * pin the rules that a browser test would only ever sample: which health wins
 * when a channel has several route targets, which measurement a card may call
 * "latency", the funnel's ordering (excluded first), the single selected marker,
 * and the fact that a dry run must never claim a sticky HIT/MISS.
 */
import assert from "node:assert/strict";
import { describe, it } from "node:test";

import {
  CARD_MODEL_LIMIT,
  RETRY_BUDGET_SECONDS,
  channelCardHealth,
  channelCardMetrics,
  channelModelChips,
  channelProtocols,
  deriveFunnel,
  funnelCandidate,
  healthBadgeTone,
  healthLabelKey,
  isChannelTarget,
  liveTargetsForChannel,
  orderFunnelCandidates,
  thresholdSignals,
  worstHealthState,
} from "../src/lib/channelPages.js";

function channel(overrides = {}) {
  return {
    id: "chan-1",
    name: "Primary",
    enabled: true,
    last_probe_status: "",
    interfaces: [],
    models_usage: [],
    summary: {},
    priority: 100,
    ...overrides,
  };
}

function target(overrides = {}) {
  return {
    id: "chan-1:default",
    health_state: "healthy",
    latency_fast_ms: 320,
    error_rate: 0.02,
    inflight: 1,
    ...overrides,
  };
}

describe("channel-to-target matching", () => {
  it("matches the default credential and any other credential of the channel", () => {
    assert.equal(isChannelTarget("chan-1:default", "chan-1"), true);
    assert.equal(isChannelTarget("chan-1:credential-2", "chan-1"), true);
  });

  it("does not match a channel whose id is a prefix of another", () => {
    assert.equal(isChannelTarget("chan-10:default", "chan-1"), false);
    assert.equal(isChannelTarget("", "chan-1"), false);
  });

  it("selects only the channel's targets", () => {
    const items = [target(), { id: "chan-2:default" }];
    assert.deepEqual(liveTargetsForChannel(items, "chan-1").map((item) => item.id), ["chan-1:default"]);
    assert.deepEqual(liveTargetsForChannel(null, "chan-1"), []);
  });
});

describe("health vocabulary", () => {
  it("maps every router state to a locale key and a badge tone", () => {
    for (const state of ["healthy", "degraded", "probation", "open"]) {
      assert.ok(healthLabelKey(state));
      assert.notEqual(healthBadgeTone(state), "default");
    }
    assert.equal(healthLabelKey("unknown-state"), null);
    assert.equal(healthBadgeTone("unknown-state"), "default");
  });

  it("picks the worst state, not the first or the last", () => {
    assert.equal(worstHealthState(["healthy", "open", "degraded"]), "open");
    assert.equal(worstHealthState(["degraded", "healthy"]), "degraded");
    assert.equal(worstHealthState([]), "");
    assert.equal(worstHealthState(["nonsense", "probation"]), "probation");
  });
});

describe("card health", () => {
  it("reports disabled before any live state", () => {
    const health = channelCardHealth(channel({ enabled: false }), [target({ health_state: "open" })]);
    assert.equal(health.state, "disabled");
    assert.equal(health.live, false);
  });

  it("prefers live router state over the last probe", () => {
    const health = channelCardHealth(channel({ last_probe_status: "success" }), [target({ health_state: "degraded" })]);
    assert.equal(health.state, "degraded");
    assert.equal(health.live, true);
    assert.equal(health.tone, "warning");
  });

  it("labels a probe verdict as a probe verdict when no snapshot exists", () => {
    assert.deepEqual(channelCardHealth(channel({ last_probe_status: "success" })), {
      state: "probe_ok",
      labelKey: "channels.health.probeOk",
      tone: "success",
      live: false,
    });
    assert.equal(channelCardHealth(channel({ last_probe_status: "failed" })).state, "probe_failed");
    assert.equal(channelCardHealth(channel()).state, "unprobed");
  });
});

describe("card content", () => {
  it("lists protocol surfaces with their locale keys", () => {
    const surfaces = channelProtocols(channel({ interfaces: ["chat_completions", "native_responses", "unknown_surface"] }));
    assert.deepEqual(surfaces.map((surface) => surface.id), ["chat_completions", "native_responses"]);
    assert.equal(surfaces[0].labelKey, "providers.interfaceChat");
  });

  it("shows the busiest enabled models first and collapses the rest into +n", () => {
    const chips = channelModelChips(channel({
      models_usage: [
        { model: "b-model", enabled: true, summary: { request_count: 10 } },
        { model: "a-model", enabled: true, summary: { request_count: 50 } },
        { model: "disabled-model", enabled: false, summary: { request_count: 99 } },
        { model: "c-model", enabled: true, summary: { request_count: 5 } },
        { model: "d-model", enabled: true, summary: { request_count: 1 } },
      ],
    }));
    assert.equal(CARD_MODEL_LIMIT, 3);
    assert.deepEqual(chips.chips.map((chip) => chip.id), ["a-model", "b-model", "c-model"]);
    assert.deepEqual(chips.extra, ["d-model"]);
    assert.equal(chips.total, 4);
  });

  it("labels live and window measurements by their source", () => {
    const live = channelCardMetrics(channel({ summary: { avg_duration_ms: 900, request_count: 10, failed_request: 1 } }), [target()]);
    assert.equal(live.latency.sourceKey, "channels.metricSourceLive");
    assert.equal(live.latency.value, 320);
    assert.equal(live.errorRate.sourceKey, "channels.metricSourceLive");
    assert.equal(live.errorRate.value, 0.02);
    assert.equal(live.inflight, 1);

    const windowOnly = channelCardMetrics(channel({ summary: { avg_duration_ms: 900, request_count: 10, failed_request: 1 } }), []);
    assert.equal(windowOnly.latency.sourceKey, "channels.metricSourceWindow");
    assert.equal(windowOnly.latency.value, 900);
    assert.equal(windowOnly.errorRate.sourceKey, "channels.metricSourceWindow");
    assert.equal(windowOnly.errorRate.value, 0.1);
    assert.equal(windowOnly.inflight, null);

    const noData = channelCardMetrics(channel(), []);
    assert.equal(noData.latency.value, null);
    assert.equal(noData.errorRate.value, null);
    assert.equal(noData.latency.sourceKey, "");
  });
});

describe("live threshold bullets", () => {
  it("resolves each signal against the router's thresholds", () => {
    const signals = thresholdSignals({
      target: { error_rate: 0.2, timeout_rate: 0.02, ttft_fast_ms: 600, ttft_slow_ms: 400 },
      health_thresholds: {
        error_rate_degraded: 0.15,
        error_rate_open: 0.35,
        timeout_rate_degraded: 0.1,
        timeout_rate_open: 0.25,
        ttft_degraded_ratio: 1.5,
      },
    });
    assert.deepEqual(signals.map((signal) => signal.id), ["errorRate", "timeoutRate", "ttftRatio"]);
    assert.equal(signals[0].state, "degraded");
    assert.equal(signals[0].degraded, 0.15);
    assert.equal(signals[0].open, 0.35);
    assert.equal(signals[1].state, "healthy");
    // 600/400 = 1.5, which reaches the degraded ratio exactly.
    assert.equal(signals[2].value, 1.5);
    assert.equal(signals[2].state, "degraded");
  });

  it("degrades to an unknown state when the payload has no thresholds", () => {
    const signals = thresholdSignals({});
    assert.equal(signals[0].state, "unknown");
    assert.equal(signals[0].value, 0);
  });
});

describe("dry-run funnel", () => {
  const NOW = new Date("2026-01-01T00:00:00Z").getTime();

  function payload(candidates, plan = {}, extra = {}) {
    return {
      request: { endpoint: "chat_completions", model: "gpt-5", stream: true, tools: true },
      result: { plan: { execution_mode: "proxy_pass", upstream_endpoint: "chat_completions", selected_candidate_id: "c-openai", ...plan }, candidates },
      sticky_dry_run: true,
      ...extra,
    };
  }

  const candidates = [
    { candidate_id: "c-zai", route_target_id: "zai:default", channel_id: "zai", upstream_model: "gpt-5", execution_mode: "proxy_pass", upstream_endpoint: "chat_completions", selectable: false, selected: false, reason: "requires_responses", filter_reason: "unsupported_path", rank: 0, health_state: "healthy", model_health_state: "healthy", circuit_open: false, available_at: null, routing_score: 0 },
    { candidate_id: "c-openai", route_target_id: "openai:default", channel_id: "openai", upstream_model: "gpt-5", execution_mode: "proxy_pass", upstream_endpoint: "chat_completions", selectable: true, selected: true, reason: "selected", filter_reason: "", rank: 1, health_state: "healthy", model_health_state: "healthy", circuit_open: false, available_at: null, routing_score: 0.42 },
    { candidate_id: "c-azure", route_target_id: "azure:default", channel_id: "azure", upstream_model: "gpt-5", execution_mode: "proxy_pass", upstream_endpoint: "chat_completions", selectable: true, selected: false, reason: "selected", filter_reason: "", rank: 2, health_state: "degraded", model_health_state: "healthy", circuit_open: false, available_at: "2026-01-01T00:00:12Z", routing_score: 0.61 },
  ];

  it("keeps every candidate and puts the excluded ones first", () => {
    const funnel = deriveFunnel(payload(candidates), NOW);
    assert.deepEqual(funnel.candidates.map((candidate) => candidate.id), ["c-zai", "c-openai", "c-azure"]);
    assert.deepEqual(funnel.counts, { total: 3, selectable: 2, excluded: 1 });
  });

  it("orders selectable candidates best-score-first", () => {
    assert.deepEqual(orderFunnelCandidates([
      { selectable: true, score: 0.8, rank: 2, target: "b" },
      { selectable: true, score: 0.2, rank: 1, target: "a" },
    ]).map((candidate) => candidate.target), ["a", "b"]);
  });

  it("marks exactly one selected target", () => {
    const funnel = deriveFunnel(payload(candidates), NOW);
    assert.equal(funnel.candidates.filter((candidate) => candidate.selected).length, 1);
    assert.equal(funnel.selectedCandidate.id, "c-openai");
  });

  it("reports the wait before a filtered candidate may recover", () => {
    const funnel = deriveFunnel(payload(candidates), NOW);
    const azure = funnel.candidates.find((candidate) => candidate.id === "c-azure");
    assert.equal(azure.availableInSeconds, 12);
    assert.equal(azure.healthState, "degraded");
  });

  it("maps filter reasons to translator keys but keeps the raw rule", () => {
    const funnel = deriveFunnel(payload(candidates), NOW);
    const excluded = funnel.candidates[0];
    assert.equal(excluded.filterReason, "unsupported_path");
    assert.equal(excluded.filterReasonKey, "channels.funnel.filter.unsupportedPath");
    assert.equal(excluded.reasonKey, "channels.funnel.reason.requiresResponses");
  });

  it("states the sticky dry-run note only when the backend declares it", () => {
    assert.equal(deriveFunnel(payload(candidates), NOW).stickyDryRun, true);
    const older = payload(candidates);
    delete older.sticky_dry_run;
    assert.equal(deriveFunnel(older, NOW).stickyDryRun, false);
  });

  it("carries the proxy retry budget and never invents retries", () => {
    const funnel = deriveFunnel(payload(candidates), NOW);
    assert.equal(funnel.retryBudgetSeconds, RETRY_BUDGET_SECONDS);
    assert.equal(RETRY_BUDGET_SECONDS, 30);
  });

  it("renders a documented rejection with no plan", () => {
    const funnel = deriveFunnel({ request: { model: "gpt-5" }, error: "no matching route" }, NOW);
    assert.equal(funnel.error, "no matching route");
    assert.deepEqual(funnel.candidates, []);
    assert.equal(funnel.selectedCandidate, null);
    assert.equal(funnel.counts.total, 0);
  });

  it("degrades an empty payload instead of throwing", () => {
    const funnel = deriveFunnel(null, NOW);
    assert.equal(funnel.request.model, "");
    assert.equal(funnel.stickyDryRun, false);
    assert.deepEqual(funnel.candidates, []);
  });

  it("normalises one candidate without an index collision", () => {
    const candidate = funnelCandidate({ channel_id: "openai" }, 3, NOW);
    assert.equal(candidate.target, "openai");
    assert.equal(candidate.id, "openai");
    assert.equal(candidate.score, 0);
    assert.equal(candidate.availableInSeconds, null);
  });
});
