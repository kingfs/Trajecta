import { expect, test } from "@playwright/test";

/*
 * `/live` is a bookmark into the dashboard's live mode, not a page of its own
 * (Task 3.21): the old standalone Live view - a request stream, per-channel
 * in-flight counters and the analysis queue depths - was deleted and its
 * content moved to the pages that own it (traffic, channels, system). The route
 * now redirects to `/overview?live=1`, and the overview reads that flag as "add
 * the 5 s sampler on top of the socket".
 *
 * This file follows the redirect instead of asserting the old layout. The Live
 * page's four intents are kept, each against the dashboard that replaced it:
 *
 *   1. a traffic push refreshes the numbers without waiting for the sampler
 *      (the socket invalidates `/api/overview`, coalesced at 150 ms);
 *   2. an idle page still samples on its own timer - the `live=1` read is
 *      refetched every 5 s - and turning live off stops that sampler;
 *   3. pausing no longer freezes a row list (there is none), so the equivalent
 *      is asserted instead: with the sampler off the dashboard keeps updating
 *      from realtime pushes;
 *   4. a trace opened from the live dashboard comes back to the same window.
 *
 * The rewritten pages are served under the UI cutover flag, so the fixture
 * stores the `next` variant before the app boots; every endpoint the dashboard
 * reads is mocked and the request list is captured, because "which window was
 * asked for" is half of what these tests prove.
 */
const timestamp = "2026-12-10T12:00:00Z";

const trace = {
  id: "live-trace",
  recorded_at: timestamp,
  model: "model-one",
  provider: "openai",
  operation: "chat.completions",
  endpoint: "/v1/chat/completions",
  method: "POST",
  url: "https://example.test/v1/chat/completions",
  status_code: 500,
  duration_ms: 1000,
  ttft_ms: 200,
  total_tokens: 30,
  prompt_tokens: 10,
  completion_tokens: 20,
  cached_tokens: 0,
  is_stream: true,
  error: "upstream boom",
  observation: { status: "unparsed" },
};

const performance = {
  request_count: 1, success_request: 0, failed_request: 1, success_rate: 0,
  duration_ms: 1000, ttft_ms: 200, tokens_per_sec: 25, total_tokens: 30,
  prompt_tokens: 10, completion_tokens: 20, cached_tokens: 0, cache_ratio: 0,
};

/** The `sections=traffic` overview the dashboard asks for. */
function overviewPayload(windowValue, summary) {
  return {
    window: windowValue,
    refreshed_at: timestamp,
    summary: {
      request_count: 1234, success_request: 1200, failed_request: 34, success_rate: 97.2, total_tokens: 300,
      avg_ttft_ms: 200, avg_duration_ms: 1000, p95_ttft_ms: 200, p95_duration_ms: 1000,
      stream_count: 1, session_count: 0, current_rpm: 1, current_tpm: 30,
      avg_rpm: 1, avg_tpm: 30, peak_rpm: 1, peak_tpm: 30,
      ...summary,
    },
    timeline: [
      { time: timestamp, request_count: 10, failed_request: 1, total_tokens: 300, avg_ttft_ms: 100, avg_duration_ms: 900, rpm: 1, tpm: 3 },
    ],
    breakdown: {
      models: [{ label: "model-one", count: 10 }],
      providers: [{ label: "openai", count: 10 }],
      endpoints: [{ label: "/v1/chat/completions", count: 10 }],
      upstreams: [],
      routing_failure_reasons: [],
      finding_categories: [],
    },
    attention: { recent_failures: [trace], high_risk_findings: [], routing_failures: [], slow_traces: [] },
  };
}

/**
 * Mock every read the dashboard makes - the overview itself, the shell's event
 * badge and about card, and the trace detail its review queue links to - and
 * record what was asked for so the tests can assert the window argument.
 */
async function mockDashboard(page) {
  const state = {
    summary: {},
    overviewReads: [],
    socket: null,
  };

  await page.addInitScript(() => {
    window.localStorage.setItem("trajecta.monitor.language", "en");
    // The rewritten overview is the only one with a live mode; the cutover flag
    // is what a reader uses to opt into it (the `/live` redirect carries no
    // `?ui=next`, so the stored variant is the one that survives the redirect).
    window.localStorage.setItem("trajecta.monitor.ui", "next");
  });

  await page.routeWebSocket(/\/api\/events\/ws/, (socket) => {
    state.socket = socket;
    socket.onMessage(() => {});
  });

  await page.route("**/api/**", (route) => {
    const url = new URL(route.request().url());
    switch (url.pathname) {
      case "/api/auth/status":
        return route.fulfill({ json: { auth_required: false } });
      case "/api/events/summary":
        return route.fulfill({ json: {
          total: 2, unread: 1, critical: 0, error: 1, warning: 1,
          by_source: [], by_category: [], window: "all",
        } });
      case "/api/about":
        return route.fulfill({ json: { name: "Trajecta", version: "dev", generated_at: timestamp } });
      case "/api/overview":
        state.overviewReads.push({
          window: url.searchParams.get("window"),
          sections: url.searchParams.get("sections"),
        });
        return route.fulfill({ json: overviewPayload(url.searchParams.get("window"), state.summary) });
      case "/api/traces/live-trace":
        return route.fulfill({ json: {
          id: trace.id,
          header: { version: "LLM_PROXY_V3", meta: { ...trace, time: timestamp }, layout: { is_stream: true } },
          events: [],
          messages: [],
          tools: [],
          ai_content: "",
          ai_reasoning: "",
          ai_blocks: [],
          tool_calls: [],
          performance,
          resources: 0,
        } });
      default:
        return route.fulfill({ json: {} });
    }
  });

  return state;
}

