import { expect, test } from "@playwright/test";

/*
 * The trace and session detail pages after the information-architecture
 * cutover (`?ui=next`).
 *
 * The rewritten trace page has four tabs - Conversation, Timeline, Usage, Raw -
 * and every one of them reads the exchange itself. The rewritten session page
 * has three tabs - Timeline, Usage, Traces - and reads the session payload.
 *
 * The previous version of this spec drove the legacy nine-tab page through
 * `/api/traces/{id}/session-steps`: turn pagination in both directions, turn
 * expansion surviving prepended history, the three-lane trajectory with
 * drag-to-filter and a ledger search. None of those behaviours exists in the new
 * page (its Timeline tab renders the cassette's recorded events and the session
 * Timeline is one compact row per request), so those cases were deleted rather
 * than rewritten against a UI that cannot exhibit them. What stays is the new
 * page's own contract, including the old-tab-link aliases that keep a bookmark
 * landing on the panel that now carries that reading.
 */

const traceEvents = [
  {
    type: "request",
    time: "2026-05-01T09:00:00Z",
    method: "POST",
    url: "https://api.openai.com/v1/chat/completions",
    status_code: 200,
    is_stream: true,
    header_bytes: 512,
    body_bytes: 1024,
  },
  {
    type: "response",
    time: "2026-05-01T09:00:01Z",
    status_code: 200,
    is_stream: true,
    header_bytes: 256,
    body_bytes: 2048,
    message: "stream completed",
  },
];

const traceDetail = {
  id: "trace-1",
  header: {
    version: "LLM_PROXY_V3",
    meta: {
      model: "gpt-test",
      provider: "openai_compatible",
      endpoint: "/v1/chat/completions",
      method: "POST",
      time: "2026-05-01T09:00:00Z",
      duration_ms: 1000,
      ttft_ms: 200,
      status_code: 200,
    },
    layout: { is_stream: true },
    // OpenAI's input counter already includes the cache read: 900 of 1220 total
    // tokens, so the usage tab's derived hit rate is 73.8%.
    usage: {
      prompt_tokens: 1200,
      completion_tokens: 20,
      total_tokens: 1220,
      prompt_tokens_details: { cached_tokens: 900 },
    },
  },
  session: { session_id: "sess-1", session_source: "header.session_id" },
  audit: { total: 0, sensitive: 0, pii: 0, credential: 0, other: 0, masked: 0, findings: 0 },
  events: traceEvents,
  tools: [],
  tool_calls: [],
  messages: [],
  ai_content: "",
  ai_reasoning: "",
  ai_blocks: [],
  resources: 0,
  performance: {
    request_count: 1,
    success_request: 1,
    failed_request: 0,
    success_rate: 100,
    duration_ms: 1000,
    ttft_ms: 200,
    tokens_per_sec: 20,
    total_tokens: 1220,
    prompt_tokens: 1200,
    completion_tokens: 20,
    cached_tokens: 900,
    cache_ratio: 0.738,
  },
  project: { root: "/data/src/github.com/kingfs/Trajecta", root_key: "/data/src/github.com/kingfs/Trajecta", source: "dsh_runtime_context" },
};

const traceRaw = {
  request_protocol: "POST /v1/chat/completions\nmodel: gpt-test\nstream: true",
  response_protocol: "HTTP/1.1 200 OK\nassistant: done",
  truncated: false,
};

const observation = {
  id: "trace-1",
  summary: {
    trace_id: "trace-1",
    parser: "openai",
    parser_version: "0.1.0",
    status: "parsed",
    provider: "openai_compatible",
    operation: "chat.completions",
    model: "gpt-test",
    warnings: [],
  },
  nodes: [],
  request_tree: [],
  response_tree: [],
  usage: { input_tokens: 1200, output_tokens: 20, total_tokens: 1220, cache_read_tokens: 900 },
  timings: { duration_ms: 1000, ttft_ms: 200 },
};

