import { expect, test } from "@playwright/test";

/*
 * The Browser Playground (#13b).
 *
 * The page posts a synthesized request to `/api/playground/run` and renders
 * what the proxy recorded: model output, trace metadata, the secret-masking
 * summary and a link into the trace detail. These tests mock the endpoint with
 * the three response shapes the backend emits (JSON envelope, SSE stream with
 * a trailing `playground.meta` event, error) and pin the page contract,
 * including a clean console.
 */

const timestamp = "2026-12-10T12:00:00Z";

const traceDetail = {
  id: "pg-trace-1",
  header: {
    version: "LLM_PROXY_V3",
    meta: {
      request_id: "pg-trace-1",
      trace_id: "pg-trace-1",
      time: timestamp,
      model: "gpt-5",
      provider: "openai",
      endpoint: "/v1/chat/completions",
      method: "POST",
      url: "https://api.openai.example/v1/chat/completions",
      status_code: 200,
      duration_ms: 420,
      ttft_ms: 120,
      selected_upstream_id: "openai-primary",
      selected_upstream_base_url: "https://api.openai.example/v1",
      selected_upstream_provider_preset: "openai",
    },
    layout: { is_stream: false },
    usage: { prompt_tokens: 12, completion_tokens: 8, total_tokens: 20 },
  },
  events: [],
  messages: [
    { role: "system", content: "be brief", message_type: "message" },
    { role: "user", content: "hello", message_type: "message" },
    { role: "assistant", content: "hello from playground", message_type: "message" },
  ],
  tools: [],
  ai_content: "",
  ai_reasoning: "",
  ai_blocks: [],
  tool_calls: [],
  resources: 0,
  performance: {
    request_count: 1,
    success_request: 1,
    failed_request: 0,
    success_rate: 100,
    duration_ms: 420,
    ttft_ms: 120,
    tokens_per_sec: 50,
    total_tokens: 20,
    prompt_tokens: 12,
    completion_tokens: 8,
    cached_tokens: 0,
    cache_ratio: 0,
  },
};

function envelope(overrides = {}) {
  return {
    ok: true,
    status: 200,
    protocol: "chat_completions",
    stream: false,
    trace_id: "pg-trace-1",
    selected_upstream_id: "openai-primary",
    duration_ms: 420,
    ttft_ms: 120,
    usage: { input_tokens: 12, output_tokens: 8, total_tokens: 20 },
    secret_masking: { triggered: false, count: 0, rules: [] },
    response: { choices: [{ message: { role: "assistant", content: "hello from playground" } }] },
    ...overrides,
  };
}

const streamBody = [
  'data: {"choices":[{"delta":{"role":"assistant","content":"Hel"}}]}',
  "",
  'data: {"choices":[{"delta":{"content":"lo"}}]}',
  "",
  "data: [DONE]",
  "",
  "event: playground.meta",
  'data: {"trace_id":"pg-stream-1","selected_upstream_id":"openai-primary","duration_ms":510,"ttft_ms":80,"usage":{"input_tokens":3,"output_tokens":2,"total_tokens":5},"secret_masking":{"triggered":false,"count":0,"rules":[]}}',
  "",
].join("\n");

const streamErrorBody = [
  'data: {"choices":[{"delta":{"role":"assistant","content":"Partial"}}]}',
  "",
  "event: error",
  'data: {"type":"error","message":"model failed mid-stream"}',
  "",
  "event: playground.meta",
  'data: {"ok":true,"status":200,"trace_id":"pg-stream-error","selected_upstream_id":"openai-primary","duration_ms":510,"ttft_ms":80,"usage":{"input_tokens":3,"output_tokens":2,"total_tokens":5},"secret_masking":{"triggered":false,"count":0,"rules":[]}}',
  "",
].join("\n");

const enabledModels = [
  {
    model: "gpt-5",
    display_name: "gpt-5",
    available: true,
    channel_count: 1,
    available_channel_count: 1,
    protocols: ["chat_completions"],
    channels: [],
  },
  {
    model: "claude-3-5-sonnet",
    display_name: "Claude 3.5 Sonnet",
    available: true,
    channel_count: 1,
    available_channel_count: 1,
    protocols: ["messages"],
    channels: [],
  },
  {
    model: "qwen3-32b",
    display_name: "Qwen3 32B",
    available: true,
    channel_count: 1,
    available_channel_count: 1,
    protocols: ["chat_completions"],
    channels: [],
  },
];

