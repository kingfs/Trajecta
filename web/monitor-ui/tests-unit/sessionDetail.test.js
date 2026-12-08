import assert from "node:assert/strict";
import { describe, it } from "node:test";

import {
  DEFAULT_SESSION_TAB,
  DEFAULT_UPSTREAM_TAB,
  REQUEST_FILTER_ALL,
  REQUEST_FILTER_FAILED,
  failureBarHeight,
  failureTimelineMax,
  filterModelNames,
  filterRequestRows,
  isFailedRequest,
  latestRequestPreview,
  normalizeSessionTab,
  normalizeUpstreamTab,
  requestFilterFromParam,
  requestFilterParam,
  requestTraceID,
  sessionTabParam,
  upstreamTabParam,
  upstreamThresholdChecks,
} from "../src/lib/sessionDetail.js";

/*
 * The session and upstream detail pages derive their request rows, their
 * 全部/仅失败 facet and their threshold verdicts from these helpers, so the
 * arithmetic a reader would check by hand is asserted here rather than through
 * the DOM: a stream that failed after a 200 status line still reads as a
 * failure, a missing preview never blanks the header, and a TTFT ratio has no
 * circuit breaker to report.
 */

function request(overrides = {}) {
  return {
    id: "trace-1",
    recorded_at: "2026-01-01T00:00:00Z",
    model: "gpt-5",
    provider: "openai",
    endpoint: "/v1/chat/completions",
    status_code: 200,
    duration_ms: 1200,
    ttft_ms: 200,
    total_tokens: 100,
    request_preview: "",
    ...overrides,
  };
}

describe("request failure verdict", () => {
  it("treats a 2xx status as success", () => {
    assert.equal(isFailedRequest(request()), false);
    assert.equal(isFailedRequest(request({ status_code: 204 })), false);
  });

  it("treats a non-2xx status as failure", () => {
    assert.equal(isFailedRequest(request({ status_code: 404 })), true);
    assert.equal(isFailedRequest(request({ status_code: 500 })), true);
    assert.equal(isFailedRequest(request({ status_code: 199 })), true);
    assert.equal(isFailedRequest(request({ status_code: 300 })), true);
  });

  it("treats a recorded error as failure even after a 200 status line", () => {
    assert.equal(isFailedRequest(request({ status_code: 200, error: "stream aborted" })), true);
  });

  it("treats a missing status as failure and a missing row as no verdict", () => {
    assert.equal(isFailedRequest(request({ status_code: undefined })), true);
    assert.equal(isFailedRequest(null), false);
  });
});

describe("request row identity", () => {
  it("addresses a list row by id and a timeline row by trace_id", () => {
    assert.equal(requestTraceID({ id: "list-id" }), "list-id");
    assert.equal(requestTraceID({ trace_id: "timeline-id" }), "timeline-id");
  });

  it("prefers the list id when both are present", () => {
    assert.equal(requestTraceID({ id: "list-id", trace_id: "timeline-id" }), "list-id");
  });

  it("returns an empty string for a row without an id", () => {
    assert.equal(requestTraceID({}), "");
    assert.equal(requestTraceID(null), "");
  });
});

describe("request facet", () => {
  const rows = [
    request({ id: "ok", status_code: 200 }),
    request({ id: "bad", status_code: 500 }),
    request({ id: "aborted", status_code: 200, error: "aborted" }),
  ];

  it("keeps every row on 全部", () => {
    assert.equal(filterRequestRows(rows, REQUEST_FILTER_ALL), rows);
  });

  it("keeps only failures on 仅失败", () => {
    assert.deepEqual(
      filterRequestRows(rows, REQUEST_FILTER_FAILED).map((item) => item.id),
      ["bad", "aborted"],
    );
  });

  it("round-trips the facet through the query string", () => {
    assert.equal(requestFilterFromParam("failed"), REQUEST_FILTER_FAILED);
    assert.equal(requestFilterFromParam(""), REQUEST_FILTER_ALL);
    assert.equal(requestFilterFromParam("nonsense"), REQUEST_FILTER_ALL);
    assert.equal(requestFilterParam(REQUEST_FILTER_FAILED), "failed");
    assert.equal(requestFilterParam(REQUEST_FILTER_ALL), "");
  });
});

describe("header preview", () => {
  it("takes the newest non-empty preview from the newest-first list", () => {
    const rows = [
      request({ request_preview: "" }),
      request({ request_preview: "second" }),
      request({ request_preview: "first" }),
    ];
    assert.equal(latestRequestPreview(rows), "second");
  });

  it("skips a newest request recorded without a preview", () => {
    const rows = [
      request({ request_preview: "" }),
      request({ request_preview: "" }),
      request({ request_preview: "older" }),
    ];
    assert.equal(latestRequestPreview(rows), "older");
  });

  it("has no preview when no request carries one", () => {
    assert.equal(latestRequestPreview([request(), request()]), "");
    assert.equal(latestRequestPreview([]), "");
  });
});