/** The headline number of one KPI cell (the `strong` the strip renders). */
const kpi = (page, label) => page.locator('[data-slot="stat"]').filter({ hasText: label }).locator("strong");

test("the live bookmark lands on the dashboard and renders the traffic sections", async ({ page }) => {
  const state = await mockDashboard(page);
  await page.goto("/live");

  await expect(page).toHaveURL(/\/overview\?live=1$/);

  // The traffic half of the overview: four KPIs, two charts, the review queue
  // and the breakdown. These are the numbers the old Live page also carried.
  await expect(kpi(page, "Requests")).toHaveText("1234");
  await expect(kpi(page, "Failed")).toHaveText("34");
  await expect(page.getByText("Requests and failures")).toBeVisible();
  // "Latency" is both a panel title and a chart series, and "model-one" is both
  // the review-queue row and a breakdown row - one visible match is the claim.
  await expect(page.getByText("Latency", { exact: true }).first()).toBeVisible();
  await expect(page.getByText("Needs review")).toBeVisible();
  await expect(page.getByRole("link", { name: "live-trace" })).toBeVisible();
  await expect(page.getByText("Main breakdown")).toBeVisible();
  await expect(page.getByText("model-one", { exact: true }).first()).toBeVisible();

  // The dashboard reads the traffic sections only, and the default window.
  expect(state.overviewReads).toHaveLength(1);
  expect(state.overviewReads[0]).toEqual({ window: "today", sections: "traffic" });
  await expect(page.getByRole("button", { name: "Live", exact: true })).toBeVisible();
});

test("live mode samples every 5s for its window and stops when live is turned off", async ({ page }) => {
  const state = await mockDashboard(page);
  await page.goto("/overview?live=1&window=7d");

  await expect(kpi(page, "Requests")).toHaveText("1234");
  expect(state.overviewReads.at(-1)).toEqual({ window: "7d", sections: "traffic" });

  // The sampler is the live mode's own timer: a number that only the next
  // request can produce has to appear without any socket push.
  state.summary = { request_count: 4321 };
  await expect(kpi(page, "Requests")).toHaveText("4321", { timeout: 8000 });
  expect(state.overviewReads).toHaveLength(2);
  expect(state.overviewReads[1]).toEqual({ window: "7d", sections: "traffic" });

  // Turning live off drops the flag from the URL and stops the sampler. The
  // dashboard keeps its last data; five seconds of quiet is what proves it.
  await page.getByRole("button", { name: "Live", exact: true }).click();
  await expect(page).toHaveURL(/\/overview\?window=7d$/);
  await page.waitForTimeout(500);
  const settled = state.overviewReads.length;
  state.summary = { request_count: 9999 };
  await page.waitForTimeout(6000);
  expect(state.overviewReads).toHaveLength(settled);
  await expect(kpi(page, "Requests")).toHaveText("4321");
});

test("a traffic push refreshes the dashboard immediately, even with the sampler off", async ({ page }) => {
  const state = await mockDashboard(page);
  await page.goto("/overview?live=1");

  await expect(kpi(page, "Requests")).toHaveText("1234");
  await expect.poll(() => state.socket !== null).toBe(true);

  // A push is a hint, not a poll: the coalesced invalidation refetches the
  // overview well before the 5 s sampler's first tick.
  state.summary = { request_count: 777 };
  state.socket.send(JSON.stringify({ topic: "traffic" }));
  await expect(kpi(page, "Requests")).toHaveText("777", { timeout: 3000 });

  // With live off there is no sampler left, but the socket is still the source
  // of freshness - this is the old "paused page still sees live counters".
  await page.getByRole("button", { name: "Live", exact: true }).click();
  await expect(page).toHaveURL(/\/overview$/);
  state.summary = { request_count: 888 };
  state.socket.send(JSON.stringify({ topic: "traffic" }));
  await expect(kpi(page, "Requests")).toHaveText("888", { timeout: 3000 });
});

test("a trace opened from the live dashboard returns to it with the same window", async ({ page }) => {
  const state = await mockDashboard(page);
  await page.goto("/overview?live=1&window=7d");
  await expect(kpi(page, "Requests")).toHaveText("1234");

  await page.getByRole("link", { name: "live-trace" }).click();
  await expect(page).toHaveURL(/\/traces\/live-trace$/);
  await expect(page.getByRole("heading", { name: "model-one" })).toBeVisible();

  // The sampler belongs to the dashboard, not to the worker: while the trace
  // detail is open the live read is unmounted, so it must not keep polling.
  const readsOnTrace = state.overviewReads.length;
  await page.waitForTimeout(6000);
  expect(state.overviewReads).toHaveLength(readsOnTrace);

  // The dashboard is one history entry back, and its window is part of that
  // entry - a reader who opened a failure does not lose the window they chose.
  await page.goBack();
  await expect(page).toHaveURL(/\/overview\?live=1&window=7d$/);
  await expect(kpi(page, "Requests")).toHaveText("1234");
});