async function mockPlayground(page) {
  const state = { mode: "ok", bodies: [], headers: [], errors: [], models: enabledModels };
  await page.addInitScript(() => localStorage.setItem("trajecta.monitor.language", "en"));
  // The console keeps one realtime socket open; a silent handler avoids the
  // reconnect backoff logging a failed connection per attempt.
  await page.routeWebSocket(/\/api\/events\/ws/, (socket) => {
    socket.onMessage(() => {});
  });
  page.on("console", (message) => {
    if (message.type() === "error" && !message.text().includes("Failed to load resource")) {
      state.errors.push(message.text());
    }
  });
  page.on("pageerror", (error) => state.errors.push(`uncaught: ${error.message || error}`));
  await page.route("**/api/**", (route) => {
    const url = new URL(route.request().url());
    switch (url.pathname) {
      case "/api/auth/status":
        return route.fulfill({ json: { auth_required: false } });
      case "/api/events/summary":
        return route.fulfill({
          json: { total: 0, unread: 0, critical: 0, error: 0, warning: 0, by_source: [], by_category: [], window: "all" },
        });
      case "/api/onboarding":
        return route.fulfill({
          json: {
            steps: [
              { key: "channel", done: true },
              { key: "token", done: true },
              { key: "trace", done: true, first_trace_id: "pg-trace-1" },
            ],
            completed: true,
            completed_count: 3,
            total: 3,
          },
        });
      case "/api/model-square":
        return route.fulfill({
          json: {
            refreshed_at: timestamp,
            scope: "enabled",
            summary: {
              models: state.models.length,
              available: state.models.length,
              matched: state.models.length,
              channels: state.models.length > 0 ? 1 : 0,
            },
            items: state.models,
          },
        });
      case "/api/playground/run": {
        state.bodies.push(route.request().postDataJSON());
        state.headers.push(route.request().headers());
        if (state.mode === "http-error") {
          return route.fulfill({ status: 400, json: { error: "max_tokens must be between 0 and 32768" } });
        }
        if (state.mode === "sse") {
          return route.fulfill({
            status: 200,
            headers: { "Content-Type": "text/event-stream", "Cache-Control": "no-cache" },
            body: streamBody,
          });
        }
        if (state.mode === "sse-error") {
          return route.fulfill({
            status: 200,
            headers: { "Content-Type": "text/event-stream", "Cache-Control": "no-cache" },
            body: streamErrorBody,
          });
        }
        if (state.mode === "envelope-error") {
          return route.fulfill({
            json: envelope({
              ok: false,
              status: 502,
              trace_id: "",
              selected_upstream_id: "",
              duration_ms: 0,
              ttft_ms: 0,
              usage: {},
              response: undefined,
              error: "upstream unavailable",
            }),
          });
        }
        if (state.mode === "anthropic") {
          return route.fulfill({
            json: envelope({
              protocol: "anthropic_messages",
              trace_id: "pg-anthropic-1",
              selected_upstream_id: "anthropic-primary",
              duration_ms: 300,
              ttft_ms: 90,
              usage: { input_tokens: 5, output_tokens: 4, total_tokens: 9 },
              response: { content: [{ type: "text", text: "anthropic reply" }] },
            }),
          });
        }
        return route.fulfill({
          json: envelope({
            secret_masking: {
              triggered: true,
              count: 3,
              rules: [
                { rule: "openai_api_key", count: 2 },
                { vendor: "anthropic", kind: "api_key", count: 1 },
              ],
            },
          }),
        });
      }
      case "/api/traces/pg-trace-1":
        return route.fulfill({ json: traceDetail });
      case "/api/traces/pg-trace-1/observation":
        return route.fulfill({ json: {} });
      case "/api/traces/pg-trace-1/findings":
        return route.fulfill({ json: { id: "pg-trace-1", items: [], total: 0 } });
      case "/api/traces/pg-trace-1/raw":
        return route.fulfill({ json: { data: { request_protocol: "{}", response_protocol: "{}" } } });
      default:
        return route.fulfill({ json: {} });
    }
  });
  return state;
}

