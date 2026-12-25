import { expect, test } from "@playwright/test";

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
  status_code: 200,
  duration_ms: 1000,
  ttft_ms: 200,
  total_tokens: 30,
  prompt_tokens: 10,
  completion_tokens: 20,
  cached_tokens: 0,
  is_stream: true,
  observation: { status: "unparsed" },
};
const performance = {
  request_count: 1, success_request: 1, failed_request: 0, success_rate: 100,
  duration_ms: 1000, ttft_ms: 200, tokens_per_sec: 25, total_tokens: 30,
  prompt_tokens: 10, completion_tokens: 20, cached_tokens: 0, cache_ratio: 0,
};

async function mockLive(page) {
  const state = {
    fresh: 4,
    backfill: 120,
    inflight: 0,
    items: [trace],
    queueReads: 0,
    healthReads: 0,
    urls: [],
    socket: null,
  };
  await page.addInitScript(() => localStorage.setItem("trajecta.monitor.language", "en"));
  await page.routeWebSocket(/\/api\/events\/ws/, (socket) => {
    state.socket = socket;
    socket.onMessage(() => {});
  });
  await page.route("**/api/**", (route) => {
    const url = new URL(route.request().url());
    state.urls.push(url.pathname + url.search);
    switch (url.pathname) {
      case "/api/auth/status":
        return route.fulfill({ json: { auth_required: false } });
      case "/api/events/summary":
        return route.fulfill({ json: {
          total: 0, unread: 0, critical: 0, error: 0, warning: 0, by_source: [], by_category: [], window: "all",
        } });
      case "/api/overview":
        return route.fulfill({ json: {
          window: url.searchParams.get("window"), refreshed_at: timestamp,
          summary: {
            request_count: 1, success_request: 1, failed_request: 0, success_rate: 100, total_tokens: 30,
            avg_ttft_ms: 200, avg_duration_ms: 1000, p95_ttft_ms: 200, p95_duration_ms: 1000,
            stream_count: 1, session_count: 0, current_rpm: 1, current_tpm: 30,
            avg_rpm: 1, avg_tpm: 30, peak_rpm: 1, peak_tpm: 30,
          },
          timeline: [],
          breakdown: { models: [], providers: [], endpoints: [], upstreams: [], routing_failure_reasons: [], finding_categories: [] },
          attention: { recent_failures: [], high_risk_findings: [], routing_failures: [], slow_traces: [] },
        } });
      case "/api/traces":
        return route.fulfill({ json: {
          page: 1, page_size: 100, total: state.items.length, total_pages: 1, refreshed_at: timestamp, items: state.items,
          stats: {
            total_request: 1, avg_ttft: 200, total_tokens: 30, success_request: 1, failed_request: 0, success_rate: 100,
            current_rpm: 1, current_tpm: 30, avg_rpm: 1, avg_tpm: 30,
          },
        } });
      case "/api/upstreams":
        state.healthReads++;
        return route.fulfill({ json: { items: [{ id: "channel", name: "Channel", enabled: true, health_state: "healthy", inflight: state.inflight }] } });
      case "/api/settings/analysis-queue":
        state.queueReads++;
        return route.fulfill({ json: { queue: { fresh_queued: state.fresh, backfill_queued: state.backfill } } });
      case "/api/traces/live-trace":
        return route.fulfill({ json: {
          id: trace.id, header: { version: "LLM_PROXY_V3", meta: { ...trace, time: timestamp }, layout: { is_stream: true } },
          events: [], messages: [], tools: [], ai_content: "", ai_reasoning: "", ai_blocks: [], tool_calls: [], resources: 0, performance,
        } });
      case "/api/traces/live-trace/findings":
        return route.fulfill({ json: { id: trace.id, items: [], total: 0 } });
      default:
        return route.fulfill({ json: {} });
    }
  });
  return state;
}

// Queue lanes are localized now (queues are rendered from the system locale
// keys rather than bare fresh/backfill). CSS uppercases them visually; the
// accessible text remains the locale value.
const QUEUE_LABEL = { fresh: "Queued (fresh)", backfill: "Queued (history)" };
const queueCell = (page, lane) => page.getByText(QUEUE_LABEL[lane], { exact: true }).locator("..").locator("strong");

test("traffic pushes update queue depths without waiting for the sampler", async ({ page }) => {
  const state = await mockLive(page);
  await page.goto("/live");
  await expect(queueCell(page, "fresh")).toHaveText("4");
  await expect.poll(() => state.socket !== null).toBe(true);
  state.fresh = 0;
  state.backfill = 3;
  state.socket.send(JSON.stringify({ topic: "traffic" }));
  await expect(queueCell(page, "fresh")).toHaveText("0", { timeout: 2000 });
  await expect(queueCell(page, "backfill")).toHaveText("3");
});

