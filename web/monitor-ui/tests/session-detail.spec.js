import { expect, test } from "@playwright/test";

/*
 * The session detail page: three primary tabs (Timeline, Usage, Traces) and
 * their sub-views live in `?tab=` / `?view=`. These cases pin the URL contract,
 * the legacy `?tab=` names readers still have bookmarked, and the two pieces of
 * state that must survive a tab round-trip (the active sub-view when the active
 * primary tab is clicked, and the Traces failed-only filter).
 */

const session = {
  summary: {
    session_id: "sess-1",
    session_source: "header.session_id",
    request_count: 2,
    success_request: 1,
    failed_request: 1,
    success_rate: 50,
    providers: ["openai_compatible"],
    first_seen: "2026-06-22T08:00:00Z",
    last_seen: "2026-06-22T08:05:00Z",
    last_model: "gpt-5",
    total_tokens: 100,
    avg_ttft: 120,
    total_duration_ms: 2400,
    stream_count: 1,
  },
  project: {
    root: "/data/src/github.com/kingfs/Trajecta",
    root_key: "/data/src/github.com/kingfs/Trajecta",
    source: "dsh_runtime_context",
  },
  breakdown: {
    models: [{ label: "gpt-5", count: 2 }],
    endpoints: [{ label: "/v1/chat/completions", count: 2 }],
    failed_traces: 1,
  },
  timeline: [
    {
      trace_id: "trace-1",
      time: "2026-06-22T08:00:00Z",
      model: "gpt-5",
      provider: "openai_compatible",
      endpoint: "/v1/chat/completions",
      status_code: 200,
      duration_ms: 1000,
      ttft_ms: 120,
      total_tokens: 100,
      is_stream: true,
    },
    {
      trace_id: "trace-2",
      time: "2026-06-22T08:01:00Z",
      model: "gpt-5",
      provider: "openai_compatible",
      endpoint: "/v1/chat/completions",
      status_code: 500,
      duration_ms: 1400,
      ttft_ms: 200,
      total_tokens: 0,
      is_stream: false,
      error: "upstream 500",
    },
  ],
  performance: {
    request_count: 2,
    success_request: 1,
    failed_request: 1,
    success_rate: 50,
    duration_ms: 2400,
    ttft_ms: 160,
    tokens_per_sec: 12.5,
    total_tokens: 100,
    prompt_tokens: 60,
    completion_tokens: 40,
    cached_tokens: 0,
    cache_ratio: 0,
  },
  analysis: [
    {
      id: 1,
      kind: "session_summary",
      analyzer: "heuristic",
      analyzer_version: "1",
      input_ref: "session:sess-1",
      output: { summary: "two requests" },
      status: "completed",
      created_at: "2026-06-22T08:06:00Z",
    },
  ],
  traces: [
    {
      id: "trace-1",
      session_id: "sess-1",
      recorded_at: "2026-06-22T08:00:00Z",
      model: "gpt-5",
      provider: "openai_compatible",
      operation: "chat.completions",
      endpoint: "/v1/chat/completions",
      method: "POST",
      url: "https://api.openai.example/v1/chat/completions",
      status_code: 200,
      duration_ms: 1000,
      ttft_ms: 120,
      total_tokens: 100,
      prompt_tokens: 60,
      completion_tokens: 40,
      cached_tokens: 0,
      is_stream: true,
      observation: { status: "parsed" },
    },
    {
      id: "trace-2",
      session_id: "sess-1",
      recorded_at: "2026-06-22T08:01:00Z",
      model: "gpt-5",
      provider: "openai_compatible",
      operation: "chat.completions",
      endpoint: "/v1/chat/completions",
      method: "POST",
      url: "https://api.openai.example/v1/chat/completions",
      status_code: 500,
      duration_ms: 1400,
      ttft_ms: 200,
      total_tokens: 0,
      prompt_tokens: 0,
      completion_tokens: 0,
      cached_tokens: 0,
      is_stream: false,
      observation: { status: "parsed" },
      error: "upstream 500",
    },
  ],
};