test("the protocol and model dropdowns use the shared select and list every enabled model", async ({ page }) => {
  const state = await mockPlayground(page);
  await page.goto("/playground");
  const protocol = page.getByTestId("playground-protocol");
  const model = page.getByTestId("playground-model");
  await expect(protocol).toHaveText("OpenAI Chat Completions");
  await expect(model).toHaveText("gpt-5");

  // Both dropdowns must share the form-control box with each other and with
  // the plain Input beside them (32px, sunken surface, plain border).
  const boxOf = async (locator) =>
    locator.evaluate((element) => {
      const style = getComputedStyle(element);
      return {
        height: style.height,
        background: style.backgroundColor,
        border: style.borderTopColor,
        radius: style.borderRadius,
      };
    });
  const tokens = await page.evaluate(() => {
    const probe = document.createElement("div");
    probe.style.backgroundColor = "var(--surface-2)";
    probe.style.borderTopColor = "var(--border)";
    document.body.append(probe);
    const style = getComputedStyle(probe);
    const colours = { surface: style.backgroundColor, border: style.borderTopColor };
    probe.remove();
    return colours;
  });
  const protocolBox = await boxOf(protocol);
  const modelBox = await boxOf(model);
  const inputBox = await boxOf(page.getByTestId("playground-max-tokens"));
  expect(protocolBox).toEqual(modelBox);
  expect(modelBox).toEqual(inputBox);
  expect(modelBox.height).toBe("32px");
  expect(modelBox.background).toBe(tokens.surface);
  expect(modelBox.border).toBe(tokens.border);

  // The model dropdown lists every enabled model (not just the prefilled one)
  // and keeps a single selection.
  await model.click();
  await expect(page.getByRole("option")).toHaveText(["gpt-5", "claude-3-5-sonnet", "qwen3-32b"]);
  await page.getByRole("option", { name: "claude-3-5-sonnet", exact: true }).click();
  await expect(model).toHaveText("claude-3-5-sonnet");
  await expect(page.getByRole("option")).toHaveCount(0);

  await protocol.click();
  await expect(page.getByRole("option")).toHaveText([
    "OpenAI Chat Completions",
    "OpenAI Responses",
    "Anthropic Messages",
  ]);
  await page.keyboard.press("Escape");
  await expect(protocol).toHaveText("OpenAI Chat Completions");

  await page.getByTestId("playground-user-prompt").fill("hello");
  await page.getByTestId("playground-run").click();
  await expect(page.getByTestId("playground-trace-id")).toHaveText("pg-trace-1");
  expect(state.bodies[0]?.model).toBe("claude-3-5-sonnet");
  expect(state.errors).toEqual([]);
});

test("the model dropdown is disabled with an empty hint when no model is enabled", async ({ page }) => {
  const state = await mockPlayground(page);
  state.models = [];
  await page.goto("/playground");
  const model = page.getByTestId("playground-model");
  await expect(model).toBeDisabled();
  await expect(model).toHaveText("Select a model");
  await expect(
    page.getByText("No enabled models available. Enable a model on an enabled channel first."),
  ).toBeVisible();

  await page.getByTestId("playground-user-prompt").fill("hello");
  await page.getByTestId("playground-run").click();
  await expect(page.getByTestId("playground-error")).toContainText("Enter a model and a user prompt first.");
  expect(state.bodies).toHaveLength(0);
  expect(state.errors).toEqual([]);
});

test("a non-streaming run shows output, metadata and links to the recorded trace", async ({ page }) => {
  const state = await mockPlayground(page);
  await page.goto("/playground");
  await expect(page.getByRole("heading", { name: "Browser Playground", exact: true })).toBeVisible();
  // The enabled model square prefills the model field.
  await expect(page.getByTestId("playground-model")).toHaveText("gpt-5");

  await page.getByTestId("playground-system-prompt").fill("be brief");
  await page.getByTestId("playground-user-prompt").fill("hello");
  await page.getByTestId("playground-run").click();

  await expect(page.getByTestId("playground-output")).toHaveText("hello from playground");
  await expect(page.getByTestId("playground-trace-id")).toHaveText("pg-trace-1");
  const meta = page.getByTestId("playground-meta");
  await expect(meta).toContainText("openai-primary");
  await expect(meta).toContainText("420 ms");
  await expect(meta).toContainText("120 ms");
  await expect(meta).toContainText("in 12 · out 8 · total 20");
  await expect(meta).toContainText("3 value(s) masked");
  await expect(meta).toContainText("openai_api_key × 2");
  await expect(meta).toContainText("anthropic × 1");

  expect(state.bodies).toHaveLength(1);
  expect(state.bodies[0]).toEqual({
    protocol: "chat_completions",
    model: "gpt-5",
    system_prompt: "be brief",
    user_prompt: "hello",
    stream: false,
    max_tokens: 0,
  });
  expect(state.headers[0].accept).toContain("application/json");

  await page.getByTestId("playground-trace-link").click();
  await expect(page).toHaveURL(/\/traces\/pg-trace-1$/);
  await expect(page.getByRole("heading", { name: "gpt-5", exact: true })).toBeVisible();
  await expect(page.getByRole("link", { name: "Back to list", exact: true })).toBeVisible();
  // The recorded conversation renders on the landing tab; the routing decision
  // and timing metrics live on the Usage tab.
  await expect(page.getByRole("tab", { name: "Conversation", selected: true })).toBeVisible();
  await expect(page.getByText("hello from playground")).toBeVisible();
  await page.getByRole("tab", { name: "Usage", exact: true }).click();
  await expect(page.getByText("Selected route target")).toBeVisible();
  await expect(page.getByText("openai-primary").first()).toBeVisible();
  await expect(page.getByText("0.42s (420 ms)").first()).toBeVisible();
  expect(state.errors).toEqual([]);
});