function sessionDetailPayload() {
  return {
    summary: {
      session_id: "sess-1",
      session_source: "header.session_id",
      request_count: 5,
      success_request: 5,
      failed_request: 0,
      success_rate: 100,
      providers: [],
      first_seen: "2026-06-22T08:00:00Z",
      last_seen: "2026-06-22T08:05:00Z",
      last_model: "gpt-5",
      total_tokens: 100,
      avg_ttft: 120,
      total_duration_ms: 2400,
      stream_count: 0,
    },
    project: { root: "/data/src/github.com/kingfs/Trajecta", root_key: "/data/src/github.com/kingfs/Trajecta", source: "dsh_runtime_context" },
    breakdown: { models: [], endpoints: [], failed_traces: 0 },
    // The new session Timeline tab renders one compact row per entry, so the
    // fixture carries two recorded requests rather than a paged step window.
    timeline: [
      {
        trace_id: "trace-3",
        time: "2026-06-22T08:00:00Z",
        model: "gpt-5",
        provider: "openai_compatible",
        endpoint: "/v1/chat/completions",
        status_code: 200,
        duration_ms: 1000,
        ttft_ms: 100,
        total_tokens: 40,
        is_stream: false,
      },
      {
        trace_id: "trace-4",
        time: "2026-06-22T08:01:00Z",
        model: "gpt-5",
        provider: "openai_compatible",
        endpoint: "/v1/responses",
        status_code: 200,
        duration_ms: 1400,
        ttft_ms: 120,
        total_tokens: 60,
        is_stream: false,
      },
    ],
    performance: {
      request_count: 5,
      success_request: 5,
      failed_request: 0,
      success_rate: 100,
      duration_ms: 2400,
      ttft_ms: 120,
      tokens_per_sec: 41.7,
      total_tokens: 100,
      prompt_tokens: 60,
      completion_tokens: 40,
      cached_tokens: 0,
      cache_ratio: 0,
    },
    traces: [
      {
        id: "trace-3",
        session_id: "sess-1",
        session_source: "header.session_id",
        recorded_at: "2026-06-22T08:00:00Z",
        model: "gpt-5",
        provider: "openai_compatible",
        operation: "chat.completions",
        endpoint: "/v1/chat/completions",
        method: "POST",
        url: "https://api.openai.com/v1/chat/completions",
        status_code: 200,
        duration_ms: 1000,
        ttft_ms: 100,
        total_tokens: 40,
        prompt_tokens: 20,
        completion_tokens: 20,
        cached_tokens: 0,
        is_stream: false,
        observation: { status: "parsed" },
      },
      {
        id: "trace-4",
        session_id: "sess-1",
        session_source: "header.session_id",
        recorded_at: "2026-06-22T08:01:00Z",
        model: "gpt-5",
        provider: "openai_compatible",
        operation: "responses",
        endpoint: "/v1/responses",
        method: "POST",
        url: "https://api.openai.com/v1/responses",
        status_code: 200,
        duration_ms: 1400,
        ttft_ms: 120,
        total_tokens: 60,
        prompt_tokens: 40,
        completion_tokens: 20,
        cached_tokens: 0,
        is_stream: false,
        observation: { status: "parsed" },
      },
    ],
    analysis: [],
  };
}

test.beforeEach(async ({ page }) => {
  await page.addInitScript(() => {
    localStorage.setItem("trajecta.monitor.language", "en");
    localStorage.setItem("trajecta.monitor.token", "test-monitor-jwt");
    // Pin the migrated UI explicitly rather than relying on the route default.
    localStorage.setItem("trajecta.monitor.ui", "next");
  });
  await page.route("**/api/**", async (route) => {
    const url = new URL(route.request().url());
    if (url.pathname === "/api/auth/status") return route.fulfill({ json: { auth_required: false } });
    if (url.pathname === "/api/traces/trace-1") return route.fulfill({ json: traceDetail });
    if (url.pathname === "/api/traces/trace-1/observation") return route.fulfill({ json: observation });
    if (url.pathname === "/api/traces/trace-1/raw") return route.fulfill({ json: traceRaw });
    if (url.pathname === "/api/sessions/sess-1") return route.fulfill({ json: sessionDetailPayload() });
    return route.fulfill({ json: {} });
  });
});

test("the trace page serves four tabs and normalizes old tab links", async ({ page }) => {
  await page.goto("/traces/trace-1");
  await expect(page.getByRole("tab")).toHaveCount(4);
  await expect(page.getByRole("tab", { name: "Conversation" })).toHaveAttribute("aria-selected", "true");
  await expect(page.getByText("No protocol observation")).toBeVisible();

  // `?tab=stats` was the legacy statistics panel; the numbers now live on Usage.
  await page.goto("/traces/trace-1?tab=stats");
  await expect(page.getByRole("tab", { name: "Usage" })).toHaveAttribute("aria-selected", "true");
  await expect(page.locator('[data-slot="stat"]').filter({ hasText: "input tokens" })).toContainText("1.2K");

  // `?tab=trajectory` was the ledger and timeline; the events now live on Timeline.
  await page.goto("/traces/trace-1?tab=trajectory");
  await expect(page.getByRole("tab", { name: "Timeline" })).toHaveAttribute("aria-selected", "true");
  await expect(page.getByText("https://api.openai.com/v1/chat/completions")).toBeVisible();

  // `?tab=protocol` was the parsed protocol tree; it now shares the Raw tab.
  await page.goto("/traces/trace-1?tab=protocol");
  await expect(page.getByRole("tab", { name: "Raw data" })).toHaveAttribute("aria-selected", "true");
  await expect(page.locator('[data-slot="raw-body"]')).toHaveCount(2);
});