test.beforeEach(async ({ page }) => {
  await page.addInitScript(() => {
    localStorage.setItem("trajecta.monitor.language", "en");
    localStorage.setItem("trajecta.monitor.token", "test-monitor-jwt");
  });
  await page.route("**/api/**", (route) => {
    const url = new URL(route.request().url());
    if (url.pathname === "/api/auth/status") return route.fulfill({ json: { auth_required: false } });
    if (url.pathname === "/api/sessions/sess-1") return route.fulfill({ json: session });
    if (url.pathname === "/api/sessions/sess-1/trajectory") {
      return route.fulfill({ json: { steps: [], extra: { warnings: [] } } });
    }
    return route.fulfill({ json: {} });
  });
});

test("primary tabs and sub-views write their state to the URL", async ({ page }) => {
  await page.goto("/sessions/sess-1");
  await expect(page).toHaveURL(/\/sessions\/sess-1$/);
  await expect(page.getByRole("tab", { name: "Timeline" })).toHaveAttribute("aria-selected", "true");
  await expect(page.getByRole("button", { name: "Requests" })).toHaveAttribute("aria-pressed", "true");
  await expect(page.getByRole("heading", { name: "Request sequence" })).toBeVisible();

  await page.getByRole("tab", { name: "Usage" }).click();
  await expect(page).toHaveURL(/\/sessions\/sess-1\?tab=usage$/);
  await expect(page.getByRole("button", { name: "Overview" })).toHaveAttribute("aria-pressed", "true");
  await expect(page.getByRole("heading", { name: "Models and endpoints" })).toBeVisible();
  // The usage strip carries the real readings, not placeholders: the cache
  // hit rate comes from the session performance read, and the successful
  // request count the old health card showed stays visible as the detail.
  await expect(page.locator('[data-slot="stat"]', { hasText: "cache hit rate" }).locator("strong")).toHaveText("0.0%");
  await expect(page.getByText("1 successful")).toBeVisible();

  await page.getByRole("button", { name: "Performance" }).click();
  await expect(page).toHaveURL(/\/sessions\/sess-1\?tab=usage&view=performance$/);
  await expect(page.getByRole("heading", { name: "Latency and tokens" })).toBeVisible();

  await page.getByRole("tab", { name: "Traces" }).click();
  await expect(page).toHaveURL(/\/sessions\/sess-1\?tab=traces$/);
  await expect(page.getByRole("heading", { name: "Grouped request list" })).toBeVisible();

  await page.getByRole("button", { name: "Audit" }).click();
  await expect(page).toHaveURL(/\/sessions\/sess-1\?tab=traces&view=audit$/);
  await expect(page.getByRole("heading", { name: "Risk entry points" })).toBeVisible();

  await page.getByRole("tab", { name: "Timeline" }).click();
  await expect(page).toHaveURL(/\/sessions\/sess-1$/);
  await expect(page.getByRole("button", { name: "Requests" })).toHaveAttribute("aria-pressed", "true");
});

test("re-selecting the active primary tab keeps its sub-view", async ({ page }) => {
  await page.goto("/sessions/sess-1?tab=usage&view=performance");
  await expect(page.getByRole("heading", { name: "Latency and tokens" })).toBeVisible();

  await page.getByRole("tab", { name: "Usage" }).click();
  await expect(page).toHaveURL(/\/sessions\/sess-1\?tab=usage&view=performance$/);
  await expect(page.getByRole("button", { name: "Performance" })).toHaveAttribute("aria-pressed", "true");
  await expect(page.getByRole("heading", { name: "Latency and tokens" })).toBeVisible();
});

test("same-task primary tab selections land on the last selected tab", async ({ page }) => {
  await page.goto("/sessions/sess-1?tab=traces");
  await expect(page.getByRole("tab", { name: "Traces" })).toHaveAttribute("aria-selected", "true");

  // Both click handlers run before React can re-render the URL. The second
  // writer must build on the first one's URL instead of reading the old
  // ?tab=traces address and treating itself as a no-op.
  await page.evaluate(() => {
    const tabs = [...document.querySelectorAll('[role="tab"]')];
    tabs.find((tab) => tab.textContent.trim() === "Usage")?.click();
    tabs.find((tab) => tab.textContent.trim() === "Traces")?.click();
  });
  await expect(page).toHaveURL(/\/sessions\/sess-1\?tab=traces$/);
  await expect(page.getByRole("tab", { name: "Traces" })).toHaveAttribute("aria-selected", "true");
});