test("a streaming run relays SSE deltas and appends the trailing metadata event", async ({ page }) => {
  const state = await mockPlayground(page);
  state.mode = "sse";
  await page.goto("/playground");
  await expect(page.getByTestId("playground-model")).toHaveText("gpt-5");

  await page.getByTestId("playground-stream").click();
  await expect(page.getByTestId("playground-stream")).toHaveAttribute("data-state", "checked");
  await page.getByTestId("playground-user-prompt").fill("stream please");
  await page.getByTestId("playground-run").click();

  await expect(page.getByTestId("playground-output")).toHaveText("Hello");
  await expect(page.getByTestId("playground-trace-id")).toHaveText("pg-stream-1");
  await expect(page.getByTestId("playground-meta")).toContainText("in 3 · out 2 · total 5");
  await expect(page.getByTestId("playground-meta")).toContainText("510 ms");
  await expect(page.getByTestId("playground-meta")).toContainText("80 ms");
  await expect(page.getByText("Stream finished", { exact: true })).toBeVisible();

  expect(state.bodies[0]).toMatchObject({
    protocol: "chat_completions",
    model: "gpt-5",
    user_prompt: "stream please",
    stream: true,
  });
  expect(state.headers[0].accept).toContain("text/event-stream");
  expect(state.errors).toEqual([]);
});

test("an Anthropic Messages run sends its protocol shape and extracts text blocks", async ({ page }) => {
  const state = await mockPlayground(page);
  state.mode = "anthropic";
  await page.goto("/playground");
  await expect(page.getByTestId("playground-model")).toHaveText("gpt-5");

  await page.getByTestId("playground-protocol").click();
  await page.getByRole("option", { name: "Anthropic Messages", exact: true }).click();
  await expect(page.getByTestId("playground-protocol")).toHaveText("Anthropic Messages");
  await page.getByTestId("playground-max-tokens").fill("256");
  await page.getByTestId("playground-user-prompt").fill("ping");
  await page.getByTestId("playground-run").click();

  await expect(page.getByTestId("playground-output")).toHaveText("anthropic reply");
  await expect(page.getByTestId("playground-trace-id")).toHaveText("pg-anthropic-1");
  await expect(page.getByTestId("playground-meta")).toContainText("anthropic-primary");
  await expect(page.getByTestId("playground-meta")).toContainText("No secrets masked");

  expect(state.bodies[0]).toEqual({
    protocol: "anthropic_messages",
    model: "gpt-5",
    system_prompt: "",
    user_prompt: "ping",
    stream: false,
    max_tokens: 256,
  });
  expect(state.errors).toEqual([]);
});

test("an in-stream error keeps the partial output", async ({ page }) => {
  const state = await mockPlayground(page);
  state.mode = "sse-error";
  await page.goto("/playground");
  await expect(page.getByTestId("playground-model")).toHaveText("gpt-5");

  await page.getByTestId("playground-stream").click();
  await page.getByTestId("playground-user-prompt").fill("stream error please");
  await page.getByTestId("playground-run").click();

  await expect(page.getByTestId("playground-output")).toHaveText("Partial");
  await expect(page.getByTestId("playground-error")).toContainText("model failed mid-stream");
  await expect(page.getByTestId("playground-trace-id")).toHaveText("pg-stream-error");
  await expect(page.getByText("Stream finished", { exact: true })).toHaveCount(0);
  expect(state.errors).toEqual([]);
});

test("an upstream failure envelope is shown as an error without a trace link", async ({ page }) => {
  const state = await mockPlayground(page);
  state.mode = "envelope-error";
  await page.goto("/playground");
  await expect(page.getByTestId("playground-model")).toHaveText("gpt-5");

  await page.getByTestId("playground-user-prompt").fill("hello");
  await page.getByTestId("playground-run").click();

  await expect(page.getByTestId("playground-error")).toContainText("upstream unavailable");
  await expect(page.getByTestId("playground-trace-link")).toHaveCount(0);
  await expect(page.getByText("No trace id was returned for this request.")).toBeVisible();
  expect(state.errors).toEqual([]);
});

test("an HTTP validation error from the API is surfaced on the page", async ({ page }) => {
  const state = await mockPlayground(page);
  state.mode = "http-error";
  await page.goto("/playground");
  await expect(page.getByTestId("playground-model")).toHaveText("gpt-5");

  await page.getByTestId("playground-user-prompt").fill("hello");
  await page.getByTestId("playground-max-tokens").fill("99999");
  await page.getByTestId("playground-run").click();

  await expect(page.getByTestId("playground-error")).toContainText("max_tokens must be between 0 and 32768");
  expect(state.bodies[0]?.max_tokens).toBe(99999);
  expect(state.errors).toEqual([]);
});
