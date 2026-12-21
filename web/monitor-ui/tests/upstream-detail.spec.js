import { expect, test } from "@playwright/test";

const timestamp = "2026-12-10T12:00:00Z";
const trace = {
  id: "trace-ok",
  recorded_at: timestamp,
  model: "gpt-5",
  provider: "openai",
  operation: "chat.completions",
  endpoint: "/v1/chat/completions",
  method: "POST",
  url: "https://api.openai.example/v1/chat/completions",
  status_code: 200,
  duration_ms: 800,
  ttft_ms: 200,
  total_tokens: 30,
  prompt_tokens: 10,
  completion_tokens: 20,
  cached_tokens: 0,
  is_stream: false,
  observation: { status: "unparsed" },
};

const detail = {
  target: {
    id: "openai-primary",
    name: "OpenAI Primary",
    provider_preset: "openai",
    routing_profile: "balanced",
    protocol_family: "openai_compatible",
    health_state: "healthy",
    base_url: "https://api.openai.example/v1",
    last_seen: timestamp,
    request_count: 42,
    success_rate: 97.5,
    avg_ttft: 320,
    total_tokens: 12345,
    current_rpm: 12,
    current_tpm: 456,
    failed_request: 3,
    inflight: 1,
    weight: 2,
    capacity_hint: 10,
    error_rate: 0.02,
    timeout_rate: 0.01,
    ttft_fast_ms: 200,
    latency_fast_ms: 800,
    last_refresh_status: "ok",
    models: ["gpt-5", "gpt-4o"],
    recent_models: ["gpt-5"],
    last_model: "gpt-5",
  },
  breakdown: {
    failed_traces: 3,
    failure_reasons: [{ label: "timeout", count: 2 }],
    models: [{ label: "gpt-5", count: 40 }],
    endpoints: [{ label: "/v1/chat/completions", count: 42 }],
  },
  health_thresholds: {
    error_rate_degraded: 0.05,
    error_rate_open: 0.2,
    timeout_rate_degraded: 0.05,
    timeout_rate_open: 0.2,
    ttft_degraded_ratio: 2,
    failure_threshold: 5,
    open_window: "5m",
  },
  timeline: [
    {
      trace_id: "trace-failed",
      status_code: 502,
      endpoint: "/v1/chat/completions",
      reason: "timeout",
      model: "gpt-5",
      recorded_at: timestamp,
      error_text: "upstream timeout",
    },
  ],
  failure_timeline: [{ time: timestamp, count: 2 }],
  traces: [trace],
};

async function mockUpstream(page, { failFirst = false } = {}) {
  const state = { upstreamUrls: [], fail: failFirst };
  await page.addInitScript(() => localStorage.setItem("trajecta.monitor.language", "en"));
  await page.routeWebSocket(/\/api\/events\/ws/, (socket) => {
    socket.onMessage(() => {});
  });
  await page.route("**/api/**", (route) => {
    const url = new URL(route.request().url());
    switch (url.pathname) {
      case "/api/auth/status":
        return route.fulfill({ json: { auth_required: false } });
      case "/api/events/summary":
        return route.fulfill({
          json: { total: 0, unread: 0, critical: 0, error: 0, warning: 0, by_source: [], by_category: [], window: "all" },
        });
      case "/api/upstreams/openai-primary":
        state.upstreamUrls.push(url.toString());
        if (state.fail) {
          return route.fulfill({ status: 500, json: { error: "upstream detail unavailable" } });
        }
        return route.fulfill({ json: detail });
      default:
        return route.fulfill({ json: {} });
    }
  });
  return state;
}

test("upstream detail renders identity, health, signals, catalogs and traces", async ({ page }) => {
  const state = await mockUpstream(page);
  await page.goto("/upstreams/openai-primary?window=7d");

  await expect(page.getByRole("heading", { name: "OpenAI Primary", exact: true })).toBeVisible();
  await expect(page.locator(".detail-tag-group .inline-tag")).toHaveText(["healthy", "openai", "balanced"]);
  await expect(page.getByText("https://api.openai.example/v1")).toBeVisible();
  await expect(page.locator(".detail-toolbar-tokens .token-badge")).toHaveCount(5);

  for (const heading of [
    "Window and model",
    "Decision signals",
    "Models and endpoints",
    "Full routing surface",
    "Time-bucketed failures",
    "Latest failed traces",
    "Latest routed traces",
  ]) {
    await expect(page.getByText(heading, { exact: true })).toBeVisible();
  }

  const stats = page.locator(".stat-card");
  await expect(stats).toHaveCount(4);
  await expect(stats.filter({ hasText: "Requests" }).locator("strong")).toHaveText("42");
  await expect(stats.filter({ hasText: "Failed" }).locator("strong")).toHaveText("3");
  await expect(stats.filter({ hasText: "Inflight" }).locator("strong")).toHaveText("1");

  // Both catalogs render, and the most recently routed model keeps its tag.
  await expect(page.locator(".model-catalog-row", { hasText: "gpt-4o" })).toBeVisible();
  await expect(page.locator(".model-catalog-row", { hasText: "gpt-5" }).getByText("last", { exact: true })).toBeVisible();

  // Failure timeline, failed trace card and the routed trace table all stay.
  await expect(page.locator(".routing-timeline")).toBeVisible();
  await expect(page.locator(".upstream-failure-card")).toContainText("upstream timeout");
  await expect(page.locator(".trace-row")).toHaveCount(1);
  await expect(page.locator(".trace-row")).toContainText("gpt-5");
  expect(state.upstreamUrls.at(-1)).toContain("window=7d");
});

test("upstream detail model filter updates the query and resets", async ({ page }) => {
  const state = await mockUpstream(page);
  await page.goto("/upstreams/openai-primary?window=7d");
  await expect(page.getByRole("heading", { name: "OpenAI Primary", exact: true })).toBeVisible();

  const before = state.upstreamUrls.length;
  await page.getByPlaceholder("Filter detail by model").fill("gpt-4o");
  await page.getByRole("button", { name: "Apply", exact: true }).click();
  await expect(page).toHaveURL(/window=7d/);
  await expect(page).toHaveURL(/model=gpt-4o/);
  await expect
    .poll(() => state.upstreamUrls.slice(before).some((url) => url.includes("model=gpt-4o") && url.includes("window=7d")))
    .toBe(true);

  await page.getByRole("button", { name: "Reset", exact: true }).click();
  await expect(page).not.toHaveURL(/model=/);
  await expect(page.getByPlaceholder("Filter detail by model")).toHaveValue("");
});

test("upstream detail surfaces a failed read and recovers on retry", async ({ page }) => {
  const state = await mockUpstream(page, { failFirst: true });
  await page.goto("/upstreams/openai-primary");

  await expect(page.getByText("Unable to load upstream detail")).toBeVisible();
  await expect(page.getByText("upstream detail unavailable")).toBeVisible();
  state.fail = false;
  await page.getByRole("button", { name: "Retry", exact: true }).click();
  await expect(page.getByRole("heading", { name: "OpenAI Primary", exact: true })).toBeVisible();
  await expect(page.locator(".trace-row")).toHaveCount(1);
});