test("idle sockets still sample in-flight requests and queue starts", async ({ page }) => {
  const state = await mockLive(page);
  await page.goto("/live");
  await expect(queueCell(page, "fresh")).toHaveText("4");
  await expect(page.getByTitle("Requests the proxy is handling right now")).toHaveText("in flight 0");
  state.inflight = 1;
  state.fresh = 2;
  await expect(queueCell(page, "fresh")).toHaveText("2", { timeout: 8000 });
  await expect(page.getByTitle("Requests the proxy is handling right now")).toHaveText("in flight 1");
  expect(state.healthReads).toBeGreaterThan(1);
  await page.getByRole("cell", { name: /model-one/ }).click();
  await expect(page.getByRole("link", { name: "Back to list", exact: true })).toBeVisible();
  const reads = { queue: state.queueReads, health: state.healthReads };
  await page.clock.install();
  await page.clock.fastForward(10_000);
  expect({ queue: state.queueReads, health: state.healthReads }).toEqual(reads);
});

test("pausing freezes the whole live page until resume loads the latest data", async ({ page }) => {
  const state = await mockLive(page);
  await page.goto("/live");
  await expect(page.getByRole("cell", { name: /model-one/ })).toBeVisible();
  await expect(queueCell(page, "fresh")).toHaveText("4");
  await expect(page.getByTitle("Requests the proxy is handling right now")).toHaveText("in flight 0");
  await expect.poll(() => state.socket !== null).toBe(true);
  await page.getByRole("button", { name: "Pause", exact: true }).click();
  await expect(page.getByText(/This page is not receiving live updates/)).toBeVisible();
  state.items = [{ ...trace, id: "next-trace", model: "model-two" }];
  state.fresh = 0;
  state.inflight = 1;
  state.socket.send(JSON.stringify({ topic: "traffic" }));
  await page.waitForTimeout(700);
  // Paused: socket pushes and the 5-second sampler no longer touch the page.
  await expect(queueCell(page, "fresh")).toHaveText("4");
  await expect(page.getByTitle("Requests the proxy is handling right now")).toHaveText("in flight 0");
  await expect(page.getByRole("cell", { name: /model-one/ })).toBeVisible();
  await expect(page.getByRole("cell", { name: /model-two/ })).toHaveCount(0);
  const pausedReads = { queue: state.queueReads, health: state.healthReads };
  await page.waitForTimeout(1200);
  expect({ queue: state.queueReads, health: state.healthReads }).toEqual(pausedReads);
  await page.getByRole("button", { name: "Resume", exact: true }).click();
  await expect(page.getByRole("cell", { name: /model-two/ })).toBeVisible();
  await expect(queueCell(page, "fresh")).toHaveText("0");
  await expect(page.getByTitle("Requests the proxy is handling right now")).toHaveText("in flight 1");
});

test("clear list hides already shown rows while new requests keep arriving", async ({ page }) => {
  const state = await mockLive(page);
  await page.goto("/live");
  await expect(page.getByRole("cell", { name: /model-one/ })).toBeVisible();
  await page.getByRole("button", { name: "Clear list", exact: true }).click();
  await expect(page.getByRole("cell", { name: /model-one/ })).toHaveCount(0);
  await expect(page.getByText("No traffic yet")).toBeVisible();
  await page.waitForTimeout(30);
  state.items = [{ ...trace, id: "after-clear", model: "model-after", recorded_at: new Date().toISOString() }];
  state.socket.send(JSON.stringify({ topic: "traffic" }));
  await expect(page.getByRole("cell", { name: /model-after/ })).toBeVisible({ timeout: 3000 });
});

test("live page always reads the trailing 24 hours and strips a legacy window parameter", async ({ page }) => {
  const state = await mockLive(page);
  await page.goto("/live?window=7d");
  await expect(page.getByRole("cell", { name: /model-one/ })).toBeVisible();
  await expect(page).toHaveURL(/\/live$/);
  await expect(page.getByRole("radiogroup", { name: /window/i })).toHaveCount(0);
  const stream = state.urls.filter((url) => url.startsWith("/api/traces?"));
  expect(stream.length).toBeGreaterThan(0);
  for (const url of stream) {
    expect(new URL("https://example.test" + url).searchParams.get("window")).toBe("24h");
  }
  const windowed = state.urls.filter((url) => url.startsWith("/api/overview") || url.startsWith("/api/upstreams"));
  expect(windowed.length).toBeGreaterThan(0);
  for (const url of windowed) {
    expect(new URL("https://example.test" + url).searchParams.get("window")).toBe("today");
  }
  // The event mix remains the global inbox summary, not a traffic window.
  expect(state.urls.some((url) => url.startsWith("/api/events/summary?window=all"))).toBe(true);

  await page.getByRole("cell", { name: /model-one/ }).click();
  await expect(page).toHaveURL(/\/traces\/live-trace\?view=live$/);
  await page.getByRole("link", { name: "Back to list", exact: true }).click();
  await expect(page).toHaveURL(/\/live$/);
  await expect(page.getByRole("cell", { name: /model-one/ })).toBeVisible();
});