test("the timeline tab renders the recorded request and response events", async ({ page }) => {
  await page.goto("/traces/trace-1?tab=timeline");
  await expect(page.locator("ol details")).toHaveCount(2);
  await expect(page.getByText("https://api.openai.com/v1/chat/completions")).toBeVisible();
  await expect(page.getByText("512 B · 1.0 KiB")).toBeVisible();
  await expect(page.getByText("stream completed")).toBeVisible();
  // The panel still names the session the exchange belongs to.
  await expect(page.locator("p").filter({ hasText: "session ·" })).toContainText("sess-1");
});

test("the usage tab reads tokens, cache rate and latency off the exchange", async ({ page }) => {
  await page.goto("/traces/trace-1?tab=usage");
  const stat = (label) => page.locator('[data-slot="stat"]').filter({ hasText: label });

  await expect(stat("input tokens")).toContainText("1.2K");
  await expect(stat("cached tokens")).toContainText("900");
  await expect(stat("cache hit rate")).toContainText("73.8%");
  await expect(stat("ttft")).toContainText("0.2s");
});

test("the raw tab filters the body and switches to the protocol view", async ({ page }) => {
  await page.goto("/traces/trace-1?tab=raw");
  await expect(page.locator('[data-slot="raw-body"]')).toHaveCount(2);

  await page.locator('[data-slot="panel"]').getByPlaceholder("Search").fill("gpt-test");
  await expect(page.locator('[data-slot="raw-body"]').filter({ hasText: "gpt-test" })).toHaveCount(1);
  await expect(page.locator('[data-slot="raw-body"]').filter({ hasText: "HTTP/1.1" })).toHaveCount(0);

  await page.getByRole("radio", { name: "Protocol" }).click();
  await expect(page.getByText("No protocol observation")).toBeVisible();
  await expect(page.locator('[data-slot="raw-body"]')).toHaveCount(0);
});

test("the project a harness declared links from the trace summary", async ({ page }) => {
  await page.goto("/traces/trace-1");
  const project = page.getByRole("link", { name: "Trajecta" });
  await expect(project).toBeVisible();
  await expect(project).toHaveAttribute("href", /\/traces\?tab=sessions&project=%2Fdata%2Fsrc%2Fgithub.com%2Fkingfs%2FTrajecta/);
});

test("the session page renders its timeline, usage and trace tabs", async ({ page }) => {
  await page.goto("/sessions/sess-1");
  await expect(page.getByRole("tab")).toHaveCount(3);

  // Timeline: one compact row per recorded request. The session-level step
  // read model is not paginated here, so there is no turn cursor to load.
  const rows = page.locator('[data-slot="step-row"]');
  await expect(rows).toHaveCount(2);
  await expect(rows.nth(0)).toContainText("#1");
  await expect(rows.nth(0)).toContainText("gpt-5");
  await expect(rows.nth(0)).toContainText("/v1/chat/completions");
  await expect(rows.nth(1)).toContainText("/v1/responses");
  await expect(page.getByRole("button", { name: "Load earlier steps" })).toHaveCount(0);

  // Usage: the session summary's counters.
  await page.getByRole("tab").nth(1).click();
  const stat = (label) => page.locator('[data-slot="stat"]').filter({ hasText: label });
  await expect(stat("total tokens")).toContainText("100");
  await expect(stat("Requests")).toContainText("5");
  await expect(stat("Success")).toContainText("100%");

  // Traces: the same session's requests, and a row opens its trace.
  await page.getByRole("tab", { name: "Traces" }).click();
  const traceRows = page.locator('[data-slot="trace-row"]');
  await expect(traceRows).toHaveCount(2);
  await traceRows.first().click();
  await expect(page).toHaveURL(/\/traces\/trace-3$/);
});