test("legacy ?tab= links land on the tab and sub-view that own the data", async ({ page }) => {
  const cases = [
    { query: "?tab=stats", tab: "Timeline", view: "Statistics" },
    { query: "?tab=trajectory", tab: "Timeline", view: "Trajectory" },
    { query: "?tab=performance", tab: "Usage", view: "Performance", heading: "Latency and tokens" },
    { query: "?tab=analysis", tab: "Usage", view: "Analysis", heading: "Analysis runs" },
    { query: "?tab=traces", tab: "Traces", view: "HTTP exchanges", heading: "Grouped request list" },
    { query: "?tab=audit", tab: "Traces", view: "Audit", heading: "Risk entry points" },
    { query: "?tab=usage", tab: "Usage", view: "Overview", heading: "Models and endpoints" },
    { query: "?tab=timeline", tab: "Timeline", view: "Requests", heading: "Request sequence" },
  ];
  for (const item of cases) {
    await page.goto(`/sessions/sess-1${item.query}`);
    await expect(page.getByRole("tab", { name: item.tab }), item.query).toHaveAttribute("aria-selected", "true");
    await expect(page.getByRole("button", { name: item.view, exact: true }), item.query).toHaveAttribute(
      "aria-pressed",
      "true",
    );
    if (item.heading) {
      await expect(page.getByRole("heading", { name: item.heading }), item.query).toBeVisible();
    }
  }
});

test("a legacy address becomes canonical while keeping the sub-view", async ({ page }) => {
  await page.goto("/sessions/sess-1?tab=stats");
  await expect(page.getByRole("button", { name: "Statistics" })).toHaveAttribute("aria-pressed", "true");

  await page.getByRole("tab", { name: "Timeline" }).click();
  await expect(page).toHaveURL(/\/sessions\/sess-1\?view=stats$/);
  await expect(page.getByRole("button", { name: "Statistics" })).toHaveAttribute("aria-pressed", "true");
});

test("the failed-only trace filter survives a primary tab round-trip", async ({ page }) => {
  await page.goto("/sessions/sess-1?tab=traces");
  await page.getByRole("radio", { name: "Failed only" }).click();
  await expect(page.getByRole("heading", { name: "Failed request list" })).toBeVisible();
  await expect(page.getByText("1 / 2 traces")).toBeVisible();

  await page.getByRole("tab", { name: "Usage" }).click();
  await page.getByRole("tab", { name: "Traces" }).click();
  await expect(page.getByRole("heading", { name: "Failed request list" })).toBeVisible();
  await expect(page.getByText("1 / 2 traces")).toBeVisible();
  await expect(page.getByRole("radio", { name: "Failed only" })).toHaveAttribute("aria-checked", "true");
});

// The session's repeated failures of the same status still collapse into one
// expandable row in the redesigned table, in the place the first failure
// appeared, and opening it brings the member rows back with their own actions.
test("a session's repeated failures collapse into an expandable group", async ({ page }) => {
  const failed = session.traces[1];
  const grouped = {
    ...session,
    traces: [
      session.traces[0],
      { ...failed, id: "trace-fail-1", model: "gpt-fail-1", recorded_at: "2026-06-22T08:01:00Z" },
      { ...failed, id: "trace-fail-2", model: "gpt-fail-2", recorded_at: "2026-06-22T08:02:00Z" },
    ],
  };
  await page.route("**/api/sessions/sess-1", (route) => route.fulfill({ json: grouped }));

  await page.goto("/sessions/sess-1?tab=traces");
  await expect(page.locator(".trace-row")).toHaveCount(2);
  const group = page.locator(".trace-row-group");
  await expect(group).toHaveCount(1);
  await expect(group).toContainText("2 failures");

  await page.getByRole("button", { name: "Expand" }).click();
  await expect(page.locator(".trace-row")).toHaveCount(4);
  await expect(page.locator(".trace-row-grouped-child")).toHaveCount(2);
  await expect(page.locator(".trace-row-grouped-child").first()).toContainText("gpt-fail-1");
  await expect(page.locator(".trace-row-grouped-child").nth(1)).toContainText("gpt-fail-2");
  await expect(group.getByRole("button", { name: "Collapse" })).toBeVisible();
});