describe("tab vocabulary", () => {
  it("defaults the session page to the trajectory", () => {
    assert.equal(normalizeSessionTab(""), DEFAULT_SESSION_TAB);
    assert.equal(DEFAULT_SESSION_TAB, "trajectory");
  });

  it("translates the three retired session tabs onto 请求", () => {
    for (const legacy of ["timeline", "traces", "audit"]) {
      assert.equal(normalizeSessionTab(legacy), "requests", legacy);
    }
  });

  it("falls back to the default for an unknown session tab", () => {
    assert.equal(normalizeSessionTab("nonsense"), DEFAULT_SESSION_TAB);
  });

  it("keeps the default tab out of the address", () => {
    assert.equal(sessionTabParam(DEFAULT_SESSION_TAB), "");
    assert.equal(sessionTabParam("requests"), "requests");
  });

  it("defaults the upstream page to the overview and keeps it out of the address", () => {
    assert.equal(normalizeUpstreamTab(""), DEFAULT_UPSTREAM_TAB);
    assert.equal(DEFAULT_UPSTREAM_TAB, "overview");
    assert.equal(normalizeUpstreamTab("nonsense"), DEFAULT_UPSTREAM_TAB);
    assert.equal(upstreamTabParam(DEFAULT_UPSTREAM_TAB), "");
    assert.equal(upstreamTabParam("failures"), "failures");
  });
});

describe("upstream threshold checks", () => {
  const thresholds = {
    error_rate_degraded: 0.05,
    error_rate_open: 0.2,
    timeout_rate_degraded: 0.02,
    timeout_rate_open: 0.1,
    ttft_degraded_ratio: 1.5,
  };

  it("reports the three measured rows in reading order", () => {
    const checks = upstreamThresholdChecks({}, thresholds);
    assert.deepEqual(
      checks.map((check) => check.id),
      ["error_rate", "timeout_rate", "ttft_ratio"],
    );
  });

  it("resolves a healthy measurement below the degraded line", () => {
    const [errorRate] = upstreamThresholdChecks({ error_rate: 0.001 }, thresholds);
    assert.equal(errorRate.state, "healthy");
    assert.equal(errorRate.value, 0.001);
    assert.equal(errorRate.degraded, 0.05);
    assert.equal(errorRate.open, 0.2);
  });

  it("resolves degraded and open measurements", () => {
    assert.equal(upstreamThresholdChecks({ error_rate: 0.06 }, thresholds)[0].state, "degraded");
    assert.equal(upstreamThresholdChecks({ error_rate: 0.25 }, thresholds)[0].state, "open");
  });

  it("reports unknown when the measurement or its threshold is missing", () => {
    assert.equal(upstreamThresholdChecks({}, thresholds)[0].state, "unknown");
    assert.equal(upstreamThresholdChecks({ error_rate: 0.06 }, null)[0].state, "unknown");
  });

  it("gives the TTFT ratio no circuit breaker", () => {
    const ttft = upstreamThresholdChecks({ ttft_fast_ms: 300, ttft_slow_ms: 200 }, thresholds)[2];
    assert.equal(ttft.value, 1.5);
    assert.equal(ttft.open, null);
    assert.equal(ttft.state, "degraded");
  });

  it("treats a target with no TTFT measurement as unknown", () => {
    const ttft = upstreamThresholdChecks({}, thresholds)[2];
    assert.equal(ttft.value, 0);
    assert.equal(ttft.state, "unknown");
  });
});

describe("failure timeline bars", () => {
  it("draws a hairline for an empty bucket", () => {
    assert.equal(failureBarHeight(0, 10), 6);
  });

  it("keeps a non-zero bucket visible beside a spike", () => {
    assert.equal(failureBarHeight(1, 10), 16);
  });

  it("scales proportionally and tops out at 100", () => {
    assert.equal(failureBarHeight(5, 10), 50);
    assert.equal(failureBarHeight(10, 10), 100);
  });

  it("has a hairline when every bucket is empty", () => {
    assert.equal(failureBarHeight(0, 0), 6);
    assert.equal(failureBarHeight(3, 0), 6);
  });

  it("finds the tallest bucket", () => {
    assert.equal(failureTimelineMax([{ count: 3 }, { count: 10 }, { count: 1 }]), 10);
    assert.equal(failureTimelineMax([]), 0);
    assert.equal(failureTimelineMax([{}, { count: undefined }]), 0);
  });
});

describe("model filter", () => {
  const models = ["gpt-5", "qwen3-coder", "claude-sonnet"];

  it("returns the list unchanged for an empty query", () => {
    assert.equal(filterModelNames(models, ""), models);
    assert.equal(filterModelNames(models, "   "), models);
  });

  it("matches case-insensitively anywhere in the name", () => {
    assert.deepEqual(filterModelNames(models, "QWEN"), ["qwen3-coder"]);
    assert.deepEqual(filterModelNames(models, "sonnet"), ["claude-sonnet"]);
  });

  it("returns an empty list when nothing matches", () => {
    assert.deepEqual(filterModelNames(models, "llama"), []);
  });
});
