import { expect, test } from "@playwright/test";

// The pair the credential-masking audit table holds for the fixtures below: a
// 132-character project key as the client sent it, and the same-length stand-in
// the upstream received. Both are built rather than written out so the file
// carries no credential-shaped literal, and the two ends differ everywhere they
// can, which is the property the screens have to show.
const MASK_ORIGINAL = `sk-proj-${"a".repeat(60)}T3BlbkFJ${"b".repeat(56)}`;
const MASK_STAND_IN = `sk-proj-${"s".repeat(60)}T3BlbkFJ${"c".repeat(56)}`;

// The release check is the one read on the About page that only happens when a
// person presses the button, so what was requested is itself the assertion.
let releaseCheckReads = [];
// What the certificate form sent, captured by the test that drives it.

// The mocked socket, when a test needs the server side of a realtime push.
let realtimeSocket = null;
let realtimeSubscribed = false;

test.beforeEach(async ({ page }) => {
  releaseCheckReads = [];
  realtimeSocket = null;
  realtimeSubscribed = false;
  // The Monitor UI defaults to Chinese when no language is persisted, while
  // this smoke suite asserts English labels. Pin the language for every test.
  await page.addInitScript(() => {
    window.localStorage.setItem("trajecta.monitor.language", "en");
  });
  // Reading a colour by parsing its computed string stopped working once the
  // palette started resolving through `color-mix()`: Chromium reports those as
  // `oklab(...)`, and `match(/[\d.]+/g)` then reads three fractional channel
  // values as if they were 0-255 sRGB. Painting the colour into a one-pixel
  // canvas and reading the pixel back resolves whatever syntax Chromium
  // accepted into the sRGB channels the compositor would actually use.
  await page.addInitScript(() => {
    const canvas = document.createElement("canvas");
    canvas.width = 1;
    canvas.height = 1;
    const ctx = canvas.getContext("2d", { willReadFrequently: true });
    window.__paint = (colour) => {
      ctx.clearRect(0, 0, 1, 1);
      ctx.fillStyle = "#000";
      ctx.fillStyle = String(colour);
      ctx.fillRect(0, 0, 1, 1);
      const [r, g, b, a] = ctx.getImageData(0, 0, 1, 1).data;
      return { r, g, b, a: a / 255 };
    };
    // WCAG relative luminance of whatever `__paint` resolved.
    window.__luminance = (colour) => {
      const { r, g, b } = window.__paint(colour);
      const channel = (value) => {
        const v = value / 255;
        return v <= 0.03928 ? v / 12.92 : ((v + 0.055) / 1.055) ** 2.4;
      };
      return 0.2126 * channel(r) + 0.7152 * channel(g) + 0.0722 * channel(b);
    };
    // OKLab lightness, which is the scale a "is this surface dark?" threshold
    // was written against. Same maths as tests-unit/color-math.js.
    window.__oklabLightness = (colour) => {
      const { r, g, b } = window.__paint(colour);
      const linear = (value) => {
        const v = value / 255;
        return v <= 0.04045 ? v / 12.92 : ((v + 0.055) / 1.055) ** 2.4;
      };
      const [lr, lg, lb] = [r, g, b].map(linear);
      const l = Math.cbrt(0.4122214708 * lr + 0.5363325363 * lg + 0.0514459929 * lb);
      const m = Math.cbrt(0.2119034982 * lr + 0.6806995451 * lg + 0.1073969566 * lb);
      const s = Math.cbrt(0.0883024619 * lr + 0.2817188376 * lg + 0.6299787005 * lb);
      return 0.2104542553 * l + 0.793617785 * m - 0.0040720468 * s;
    };
  });
  // The console keeps one realtime socket open. The mock layer answers /api/**
  // but not the WebSocket upgrade, so without this every test would spend its
  // run in the reconnect backoff and log a failed connection per attempt. A
  // handler that does nothing is a socket that stays open and silent. Keeping
  // the route lets a test push the server half of a topic message.
  await page.routeWebSocket(/\/api\/events\/ws/, (ws) => {
    realtimeSocket = ws;
    ws.onMessage((message) => {
      try {
        if (Array.isArray(JSON.parse(String(message)).topics)) {
          realtimeSubscribed = true;
        }
      } catch {
        // A malformed frame is not this test's concern.
      }
    });
  });
  await page.route("**/api/**", async (route) => {
    const url = new URL(route.request().url());
    const path = url.pathname;
    const method = route.request().method();

    if (path === "/api/auth/status") {
      return route.fulfill({ json: { auth_required: false } });
    }
    if (path === "/api/onboarding") {
      return route.fulfill({ json: onboardingPayload() });
    }
    if (path === "/api/events/summary") {
      return route.fulfill({ json: eventSummaryPayload() });
    }
    if (path === "/api/events/read-all" && method === "POST") {
      return route.fulfill({ json: { updated: 3 } });
    }
    if (path === "/api/events") {
      expect(url.searchParams.get("window")).toBe("all");
      expect(url.searchParams.get("status")).toBe("unread");
      return route.fulfill({ json: eventListPayload() });
    }
    if (path === "/api/models") {
      return route.fulfill({ json: modelListPayload() });
    }
    if (path === "/api/model-square") {
      return route.fulfill({ json: modelSquarePayload() });
    }
    if (path === "/api/usage/endpoints" || path === "/api/usage/models" || path === "/api/usage/providers") {
      return route.fulfill({ json: usageQualityPayload(url) });
    }
    if (path === "/api/auth/tokens" && method === "GET") {
      return route.fulfill({ json: tokenListPayload() });
    }
    if (path === "/api/auth/tokens" && method === "POST") {
      const body = route.request().postDataJSON();
      // The dialog hides the single-valued scope and turns the picked expiry
      // into the Go duration the API takes.
      expect(body.name).toBe("local-dev");
      expect(body.scope).toBe("api");
      expect(body.ttl).toMatch(/^(\d+s)?$/);
      expect(Array.isArray(body.allowed_models)).toBe(true);
      expect(typeof body.rpm_limit).toBe("number");
      return route.fulfill({ json: { token: `sk-${"a".repeat(40)}`, prefix: "sk-aaaaaaaa" } });
    }
    if (path === "/api/models/gpt-5") {
      return route.fulfill({ json: modelDetailPayload() });
    }
    if (path === "/api/channels" && method === "GET") {
      return route.fulfill({ json: channelListPayload() });
    }
    if (path === "/api/channels" && method === "POST") {
      const body = route.request().postDataJSON();
      expect(body.provider_preset).toBe("openai");
      expect(body.base_url).toBe("https://api.openai.example/v1");
      expect(body.api_key).toBe("sk-test-secret");
      expect(body.models).toEqual(["gpt-5"]);
      expect(body.capabilities.chat_completions).toBe(true);
      expect(body.capabilities.responses).toBe(true);
      return route.fulfill({ json: channelDetailPayload() });
    }
    if (path === "/api/provider-probe" && method === "POST") {
      const body = route.request().postDataJSON();
      expect(body.base_url).toBe("https://api.openai.example/v1");
      expect(body.api_type).toBe("chat_completions");
      return route.fulfill({ json: providerProbePreviewPayload() });
    }
    if (path === "/api/provider-probe/report" && method === "POST") {
      const body = route.request().postDataJSON();
      expect(body).toEqual({ channel_id: "openai-primary" });
      return route.fulfill({ json: providerProbeBatchReportPayload() });
    }
    if (path === "/api/provider-probe/report/apply" && method === "POST") {
      const body = route.request().postDataJSON();
      expect(body).toEqual({ channel_id: "openai-primary" });
      expect(JSON.stringify(body)).not.toContain("sk-test-secret");
      return route.fulfill({
        json: {
          report: providerProbeBatchReportPayload(),
          applied: [{ channel_id: "openai-primary", status: "detected", applied: true, applied_fields: ["capabilities.models"] }],
        },
      });
    }
    if (path === "/api/provider-model-test" && method === "POST") {
      const body = route.request().postDataJSON();
      // The quick test only names what to probe; the channel already holds the
      // credential, so the payload must not carry one.
      expect(body.channel_id).toBe("openai-primary");
      expect(body.model).toBe("gpt-5");
      expect(body.protocol).toBe("auto");
      const raw = JSON.stringify(body);
      expect(raw).not.toContain("sk-test-secret");
      expect(raw).not.toMatch(/api[_-]?key|authorization/i);
      return route.fulfill({ json: providerModelTestPayload(body) });
    }
    if (path === "/api/provider-setup/validate" && method === "POST") {
      const body = route.request().postDataJSON();
      expect(body.base_url).toBe("https://api.openai.example/v1");
      expect(body.api_key).toBe("sk-test-secret");
      return route.fulfill({ json: providerSetupValidatePayload(body) });
    }
    if (path === "/api/provider-setup/apply" && method === "POST") {
      const body = route.request().postDataJSON();
      expect(body.base_url).toBe("https://api.openai.example/v1");
      expect(body.api_key).toBe("sk-test-secret");
      expect(body.api_type).toBe("chat_completions");
      expect(body.protocol_family).toBe("openai_compatible");
      return route.fulfill({ json: { applied: true, channel: channelDetailPayload() } });
    }
    if (path === "/api/provider-presets") {
      return route.fulfill({ json: providerPresetPayload() });
    }
    if (path === "/api/catalog/providers") {
      return route.fulfill({ json: providerCatalogPayload() });
    }
    if (path === "/api/channels/openai-primary" && method === "GET") {
      return route.fulfill({ json: channelDetailPayload() });
    }
    if (path === "/api/channels/openai-primary" && method === "PATCH") {
      return route.fulfill({ json: channelDetailPayload() });
    }
    if (path === "/api/channels/openai-primary/probe") {
      const body = route.request().postDataJSON();
      expect(body.enable_discovered).toBe(false);
      expect(body.detect_provider).toBe(true);
      return route.fulfill({ status: 502, json: probeFailurePayload() });
    }
    if (path === "/api/channels/openai-primary/models") {
      return route.fulfill({ json: { model: "gpt-manual", enabled: true, source: "manual" } });
    }
    if (path === "/api/channels/openai-primary/models/gpt-5") {
      return route.fulfill({ json: { ok: true } });
    }
    if (path === "/api/channels/openai-primary/models/batch" && method === "PATCH") {
      const body = route.request().postDataJSON();
      expect(body).toEqual({ models: ["gpt-new"], enabled: true });
      return route.fulfill({ json: { updated: 1, models: ["gpt-new"], enabled: true } });
    }
    // The routing page owns the strategy, limits and dry-run inspector tabs, and
    // the alias table is a tab of the model page. Each panel mounts only when
    // its tab is opened, so these mocks are what those tabs read.
    if (path === "/api/settings/routing" && method === "GET") {
      return route.fulfill({ json: routingSettingsPayload() });
    }
    if (path === "/api/settings/routing" && method === "PATCH") {
      return route.fulfill({ json: route.request().postDataJSON() });
    }
    if (path === "/api/routing/inspect" && method === "POST") {
      const body = route.request().postDataJSON();
      expect(body.endpoint).toBe("responses");
      expect(body.model).toBe("gpt-5");
      return route.fulfill({ json: routeInspectPayload(body) });
    }
    if (path === "/api/model-aliases" && method === "GET") {
      return route.fulfill({ json: { items: modelAliasPayload() } });
    }
    if (path === "/api/traces/filter-options") {
      return route.fulfill({ json: traceFilterOptionsPayload(url.searchParams.get("window") || "all") });
    }
    if (path === "/api/traces") {
      return route.fulfill({ json: traceListPayload() });
    }
    if (path === "/api/traces/trace-routed") {
      return route.fulfill({ json: tracePayload() });
    }
    if (path === "/api/traces/trace-routed/raw") {
      return route.fulfill({ json: { data: { request_protocol: "{}", response_protocol: "{}" } } });
    }
    if (path === "/api/traces/trace-routed/reanalyze" && method === "POST") {
      return route.fulfill({ json: { job: analysisJobPayload({ id: 301, job_type: "trace_reanalyze", target_type: "trace", target_id: "trace-routed", status: "completed" }) } });
    }
    if (path === "/api/traces/trace-routed/observation" || path === "/api/traces/trace-routed/findings" || path === "/api/traces/trace-routed/performance") {
      return route.fulfill({ json: {} });
    }
    // A trace whose observation has been parsed: the 会话 tab renders its nodes,
    // and its one finding names a node to jump to.
    if (path === "/api/traces/trace-parsed") {
      return route.fulfill({ json: parsedTracePayload() });
    }
    if (path === "/api/traces/trace-parsed/raw") {
      return route.fulfill({ json: { data: { request_protocol: "{}", response_protocol: "{}" } } });
    }
    if (path === "/api/traces/trace-parsed/observation") {
      return route.fulfill({ json: parsedObservationPayload() });
    }
    if (path === "/api/traces/trace-parsed/findings") {
      return route.fulfill({ json: parsedFindingsPayload() });
    }
    if (path === "/api/traces/trace-parsed/performance") {
      return route.fulfill({ json: { performance: { duration_ms: 1200, ttft_ms: 120, tokens_per_sec: 18.5 } } });
    }
    // The audit finding's locate read names the node and the value that proved
    // it; the value is what the conversation highlights, the node is the step.
    // The credential audit row's locate read: every step that carries the
    // original value, addressed by the step the conversation opens.
    if (path === "/api/traces/trace-parsed/secret-masks/mask-1/locate") {
      return route.fulfill({
        json: {
          id: "trace-parsed",
          mask_id: "mask-1",
          anchor: "node_result_failed",
          items: [
            {
              node_id: "node_result_failed",
              node_path: "$.input[4]",
              anchor: "node_result_failed",
              view: "text",
              start: 0,
              end: MASK_ORIGINAL.length,
            },
          ],
        },
      });
    }
    if (path === "/api/traces/trace-parsed/findings/finding-1/locate") {
      return route.fulfill({
        json: {
          id: "trace-parsed",
          finding_id: "finding-1",
          anchor: "node_result_failed",
          value: "permission denied",
          node_id: "node_result_failed",
          node_path: "$.input[4]",
          view: "text",
          start: 0,
          end: 17,
        },
      });
    }
    // A trace that declared two tools and called one of them: the 工具调用 tab is
    // one row per tool, and the called one opens its input/output transcript.
    if (path === "/api/traces/trace-tools") {
      return route.fulfill({ json: toolsTracePayload() });
    }
    if (path === "/api/traces/trace-tools/raw") {
      return route.fulfill({ json: { data: { request_protocol: "{}", response_protocol: "{}" } } });
    }
    if (path === "/api/traces/trace-tools/observation") {
      return route.fulfill({ json: { id: "trace-tools", summary: { status: "parsed", parser: "openai", provider: "openai" }, nodes: [], request_tree: [], response_tree: [] } });
    }
    if (path === "/api/traces/trace-tools/findings") {
      return route.fulfill({ json: { items: [], total: 0 } });
    }
    if (path === "/api/traces/trace-tools/performance") {
      return route.fulfill({ json: { performance: { duration_ms: 800, ttft_ms: 90, tokens_per_sec: 20 } } });
    }
    if (path === "/api/traces/trace-raw") {
      return route.fulfill({ json: rawTracePayload() });
    }
    if (path === "/api/traces/trace-raw/raw") {
      return route.fulfill({ json: rawProtocolPayload() });
    }
    if (path === "/api/traces/trace-raw/download") {
      return route.fulfill({ body: "raw cassette bytes\n", contentType: "application/octet-stream" });
    }
    if (path === "/api/traces") {
      return route.fulfill({ json: traceListPayload() });
    }
    if (path === "/api/sessions") {
      return route.fulfill({ json: sessionListPayload() });
    }
    if (path === "/api/about") {
      return route.fulfill({ json: aboutPayload() });
    }
    if (path === "/api/version/latest") {
      releaseCheckReads.push(url.toString());
      return route.fulfill({ json: releaseCheckPayload() });
    }
    if (path === "/api/system/host") {
      return route.fulfill({ json: systemHostPayload() });
    }
    if (path === "/api/system/runtime") {
      return route.fulfill({ json: systemRuntimePayload() });
    }
    if (path === "/api/system/db") {
      return route.fulfill({
        json: {
          driver: "postgres",
          supported: true,
          unsupported: false,
          server: { version: "PostgreSQL 17.2" },
          database: { size_bytes: 5 * 1024 ** 3 },
          activity: { sessions: 2, total_sessions: 5 },
          warnings: [],
        },
      });
    }
    if (path === "/api/settings/analysis-queue") {
      const payload = {
        parse_max_attempts: 3,
        backfill_enabled: true,
        backfill_batch_size: 2,
        backfill_interval_ms: 5000,
        backfill_chunk_size: 1000,
        backfill_low_watermark: 200,
        backfill_scope: "declarers",
        runtime_attached: true,
        queue: {
          fresh_queued: 4,
          fresh_running: 1,
          backfill_queued: 120,
          backfill_running: 0,
          running: 1,
          failed: 0,
          attributed: 315,
        },
        backfill: { project_through: "2026-11-20T10:00:00Z", completed_at: null },
      };
      // The live-topic read asks for stats explicitly; plain readers (Live,
      // Services) stay on the light shape the backend actually returns.
      if (url.searchParams.get("include_stats") === "1") {
        payload.stats = {
          transport: { mode: "embedded", stream_prefix: "trajecta", connected: true, embedded_store_dir: "/app/data/traces/queue" },
          topics: [
            {
              topic: "parse.fresh",
              stream: "trajecta_parse_fresh",
              subject: "trajecta.parse.fresh",
              messages: 4,
              bytes: 2048,
              consumers: 1,
              pending: 4,
              ack_pending: 0,
              redelivered: 0,
            },
            {
              topic: "parse.backfill",
              stream: "trajecta_parse_backfill",
              subject: "trajecta.parse.backfill",
              messages: 120,
              bytes: 61440,
              consumers: 1,
              pending: 120,
              ack_pending: 0,
              redelivered: 0,
            },
            {
              topic: "analysis",
              stream: "trajecta_analysis",
              subject: "trajecta.analysis",
              messages: 0,
              bytes: 0,
              consumers: 1,
              pending: 0,
              ack_pending: 0,
              redelivered: 0,
            },
          ],
        };
      }
      return route.fulfill({ json: payload });
    }
    if (path === "/api/operation-audits") {
      return route.fulfill({
        json: { items: [], total: 0, limit: 50, has_more: false, refreshed_at: "2026-12-20T10:00:00Z" },
      });
    }
    if (path === "/api/settings/network-proxy") {
      if (method === "PATCH") {
        const body = route.request().postDataJSON();
        const httpProxy = body.http_proxy && !body.http_proxy.includes("://") ? `http://${body.http_proxy}` : body.http_proxy;
        return route.fulfill({
          json: {
            ...body,
            http_proxy: httpProxy,
            effective_https_proxy: body.https_proxy || httpProxy,
          },
        });
      }
      return route.fulfill({ json: { enabled: false, http_proxy: "", https_proxy: "", no_proxy: "" } });
    }
    if (path === "/api/findings") {
      return route.fulfill({ json: parsedFindingsPayload() });
    }
    if (path === "/api/secret-masks") {
      // Both callers narrow the read by trace; the events page adds the rule the
      // notification named. Anything else would return rows from another
      // request, which is the bug this endpoint's filters exist to prevent.
      expect(url.searchParams.get("trace_id")).toBe("trace-parsed");
      const rule = url.searchParams.get("rule");
      if (rule !== null) {
        expect(rule).toBe("openai.project_key");
      }
      return route.fulfill({ json: credentialMaskPayload() });
    }
    if (path === "/api/responses/audit/trace") {
      expect(["resp_123", "resp 123/encoded"]).toContain(url.searchParams.get("response_id"));
      return route.fulfill({ json: responsesAuditTracePayload() });
    }
    if (path === "/api/responses/function-executors") {
      return route.fulfill({ json: responsesFunctionExecutorsPayload() });
    }
    if (path === "/api/analysis") {
      return route.fulfill({ json: analysisPayload() });
    }
    if (path === "/api/analysis/jobs") {
      return route.fulfill({ json: { total: 1, items: [analysisJobPayload()] } });
    }
    if (path === "/api/analysis/batch/reanalyze" && method === "POST") {
      const body = route.request().postDataJSON();
      expect(body.missing_usage).toBe(true);
      expect(body.repair_usage).toBe(true);
      return route.fulfill({ json: { job: analysisJobPayload({ id: 202, job_type: "batch_reanalyze", target_type: "batch", target_id: "trace_filter", status: "queued" }) } });
    }
    return route.fulfill({ status: 404, json: { error: `unhandled ${method} ${path}` } });
  });
});

// On a phone the rail lives in a drawer behind the bar's menu button; a test
// that reaches for rail chrome opens it first.
async function openRail(page, isMobile) {
  if (!isMobile) {
    return;
  }
  await page.getByRole("button", { name: "Primary navigation" }).click();
  await expect(page.getByRole("dialog", { name: "Primary navigation" })).toBeVisible();
}

// The browser's first subscription frame is what proves the console socket is
// ready for a server push; sending before it would race the page's own connect.
async function pushRealtimeTopic(topic) {
  await expect.poll(() => realtimeSubscribed).toBe(true);
  realtimeSocket.send(JSON.stringify({ topic }));
}

test("models marketplace and detail render", async ({ page }) => {
  await page.goto("/models");
  await expect(page.getByRole("heading", { name: "Models", exact: true })).toBeVisible();
  // The square is the inventory table now: one row per configured model, with
  // its channel support chips, coverage and callable state. Usage stays a tab away.
  await expect(page.getByRole("tab", { name: "Inventory" })).toHaveAttribute("aria-selected", "true");
  const row = page.locator('[data-slot="model-row"]');
  await expect(row).toHaveCount(1);
  await expect(row).toContainText("OpenAI Primary");
  await expect(row).toContainText("1/1");
  await expect(row).toContainText("Available");
  await expect(page.getByRole("link", { name: /gpt-5/i })).toBeVisible();
  await expect(page.getByText("OpenAI Primary").first()).toBeVisible();

  await page.getByRole("link", { name: /gpt-5/i }).first().click();
  await expect(page.getByRole("heading", { name: "gpt-5" })).toBeVisible();
  // The detail keeps the facts card, the derived protocols and the channels that
  // serve the model; the config editor and usage tab stay reachable below.
  await expect(page.getByText("Facts and description")).toBeVisible();
  await expect(page.getByText("Protocols")).toBeVisible();
  const protocolsPanel = page
    .locator('[data-slot="panel"]')
    .filter({ has: page.getByRole("heading", { name: "Protocols", exact: true }) });
  await expect(protocolsPanel).toContainText("chat_completions");
  await expect(protocolsPanel).toContainText("responses");
  await expect(protocolsPanel).not.toContainText("native_responses");
  await expect(page.getByText("Channel coverage")).toBeVisible();
  await expect(page.getByText("openai-primary").first()).toBeVisible();

  await page.getByRole("tab", { name: "Live usage" }).click();
  await expect(page.getByText("1 missing usage").first()).toBeVisible();
  await expect(page.getByText("Channel usage")).toBeVisible();
});

test("models usage tab draws trend charts and omits zero-usage models", async ({ page }) => {
  const base = modelListPayload();
  const idle = {
    ...base.items[0],
    model: "idle-model",
    display_name: "Idle Model",
    summary: usageSummary(),
    today: usageSummary(),
    trends: [],
  };
  await page.route(/\/api\/models(\?.*)?$/, (route) => {
    if (route.request().method() !== "GET") return route.fallback();
    return route.fulfill({ json: { ...base, items: [...base.items, idle] } });
  });
  await page.goto("/models?tab=usage");
  await expect(page.getByRole("tab", { name: "Live usage" })).toHaveAttribute("aria-selected", "true");
  const trendToggle = page.getByRole("radiogroup", { name: "Trend" });
  await expect(trendToggle).toBeVisible();
  await expect(trendToggle.getByRole("radio", { name: "Tokens", exact: true })).toHaveAttribute("aria-checked", "true");
  await expect(page.locator(".recharts-surface").first()).toBeVisible();
  // Only the model with traffic is a series; the idle model and the old usage
  // cards, search and pager are gone.
  await expect(page.locator(".recharts-line")).toHaveCount(1);
  await expect(page.getByText("Idle Model")).toHaveCount(0);
  const order = await page.evaluate(() => {
    const chart = document.querySelector('[data-slot="panel"]');
    const stats = document.querySelector('[data-slot="stat-strip"]');
    return Boolean(chart && stats && chart.compareDocumentPosition(stats) & Node.DOCUMENT_POSITION_FOLLOWING);
  });
  expect(order).toBe(true);
  const stats = page.locator('[data-slot="stat-strip"]');
  await expect(stats.locator('[data-slot="stat"]').filter({ hasText: "Models" }).locator("strong")).toHaveText("1");
  await expect(stats).toContainText("23K");
  await expect(page.getByText("1 missing usage").first()).toBeVisible();
  await expect(page.locator(".model-market-card")).toHaveCount(0);
  await expect(page.locator(".model-market-grid")).toHaveCount(0);
  await expect(page.getByPlaceholder("Search model name")).toHaveCount(0);

  const chartHeadings = page.locator(".usage-chart-panel .breakdown-title");
  await trendToggle.getByRole("radio", { name: "Requests and failures", exact: true }).click();
  await expect(page.locator(".usage-chart-panel")).toHaveCount(2);
  await expect(page.locator(".recharts-line")).toHaveCount(2);
  await expect(chartHeadings).toHaveText(["Requests", "Failed"]);
  await trendToggle.getByRole("radio", { name: "Rate", exact: true }).click();
  await expect(page.locator(".usage-chart-panel")).toHaveCount(2);
  await expect(chartHeadings).toHaveText(["RPM (r/m)", "TPM (t/m)"]);
  await trendToggle.getByRole("radio", { name: "TTFT and latency", exact: true }).click();
  await expect(page.locator(".usage-chart-panel")).toHaveCount(2);
  await expect(chartHeadings).toHaveText(["Avg TTFT", "Latency"]);
});

test("models usage tab shows its empty state when no model has traffic", async ({ page }) => {
  await page.route(/\/api\/models(\?.*)?$/, (route) => {
    if (route.request().method() !== "GET") return route.fallback();
    return route.fulfill({ json: { ...modelListPayload(), items: [] } });
  });
  await page.goto("/models?tab=usage");
  await expect(page.getByText("No trend data")).toBeVisible();
  await expect(page.getByText("No models", { exact: true })).toBeVisible();
  await expect(page.getByText("No model produced traffic in the current window.")).toBeVisible();
  const stats = page.locator('[data-slot="stat-strip"]');
  await expect(stats.locator('[data-slot="stat"]').filter({ hasText: "Models" }).locator("strong")).toHaveText("0");
});

test("channel management renders and supports core actions", async ({ page }) => {
  await page.goto("/providers");
  await expect(page.getByRole("heading", { name: "Channels", exact: true })).toBeVisible();
  await expect(page.getByText("web-managed").first()).toBeVisible();
  await expect(page.getByText("encrypted-local").first()).toBeVisible();
  await page.getByRole("button", { name: "New channel" }).click();
  await expect(page.getByRole("heading", { name: "Create channel" })).toBeVisible();
  await expect(page.getByRole("tab", { name: "Official providers" })).toHaveAttribute("aria-selected", "true");
  // The official tab lists the built-in providers directly; clicking one fills
  // the endpoint from the catalog, so only the key and optional models remain.
  const createDialog = page.locator(".provider-create-modal");
  await expect(createDialog.locator(".provider-catalog-card")).toHaveCount(3);
  // A wrapped protocol list must grow the card, not spill into the next grid
  // row. The catalog used to clip these cards to a fixed 66px row.
  const clippedCard = await createDialog.locator(".provider-catalog-card").evaluateAll((cards) =>
    cards.some((card) => card.scrollHeight > card.clientHeight + 1),
  );
  expect(clippedCard).toBe(false);
  await page.locator(".provider-catalog-card").filter({ hasText: "OpenAI" }).first().click();
  // The compact selection row replaces the old endpoint/description summary;
  // its link icon opens the plugin detail drawer.
  await expect(createDialog.locator(".provider-selected-row")).toBeVisible();
  await expect(createDialog.getByRole("button", { name: "View channel plugin details" })).toBeVisible();
  await createDialog.getByLabel("API key").fill("sk-test-secret");
  await createDialog.getByLabel("Models").fill("gpt-5");
  await expect(page.getByRole("button", { name: "Create channel" })).toBeEnabled();
  await page.getByRole("button", { name: "Create channel" }).click();
  await expect(page.getByRole("heading", { name: "Create channel" })).toBeHidden();

  await expect(page).toHaveURL(/channels\/openai-primary/);
  await expect(page.getByRole("heading", { name: "OpenAI Primary" })).toBeVisible();
  await expect(page.getByText("config source").first()).toBeVisible();
  await expect(page.getByText("web-managed").first()).toBeVisible();
  await expect(page.getByText("chat_completions").first()).toBeVisible();
  await expect(page.getByText("1 missing usage").first()).toBeVisible();
  await expect(page.getByText("encrypted-local").first()).toBeVisible();
  // A discovered-but-disabled model has to stay visibly marked as both. The card
  // used to print one combined "discovered, disabled" span; it now names the
  // source beside the model name and carries the state as its own tag, so the
  // assertion moved into the row the same way.
  const discoveredCard = page.locator(".provider-model-card").filter({ hasText: "gpt-new" });
  await expect(discoveredCard.getByText("probe discovered")).toBeVisible();
  await expect(discoveredCard.getByText("Disabled")).toBeVisible();

  await page.getByRole("button", { name: "Edit channel" }).click();
  await expect(page.getByRole("heading", { name: "Edit channel" })).toBeVisible();
  await expect(page.getByLabel("Channel preset")).toHaveText("openai");
  await expect(page.locator(".provider-edit-modal").getByText(/^Enabled$/)).toHaveCount(0);
  await page.getByRole("button", { name: "Advanced options" }).click();
  await expect(page.getByLabel("API type")).toHaveText("Chat Completions");
  await expect(page.getByLabel("protocol")).toHaveText("openai_compatible");
  await expect(page.getByLabel("Routing profile")).toHaveText("openai_default");
  await expect(page.locator("textarea")).toContainText("Authorization: ***");
  await page.getByRole("button", { name: "Cancel" }).click();

  await page.getByPlaceholder("Add model manually").fill("gpt-manual");
  await page.getByRole("button", { name: "Add model" }).click();
  await expect(page.getByRole("button", { name: "Adding" })).toBeHidden();

  await page.getByRole("button", { name: "Probe channel" }).click();
  await expect(page.getByText("auth_error").first()).toBeVisible();
  await expect(page.getByText(/Verify the API key/i).first()).toBeVisible();
  await expect(page.getByRole("heading", { name: "Probe suggestions" })).toBeVisible();
  await expect(page.getByText("chat_completions").first()).toBeVisible();

  await page.getByRole("button", { name: "Enable discovered (1)" }).click();
  await expect(page.getByRole("button", { name: "Enabling" })).toBeHidden();
});

// The edit dialog used to call the mutation object as if it were the function
// (`await onSave()`), so "Save changes" threw before any request was made and a
// corrected base URL could never be persisted. It now submits through `.mutate()`.
test("editing a channel persists a corrected base URL", async ({ page }) => {
  await page.goto("/providers/openai-primary");

  await page.getByRole("button", { name: "Edit channel" }).click();
  await expect(page.getByRole("heading", { name: "Edit channel" })).toBeVisible();
  await page.getByLabel("Base URL").fill("https://api.openai.example/v2");

  const patched = page.waitForRequest((request) => request.method() === "PATCH" && new URL(request.url()).pathname === "/api/channels/openai-primary");
  await page.getByRole("button", { name: "Save changes" }).click();

  const body = (await patched).postDataJSON();
  expect(body.base_url).toBe("https://api.openai.example/v2");
  await expect(page.getByRole("heading", { name: "Edit channel" })).toBeHidden();
});

// A custom channel (no provider preset) is edited with the same controls the
// create flow uses: the checked protocols are the configuration of record, the
// API surface is derived from them on save, and capability keys the form does
// not edit (tool_calling here) ride along untouched instead of being dropped.
test("custom channel edit derives the API surface from checked protocols", async ({ page }) => {
  const customDetail = {
    ...channelDetailPayload(),
    provider_preset: "",
    api_type: "messages",
    protocol_family: "anthropic_messages",
    routing_profile: "anthropic_default",
    capabilities: { responses: false, chat_completions: false, messages: true, gemini_generate_content: false, tool_calling: true },
  };
  await page.route(/\/api\/channels\/openai-primary(\?.*)?$/, (route) => {
    if (route.request().method() === "GET") {
      return route.fulfill({ json: customDetail });
    }
    return route.fulfill({ json: { ...customDetail, ...route.request().postDataJSON() } });
  });
  await page.goto("/providers/openai-primary");

  await page.getByRole("button", { name: "Edit channel" }).click();
  const dialog = page.locator(".provider-edit-modal");
  await expect(dialog.getByRole("heading", { name: "Edit channel" })).toBeVisible();
  // No protocol-family picker for a custom channel; the supported protocols are
  // the only interface control.
  await expect(dialog.getByLabel("Protocol family")).toHaveCount(0);
  await expect(dialog.getByRole("group", { name: "Supported protocols" })).toBeVisible();
  await expect(dialog.getByLabel("Anthropic Messages")).toBeChecked();
  await expect(dialog.getByLabel("Chat Completions")).not.toBeChecked();
  // Advanced options hide the API type / protocol selectors for custom channels.
  await page.getByRole("button", { name: "Advanced options" }).click();
  await expect(dialog.getByLabel("API type")).toHaveCount(0);
  await expect(dialog.getByLabel("protocol")).toHaveCount(0);
  // Chat Completions joins Messages: Chat wins the derived surface.
  await dialog.getByLabel("Chat Completions").check();

  const patched = page.waitForRequest((request) => request.method() === "PATCH" && new URL(request.url()).pathname === "/api/channels/openai-primary");
  await page.getByRole("button", { name: "Save changes" }).click();

  const body = (await patched).postDataJSON();
  expect(body.provider_preset).toBe("");
  expect(body.api_type).toBe("chat_completions");
  expect(body.protocol_family).toBe("openai_compatible");
  expect(body.routing_profile).toBe("openai_default");
  expect(body.capabilities.chat_completions).toBe(true);
  expect(body.capabilities.messages).toBe(true);
  expect(body.capabilities.tool_calling).toBe(true);
});

// Creating a token is a rare, deliberate act, so its form lives behind a button
// in a dialog instead of occupying a card above the list it appends to.
test("API tokens are created in a dialog and copied from it", async ({ page, context }) => {
  await context.grantPermissions(["clipboard-read", "clipboard-write"]);
  await page.goto("/connect?tab=tokens");
  await expect(page.getByRole("heading", { name: "Active tokens" })).toBeVisible();

  // Scope is neither a choice nor a column: every row would read the same word.
  await expect(page.locator(".token-table-head span")).toHaveCount(8);
  await expect(page.locator(".token-table-head")).not.toContainText("Scope");
  await expect(page.locator(".token-table-head")).toContainText("Policy");
  await expect(page.locator(".token-policy").first()).toContainText("gpt-4o-mini");
  await expect(page.locator(".token-policy").first()).toContainText("60 req/min");

  // The form is not on the page until the button opens it.
  await expect(page.locator("#token-name")).toHaveCount(0);
  await page.getByRole("button", { name: "Create token" }).click();
  await expect(page.getByRole("heading", { name: "Create token" })).toBeVisible();

  // Scope has exactly one value, so the form does not offer a choice, and the
  // expiry is a time picker rather than a free-text TTL.
  await expect(page.locator("#token-scope")).toHaveCount(0);
  await expect(page.locator("#token-expiry")).toHaveAttribute("type", "datetime-local");
  await expect(page.locator("#token-allowed-models")).toBeVisible();
  await expect(page.locator("#token-rpm-limit")).toBeVisible();
  await page.locator("#token-expiry").fill("2030-01-02T10:30");
  await page.locator("#token-allowed-models").fill("gpt-4o-mini, claude-sonnet-4-5");
  await page.locator("#token-rpm-limit").fill("60");
  const created = page.waitForRequest((request) => request.method() === "POST" && new URL(request.url()).pathname === "/api/auth/tokens");
  await page.getByRole("button", { name: "Generate token" }).click();
  const createdBody = (await created).postDataJSON();
  expect(createdBody.allowed_models).toEqual(["gpt-4o-mini", "claude-sonnet-4-5"]);
  expect(createdBody.rpm_limit).toBe(60);

  const secret = page.locator(".token-secret-value");
  await expect(secret).toHaveText(`sk-${"a".repeat(40)}`);
  // One click selects the whole secret, which is the fallback wherever the
  // clipboard API is unavailable - a Monitor served over plain HTTP.
  await expect(secret).toHaveCSS("user-select", "all");

  await page.getByRole("button", { name: "Copy" }).click();
  await expect(page.getByRole("button", { name: "Copied" })).toBeVisible();
  expect(await page.evaluate(() => navigator.clipboard.readText())).toBe(`sk-${"a".repeat(40)}`);

  await page.getByRole("button", { name: "Done" }).click();
  await expect(page.getByRole("heading", { name: "Create token" })).toBeHidden();
});

// The expiry field starts empty and empty means "never expires", so the request
// has to carry no ttl at all rather than a zero one.
test("a token with no expiry sends no ttl", async ({ page }) => {
  await page.goto("/connect?tab=tokens");
  await page.getByRole("button", { name: "Create token" }).click();

  const created = page.waitForRequest((request) => request.method() === "POST" && new URL(request.url()).pathname === "/api/auth/tokens");
  await page.getByRole("button", { name: "Generate token" }).click();

  const createdBody = (await created).postDataJSON();
  expect(createdBody.ttl).toBe("");
  expect(createdBody.allowed_models).toEqual([]);
  expect(createdBody.rpm_limit).toBe(0);
  await expect(page.locator(".token-secret-value")).toBeVisible();
});

// /channels is the canonical address now and /routing is a page of its own
// again. /providers is an old bookmark: it redirects to the channel page and
// keeps the query string, so a link that names a window still lands on that
// window.
test("the old provider addresses redirect while routing is its own page", async ({ page }) => {
  await page.goto("/routing?window=7d");
  await expect(page).toHaveURL(/\/routing\?window=7d$/);
  await expect(page.getByRole("heading", { name: "Routing", exact: true })).toBeVisible();

  await page.goto("/providers");
  await expect(page).toHaveURL(/\/channels$/);

  await page.goto("/providers/openai-primary?window=7d");
  await expect(page).toHaveURL(/\/channels\/openai-primary\?window=7d$/);
});

// Routing is a standalone destination again, so the rail draws it beside
// channels; the channel entry no longer lights up for it. Sessions and projects
// remain tabs of Traffic rather than rail entries of their own.
test("the rail draws routing and channels as separate destinations", async ({ page, isMobile }) => {
  await page.goto("/overview");
  await openRail(page, isMobile);
  const nav = page.getByRole("navigation", { name: "Primary navigation" });
  await expect(nav.locator('a[href="/channels"]')).toBeVisible();
  await expect(nav.locator('a[href="/routing"]')).toBeVisible();
  await expect(nav.locator('a[href="/providers"]')).toHaveCount(0);
  await expect(nav.locator('a[href="/sessions"]')).toHaveCount(0);
  await expect(nav.locator('a[href="/projects"]')).toHaveCount(0);

  // The routing entry lights up on its own page.
  await page.goto("/routing");
  await openRail(page, isMobile);
  await expect(nav.locator('a[href="/routing"]')).toHaveClass(/nav-item-active/);
  await expect(nav.locator('a[href="/channels"]')).not.toHaveClass(/nav-item-active/);
});

// The standalone /routing page owns three tabs: the strategy form, the
// rate-alert limits and the dry-run inspector. The channel page no longer
// embeds them, so this is the only mount point.
test("the routing page keeps the routing settings and the dry-run inspector", async ({ page }) => {
  await page.route("**/api/settings/rates-alerts", (route) =>
    route.fulfill({ json: { enabled: false, max_rpm: 0, max_tpm: 0, severity: "warning" } }),
  );
  await page.goto("/routing");
  await expect(page.getByRole("heading", { name: "Routing", exact: true })).toBeVisible();

  // Strategy is the landing tab and holds the settings form.
  await expect(page.getByRole("tab", { name: "Strategy", selected: true })).toBeVisible();
  await expect(page.getByLabel("Responses strategy")).toHaveText(/auto/);
  await expect(page.getByLabel("Selection policy")).toHaveText("p2c");

  // Limits is the rate-alert form that used to be a separate card.
  await page.getByRole("tab", { name: "Limits" }).click();
  await expect(page).toHaveURL(/\/routing\?tab=limits$/);
  await expect(page.getByRole("switch", { name: "Enable rate alerts" })).not.toBeChecked();
  await expect(page.getByLabel("RPM limit (per minute)")).toBeVisible();

  // Inspector is the dry run, rendered in place rather than in a collapsed card.
  await page.getByRole("tab", { name: "Inspector" }).click();
  await expect(page).toHaveURL(/\/routing\?tab=inspector$/);
  await expect(page.getByText("No dry run yet")).toBeVisible();

  await page.getByPlaceholder("Model").fill("gpt-5");
  // `{ exact: true }` keeps the submit button apart from the disclosure trigger,
  // whose accessible name contains the word "inspector".
  await page.getByRole("button", { name: "Inspect", exact: true }).click();
  // Exact text keeps each assertion on the summary card rather than on the raw
  // inspector JSON that repeats the same values further down.
  await expect(page.getByText("Execution", { exact: true })).toBeVisible();
  await expect(page.getByText("proxy_pass", { exact: true })).toBeVisible();
  await expect(page.getByText("/v1/responses", { exact: true })).toBeVisible();
  await expect(page.getByText("alias gpt-5 → gpt-4o", { exact: true })).toBeVisible();
  await expect(page.getByText("Selected tier", { exact: true })).toBeVisible();
  await expect(page.getByText("selected (1)", { exact: true })).toBeVisible();
  await expect(page.getByText("Fallback order (1)", { exact: true })).toBeVisible();
  await expect(page.getByText("filtered (1)", { exact: true })).toBeVisible();
  await expect(page.getByText("Channel health: healthy").first()).toBeVisible();
  await expect(page.getByText("Model health: open", { exact: true })).toBeVisible();
  await expect(page.getByText("requires_responses", { exact: true })).toBeVisible();
  await expect(
    page
      .locator("article.routing-candidate-card", { hasText: "openai-backup:default" })
      .locator(".detail-meta-pill", { hasText: "Priority" }),
  ).toContainText("0");
});

// The square's filter is the part a unit test cannot see: the scope switch and
// the search box have to reach the API with the params the endpoint reads.
test("the model square forwards its scope and search to the API", async ({ page }) => {
  const requests = [];
  await page.route("**/api/model-square*", (route) => {
    requests.push(new URL(route.request().url()).searchParams);
    return route.fulfill({ json: modelSquarePayload() });
  });
  await page.goto("/models");
  await page.getByRole("radio", { name: "All configured" }).click();
  await expect.poll(() => requests.some((params) => params.get("scope") === "all")).toBeTruthy();

  await page.getByPlaceholder("Search model, provider, or channel").fill("gpt");
  await page.getByRole("button", { name: "Apply" }).click();
  await expect.poll(() => requests.some((params) => params.get("square_q") === "gpt")).toBeTruthy();
});

// The alias table moved to the page whose subject it is: an alias resolves a
// model name, so it is its own tab on the model page now.
test("the model page keeps the alias table", async ({ page }) => {
  await page.goto("/models");
  await page.getByRole("tab", { name: "Model aliases" }).click();
  await expect(page).toHaveURL(/tab=aliases$/);
  await expect(page.getByText("fast to gpt-5")).toBeVisible();
  await expect(page.getByPlaceholder("Alias, e.g. abc")).toBeVisible();
});

test("the alias table says so when there is none", async ({ page }) => {
  // Registered after the suite-wide mock, so it wins for this read: the panel
  // has to render the empty state instead of a blank section.
  await page.route("**/api/model-aliases", (route) => route.fulfill({ json: { items: [] } }));
  await page.goto("/models");
  await page.getByRole("tab", { name: "Model aliases" }).click();
  await expect(page.getByText("No aliases configured")).toBeVisible();
});

test("events page opens the all-window unread inbox", async ({ page }) => {
  await page.goto("/events");
  await expect(page.getByRole("heading", { name: "Events" })).toBeVisible();
  // The window picker is a radio group, so the selected window is a checked
  // radio rather than a button carrying an `active` class.
  await expect(page.getByRole("radio", { name: "All time", exact: true })).toHaveAttribute("aria-checked", "true");
  await expect(page.getByText("18").first()).toBeVisible();
  await expect(page.getByText("analysis job failed").first()).toBeVisible();
});

// `all` used to be written as an absent `status` parameter, which the page then
// read back as its unread default: the option looked selectable and always
// snapped back to Unread. `all` is a filter of its own now, and it is the only
// way to find the events that were already marked read, resolved or ignored.
test("the event status filter reaches previously marked events", async ({ page }) => {
  const reads = [];
  await page.route("**/api/events?*", async (route) => {
    const url = new URL(route.request().url());
    const status = url.searchParams.get("status");
    reads.push(status);
    const payload = eventListPayload();
    if (status === "all" || status === "resolved") {
      payload.items = [{
        ...payload.items[0],
        id: "event-resolved-1",
        title: "resolved event",
        status: "resolved",
      }];
    }
    return route.fulfill({ json: payload });
  });

  await page.goto("/events");
  const statusSelect = page.getByLabel("Status");
  await expect(statusSelect).toHaveValue("unread");

  await statusSelect.selectOption("all");
  await expect(page).toHaveURL(/status=all/);
  await expect(statusSelect).toHaveValue("all");
  await expect(page.getByRole("heading", { name: "resolved event" })).toBeVisible();
  expect(reads.at(-1)).toBe("all");

  await statusSelect.selectOption("resolved");
  await expect(page).toHaveURL(/status=resolved/);
  await expect(statusSelect).toHaveValue("resolved");
  await expect(page.getByRole("heading", { name: "resolved event" })).toBeVisible();

  // Unread is the default again, which keeps the URL clean.
  await statusSelect.selectOption("unread");
  await expect(page).not.toHaveURL(/status=/);
  await expect(statusSelect).toHaveValue("unread");
});

// A big window can take seconds. While the next response is in flight the page
// keeps the previous one, so without the mask a settled-looking list and a list
// that is still loading were the same picture.
test("a slow read shows the loading mask until its response lands", async ({ page }) => {
  await page.route("**/api/events?*", async (route) => {
    await new Promise((resolve) => setTimeout(resolve, 700));
    return route.fulfill({ json: eventListPayload() });
  });

  await page.goto("/events");
  const mask = page.locator(".page-loading-mask-visible");
  await expect(mask).toBeVisible();
  await expect(mask.getByText("Loading")).toBeVisible();
  await expect(mask.getByRole("status")).toBeVisible();

  await expect(page.getByText("analysis job failed").first()).toBeVisible();
  await expect(page.locator(".page-loading-mask-visible")).toHaveCount(0);
});

// The mask still belongs to a filter change: the response for the new key is
// not there yet, even though the page keeps the previous rows visible.
test("a slow filter change still masks the previous result", async ({ page }) => {
  await page.route("**/api/events?*", async (route) => {
    if (new URL(route.request().url()).searchParams.get("status") === "all") {
      await new Promise((resolve) => setTimeout(resolve, 700));
    }
    return route.fulfill({ json: eventListPayload() });
  });

  await page.goto("/events");
  await expect(page.getByText("analysis job failed").first()).toBeVisible();

  await page.getByLabel("Status").selectOption("all");
  await expect(page.locator(".page-loading-mask-visible")).toBeVisible();
  await expect(page.locator(".page-loading-mask-visible")).toHaveCount(0, { timeout: 5_000 });
});

// A realtime push refreshes a read that already has a response on screen. That
// is a background update of prepared content, not a page whose answer is
// missing, and it must not put the scrim back over it.
test("a background refresh does not mask prepared content", async ({ page }) => {
  let calls = 0;
  let releaseRefetch;
  const refetchGate = new Promise((resolve) => {
    releaseRefetch = resolve;
  });
  await page.route("**/api/events?*", async (route) => {
    calls += 1;
    if (calls > 1) {
      await refetchGate;
    }
    return route.fulfill({ json: eventListPayload() });
  });

  await page.goto("/events");
  await expect(page.getByText("analysis job failed").first()).toBeVisible();
  const settled = calls;

  await pushRealtimeTopic("events");
  await expect.poll(() => calls).toBeGreaterThan(settled);
  // The refetch is still in flight, and it is older than the 200 ms delay that
  // would reveal the mask if this counted as a read with nothing to show.
  await page.waitForTimeout(300);
  await expect(page.locator(".page-loading-mask-visible")).toHaveCount(0);
  await expect(page.getByText("analysis job failed").first()).toBeVisible();
  releaseRefetch();
});

// A trace is a finished recording; the detail page used to subscribe to the
// broad `/api/traces` prefix, so every request the proxy recorded refetched the
// detail and its sub-resources (one of which reparses the cassette) and flashed
// the loading mask over a page whose content was already there. The page now
// loads only the reads the current tab needs: opening the conversation tab
// fetches the detail and the flat observation, never the protocol trees or the
// other tabs' sub-resources.
test("a traffic push does not reload the trace on screen", async ({ page }) => {
  const reads = [];
  page.on("request", (request) => {
    const url = new URL(request.url());
    if (request.method() === "GET" && url.pathname.startsWith("/api/traces/trace-routed")) {
      reads.push(url);
    }
  });

  await page.goto("/traces/trace-routed");
  await expect(page.getByRole("heading", { name: "gpt-5" })).toBeVisible();
  // The detail plus the flat observation the conversation tab reads. The
  // protocol trees and the raw/findings/resources/performance panels belong to
  // the other tabs and are not read here.
  await expect.poll(() => reads.some((url) => url.pathname === "/api/traces/trace-routed")).toBe(true);
  await expect
    .poll(() =>
      reads.some(
        (url) =>
          url.pathname === "/api/traces/trace-routed/observation" && url.searchParams.get("view") === "flat",
      ),
    )
    .toBe(true);
  // Nothing else is prefetched: no protocol trees, and none of the other
  // tabs' sub-resources (raw, findings, resources, performance) nor the same
  // observation twice.
  expect(reads.map((url) => url.pathname).sort()).toEqual([
    "/api/traces/trace-routed",
    "/api/traces/trace-routed/observation",
  ]);
  const settled = reads.length;

  await pushRealtimeTopic("traffic");
  await page.waitForTimeout(500);
  expect(reads.length).toBe(settled);
  await expect(page.locator(".page-loading-mask-visible")).toHaveCount(0);
});

// A view is a reading of a response already loaded, not a different response.
// The observation is read per view: the conversation reads the flat nodes and
// the protocol view inside Raw reads the trees, so opening Protocol costs one
// request for that view, while a view already in the query cache is reused.
test("switching trace tabs reuses the panel already loaded", async ({ page }) => {
  const reads = [];
  page.on("request", (request) => {
    const url = new URL(request.url());
    if (request.method() === "GET" && url.pathname === "/api/traces/trace-parsed/observation") {
      reads.push(url.searchParams.get("view"));
    }
  });

  await page.goto("/traces/trace-parsed");
  await expect(page.locator("[data-conversation-step]").first()).toBeVisible();
  await expect.poll(() => reads.filter((view) => view === "flat").length).toBe(1);
  expect(reads.filter((view) => view === "trees")).toHaveLength(0);

  // Protocol lives inside the Raw tab now: the body view costs the raw read,
  // and the protocol view is what asks for the trees.
  await page.getByRole("tab", { name: "Raw data" }).click();
  await expect(page.getByRole("tab", { name: "Raw data", selected: true })).toBeVisible();
  expect(reads.filter((view) => view === "trees")).toHaveLength(0);
  await page.getByRole("radio", { name: "Protocol" }).click();
  await expect(page.getByRole("radio", { name: "Protocol" })).toHaveAttribute("aria-checked", "true");
  // Protocol is a different view of the same response, so it fetches the trees
  // exactly once and never refetches the flat nodes.
  await expect.poll(() => reads.filter((view) => view === "trees").length).toBe(1);
  expect(reads.filter((view) => view === "flat")).toHaveLength(1);

  // Going back to a view whose response is still in the query cache must not
  // issue another read, in either direction.
  await page.getByRole("tab", { name: "Conversation" }).click();
  await expect(page.getByRole("tab", { name: "Conversation", selected: true })).toBeVisible();
  await page.waitForTimeout(300);
  expect(reads.filter((view) => view === "flat")).toHaveLength(1);

  await page.getByRole("tab", { name: "Raw data" }).click();
  await page.getByRole("radio", { name: "Protocol" }).click();
  await expect(page.getByRole("radio", { name: "Protocol" })).toHaveAttribute("aria-checked", "true");
  await page.waitForTimeout(300);
  expect(reads.filter((view) => view === "trees")).toHaveLength(1);
  expect(reads).toHaveLength(2);
});

test("trace routing links to channel and upstream views", async ({ page }) => {
  await page.goto("/traces/trace-routed?tab=request");
  await expect(page.getByRole("heading", { name: "Selected route target" })).toBeVisible();
  await expect(page.getByRole("link", { name: "Open Channel" })).toHaveAttribute("href", "/channels/openai-primary");
  await expect(page.getByRole("link", { name: "Open Upstream" })).toHaveAttribute("href", "/upstreams/openai-primary");
  await expect(page.getByRole("link", { name: "Responses audit" })).toHaveAttribute("href", "/audit?response_id=resp+123%2Fencoded");
  await page.getByRole("button", { name: "Reanalyze" }).click();
  // The queued job is reported as a toast, and the toast layer is a live region,
  // so the outcome is announced as well as shown.
  await expect(page.getByRole("region", { name: /Notifications/ })).toContainText(/job #301 completed/);
});

// A write on the trace page must refresh the derived reads that are mounted,
// not only the detail record. The URL of each read is its own query key, so the
// observation read on the conversation tab has to be listed separately.
test("a trace write refetches the derived observation read", async ({ page }) => {
  const observations = [];
  page.on("request", (request) => {
    if (request.method() === "GET" && new URL(request.url()).pathname === "/api/traces/trace-routed/observation") {
      observations.push(request.url());
    }
  });
  await page.goto("/traces/trace-routed");
  await expect(page.getByRole("tab", { name: "Conversation", selected: true })).toBeVisible();
  await expect.poll(() => observations.length).toBeGreaterThan(0);
  const before = observations.length;
  await page.getByRole("button", { name: "Reanalyze" }).click();
  await expect(page.getByRole("region", { name: /Notifications/ })).toContainText(/job #301 completed/);
  await expect.poll(() => observations.length).toBeGreaterThan(before);
});

// The recorded messages are the fallback the 会话 tab shows when a trace has no
// parsed nodes; a long one is collapsed until the reader asks for it.
test("the conversation tab collapses a long recorded message until asked", async ({ page }) => {
  await page.goto("/traces/trace-routed");
  await expect(page.getByRole("button", { name: "Show all" })).toBeVisible();
  await page.getByRole("button", { name: "Show all" }).click();
  await expect(page.getByRole("button", { name: "Show less" })).toBeVisible();
});

// One trace, four readings, one visible at a time. The nine tabs of the legacy
// page are grouped here: tools/resources/audit fold below the conversation,
// trajectory/statistics share Timeline with the recorded events, request info
// lives on Usage, and the parsed protocol tree shares Raw with the bytes. Every
// old `?tab=` address still opens the reading it named.
test("a trace is read through four tabs with every old reading still reachable", async ({ page }) => {
  await page.goto("/traces/trace-parsed");
  await expect(page.getByRole("tab")).toHaveText([
    /^Conversation$/,
    /^Timeline$/,
    /^Usage$/,
    /^Raw data$/,
  ]);
  // The strip is the page-level row every other page renders, not a card of its
  // own: it has no titled frame around it.
  expect(await page.getByRole("tablist").evaluate((element) => element.closest('[data-slot="card"]') === null)).toBe(true);
  await expect(page.getByRole("heading", { name: "Trace inspector" })).toHaveCount(0);
  // The routing card is not on the conversation tab any more.
  await expect(page.getByRole("heading", { name: "Selected route target" })).toHaveCount(0);

  // `?tab=request` was the Request info tab; it lands on Usage, which carries
  // the performance strip and the routing facts.
  await page.goto("/traces/trace-parsed?tab=request");
  await expect(page).toHaveURL(/tab=request$/);
  await expect(page.getByRole("tab", { name: "Usage", selected: true })).toBeVisible();
  await expect(page.getByRole("heading", { name: "Selected route target" })).toBeVisible();
  await expect(page.getByRole("heading", { name: "Request metrics" })).toBeVisible();
  await expect(page.getByRole("link", { name: "Responses audit" })).toBeVisible();

  // The old tab tokens open the fold or sub-view they named.
  await page.goto("/traces/trace-parsed?tab=audit");
  await expect(page.getByRole("tab", { name: "Conversation", selected: true })).toBeVisible();
  await expect(page.locator(".finding-list .finding-card")).toContainText("Attempt to read a credential file");
  await page.goto("/traces/trace-tools?tab=tools");
  await expect(page.getByRole("heading", { name: "Request tools" })).toBeVisible();
  await page.goto("/traces/trace-parsed?tab=stats");
  await expect(page.getByRole("tab", { name: "Timeline", selected: true })).toBeVisible();
  await expect(page.getByRole("radio", { name: "Statistics" })).toHaveAttribute("aria-checked", "true");
  await page.goto("/traces/trace-parsed?tab=trajectory");
  await expect(page.getByRole("radio", { name: "Trajectory" })).toHaveAttribute("aria-checked", "true");
  await page.goto("/traces/trace-parsed?tab=timeline");
  // The recorded event stream is the Timeline's first view; this fixture has no
  // events, and the panel says so rather than rendering nothing.
  await expect(page.getByText("No recorded events")).toBeVisible();

  // Clicking the primary tabs writes their own tokens.
  await page.getByRole("tab", { name: "Usage" }).click();
  await expect(page).toHaveURL(/tab=usage$/);
  await expect(page.getByRole("heading", { name: "Request metrics" })).toBeVisible();
  await page.getByRole("tab", { name: "Raw data" }).click();
  await expect(page).toHaveURL(/tab=raw$/);
  await expect(page.getByRole("heading", { name: "Request / Response" })).toBeVisible();
  await expect(page.getByText("Recorded events")).toHaveCount(0);
  await page.getByRole("radio", { name: "Protocol" }).click();
  await expect(page).toHaveURL(/tab=protocol$/);
  await expect(page.getByRole("heading", { name: "Parsed request" })).toBeVisible();
});

// The raw reader searches the recorded payload without rewriting it, and keeps
// both the old wrap/focus controls and a hard cap on how much body reaches the
// DOM once a large half is expanded.
test("the raw tab filters by search and clips oversized bodies without touching the download", async ({ page }) => {
  await page.goto("/traces/trace-raw?tab=raw");
  const panel = page.locator(".raw-panel");
  await expect(panel.getByRole("heading", { name: "Request / Response" })).toBeVisible();
  const requestColumn = panel.locator(".protocol-column").nth(0);
  const responseColumn = panel.locator(".protocol-column").nth(1);
  const requestBody = requestColumn.locator('[data-slot="raw-body"]');
  const responseBody = responseColumn.locator('[data-slot="raw-body"]');

  // The wrap control is still the legacy checkbox, present from the first render.
  await expect(panel.getByLabel("Wrap lines")).toBeVisible();
  await expect(requestBody).toContainText("x-other: gamma");

  const search = panel.getByLabel("Search");
  await search.fill("X-SEARCH-TARGET");
  await expect(requestColumn.locator("[data-raw-matches]")).toHaveText("Matching lines: 2");
  await expect(responseColumn.locator("[data-raw-matches]")).toHaveText("Matching lines: 1");
  await expect(requestBody).toContainText("x-search-target: alpha");
  await expect(requestBody).toContainText("x-search-target: beta");
  await expect(requestBody).not.toContainText("x-other: gamma");
  await expect(responseBody).toContainText("x-search-target: response");
  await expect(responseBody).not.toContainText("body-body-body");

  // Search only shapes the rendered text: the download still receives the
  // complete cassette bytes from the server, not the filtered view.
  const downloadPromise = page.waitForEvent("download");
  await page.getByRole("button", { name: "Download trace" }).click();
  const download = await downloadPromise;
  expect(download.suggestedFilename()).toBe("trace-raw.http");
  const stream = await download.createReadStream();
  let downloaded = "";
  for await (const chunk of stream) downloaded += chunk.toString();
  expect(downloaded).toBe("raw cassette bytes\n");

  // Clearing the query restores the lines the search hid: the payload was never
  // mutated to make the filter work.
  await search.fill("");
  await expect(requestBody).toContainText("x-other: gamma");

  // A large half expands to the display cap rather than the whole body.
  await responseColumn.getByRole("button", { name: "Show" }).click();
  await expect(responseColumn.locator("[data-raw-clipped]")).toBeVisible();
  const shown = await responseBody.evaluate((element) => element.textContent?.length ?? 0);
  expect(shown).toBeGreaterThan(16_000);
  expect(shown).toBeLessThanOrEqual(200_001);
});

// The conversation is built from the Observation IR, so a tool call and the
// result that answers it are one card, a failed run is marked, and a
// declaration - which is not part of a dialogue - has no step.
test("the conversation renders the parsed steps instead of the flat messages", async ({ page }) => {
  await page.goto("/traces/trace-parsed");
  await expect(page.locator("[data-conversation-step]")).toHaveCount(6);

  const call = page.locator("[data-conversation-step]").filter({ hasText: "exec_command" });
  await expect(call).toContainText("ls -la");
  await expect(call.locator(".conversation-result")).toContainText("total 12");

  const failed = page.locator('[data-conversation-step][data-failed="true"]');
  await expect(failed).toHaveCount(1);
  await expect(failed).toContainText("permission denied");
  await expect(failed).toContainText("failed");

  // A declaration has no place in the dialogue.
  await expect(page.locator('[data-conversation-step][data-kind="tool_declaration"]')).toHaveCount(0);
  // The step number is the conversation's own, not the payload index: the two
  // calls sit at $.input[1] and $.input[3] and are steps 3 and 6.
  await expect(page.locator("#node_call .conversation-index")).toHaveText("#3");
  await expect(page.locator("#node_call_failed .conversation-index")).toHaveText("#6");

  // The toolbar finds rather than filters: every step stays on screen, the hit
  // is marked and counted, and the only filter left is "Failed only".
  const finder = page.getByPlaceholder("Find in conversation");
  await finder.fill("permission");
  await expect(page.locator("[data-conversation-step]")).toHaveCount(6);
  await expect(page.locator("mark.content-find")).toHaveCount(1);
  await expect(page.locator(".conversation-find-count")).toHaveText("1 / 1");
  await finder.fill("");
  await page.getByRole("checkbox", { name: "Failed only" }).check();
  await expect(page.locator("[data-conversation-step]")).toHaveCount(1);
});

// The conversation opens on its newest turn - the reader came to read what was
// just asked and answered - and the rail down the right edge navigates the rest.
test("the conversation rail navigates the turns and lands on the newest input", async ({ page }) => {
  const viewport = page.viewportSize();
  await page.goto("/traces/trace-parsed");
  await expect(page.locator("[data-conversation-step]")).toHaveCount(6);

  // The last user turn is on screen without the reader scrolling for it.
  await expect(page.locator("#node_in")).toBeInViewport();

  const rail = page.locator(".conversation-rail");
  if (viewport.width <= 720) {
    // A rail pinned over a phone transcript would hide the text it navigates.
    await expect(rail).toBeHidden();
    // The two jumps it carries live in the toolbar instead, which is where a
    // phone can reach them: without them the longest transcript had no way back
    // to its first message.
    const toTop = page.getByRole("button", { name: "Jump to the first message" });
    const toBottom = page.getByRole("button", { name: "Jump to the bottom" });
    await expect(toTop).toBeVisible();
    await toBottom.click();
    await expect(page.locator("#node_call_failed")).toBeInViewport();
    await toTop.click();
    await expect(page.locator("#node_instr")).toBeInViewport();
    return;
  }
  await expect(rail).toBeVisible();
  // One tick per input turn: the system instruction and the one user message.
  await expect(rail.locator(".conversation-rail-tick")).toHaveCount(2);
  await expect(rail.getByRole("button", { name: "Jump to the first message" })).toBeVisible();
  await expect(rail.getByRole("button", { name: "Jump to the bottom" })).toBeVisible();

  await rail.locator(".conversation-rail-tick").first().click();
  await expect(page.locator("#node_instr")).toBeInViewport();
  await rail.getByRole("button", { name: "Jump to the bottom" }).click();
  await expect(page.locator("#node_call_failed")).toBeInViewport();

  // The rail sits in the gutter the panel reserves for it, so it never covers
  // the text it navigates.
  const railBox = await rail.boundingBox();
  const stepRight = await page.locator("[data-conversation-step]").evaluateAll((nodes) => Math.max(...nodes.map((node) => node.getBoundingClientRect().right)));
  expect(Math.round(stepRight)).toBeLessThanOrEqual(Math.round(railBox.x));
});

// The protocol tab draws both halves of the parsed exchange as collapsed trees.
// It used to render the response tree alone - which made a whole conversation
// look like the parser had only seen the last turn - and then drew every node of
// both trees at once, which buried the response half past the end of a long
// request.
test("the protocol tab shows both halves as collapsed trees", async ({ page }) => {
  await page.goto("/traces/trace-parsed?tab=protocol");
  const request = page.locator(".protocol-section").first();
  const response = page.locator(".protocol-section").nth(1);
  await expect(request.getByRole("heading", { name: "Parsed request" })).toBeVisible();
  // The response half is a screen away at most, not past the end of a long
  // request: the trees are collapsed, so the page is as long as its top-level
  // keys. (One screen rather than none because a phone's chrome is tall.)
  await expect(response.getByRole("heading", { name: "Parsed response" })).toBeVisible();
  const screenHeight = page.viewportSize().height;
  const distance = await page.evaluate(() => {
    const heading = document.querySelectorAll(".protocol-section h3")[1];
    return heading.getBoundingClientRect().top + window.scrollY;
  });
  expect(distance).toBeLessThan(screenHeight * 1.6);

  // One row per top-level key, each closed, and the response keys are not in the
  // request section.
  await expect(request.locator(".json-node-row")).toHaveCount(3);
  await expect(response.locator(".json-node-row")).toHaveCount(1);
  await expect(response).not.toContainText("input");

  // Opening a container shows the parser's name for each value, not just JSON.
  await request.getByRole("button", { name: "Expand input" }).click();
  const inputRows = request.locator(".json-node-children").first().locator(".json-node-row");
  await expect(inputRows).toHaveCount(7);
  await expect(inputRows.nth(0)).toContainText("message");
  await expect(inputRows.nth(0)).toContainText("user");
  // The row says what the message said, not how many keys its JSON has.
  await expect(inputRows.nth(0)).toContainText("list the files");
  await expect(inputRows.nth(1)).toContainText("tool_call");
  await expect(inputRows.nth(2)).toContainText("tool_result");

  // A node the parser had no name for is labelled by what it is, never by
  // "unknown": the provider's own item type when there is one, and the shape
  // otherwise - an object with a role is the message every protocol spells the
  // same way.
  await expect(request).toContainText("future_item");
  await expect(request).not.toContainText("unknown");
  await expect(inputRows.nth(6)).toContainText("message");

  // Clicking a row opens the value in a dialog named by its path, holding that
  // value alone - the response half is not in there.
  await inputRows.nth(0).locator(".json-node-main").click();
  const valueDialog = page.getByRole("dialog");
  await expect(valueDialog).toContainText("$.input[0]");
  await expect(valueDialog).not.toContainText("output");

  // Drilling further stays in the dialog rather than closing it and looking for
  // the same value in the page behind, and reaches the sentence itself.
  await valueDialog.getByRole("button", { name: "Expand content" }).click();
  await valueDialog.locator(".json-node-row").filter({ has: page.locator(".json-node-key", { hasText: /^0$/ }) }).locator(".json-node-main").click();
  await expect(valueDialog).toContainText("$.input[0].content[0]");
  await expect(valueDialog).toContainText("list the files");
  await page.keyboard.press("Escape");
  await expect(valueDialog).toHaveCount(0);
});

// A parse-failure notification links to the protocol tab with
// `focus=observation`. Following that link used to change the tab and nothing
// else: the panel the message was about was somewhere down the page and nothing
// said which one it was.
test("a link to a panel marks the panel it landed on", async ({ page }) => {
  await page.goto("/traces/trace-parsed?tab=protocol&focus=observation");
  const panel = page.locator(".protocol-panel");
  await expect(panel).toHaveClass(/protocol-panel-focused/);
  // The mark is a ring rather than a border, because a Card's border colour is a
  // Tailwind utility and a utility outranks the legacy sheet that would set it.
  const ring = await panel.evaluate((element) => getComputedStyle(element).boxShadow);
  expect(ring).not.toBe("none");
  await expect(panel).toBeInViewport();

  // The tab it belongs to is still the tab the address asked for, and the link
  // carries no mark to a panel it did not name.
  await expect(page.getByRole("tab", { name: "Raw data" })).toHaveAttribute("aria-selected", "true");
  await expect(page.getByRole("radio", { name: "Protocol" })).toHaveAttribute("aria-checked", "true");
  await page.goto("/traces/trace-parsed?tab=protocol");
  await expect(page.locator(".protocol-panel-focused")).toHaveCount(0);
});

// The parsed payload is the one panel a reader scrolls, so the strip that changes
// panels stays on screen: the conversation lands on its newest turn, which is the
// bottom of the page, and a tab row that scrolled away would send the reader back
// up to leave the panel they are reading.
test("the tab strip stays on screen while the page scrolls", async ({ page, isMobile }) => {
  await page.goto("/traces/trace-parsed");
  const strip = page.locator(".trace-tabs");
  await expect(strip).toBeVisible();
  // The default landing puts the newest input on screen, so the page is already
  // scrolled and the strip has to be pinned under the header, not left behind.
  await expect(page.locator("#node_in")).toBeInViewport();
  const box = await strip.boundingBox();
  const header = await page.locator(".page-header").boundingBox();
  // On a phone the shell adds its own bar above the header, so the strip pins
  // one bar-height lower than the header alone would put it.
  const phoneBar = isMobile ? 44 : 0;
  expect(Math.round(box.y)).toBeLessThanOrEqual(Math.round(header.height) + phoneBar + 1);

  // And it holds the tabs for the panel being read.
  await strip.getByRole("tab", { name: "Usage" }).click();
  await expect(page.getByRole("heading", { name: "Request metrics" })).toBeVisible();
  await expect(strip).toBeInViewport();
});

// The declared tools are their own tab now: one row per tool, the row opens the
// definition, and a called tool opens a second, wider dialog with the input and
// the output of every call. A tool that was called without a recorded
// declaration still gets a row, because the tab is named for the calls.
test("the tool calls tab lists one row per tool and opens the calls dialog", async ({ page }) => {
  const viewport = page.viewportSize();
  await page.goto("/traces/trace-tools?tab=tools");
  const rows = page.locator(".tool-row");
  await expect(rows).toHaveCount(6);

  const called = rows.filter({ hasText: "exec_command" });
  await expect(called).toContainText("Run a shell command.");
  await expect(called).toContainText("1 call");
  await expect(rows.filter({ hasText: "read_file" })).toContainText("not invoked");
  const undeclared = rows.filter({ hasText: "write_file" });
  await expect(undeclared).toContainText("undeclared");

  // One full-width row per tool, stacked: the old layout put the list in a left
  // column and left the right one mostly empty.
  const card = page.locator('[data-slot="card"]').first();
  const cardBox = await card.boundingBox();
  const rowBoxes = await rows.evaluateAll((nodes) => nodes.map((node) => node.getBoundingClientRect()).map((box) => ({ width: box.width, top: box.top, bottom: box.bottom })));
  expect(rowBoxes[0].width).toBeGreaterThan(cardBox.width - 60);
  expect(rowBoxes[1].top).toBeGreaterThanOrEqual(rowBoxes[0].bottom - 1);

  // The row itself opens the definition, drawn as the form the schema describes:
  // one row per parameter with its type and whether it is required, nested
  // parameters indented under the one that declares them.
  await called.locator(".tool-row-main").click();
  const definition = page.getByRole("dialog");
  await expect(definition).toContainText("Tool definition");
  await expect(definition.locator(".tool-schema-row")).toHaveCount(7);
  const cmdRow = definition.locator(".tool-schema-row").first();
  await expect(cmdRow.locator(".tool-schema-name")).toHaveText("cmd");
  await expect(cmdRow).toContainText("required");
  await expect(cmdRow).toContainText("string");
  await expect(cmdRow).toContainText("The command line to run.");
  // An enumeration, a default, a nested object and an array of objects all have
  // to be readable as such.
  await expect(definition).toContainText("Accepted values:");
  await expect(definition).toContainText("fast");
  await expect(definition).toContainText('default "."');
  await expect(definition).toContainText("No undeclared fields accepted");
  await expect(definition.locator(".tool-schema-nested").first()).toContainText("NO_COLOR");
  await expect(definition).toContainText("Array elements");
  // The raw declaration stays available behind its own fold.
  await definition.getByRole("button", { name: /Raw JSON Schema/ }).click();
  await expect(definition).toContainText('"additionalProperties": false');
  await page.keyboard.press("Escape");
  await expect(definition).toHaveCount(0);

  // A tool that was called gets a second button; the dialog holds the input and
  // the output. It is wider than the read column, which the 560px default was
  // not: a JSON schema at that width is a narrow column of wrapping text.
  await called.getByRole("button", { name: /View 1 calls/ }).click();
  const calls = page.getByRole("dialog");
  await expect(calls).toContainText('"cmd": "ls -la"');
  await expect(calls).toContainText("total 12");
  const box = await calls.boundingBox();
  expect(box.width).toBeGreaterThan(Math.min(900, viewport.width - 40));
  await page.keyboard.press("Escape");

  // With no declaration to show, the row opens the calls it does have rather
  // than an empty definition.
  await undeclared.locator(".tool-row-main").click();
  await expect(page.getByRole("dialog")).toContainText("wrote 3 bytes");
});

// A chat request can declare a catalog of tools. The panel filters it by name
// and description, and says so when nothing matches rather than showing an empty
// list under a full count.
test("the tool calls tab filters a long catalog", async ({ page }) => {
  await page.goto("/traces/trace-tools?tab=tools");
  const rows = page.locator(".tool-row");
  const filter = page.getByRole("searchbox", { name: "Filter tools" });
  await expect(filter).toBeVisible();

  await filter.fill("read");
  await expect(rows).toHaveCount(2);
  await expect(rows.filter({ hasText: "read_file" })).toHaveCount(1);
  await expect(rows.filter({ hasText: "read_env" })).toHaveCount(1);

  // The description is searched too, so a reader who remembers what a tool does
  // rather than what it is called still finds it.
  await filter.fill("environment variable");
  await expect(rows).toHaveCount(1);
  await expect(rows.first()).toContainText("read_env");

  await filter.fill("no such tool");
  await expect(rows).toHaveCount(0);
  await expect(page.getByText("No matching tools")).toBeVisible();

  await filter.fill("");
  await expect(rows).toHaveCount(6);
});

// The conversation finder behaves like the browser's find: it marks every
// occurrence, shows the count, steps through them, and draws their positions on
// the rail. It does not filter the conversation away.
test("the conversation finder counts and steps through matches", async ({ page }) => {
  await page.goto("/traces/trace-parsed");
  const find = page.getByRole("searchbox", { name: "Find in conversation" });
  await expect(find).toBeVisible();

  await page.keyboard.press("Control+f");
  await expect(find).toBeFocused();
  await find.fill("line");

  await expect(page.locator("mark.content-find")).toHaveCount(16);
  await expect(page.locator(".conversation-find-count")).toHaveText("1 / 16");
  await expect(page.locator("mark.content-find-active")).toHaveCount(1);
  expect(await page.locator(".conversation-rail-hit").count()).toBeGreaterThan(0);
  // The first hit is brought into view, not merely marked in the DOM.
  await expect
    .poll(async () => {
      const box = await page.locator("mark.content-find-active").boundingBox();
      return box ? box.y > 0 && box.y < page.viewportSize().height : false;
    }, { message: "the first find hit settles inside the viewport" })
    .toBe(true);

  await find.press("Enter");
  await expect(page.locator(".conversation-find-count")).toHaveText("2 / 16");
  await expect(page.locator("mark.content-find-active")).toHaveCount(1);

  await find.press("Shift+Enter");
  await expect(page.locator(".conversation-find-count")).toHaveText("1 / 16");

  await find.press("Escape");
  await expect(page.locator("mark.content-find")).toHaveCount(0);
  await expect(page.locator(".conversation-find-count")).toHaveCount(0);

  await find.fill("not-in-this-conversation");
  await expect(page.locator(".conversation-find-count")).toHaveText("No matches");
  await expect(page.locator("mark.content-find")).toHaveCount(0);
});

// A finding names a node with an evidence path, which is precise and unreadable.
// The audit row says where it is in the same words the conversation uses, opens
// it there, and marks the value that proved the finding instead of outlining the
// whole message.
test("an audit finding opens the conversation and marks the matched bytes", async ({ page }) => {
  await page.goto("/traces/trace-parsed?tab=audit");
  // The audit tab's other card lists the credentials this request replaced, and
  // a replacement row shares the finding card's styling. The finding this test
  // drives is the one in the findings list.
  const finding = page.locator(".finding-list .finding-card");
  await expect(finding).toContainText("Attempt to read a credential file");
  const open = finding.getByRole("button", { name: /Locate/ });
  await expect(open).toContainText("$.input[4] · tool result · tool");

  await open.click();
  await expect(page).toHaveURL(/node=node_result_failed/);
  await expect(page).not.toHaveURL(/tab=audit/);
  const hit = page.locator("mark.content-hit");
  await expect(hit).toHaveText("permission denied");
  // The exact bytes carry the location; the whole-card ring would say the whole
  // message matched.
  await expect(page.locator('[data-conversation-step][data-focused="true"]')).toHaveCount(0);
  const target = page.locator("[data-conversation-step]").filter({ has: hit });
  await expect(target).toContainText("permission denied");
  // It is scrolled to, not merely rendered: the step has to be inside the
  // viewport and below the sticky topbar, or the link did nothing a reader
  // would notice.
  const viewport = page.viewportSize();
  await expect
    .poll(
      async () => {
        const y = Math.round((await target.boundingBox()).y);
        return y > 0 && y < viewport.height;
      },
      { message: "the step settles inside the viewport, below the sticky topbar" },
    )
    .toBe(true);
});

// The notification says a key was replaced; the request's audit tab says by
// what. The pair only exists in the audit table, because the event feed and the
// cassette prelude both carry no credential bytes, so this is the read that has
// to reach the two screens a reader actually visits.
test("the audit tab lists the credentials replaced in a request", async ({ page }) => {
  await page.goto("/traces/trace-parsed?tab=audit");

  await expect(page.getByRole("heading", { name: "Credential masking" })).toBeVisible();
  const row = page.locator(".credential-mask-card");
  await expect(row).toContainText("openai.project_key");
  await expect(row).toContainText("offset 148");
  // Both ends in full, and visibly different: the reader is here to confirm
  // which value was swapped for which.
  await expect(row.getByText(MASK_ORIGINAL, { exact: true })).toBeVisible();
  await expect(row.getByText(MASK_STAND_IN, { exact: true })).toBeVisible();

  // The findings card is still on the tab, below the replacements.
  await expect(page.getByRole("heading", { name: "Findings" })).toBeVisible();

  // The original value locates in the conversation, marks every occurrence and
  // never travels in the URL.
  await row.getByRole("button", { name: "Open the conversation and highlight the original value" }).click();
  await expect(page).toHaveURL(/node=node_result_failed/);
  expect(decodeURIComponent(page.url())).not.toContain(MASK_ORIGINAL);
  await expect(page.locator("mark.content-hit").first()).toHaveText(MASK_ORIGINAL);
  await expect(page.locator('[data-conversation-step][data-focused="true"]')).toHaveCount(0);
});

// The inbox half: the notification names a rule and a trace, and the detail
// panel answers it without leaving the page. Its trace link lands on the audit
// tab, which is where that answer lives.
test("a credential-masked event shows the pair it points at", async ({ page }) => {
  await page.goto("/events");
  await page.getByRole("button", { name: /credential masked/ }).click();

  await expect(page.getByRole("heading", { name: "Replaced credential" })).toBeVisible();
  await expect(page.getByText(MASK_ORIGINAL, { exact: true })).toBeVisible();
  await expect(page.getByText(MASK_STAND_IN, { exact: true })).toBeVisible();
  await expect(page.getByRole("link", { name: "Trace" })).toHaveAttribute("href", /tab=audit/);
});

// The proxy records a client's whole history, so the same key can appear in
// several messages of one request. The backend groups those into one issue with
// one location per place; the tab must render one card with every location, or
// the reader is back to reading the same paragraph twice.
test("a value found in two places is one finding card with two locations", async ({ page }) => {
  await page.route("**/api/traces/trace-parsed/findings", (route) =>
    route.fulfill({
      json: {
        id: "parsed",
        total: 1,
        items: [
          {
            id: "finding-1",
            trace_id: "trace-parsed",
            node_id: "node_result_failed",
            evidence_path: "trace#trace-parsed#node#node_result_failed#path#$.input[4]",
            category: "secret_access",
            severity: "high",
            title: "Attempt to read a credential file",
            description: "The agent tried to read /etc/shadow.",
            detector: "secret_path_scan",
            detector_version: "1",
            confidence: 0.91,
            evidence_excerpt: '{"path":"/etc/shadow"}',
            created_at: new Date().toISOString(),
            match_hash: "0123456789abcdef",
            occurrence_count: 2,
            locations: [
              {
                finding_id: "finding-1",
                node_id: "node_result_failed",
                node_path: "$.input[4]",
                source: "analyzer",
              },
              {
                finding_id: "xir:secretmask.path:/etc/shadow",
                node_path: "$.input[6]",
                source: "xir",
              },
            ],
          },
        ],
      },
    }),
  );
  await page.goto("/traces/trace-parsed?tab=audit");

  const cards = page.locator(".finding-list .finding-card");
  await expect(cards).toHaveCount(1);
  await expect(cards).toContainText("Attempt to read a credential file");
  await expect(cards).toContainText("2 occurrences");
  await expect(cards.getByRole("button", { name: /Locate/ })).toHaveCount(2);
});

// The same anchor travels in the URL, so a finding can be shared as a link - in
// either the node form or the path form the evidence path carries.
test("a conversation anchor in the URL lands on its step", async ({ page }) => {
  await page.goto("/traces/trace-parsed?node=$.input[1]");
  await expect(page.locator('[data-conversation-step][data-focused="true"]')).toContainText("exec_command");
});

// The cross-trace findings list is the other way into a finding: it has no
// observation loaded, so it names the place by the path the evidence path
// carries, and links to the conversation step. The old ?tab=findings address
// still maps onto the merged Issues tab.
test("the findings list links a finding to its conversation step", async ({ page }) => {
  await page.goto("/audit?tab=findings");
  const row = page.locator(".finding-card");
  await expect(row).toContainText("Attempt to read a credential file");
  // The list keeps only the title; the description is the hover tooltip on the
  // finding cell instead of a second paragraph in every row.
  await expect(row).not.toContainText("The agent tried to read /etc/shadow.");
  await expect(row.getByTitle("The agent tried to read /etc/shadow.")).toHaveText("Attempt to read a credential file");
  await expect(row).toContainText("high");
  await expect(row).toContainText("secret_access");
  await expect(row).toContainText("secret_path_scan 1");
  await expect(row).toContainText("node_result_failed");
  await expect(row.getByRole("link", { name: "Open Finding" })).toHaveAttribute("href", "/traces/trace-parsed?tab=audit");
  await expect(row.getByRole("link", { name: "Protocol" })).toHaveAttribute("href", "/traces/trace-parsed?tab=protocol");
  const link = row.getByRole("link", { name: /Open the conversation at this step/ });
  await expect(link).toContainText("$.input[4] · #5");
  await expect(link).toHaveAttribute("href", "/traces/trace-parsed?view=quality&node=node_result_failed");
});

test("the findings list shows localized title and hover description", async ({ page }) => {
  await page.addInitScript(() => {
    window.localStorage.setItem("trajecta.monitor.language", "zh-CN");
  });
  await page.route(/\/api\/findings(\?|$)/, (route) =>
    route.fulfill({
      json: {
        id: "findings-zh",
        total: 1,
        page: 1,
        page_size: 25,
        items: [
          {
            id: "finding-zh",
            trace_id: "trace-zh",
            node_id: "node-zh",
            evidence_path: "trace#trace-zh#node#node-zh#path#$.input[0]",
            category: "credential_leak",
            severity: "high",
            title: "Credential: openai.legacy_key",
            title_zh: "凭据：openai.legacy_key",
            description: "A value matching openai.legacy_key is strong enough to mask but appears in this trace.",
            description_zh: "匹配规则 openai.legacy_key 的值足以被遮蔽，但出现在了此 trace 中。",
            detector: "credential",
            detector_version: "0.2.0",
            confidence: 0.9,
            evidence_excerpt: "sk-[redacted]",
            created_at: new Date().toISOString(),
          },
        ],
      },
    }),
  );

  await page.goto("/audit?tab=findings");

  const row = page.locator(".finding-card");
  await expect(row).toContainText("凭据：openai.legacy_key");
  await expect(row).not.toContainText("Credential: openai.legacy_key");
  await expect(row).not.toContainText("匹配规则 openai.legacy_key 的值足以被遮蔽，但出现在了此 trace 中。");
  await expect(row.getByTitle("匹配规则 openai.legacy_key 的值足以被遮蔽，但出现在了此 trace 中。")).toHaveText(
    "凭据：openai.legacy_key",
  );
});

// Landing on a long step opens it, because the reader came for the sentence.
test("an anchor opens the long text it landed on", async ({ page }) => {
  await page.goto("/traces/trace-parsed?node=$.output[1]");
  const step = page.locator('[data-conversation-step][data-focused="true"]');
  await expect(step).toContainText("line 16 of the listing report");
  await expect(step.locator(".message-content")).not.toHaveClass(/message-content-collapsed/);
});

// The conversation is a new surface, and the light theme is where a new surface
// goes wrong: every fill it draws has to be a token, so it is judged by the
// luminance the browser resolved rather than by eye.
test("the conversation has no dark surface in the light theme", async ({ page }) => {
  await page.emulateMedia({ colorScheme: "light" });
  await page.goto("/traces/trace-parsed?node=$.output[1]");
  await expect(page.locator("[data-conversation-step]")).toHaveCount(6);
  const surfaces = await page.evaluate(() => {
    return [".conversation-step", ".conversation-result", ".conversation-anchor-chip", ".conversation-toolbar"].map((selector) => {
      const element = document.querySelector(selector);
      const background = element ? getComputedStyle(element).backgroundColor : "";
      return {
        selector,
        found: Boolean(element),
        // A fully transparent fill has nothing to judge; the ones that paint are
        // the two surfaces that must stay light.
        opaque: Boolean(element) && window.__paint(background).a > 0,
        luminance: element ? window.__luminance(background) : null,
      };
    });
  });
  for (const surface of surfaces) {
    expect(surface.found, `${surface.selector} is not on the page`).toBe(true);
  }
  const painted = surfaces.filter((surface) => surface.opaque);
  expect(painted.length, "no filled conversation surface to judge").toBeGreaterThan(0);
  for (const surface of painted) {
    expect(surface.luminance, `${surface.selector} is a dark surface in the light theme`).toBeGreaterThan(0.5);
  }
});

// A conversation is a column of long unbroken strings - JSON arguments, file
// paths, tool output - which is exactly what widens a page.
test("the conversation fits the viewport", async ({ page }) => {
  for (const width of [1440, 390]) {
    await page.setViewportSize({ width, height: 900 });
    await page.goto("/traces/trace-parsed");
    await expect(page.locator("[data-conversation-step]")).toHaveCount(6);
    const overflow = await page.evaluate(() => document.documentElement.scrollWidth - window.innerWidth);
    expect(overflow, `the ${width}px conversation overflows`).toBeLessThanOrEqual(1);
  }
});

// Markdown is react-markdown + remark-gfm now. The renderer it replaced escaped
// the source and then applied regular expressions to the escaped string, which
// meant inline emphasis ran over code spans (`**literal**` in backticks came out
// bold) and anything outside its seven constructs arrived as punctuation. Raw
// HTML is not rendered at all, and react-markdown's default url transform drops
// `javascript:` links.
test("markdown renders constructs the hand-written renderer could not", async ({ page }) => {
  await page.goto("/traces/trace-routed");
  const card = page.locator(".message-card", { hasText: "literal" });
  await expect(card.locator(".rendered-markdown")).toBeVisible();

  await expect(card.locator("strong")).toHaveText("bold");
  // One code element, asterisks intact, and no emphasis inside it.
  await expect(card.locator("code").first()).toHaveText("**literal**");
  await expect(card.locator("code").first().locator("strong")).toHaveCount(0);

  // GFM: a table and a fenced block, neither of which the old renderer produced.
  await expect(card.locator("table th")).toHaveCount(2);
  await expect(card.locator("table td")).toHaveCount(2);
  await expect(card.locator("pre.md-pre code")).toHaveText('fmt.Println("hi")');

  await expect(card.getByRole("link", { name: "unsafe" })).not.toHaveAttribute("href", /javascript/);
});

// The disclosure was a `useState` and a plain button: no `aria-expanded`, no
// `aria-controls`, and a hardcoded English "hide"/"show" in a UI that ships two
// languages. Radix Collapsible owns the first two, and the third is a key.
test("the disclosure reports its state and follows the language", async ({ page, isMobile }) => {
  await page.goto("/traces/trace-routed");
  const trigger = page.getByRole("button", { name: /^Reasoning/ }).first();
  await expect(trigger).toBeVisible();
  await expect(trigger).toHaveAttribute("aria-expanded", "false");
  await expect(trigger).toContainText("Show");
  // Closed, it names nothing: the section it would point at is not mounted, and
  // an `aria-controls` pointing at a missing id is worse than none. Radix sets
  // it only while the content is in the document.
  await expect(trigger).not.toHaveAttribute("aria-controls", /./);

  await trigger.click();
  await expect(trigger).toHaveAttribute("aria-expanded", "true");
  await expect(trigger).toContainText("Hide");
  const controls = await trigger.getAttribute("aria-controls");
  expect(controls).toBeTruthy();
  // The id it names resolves, which is the half the hand-written version could
  // not have got right without generating ids.
  await expect(page.locator(`[id="${controls}"]`)).toHaveCount(1);

  await trigger.click();
  await expect(trigger).toHaveAttribute("aria-expanded", "false");
  await expect(page.locator(`[id="${controls}"]`)).toHaveCount(0);

  // Desktop only: the mobile project's emulated viewport scales pointer
  // coordinates against a 412px document inside an 826px layout viewport, so the
  // account button click lands on its container instead of the button.
  if (!isMobile) {
    await page.getByRole("button", { name: "Account" }).first().click();
    await page.getByRole("dialog", { name: "Account" }).getByRole("radio", { name: "中文" }).click();
    await page.keyboard.press("Escape");
    await expect(page.getByRole("button", { name: /^推理/ }).first()).toContainText("展开");
  }
});

// Quality keeps lineage as its own tab beside Issues, Security, Analysis and
// XIR; the server-side tool bindings moved to 系统 → 服务端工具.
test("quality page renders responses audit trace lineage", async ({ page }) => {
  await page.goto("/audit?response_id=resp_123");
  await expect(page.getByRole("heading", { name: "Quality", exact: true })).toBeVisible();
  // A deep link carrying response_id opens the lineage tab, not the findings tab.
  await expect(page.getByRole("tab", { name: "Request lineage", selected: true })).toBeVisible();
  await expect(page.getByRole("heading", { name: "Responses request lineage" })).toBeVisible();
  await expect(page.getByText("audit_resp_123")).toBeVisible();
  await expect(page.getByText("response.request").first()).toBeVisible();
  await expect(page.getByRole("link", { name: "trace-routed" })).toHaveAttribute("href", "/traces/trace-routed");
});

// The mapping table and the suppression list were two top-level Quality tabs;
// they are now one Security tab with a segmented switch, so both old ?tab=
// addresses land on Security with the right half selected.
test("quality merges the mapping and suppression tabs into Security", async ({ page }) => {
  await page.route(/\/api\/secret-mappings/, (route) =>
    route.fulfill({ json: { items: [], total: 0, total_pages: 1, available: true, store: {} } }),
  );
  await page.route(/\/api\/secret-suppressions/, (route) =>
    route.fulfill({ json: { items: [], total: 0, total_pages: 1, rules: [], available: true } }),
  );

  await page.goto("/audit?tab=suppressions");
  await expect(page.getByRole("heading", { name: "Quality", exact: true })).toBeVisible();
  await expect(page.getByRole("tab", { name: "Security", selected: true })).toBeVisible();
  await expect(page.getByRole("radio", { name: "Suppression list" })).toHaveAttribute("aria-checked", "true");
  await expect(page.getByRole("heading", { name: "Suppression list" })).toBeVisible();

  await page.getByRole("radio", { name: "Masking map" }).click();
  await expect(page.getByRole("heading", { name: "Masking map" })).toBeVisible();
  await expect(page.getByText("No mappings", { exact: true })).toBeVisible();

  // The other old address lands on the same Security tab but opens the
  // mapping half directly.
  await page.goto("/audit?tab=mappings");
  await expect(page.getByRole("tab", { name: "Security", selected: true })).toBeVisible();
  await expect(page.getByRole("radio", { name: "Masking map" })).toHaveAttribute("aria-checked", "true");
  await expect(page.getByRole("heading", { name: "Masking map" })).toBeVisible();

  // Switching halves keeps the address current, so refreshing or sharing the
  // page lands on the half being read rather than resetting to the other one.
  await page.getByRole("radio", { name: "Suppression list" }).click();
  await expect(page).toHaveURL(/\/audit\?tab=suppressions$/);
  await expect(page.getByRole("heading", { name: "Suppression list" })).toBeVisible();
  await page.reload();
  await expect(page.getByRole("tab", { name: "Security", selected: true })).toBeVisible();
  await expect(page.getByRole("radio", { name: "Suppression list" })).toHaveAttribute("aria-checked", "true");
  await expect(page.getByRole("heading", { name: "Suppression list" })).toBeVisible();
});

// 请求 and 会话 used to be two sidebar entries and, for 请求, two URLs rendering
// the same component. They are two tabs of /traces now, with the old addresses
// redirected so existing links keep working.
test("traffic page merges requests and sessions behind a tab strip", async ({ page }) => {
  await page.goto("/traces");
  await expect(page.getByRole("heading", { name: "Traffic", exact: true })).toBeVisible();
  await expect(page.getByRole("tab", { name: "Requests", selected: true })).toBeVisible();
  await expect(page.getByRole("heading", { name: "Recent requests" })).toBeVisible();

  await page.getByRole("tab", { name: "Sessions" }).click();
  await expect(page).toHaveURL(/\/traces\?tab=sessions$/);
  await expect(page.getByRole("tab", { name: "Sessions", selected: true })).toBeVisible();
  await expect(page.getByRole("heading", { name: "Recent sessions" })).toBeVisible();

  // The tab is URL state, so a reload lands on the same panel.
  await page.reload();
  await expect(page.getByRole("tab", { name: "Sessions", selected: true })).toBeVisible();

  await page.goto("/requests");
  await expect(page).toHaveURL(/\/traces$/);
  await page.goto("/sessions");
  await expect(page).toHaveURL(/\/traces\?tab=sessions$/);
  await expect(page.getByRole("tab", { name: "Sessions", selected: true })).toBeVisible();
});

// The system page groups host resources and the server process under the
// Runtime tab; both keep their own endpoint and section. The host metrics are
// still the first thing the landing tab draws.
test("the runtime tab renders host, disk and network metrics alongside the process", async ({ page }) => {
  await page.goto("/system");
  await expect(page.getByRole("tab", { name: "Runtime", selected: true })).toBeVisible();
  await expect(page.getByRole("heading", { name: "System", exact: true })).toBeVisible();
  await expect(page.getByRole("heading", { name: "Host resources" })).toBeVisible();
  await expect(page.getByRole("heading", { name: "CPU split and host" })).toBeVisible();
  // The CPU breakdown is a fact row now, not a section of its own.
  await expect(page.getByText("9.0 %")).toBeVisible();

  // The disk table is a ring, and the two overlay mounts on one device are
  // folded into the machine's total before it is drawn.
  await expect(page.locator(".system-table-row--disk")).toHaveCount(0);
  await expect(page.locator(".system-gauge--disk .usage-donut")).toBeVisible();
  await expect(page.locator(".system-gauge--disk .usage-donut-center span")).toHaveText("70.0 GiB / 150 GiB");

  // Idle container bridges are dropped; only interfaces that moved bytes show.
  const networkRows = page.locator(".system-table-row--net");
  await expect(networkRows).toHaveCount(2);
  // Busiest interface first; the bridge that never carried a byte is gone.
  await expect(networkRows.first()).toContainText("eth0");
  await expect(networkRows.last()).toContainText("lo");

  // The server's own view is stacked in the same tab rather than a separate
  // top-level tab, so both halves of the runtime picture are reachable in one
  // place. The old `?tab=server` still lands here.
  await expect(page.getByRole("heading", { name: "Go process" })).toBeVisible();
  await expect(page.getByRole("tab", { name: "Server", exact: true })).toHaveCount(0);

  await page.goto("/system?tab=server");
  await expect(page.getByRole("tab", { name: "Runtime", selected: true })).toBeVisible();
  await expect(page.getByRole("heading", { name: "Go process" })).toBeVisible();

  // The two other old tab ids address the merged runtime and database views.
  await page.goto("/system?tab=host");
  await expect(page.getByRole("tab", { name: "Runtime", selected: true })).toBeVisible();
  await expect(page.getByRole("heading", { name: "Host resources" })).toBeVisible();
  await page.goto("/system?tab=slow");
  await expect(page.getByRole("tab", { name: "Database", selected: true })).toBeVisible();
  await expect(page.getByRole("heading", { name: "Slow queries" })).toBeVisible();
});

// The process/database/queue status summary has its own tab rather than sitting
// under every tab: the tab is a status hub with links to the detail tabs, and
// the runtime tab no longer carries a second copy of the summary.
test("the service status tab lists started services and their state", async ({ page }) => {
  await page.goto("/system?tab=services");
  await expect(page.getByRole("tab", { name: "Service status", selected: true })).toBeVisible();
  await expect(page.locator('[data-slot="service-status"] .service-status-tag')).toHaveText(["Running", "Running", "Running"]);
  await expect(page.getByRole("heading", { name: "Process", exact: true })).toBeVisible();
  await expect(page.getByRole("heading", { name: "Database", exact: true })).toBeVisible();
  await expect(page.getByRole("heading", { name: "Queue", exact: true })).toBeVisible();

  await page.goto("/system?tab=runtime");
  await expect(page.getByRole("tab", { name: "Runtime", selected: true })).toBeVisible();
  await expect(page.getByRole("heading", { name: "Host resources" })).toBeVisible();
  await expect(page.locator('[data-slot="service-status"]')).toHaveCount(0);
});

// Memory and disk are the same question about two pools, so they are one row of
// two rings. The memory ring splits the page cache out of used: `used` is total
// minus available, so it already contains the cache, and drawing both against
// the total would count it twice.
test("the memory and disk rings sit side by side and do not double-count the cache", async ({ page }) => {
  // Both viewports are set explicitly: this asserts a breakpoint, so it must not
  // inherit the one its project happens to run at.
  await page.setViewportSize({ width: 1440, height: 900 });
  await page.goto("/system");
  const memory = page.locator(".system-gauge--memory .usage-donut");
  const disk = page.locator(".system-gauge--disk .usage-donut");
  await expect(memory).toBeVisible();
  await expect(disk).toBeVisible();

  const boxes = await Promise.all([memory.boundingBox(), disk.boundingBox()]);
  expect(Math.abs(boxes[0].y - boxes[1].y), "the two rings are on one row").toBeLessThan(8);
  expect(boxes[0].x, "memory is the left-hand ring").toBeLessThan(boxes[1].x);

  // 4 GiB used, 6 GiB reclaimable cache, 12 GiB available, 16 GiB total. The
  // cache lives inside available, not inside used, so the three slices are used,
  // cache and the remainder - and they have to add up to the total, which the old
  // "used minus cache" arithmetic did not: it produced a zero slice and a ring
  // worth 18 GiB on a 16 GiB machine.
  await expect(memory.locator(".recharts-pie-sector")).toHaveCount(3);
  await expect(memory.locator(".usage-donut-center strong")).toContainText("25.0");
  await expect(memory.locator(".usage-donut-center span")).toHaveText("4.00 GiB / 16.0 GiB");
  // textContent, not innerText: innerText applies the stylesheet's text
  // transforms, which makes the keys depend on CSS.
  const memoryFacts = await page.locator(".system-gauge--memory .system-fact").evaluateAll(
    (rows) => rows.map((row) => [...row.children].map((cell) => cell.textContent.trim())),
  );
  const facts = Object.fromEntries(memoryFacts);
  expect(facts).toMatchObject({
    Used: "4.00 GiB",
    "Page cache": "6.00 GiB",
    Free: "6.00 GiB",
    Available: "12.0 GiB",
  });

  // Below two usable columns each ring takes the full width, so a phone gets
  // two readable rings rather than two unreadable ones.
  await page.setViewportSize({ width: 390, height: 844 });
  const narrow = await Promise.all([memory.boundingBox(), disk.boundingBox()]);
  expect(narrow[1].y, "the rings stack on a phone").toBeGreaterThan(narrow[0].y);
  await expect(memory).toBeVisible();
});

test("server-side tool bindings live on the system page", async ({ page }) => {
  await page.goto("/system?tab=tools");
  await expect(page.getByRole("heading", { name: "System", exact: true })).toBeVisible();
  await expect(page.getByRole("tab", { name: "Server-side tools", selected: true })).toBeVisible();
  await expect(page.getByRole("heading", { name: "Server-side tools" })).toBeVisible();
  await expect(page.getByText("lookup_order")).toBeVisible();
  await expect(page.getByText("output configured")).toBeVisible();
  await expect(page.getByText("do-not-leak")).toHaveCount(0);
});

test("the system page exposes the outbound proxy policy", async ({ page }) => {
  await page.goto("/system?tab=network");
  await expect(page.getByRole("tab", { name: "Network proxy", selected: true })).toBeVisible();
  await expect(page.getByRole("heading", { name: "Outbound network proxy" })).toBeVisible();

  const toggle = page.getByRole("switch", { name: "Enable outbound proxy" });
  await expect(toggle).not.toBeChecked();
  await toggle.click();

  // A bare host:port is accepted; the server canonicalizes it on save.
  await page.getByPlaceholder("http://127.0.0.1:7890").first().fill("127.0.0.1:7890");
  await page.getByPlaceholder(/10\.0\.0\.0\/8/).fill("localhost, 10.0.0.0/8");
  await page.getByRole("button", { name: "Save", exact: true }).click();

  await expect(page.getByText("Network proxy settings saved.")).toBeVisible();
  await expect(page.getByPlaceholder("http://127.0.0.1:7890").first()).toHaveValue("http://127.0.0.1:7890");
  // An empty https_proxy follows http_proxy, and the placeholder carries that
  // value without adding a second line under the field.
  await expect(page.getByLabel("HTTPS proxy", { exact: true })).toHaveAttribute("placeholder", "http://127.0.0.1:7890");
});

test("access page renders protocol entrypoint examples", async ({ page }) => {
  await page.goto("/connect");
  await expect(page.getByRole("heading", { name: "Access" })).toBeVisible();
  await expect(page.getByRole("tab", { name: "Client setup", selected: true })).toBeVisible();
  await expect(page.getByText("OpenAI-compatible Chat Completions")).toBeVisible();
  await expect(page.getByText("OpenAI Responses / Codex")).toBeVisible();
  await expect(page.getByText("Anthropic Messages / Claude Code")).toBeVisible();
  await expect(page.getByText("/anthropic/messages").first()).toBeVisible();
});

// /analysis is a legacy address: it redirects to the analysis tab of 质量,
// carrying its query string.
test("legacy /analysis redirects to the analysis tab of the quality page", async ({ page }) => {
  await page.goto("/analysis");
  await expect(page).toHaveURL(/\/audit\?tab=analysis$/);
  await expect(page.getByRole("heading", { name: "Quality", exact: true })).toBeVisible();
  await expect(page.getByRole("tab", { name: "Analysis jobs", selected: true })).toBeVisible();
  await expect(page.getByRole("heading", { name: "Job queue" })).toBeVisible();
  await expect(page.getByText("trace_reanalyze")).toBeVisible();
  await expect(page.getByText("session_summary", { exact: true })).toBeVisible();
  await page.getByRole("button", { name: "Repair token stats" }).click();
  await expect(page.getByText(/Batch reanalysis job #202 queued/)).toBeVisible();
});

function modelListPayload() {
  return {
    refreshed_at: new Date().toISOString(),
    window: "24h",
    items: [{
      model: "gpt-5",
      display_name: "gpt-5",
      provider_count: 1,
      channel_count: 1,
      enabled_channel_count: 1,
      channels: ["openai-primary"],
      summary: usageSummary({ request_count: 12, missing_usage_request: 1, total_tokens: 23000 }),
      today: usageSummary({ request_count: 4, missing_usage_request: 1, total_tokens: 7000 }),
      trends: trendItems(),
    }],
  };
}

function modelSquarePayload() {
  return {
    refreshed_at: new Date().toISOString(),
    scope: "enabled",
    summary: { models: 1, available: 1, matched: 1, channels: 1 },
    items: [{
      model: "gpt-5",
      display_name: "gpt-5",
      available: true,
      channel_count: 1,
      available_channel_count: 1,
      channels: [{
        channel_id: "openai-primary",
        channel_name: "OpenAI Primary",
        channel_enabled: true,
        model_enabled: true,
        available: true,
        state: "unverified",
        routable: true,
        source: "manual",
        provider_preset: "openai",
        api_type: "chat_completions",
        protocol_family: "openai_compatible",
        upstream_model: "gpt-5",
        interfaces: { chat_completions: true, native_responses: true, responses_via_chat: false, messages: false, generate_content: false },
        context_window: 400000,
        max_output_tokens: 128000,
      }],
      facts: {
        query: "gpt-5",
        matched: true,
        id: "openai/gpt-5",
        name: "OpenAI: GPT-5",
        provider: "OpenAI",
        developer: "openai",
        family: "GPT-5",
        series: "GPT-5",
        summary: "OpenAI flagship reasoning model.",
        description: "OpenAI's flagship reasoning model with tool use and structured output.",
        description_cn: "OpenAI 的旗舰推理模型，支持工具调用和结构化输出。",
        official_url: "https://openai.com/gpt-5",
        model_card_url: "https://platform.openai.com/docs/models/gpt-5",
        context_length: 400000,
        max_output: 128000,
        capabilities: ["TextIn", "TextOut", "ImageIn", "FunctionCall", "JsonMode"],
        tags: ["reasoning"],
      },
    }],
  };
}

function modelDetailPayload() {
  return {
    model: modelListPayload().items[0],
    trends: trendItems(),
    channels: [{
      channel_id: "openai-primary",
      channel_name: "OpenAI Primary",
      model: "gpt-5",
      enabled: true,
      channel_enabled: true,
      available: true,
      state: "unverified",
      routable: true,
      source: "manual",
      interfaces: { chat_completions: true, native_responses: true, responses_via_chat: false, messages: false, generate_content: false },
      upstream_model: "gpt-5",
      context_window: 400000,
      summary: usageSummary({ request_count: 12, missing_usage_request: 1, total_tokens: 23000 }),
    }],
    facts: modelSquarePayload().items[0].facts,
    available_channel_count: 1,
    refreshed_at: new Date().toISOString(),
    window: "24h",
  };
}

function channelListPayload() {
  return {
    refreshed_at: new Date().toISOString(),
    items: [channelDetailPayload()],
  };
}

function tokenListPayload() {
  const future = new Date(Date.now() + 7 * 24 * 3600 * 1000).toISOString();
  const past = new Date(Date.now() - 24 * 3600 * 1000).toISOString();
  return {
    total: 2,
    items: [
      { id: 1, name: "local-dev", prefix: "sk-aaaaaaa", scope: "api", enabled: true, status: "active", allowed_models: ["gpt-4o-mini"], rpm_limit: 60, created_at: new Date().toISOString(), expires_at: future, last_used_at: new Date().toISOString() },
      // A token minted before the sk- rename still lists under its old prefix.
      { id: 2, name: "legacy-cli", prefix: "llmtl_bbbbb", scope: "api", enabled: true, status: "expired", allowed_models: [], rpm_limit: 0, created_at: past, expires_at: past },
    ],
  };
}

function onboardingPayload() {
  return {
    steps: [
      { key: "channel", done: true },
      { key: "token", done: false },
      { key: "trace", done: true, first_trace_id: "trace-routed" },
    ],
    completed: false,
    completed_count: 2,
    total: 3,
  };
}

function onboardingCompletedPayload() {
  return {
    steps: [
      { key: "channel", done: true },
      { key: "token", done: true },
      { key: "trace", done: true, first_trace_id: "trace-routed" },
    ],
    completed: true,
    completed_count: 3,
    total: 3,
  };
}

// API usage quality (#121). One builder answers every panel query from the
// request URL, so the browser suite drives dimension, sort, drill-down, page
// and window through the same parameters the UI writes. Shares and the summary
// are recomputed from the (possibly filtered) rows so a drill-down really is a
// slice of the same numbers.
const USAGE_NOW = "2026-12-25T14:28:25Z";

const USAGE_BASE_ITEMS = {
  endpoint: [
    { label: "/v1/chat/completions", request_count: 10, success_request: 9, failed_request: 1, total_tokens: 1600, avg_ttft_ms: 200, avg_duration_ms: 900, p95_ttft_ms: 400, p95_duration_ms: 1500 },
    { label: "/v1/messages", request_count: 2, success_request: 2, failed_request: 0, total_tokens: 300, avg_ttft_ms: 100, avg_duration_ms: 1200, p95_ttft_ms: 200, p95_duration_ms: 2400 },
    { label: "/v1/responses", request_count: 1, success_request: 1, failed_request: 0, total_tokens: 100, avg_ttft_ms: 80, avg_duration_ms: 500, p95_ttft_ms: 80, p95_duration_ms: 500 },
  ],
  model: [
    { label: "gpt-5", request_count: 8, success_request: 7, failed_request: 1, total_tokens: 1600, avg_ttft_ms: 190, avg_duration_ms: 850, p95_ttft_ms: 370, p95_duration_ms: 1400 },
    { label: "claude-sonnet-4-5", request_count: 4, success_request: 4, failed_request: 0, total_tokens: 300, avg_ttft_ms: 160, avg_duration_ms: 1100, p95_ttft_ms: 300, p95_duration_ms: 2200 },
    { label: "gpt-4o-mini", request_count: 1, success_request: 1, failed_request: 0, total_tokens: 100, avg_ttft_ms: 90, avg_duration_ms: 400, p95_ttft_ms: 90, p95_duration_ms: 400 },
  ],
  provider: [
    { label: "openai", request_count: 11, success_request: 10, failed_request: 1, total_tokens: 1700, avg_ttft_ms: 190, avg_duration_ms: 850, p95_ttft_ms: 370, p95_duration_ms: 1400 },
    { label: "anthropic", request_count: 2, success_request: 2, failed_request: 0, total_tokens: 300, avg_ttft_ms: 100, avg_duration_ms: 1200, p95_ttft_ms: 200, p95_duration_ms: 2400 },
  ],
};

const USAGE_TIMELINE = [
  { time: "2026-12-25T09:00:00Z", request_count: 2, success_request: 2, failed_request: 0, total_tokens: 200, avg_ttft_ms: 150, avg_duration_ms: 800 },
  { time: "2026-12-25T10:00:00Z", request_count: 4, success_request: 3, failed_request: 1, total_tokens: 600, avg_ttft_ms: 180, avg_duration_ms: 950 },
  { time: "2026-12-25T11:00:00Z", request_count: 3, success_request: 3, failed_request: 0, total_tokens: 500, avg_ttft_ms: 170, avg_duration_ms: 900 },
  { time: "2026-12-25T12:00:00Z", request_count: 1, success_request: 1, failed_request: 0, total_tokens: 200, avg_ttft_ms: 160, avg_duration_ms: 700 },
  { time: "2026-12-25T13:00:00Z", request_count: 2, success_request: 2, failed_request: 0, total_tokens: 300, avg_ttft_ms: 140, avg_duration_ms: 800 },
  { time: "2026-12-25T14:00:00Z", request_count: 1, success_request: 1, failed_request: 0, total_tokens: 200, avg_ttft_ms: 120, avg_duration_ms: 600 },
];

function usageRoundPercent(part, whole) {
  return whole > 0 ? Math.round((part / whole) * 10000) / 100 : 0;
}

function usageQualityPayload(url, options = {}) {
  const dimension = url.pathname.endsWith("/models") ? "model" : url.pathname.endsWith("/providers") ? "provider" : "endpoint";
  const filters = {
    endpoint: (url.searchParams.get("endpoint") || "").trim(),
    model: (url.searchParams.get("model") || "").trim(),
    provider: (url.searchParams.get("provider") || "").trim(),
  };
  const requestedSort = url.searchParams.get("sort");
  const sort = ["requests", "tokens", "failures", "latency"].includes(requestedSort) ? requestedSort : "requests";
  const page = Math.max(1, Number(url.searchParams.get("page") || "1") || 1);
  const pageSize = Math.max(1, Number(url.searchParams.get("page_size") || "20") || 20);
  const windowName = url.searchParams.get("window") || "today";
  const allItems = (options.allItems || USAGE_BASE_ITEMS[dimension]).map((entry) => ({ ...entry }));
  const needle = filters[dimension];
  const matched = needle
    ? allItems.filter((entry) =>
        dimension === "provider"
          ? entry.label.toLowerCase() === needle.toLowerCase()
          : entry.label.toLowerCase().includes(needle.toLowerCase()),
      )
    : allItems;
  const totalRequest = matched.reduce((sum, entry) => sum + entry.request_count, 0);
  const successRequest = matched.reduce((sum, entry) => sum + entry.success_request, 0);
  const totalTokens = matched.reduce((sum, entry) => sum + entry.total_tokens, 0);
  const weighted = (key) =>
    totalRequest > 0
      ? Math.round(matched.reduce((sum, entry) => sum + entry[key] * entry.request_count, 0) / totalRequest)
      : 0;
  const summary = {
    request_count: totalRequest,
    success_request: successRequest,
    failed_request: totalRequest - successRequest,
    success_rate: usageRoundPercent(successRequest, totalRequest),
    total_tokens: totalTokens,
    avg_ttft_ms: weighted("avg_ttft_ms"),
    avg_duration_ms: weighted("avg_duration_ms"),
    p95_ttft_ms: matched.reduce((max, entry) => Math.max(max, entry.p95_ttft_ms), 0),
    p95_duration_ms: matched.reduce((max, entry) => Math.max(max, entry.p95_duration_ms), 0),
    current_rpm: totalRequest > 0 ? 2 : 0,
    current_tpm: totalRequest > 0 ? 300 : 0,
    avg_rpm: totalRequest > 0 ? 1.5 : 0,
    avg_tpm: totalRequest > 0 ? 200 : 0,
    peak_rpm: totalRequest > 0 ? 5 : 0,
    peak_tpm: totalRequest > 0 ? 900 : 0,
  };
  if (totalRequest > 0) {
    summary.rates_sampled_at = USAGE_NOW;
  }
  const withShares = matched.map((entry) => ({
    ...entry,
    success_rate: usageRoundPercent(entry.success_request, entry.request_count),
    request_share: usageRoundPercent(entry.request_count, totalRequest),
    token_share: usageRoundPercent(entry.total_tokens, totalTokens),
  }));
  const sorted = withShares.slice().sort((left, right) => {
    let difference;
    if (sort === "tokens") difference = right.total_tokens - left.total_tokens;
    else if (sort === "failures") difference = right.failed_request - left.failed_request;
    else if (sort === "latency") {
      difference = right.p95_duration_ms - left.p95_duration_ms || right.avg_duration_ms - left.avg_duration_ms;
    } else difference = right.request_count - left.request_count;
    return difference !== 0 ? difference : left.label.localeCompare(right.label);
  });
  const top = (key, metric) =>
    matched
      .map((entry) => ({ label: entry.label, [metric]: entry[key] }))
      .filter((entry) => entry[metric] > 0)
      .sort((left, right) => right[metric] - left[metric] || left.label.localeCompare(right.label))
      .slice(0, 5);
  const total = sorted.length;
  const totalPages = total === 0 ? 0 : Math.ceil(total / pageSize);
  const timeline =
    total === 0
      ? USAGE_TIMELINE.map((bucket) => ({
          ...bucket,
          request_count: 0,
          success_request: 0,
          failed_request: 0,
          success_rate: 0,
          total_tokens: 0,
          avg_ttft_ms: 0,
          avg_duration_ms: 0,
        }))
      : USAGE_TIMELINE.map((bucket) => ({
          ...bucket,
          success_rate: usageRoundPercent(bucket.success_request, bucket.request_count),
        }));
  const payload = {
    dimension,
    window: windowName,
    until: USAGE_NOW,
    refreshed_at: USAGE_NOW,
    filters,
    summary,
    items: sorted.slice((page - 1) * pageSize, page * pageSize),
    page,
    page_size: pageSize,
    total,
    total_pages: totalPages,
    has_more: page * pageSize < total,
    timeline,
    hotspots: {
      requests: top("request_count", "request_count"),
      tokens: top("total_tokens", "total_tokens"),
      failures: top("failed_request", "failed_request"),
      latency: top("p95_duration_ms", "p95_duration_ms"),
    },
    ...options.overrides,
  };
  if (windowName !== "all") {
    payload.since = "2026-12-24T14:28:25Z";
  }
  return payload;
}

function providerPresetPayload() {
  return {
    items: ["anthropic", "azure_openai", "google_genai", "openai", "openrouter", "vertex", "vllm"],
    presets: [
      { id: "anthropic", protocol_family: "anthropic_messages", routing_profile: "anthropic_default", support_level: "verified", allowed_profiles: ["anthropic_default"] },
      { id: "azure_openai", protocol_family: "openai_compatible", routing_profile: "", support_level: "verified", allowed_profiles: ["azure_openai_v1", "azure_openai_deployment"] },
      { id: "google_genai", protocol_family: "google_genai", routing_profile: "google_ai_studio", support_level: "verified", allowed_profiles: ["google_ai_studio"] },
      { id: "openai", protocol_family: "openai_compatible", routing_profile: "openai_default", support_level: "verified", allowed_profiles: ["openai_default"] },
      { id: "openrouter", protocol_family: "openai_compatible", routing_profile: "openai_default", support_level: "verified", allowed_profiles: ["openai_default"] },
      { id: "vertex", protocol_family: "vertex_native", routing_profile: "", support_level: "verified", allowed_profiles: ["vertex_express", "vertex_project_location"] },
      { id: "vllm", protocol_family: "openai_compatible", routing_profile: "vllm_openai", support_level: "verified", allowed_profiles: ["vllm_openai"] },
    ],
    defaults: {
      protocol_families: ["openai_compatible", "anthropic_messages", "google_genai", "vertex_native"],
      routing_profiles: ["openai_default", "azure_openai_v1", "azure_openai_deployment", "vllm_openai", "anthropic_default", "google_ai_studio", "vertex_express", "vertex_project_location"],
      model_discovery: ["list_models", "disabled"],
    },
  };
}

function providerCatalogPayload() {
  return {
    items: [
      {
        id: "openai",
        name: "OpenAI",
        kind: "vendor",
        protocols: ["chat_completions", "responses"],
        endpoints: {
          chat_completions: "https://api.openai.example/v1",
          responses: "https://api.openai.example/v1",
        },
        notes: "Official OpenAI-compatible endpoint.",
      },
      {
        id: "deepseek",
        name: "DeepSeek",
        kind: "vendor",
        protocols: ["chat_completions", "responses", "messages"],
        endpoints: {
          chat_completions: "https://api.deepseek.example/v1",
          responses: "https://api.deepseek.example/v1",
          messages: "https://api.deepseek.example/anthropic",
        },
      },
      {
        id: "github_models",
        name: "GitHub Models",
        kind: "vendor",
        protocols: ["chat_completions", "responses", "messages", "gemini"],
        endpoints: {
          chat_completions: "https://models.github.example/inference",
          responses: "https://models.github.example/inference",
          messages: "https://models.github.example/anthropic",
          gemini: "https://models.github.example/gemini",
        },
      },
    ],
  };
}

function channelDetailPayload() {
  return {
    id: "openai-primary",
    name: "OpenAI Primary",
    source: "manual",
    base_url: "https://api.openai.example/v1",
    provider_preset: "openai",
    api_type: "chat_completions",
    plugin_enabled: true,
    mode: "responses_server",
    capabilities: { responses: false, chat_completions: true, tool_calling: true },
    protocol_family: "openai_compatible",
    routing_profile: "openai_default",
    api_version: "",
    deployment: "",
    project: "",
    location: "",
    model_resource: "",
    api_key_hint: "sk-...test",
    secret_storage_mode: "encrypted-local",
    proxy: { enabled: false, http_proxy: "", https_proxy: "", no_proxy: "" },
    headers: { Authorization: "***", "X-Test": "visible" },
    enabled: true,
    priority: 100,
    weight: 1,
    capacity_hint: 1,
    model_discovery: "list_models",
    model_count: 2,
    enabled_model_count: 2,
    created_at: new Date().toISOString(),
    updated_at: new Date().toISOString(),
    last_probe_status: "success",
    summary: usageSummary({ request_count: 12, failed_request: 1, missing_usage_request: 1, total_tokens: 23000 }),
    trends: trendItems(),
    models_usage: [
      { channel_id: "openai-primary", model: "gpt-5", enabled: true, channel_enabled: true, available: true, state: "unverified", routable: true, source: "manual", "interfaces": { "chat_completions": true, "native_responses": false, "responses_via_chat": false, "messages": false, "generate_content": false }, summary: usageSummary({ request_count: 10, missing_usage_request: 1, total_tokens: 20000 }) },
      { channel_id: "openai-primary", model: "gpt-4.1", enabled: true, channel_enabled: true, available: true, state: "unverified", routable: true, source: "manual", "interfaces": { "chat_completions": true, "native_responses": false, "responses_via_chat": false, "messages": false, "generate_content": false }, summary: usageSummary({ request_count: 2, total_tokens: 3000 }) },
      { channel_id: "openai-primary", model: "gpt-new", enabled: false, channel_enabled: true, available: false, state: "disabled", routable: true, source: "discovered", "interfaces": { "chat_completions": true, "native_responses": false, "responses_via_chat": false, "messages": false, "generate_content": false }, summary: usageSummary() },
    ],
    recent_failures: [{
      trace_id: "trace-failed",
      model: "gpt-5",
      endpoint: "/v1/responses",
      status_code: 429,
      reason: "http_429",
      recorded_at: new Date().toISOString(),
      error_text: "rate limited",
    }],
    recent_probe_runs: [{
      id: "probe-success",
      status: "success",
      started_at: new Date().toISOString(),
      completed_at: new Date().toISOString(),
      duration_ms: 10,
      discovered_count: 2,
      enabled_count: 2,
      endpoint: "/v1/models",
    }, {
      id: "probe-failed",
      status: "failed",
      failure_reason: "auth_error",
      retry_hint: "Verify the API key and custom authorization headers for this channel.",
      started_at: new Date(Date.now() - 60 * 60 * 1000).toISOString(),
      completed_at: new Date(Date.now() - 60 * 60 * 1000).toISOString(),
      duration_ms: 12,
      discovered_count: 0,
      enabled_count: 0,
      endpoint: "/v1/models",
      error_text: "upstream status: 401 Unauthorized",
    }],
  };
}

function responsesAuditTracePayload() {
  return {
    query: { response_id: "resp_123", request_audit_id: "audit_resp_123" },
    request_audit: {
      id: "audit_resp_123",
      response_id: "resp_123",
      conversation_id: "thread_123",
      method: "POST",
      path: "/v1/responses",
      client_request_id: "client-123",
      header_json: { "content-type": "application/json", "x-client-request-id": "client-123" },
      body_preview: "{\"model\":\"gpt-5\",\"input\":\"hello\"}",
      body_sha256: "sha256-demo",
      status: "completed",
      created_at: "2026-06-22T08:00:00Z",
    },
    events: [
      {
        id: "event-accepted",
        response_id: "resp_123",
        request_audit_id: "audit_resp_123",
        conversation_id: "thread_123",
        event_type: "response.request",
        phase: "request",
        status: "accepted",
        details_json: { method: "POST", path: "/v1/responses" },
        occurred_at: "2026-06-22T08:00:00Z",
      },
      {
        id: "event-completed",
        response_id: "resp_123",
        request_audit_id: "audit_resp_123",
        conversation_id: "thread_123",
        event_type: "response.request",
        phase: "request",
        status: "completed",
        occurred_at: "2026-06-22T08:00:01Z",
      },
    ],
    upstream_exchanges: [
      {
        id: "exchange-1",
        response_id: "resp_123",
        request_audit_id: "audit_resp_123",
        trace_id: "trace-routed",
        upstream_id: "openai-primary",
        model: "gpt-5",
        endpoint: "/v1/responses",
        status_code: 200,
        started_at: "2026-06-22T08:00:00Z",
        completed_at: "2026-06-22T08:00:01Z",
      },
    ],
  };
}

function eventSummaryPayload() {
  return {
    total: 163,
    unread: 18,
    critical: 0,
    error: 16,
    warning: 2,
    last_seen_at: new Date().toISOString(),
    by_source: [{ label: "analyzer", count: 136 }],
    by_category: [{ label: "analysis_job_failure", count: 136 }],
    window: "all",
  };
}

function eventListPayload() {
  return {
    page: 1,
    page_size: 50,
    total: 18,
    total_pages: 1,
    window: "all",
    refreshed_at: new Date().toISOString(),
    items: [{
      id: "event-analysis-1",
      fingerprint: "analyzer:analysis_job_failure:demo",
      source: "analyzer",
      category: "analysis_job_failure",
      severity: "error",
      status: "unread",
      title: "analysis job failed",
      message: "semantic scan failed",
      occurrence_count: 3,
      first_seen_at: new Date(Date.now() - 60_000).toISOString(),
      last_seen_at: new Date().toISOString(),
      created_at: new Date(Date.now() - 60_000).toISOString(),
      updated_at: new Date().toISOString(),
      details_json: { job_id: 101 },
    }, {
      // The masking notification, which carries no credential bytes: only the
      // rule, the offsets, the length and the trace. The pair it points at comes
      // from GET /api/secret-masks.
      id: "event-masked-1",
      fingerprint: "secretmask:rule:openai.project_key",
      source: "secretmask",
      category: "credential_masked",
      severity: "warning",
      status: "unread",
      title: "credential masked",
      message: "1 credential matched openai.project_key and was replaced before forwarding",
      trace_id: "trace-parsed",
      occurrence_count: 4,
      first_seen_at: new Date(Date.now() - 60_000).toISOString(),
      last_seen_at: new Date().toISOString(),
      created_at: new Date(Date.now() - 60_000).toISOString(),
      updated_at: new Date().toISOString(),
      details_json: {
        rule: "openai.project_key",
        vendor: "OpenAI",
        kind: "api_key",
        confidence: "high",
        score: 100,
        length: MASK_ORIGINAL.length,
        offset: 148,
        trace_id: "trace-parsed",
      },
    }],
  };
}

// One replacement: the value the client sent, the stand-in that left the
// machine, and the offsets that say where in the body it was. The two ends are
// the whole point of the endpoint, so the fixture keeps them distinct and the
// same length.
function credentialMaskPayload() {
  return {
    page: 1,
    page_size: 50,
    total: 1,
    total_pages: 1,
    storage_mode: "encrypted-local",
    items: [{
      id: "mask-1",
      trace_id: "trace-parsed",
      event_index: 0,
      rule: "openai.project_key",
      vendor: "OpenAI",
      kind: "api_key",
      confidence: "high",
      score: 100,
      reasons: "strong_shape,context",
      start: 148,
      end: 148 + MASK_ORIGINAL.length,
      value_length: MASK_ORIGINAL.length,
      original: MASK_ORIGINAL,
      stand_in: MASK_STAND_IN,
      storage_mode: "encrypted-local",
      detected_at: "2026-06-22T08:00:01Z",
    }],
  };
}

function tracePayload() {
  return {
    id: "trace-routed",
    header: {
      version: "LLM_PROXY_V3",
      meta: {
        request_id: "trace-routed",
        time: new Date().toISOString(),
        model: "gpt-5",
        provider: "openai",
        endpoint: "/v1/responses",
        status_code: 200,
        duration_ms: 1200,
        ttft_ms: 120,
        selected_upstream_id: "openai-primary",
        selected_upstream_base_url: "https://api.openai.example/v1",
        selected_upstream_provider_preset: "openai",
        routing_policy: "p2c",
        routing_score: 0.82,
        routing_candidate_count: 2,
        response_id: "resp 123/encoded",
        request_audit_id: "audit_resp_123",
      },
      usage: { prompt_tokens: 100, completion_tokens: 20, total_tokens: 120 },
      layout: { is_stream: false },
    },
    // Renders the one disclosure on this page that is not gated on a tool
    // message, which is what the disclosure test drives.
    ai_reasoning: "The route was chosen because the primary upstream was healthy.",
    messages: [
      { role: "system", content: longSystemPrompt(), message_type: "message" },
      { role: "user", content: "hello", message_type: "message" },
      // Nine lines, so it stays under the collapse threshold and the page keeps
      // exactly one "Show all" button.
      { role: "assistant", content: markdownMessage(), message_type: "message", content_format: "markdown" },
    ],
    events: [],
    tools: [],
    tool_calls: [],
    ai_content: "",
    ai_blocks: [],
    resources: 0,
    performance: {
      request_count: 1,
      success_request: 1,
      failed_request: 0,
      success_rate: 100,
      duration_ms: 1200,
      ttft_ms: 120,
      tokens_per_sec: 100,
      total_tokens: 120,
      prompt_tokens: 100,
      completion_tokens: 20,
      cached_tokens: 0,
      cache_ratio: 0,
    },
  };
}

// A trace with a parsed observation: two calls, one of which failed, and the
// parts the IR emits inside the messages. The conversation is built from these
// nodes, so the shapes here are the ones `GET /api/traces/{id}/observation`
// returns - depth 0 for a step, depth 1 for a part of one.
function parsedObservationPayload() {
  const node = (overrides) => ({ parent_id: "", provider_type: "openai", role: "", depth: 0, raw: null, children: [], ...overrides });
  const instruction = node({ id: "node_instr", normalized_type: "instruction", role: "system", path: "$.instructions", index: 0, text_preview: "You are a careful agent.", raw: { role: "system", content: "You are a careful agent." } });
  const input = node({ id: "node_in", normalized_type: "message", role: "user", path: "$.input[0]", index: 0, text_preview: "list the files", raw: { role: "user", content: [{ type: "input_text", text: "list the files" }] } });
  const inputPart = node({ id: "node_in_part", parent_id: "node_in", depth: 1, normalized_type: "text", path: "$.input[0].content[0]", index: 0, text_preview: "list the files", raw: { type: "input_text", text: "list the files" } });
  const call = node({
    id: "node_call",
    normalized_type: "tool_call",
    role: "assistant",
    path: "$.input[1]",
    index: 1,
    text_preview: "exec_command",
    raw: { name: "exec_command", call_id: "call_1", arguments: '{"cmd":"ls -la"}' },
  });
  const result = node({ id: "node_result", normalized_type: "tool_result", role: "tool", path: "$.input[2]", index: 2, text_preview: "total 12\ndrwxr-xr-x  4 agent staff", raw: { call_id: "call_1", exit_code: 0 } });
  const reasoning = node({ id: "node_reasoning", normalized_type: "reasoning", path: "$.output[0]", index: 0, text_preview: "They asked for a listing.", raw: { type: "reasoning", summary: "They asked for a listing." } });
  const out = node({ id: "node_out", normalized_type: "message", role: "assistant", path: "$.output[1]", index: 1, text_preview: longAssistantMessage(), raw: { role: "assistant", content: longAssistantMessage() } });
  const callFailed = node({
    id: "node_call_failed",
    normalized_type: "tool_call",
    role: "assistant",
    path: "$.input[3]",
    index: 3,
    text_preview: "read_file",
    raw: { name: "read_file", call_id: "call_2", arguments: '{"path":"/etc/shadow"}' },
  });
  // The credential audit row's original value also appears in this result, so
  // the mask locate action has something to mark when the test opens it.
  const resultFailed = node({ id: "node_result_failed", normalized_type: "tool_result", role: "tool", path: "$.input[4]", index: 4, text_preview: `permission denied ${MASK_ORIGINAL}`, raw: { call_id: "call_2", status: "failed" } });
  // A declaration is not part of the dialogue and has no step.
  const toolDecl = node({ id: "node_tool_decl", normalized_type: "tool_declaration", path: "$.tools[0]", index: 0, text_preview: "exec_command", raw: { type: "function", function: { name: "exec_command" } } });
  // Two ways a node arrives without a semantic name: an item type a newer
  // provider invented, which the parser kept as the item's own type, and a
  // message the parser had no name for but whose shape says what it is. The
  // protocol tree labels them `future_item` and `message`; neither is drawn as
  // a bare `unknown`.
  const futureItem = node({ id: "node_future", normalized_type: "unknown", provider_type: "future_item", path: "$.input[5]", index: 5, raw: { type: "future_item", payload: { kind: "future" } } });
  const unnamedMessage = node({ id: "node_unnamed", normalized_type: "unknown", provider_type: "unknown", role: "system", path: "$.input[6]", index: 6, raw: { role: "system", content: "You are a careful agent." } });
  return {
    id: "trace-parsed",
    summary: { status: "parsed", parser: "openai", parser_version: "1", provider: "openai", operation: "responses", model: "gpt-5", warnings: [] },
    nodes: [instruction, input, inputPart, call, result, reasoning, out, callFailed, resultFailed, toolDecl],
    // The protocol tab draws the request and the response as two trees, so a
    // conversation longer than one turn is visible as a whole rather than as
    // the assistant's last message alone.
    request_tree: [instruction, { ...input, children: [inputPart] }, call, result, callFailed, resultFailed, toolDecl, futureItem, unnamedMessage],
    response_tree: [reasoning, out],
  };
}

function parsedFindingsPayload() {
  return {
    id: "parsed",
    total: 1,
    items: [
      {
        id: "finding-1",
        trace_id: "trace-parsed",
        node_id: "node_result_failed",
        evidence_path: "trace#trace-parsed#node#node_result_failed#path#$.input[4]",
        category: "secret_access",
        severity: "high",
        title: "Attempt to read a credential file",
        description: "The agent tried to read /etc/shadow.",
        detector: "secret_path_scan",
        detector_version: "1",
        confidence: 0.91,
        evidence_excerpt: '{"path":"/etc/shadow"}',
        created_at: new Date().toISOString(),
      },
    ],
  };
}

// Long enough that the conversation clamps it: landing on this step has to open
// it, or the sentence the finding named stays hidden behind "Show all".
function longAssistantMessage() {
  return Array.from({ length: 16 }, (_, index) => `line ${index + 1} of the listing report`).join("\n");
}

function parsedTracePayload() {
  const payload = tracePayload();
  return {
    ...payload,
    id: "trace-parsed",
    header: { ...payload.header, meta: { ...payload.header.meta, request_id: "trace-parsed" } },
    // Empty on purpose: the conversation must come from the observation nodes,
    // not from the messages the recorder extracted.
    messages: [],
    ai_reasoning: "",
  };
}

// The raw tab's search and display limit: a small request with searchable
// lines and a response body well past both the 16k preview and the 200k
// display cap, so neither branch needs a real multi-megabyte cassette.
function rawTracePayload() {
  const payload = tracePayload();
  return {
    ...payload,
    id: "trace-raw",
    header: { ...payload.header, meta: { ...payload.header.meta, request_id: "trace-raw" } },
    messages: [],
    ai_reasoning: "",
  };
}

function rawProtocolPayload() {
  return {
    request_protocol: [
      "POST /v1/chat/completions HTTP/1.1",
      "x-search-target: alpha",
      "x-other: gamma",
      "x-search-target: beta",
    ].join("\n"),
    response_protocol: ["HTTP/1.1 200 OK", "x-search-target: response", "x-other: response", "body-".repeat(45_000)].join("\n"),
  };
}

// Two declared tools, one of them called once, plus a call to a tool the request
// never declared. The tool result carries the `tool_call_id` that the 工具调用 tab
// matches the call against, which is how the calls dialog shows an input and the
// output that answered it.
function toolsTracePayload() {
  const payload = tracePayload();
  return {
    ...payload,
    id: "trace-tools",
    header: { ...payload.header, meta: { ...payload.header.meta, request_id: "trace-tools", endpoint: "/v1/chat/completions" } },
    messages: [
      { role: "tool", content: "total 12", message_type: "tool_result", tool_call_id: "call_1" },
      { role: "tool", content: "wrote 3 bytes", message_type: "tool_result", tool_call_id: "call_2" },
    ],
    ai_reasoning: "",
    tool_calls: [
      { id: "call_1", type: "function", function: { name: "exec_command", arguments: '{"cmd":"ls -la"}' } },
      { id: "call_2", type: "function", function: { name: "write_file", arguments: '{"path":"notes.txt"}' } },
    ],
    tools: [
      {
        type: "function",
        function: {
          name: "exec_command",
          description: "Run a shell command.",
          // A declaration with everything the schema form has to draw: a required
          // parameter, a default, an enumeration, a nested object, an array of
          // objects, and a closed object.
          parameters: {
            type: "object",
            required: ["cmd"],
            additionalProperties: false,
            properties: {
              cmd: { type: "string", description: "The command line to run.", minLength: 1 },
              cwd: { type: "string", description: "Where to run it.", default: "." },
              mode: { type: "string", enum: ["fast", "safe"] },
              env: { type: "object", properties: { NO_COLOR: { type: "boolean" } } },
              args: { type: "array", items: { type: "object", properties: { value: { type: "string" } } } },
            },
          },
        },
      },
      { type: "function", function: { name: "read_file", description: "Read a file.", parameters: { type: "object", properties: { path: { type: "string" } } } } },
      { type: "function", function: { name: "list_dir", description: "List a directory.", parameters: { type: "object", properties: { path: { type: "string" } } } } },
      { type: "function", function: { name: "search_files", description: "Search the tree.", parameters: { type: "object", properties: { pattern: { type: "string" } } } } },
      { type: "function", function: { name: "read_env", description: "Read an environment variable.", parameters: { type: "object", properties: { name: { type: "string" } } } } },
    ],
  };
}

// Every construct here is one the hand-written renderer either got wrong or did
// not know about: emphasis inside a code span, a table, a fenced block, and a
// link protocol that has to be refused.
function markdownMessage() {
  return [
    "**bold** and `**literal**` and [unsafe](javascript:alert(1))",
    "",
    "| col a | col b |",
    "| --- | --- |",
    "| 1 | 2 |",
    "",
    "```go",
    'fmt.Println("hi")',
    "```",
  ].join("\n");
}

function longSystemPrompt() {
  return [
    "You are operating inside a local trace review workflow.",
    "Preserve exact user intent.",
    "Prefer source-near evidence.",
    "Do not call external services from replay tests.",
    "Keep cassette files human inspectable.",
    "Explain storage changes before changing schemas.",
    "Handle OpenAI-compatible payloads without translation.",
    "Treat replay compatibility as a hard requirement.",
    "Keep derived indexes rebuildable.",
    "Avoid mutating unrelated trace files.",
    "This line should be hidden until the reviewer expands the prompt.",
    "This final line verifies the expanded view keeps the full system prompt available.",
  ].join("\n");
}

function routingSettingsPayload() {
  return { responses_strategy: "auto", selection_policy: "p2c" };
}

function routeInspectPayload(request) {
  const candidates = [
    {
      candidate_id: "openai-primary:default",
      route_target_id: "openai-primary:default",
      channel_id: "openai-primary",
      execution_mode: "proxy_pass",
      upstream_endpoint: "responses",
      upstream_model: request.model,
      weight: 2.5,
      priority: 200,
      selectable: true,
      reason: "selected",
      rank: 1,
      health_state: "healthy",
    },
    {
      candidate_id: "openai-backup:default",
      route_target_id: "openai-backup:default",
      channel_id: "openai-backup",
      execution_mode: "proxy_pass",
      upstream_endpoint: "responses",
      upstream_model: "gpt-4o",
      weight: 1.25,
      // Priority 0 is the channel schema default and the lowest strict tier;
      // it must render as 0, not as the "-" missing-value marker.
      priority: 0,
      selectable: true,
      reason: "selected",
      rank: 2,
      health_state: "degraded",
    },
    {
      candidate_id: "chat-only:default",
      route_target_id: "chat-only:default",
      channel_id: "chat-only",
      execution_mode: "proxy_pass",
      upstream_endpoint: "chat_completions",
      upstream_model: request.model,
      weight: 1,
      priority: 10,
      selectable: false,
      reason: "requires_responses",
      rank: 0,
      health_state: "healthy",
      model_health_state: "open",
      available_at: "2026-12-23T12:30:00Z",
    },
  ];
  return {
    request,
    result: {
      plan: {
        execution_mode: "proxy_pass",
        reason: "selected",
        upstream_endpoint: "/v1/responses",
        upstream_model: request.model,
        selected_candidate_id: "openai-primary:default",
        selected_route_target_id: "openai-primary:default",
        selected_channel_id: "openai-primary",
        requested_model: request.model,
        priority_mode: "compat",
        selected_tier: 200,
        resolved_model_candidates: [
          { model: request.model, source: "request" },
          { model: "gpt-4o", alias: request.model, channel_id: "openai-backup", source: "alias" },
        ],
        // The router sends the same slice in both places; the page must render
        // the fallback order once, from this single candidate list.
        fallbacks_considered: candidates,
      },
      candidates,
    },
  };
}

function modelAliasPayload() {
  return [
    {
      id: "alias-1",
      alias: "fast",
      target_model: "gpt-5",
      channel_id: "openai-primary",
      enabled: true,
      source: "manual",
      description: "",
    },
  ];
}

function traceListPayload() {
  return {
    page: 1,
    page_size: 100,
    total: 1,
    total_pages: 1,
    refreshed_at: new Date().toISOString(),
    stats: { total_request: 1, avg_ttft: 120, total_tokens: 120, success_request: 1, failed_request: 0, success_rate: 100, current_rpm: 0, current_tpm: 0, avg_rpm: 0, avg_tpm: 0 },
    items: [{
      id: "trace-routed",
      recorded_at: new Date().toISOString(),
      model: "gpt-5",
      provider: "openai",
      selected_upstream_id: "openai-primary",
      operation: "responses.create",
      url: "https://api.openai.example/v1/responses",
      observation: { status: "parsed" },
      endpoint: "/v1/responses",
      method: "POST",
      status_code: 200,
      duration_ms: 1200,
      ttft_ms: 120,
      total_tokens: 120,
      prompt_tokens: 100,
      completion_tokens: 20,
      cached_tokens: 0,
      is_stream: false,
    }, {
      id: "trace-missing-usage",
      recorded_at: new Date().toISOString(),
      model: "gpt-5",
      provider: "openai",
      selected_upstream_id: "openai-primary",
      operation: "responses.create",
      url: "https://api.openai.example/v1/responses",
      observation: { status: "parsed" },
      endpoint: "/v1/responses",
      method: "POST",
      status_code: 200,
      duration_ms: 900,
      ttft_ms: 90,
      total_tokens: 0,
      prompt_tokens: 0,
      completion_tokens: 0,
      cached_tokens: 0,
      is_stream: false,
    },
    // The metric chips format for width: this row is slow enough to need minutes
    // and its prefill is fast enough to need the "k" rate suffix.
    {
      id: "trace-long",
      recorded_at: new Date().toISOString(),
      model: "gpt-5",
      provider: "openai",
      selected_upstream_id: "openai-primary",
      operation: "responses.create",
      url: "https://api.openai.example/v1/responses",
      observation: { status: "parsed" },
      endpoint: "/v1/responses",
      method: "POST",
      status_code: 200,
      duration_ms: 125000,
      ttft_ms: 1000,
      total_tokens: 208110,
      prompt_tokens: 112055,
      completion_tokens: 96055,
      cached_tokens: 96055,
      is_stream: true,
    }],
  };
}

// The distinct values the filter-options endpoint reports for the traffic
// window. The panels use these to populate the channel/model/provider/harness/
// observation multi-selects; a test that needs a different set overrides the
// route for `/api/traces/filter-options`.
function traceFilterOptionsPayload(window = "all") {
  return {
    window,
    channels: [
      { value: "openai-primary", label: "OpenAI Primary", count: 12 },
      { value: "azure-fallback", label: "Azure Fallback", count: 2 },
    ],
    models: [
      { value: "gpt-5", label: "gpt-5", count: 10 },
      { value: "claude-sonnet-4-5", label: "claude-sonnet-4-5", count: 2 },
    ],
    providers: [
      { value: "openai", label: "openai", count: 10 },
      { value: "anthropic", label: "anthropic", count: 2 },
    ],
    harnesses: [
      { value: "codex-cli", label: "Codex CLI", count: 5 },
      { value: "claude-code", label: "Claude Code", count: 3 },
    ],
    observations: [
      { value: "parsed", label: "parsed", count: 8 },
      { value: "failed", label: "failed", count: 2 },
    ],
  };
}

function sessionListPayload() {
  return {
    page: 1,
    page_size: 50,
    total: 1,
    total_pages: 1,
    refreshed_at: new Date().toISOString(),
    items: [{
      session_id: "session-a",
      session_source: "responses",
      last_model: "gpt-5",
      providers: ["openai"],
      first_seen: new Date().toISOString(),
      last_seen: new Date().toISOString(),
      request_count: 3,
      success_request: 3,
      stream_count: 1,
      failed_request: 0,
      success_rate: 100,
      avg_ttft: 120,
      total_tokens: 824018077,
      total_duration_ms: 2400,
    }],
  };
}

function systemHostPayload() {
  return {
    generated_at: new Date().toISOString(),
    unsupported: false,
    reason: "",
    host: { hostname: "fixture-host", uptime_seconds: 90_000, kernel: "6.8.0-test" },
    cpu: {
      cores: 8, usage_percent: 12.5, user_percent: 9, system_percent: 3, iowait_percent: 0.5,
      idle_percent: 87.5, load1: 0.4, load5: 0.3, load15: 0.2,
      per_core_percent: [10, 11, 12, 13, 14, 15, 16, 17],
    },
    // Deliberately the shape a real host reports: `used_bytes` is MemTotal minus
    // MemAvailable and so excludes the reclaimable cache, which leaves the cache
    // larger than used. A fixture where the cache is the smaller of the two makes
    // a wrong model of these three numbers add up anyway.
    memory: {
      total_bytes: 16 * 1024 ** 3, used_bytes: 4 * 1024 ** 3, available_bytes: 12 * 1024 ** 3,
      used_percent: 25, cached_bytes: 6 * 1024 ** 3, swap_total_bytes: 1024 ** 3,
      swap_used_bytes: 0, swap_used_percent: 0,
    },
    // Two mount points on the same device, plus one that stands alone.
    disk: [
      { mount: "/data/docker/volumes/a/_data", filesystem: "ext4", device: "/dev/mapper/vg-data", total_bytes: 100 * 1024 ** 3, used_bytes: 60 * 1024 ** 3, available_bytes: 40 * 1024 ** 3, used_percent: 60 },
      { mount: "/data", filesystem: "ext4", device: "/dev/mapper/vg-data", total_bytes: 100 * 1024 ** 3, used_bytes: 60 * 1024 ** 3, available_bytes: 40 * 1024 ** 3, used_percent: 60 },
      { mount: "/", filesystem: "ext4", device: "/dev/mapper/vg-root", total_bytes: 50 * 1024 ** 3, used_bytes: 10 * 1024 ** 3, available_bytes: 40 * 1024 ** 3, used_percent: 20 },
    ],
    network: {
      interfaces: [
        { name: "lo", loopback: true, rx_bytes: 2048, tx_bytes: 2048, rx_bytes_per_sec: 10, tx_bytes_per_sec: 10 },
        { name: "eth0", loopback: false, rx_bytes: 4096, tx_bytes: 8192, rx_bytes_per_sec: 20, tx_bytes_per_sec: 40 },
        { name: "br-idle", loopback: false, rx_bytes: 0, tx_bytes: 0, rx_bytes_per_sec: 0, tx_bytes_per_sec: 0 },
      ],
      rx_bytes_per_sec: 30, tx_bytes_per_sec: 50,
    },
    process: { pid: 4321, rss_bytes: 64 * 1024 ** 2, vs_z_bytes: 1024 ** 3, cpu_percent: 1.5, threads: 12, open_fds: 21, started_at: new Date().toISOString() },
    // The server's own readings while the tab was watching, oldest first. The
    // throughput rides along so the network trend has more than one point.
    history: Array.from({ length: 6 }, (_, index) => ({
      at: new Date(Date.now() - (5 - index) * 5_000).toISOString(),
      cpu_percent: 10 + index * 2,
      memory_percent: 24 + index,
      load1: 0.4,
      rx_bytes_per_sec: 1024 * (index + 1),
      tx_bytes_per_sec: 512 * (index + 1),
    })),
    warnings: [],
  };
}

function systemRuntimePayload() {
  return {
    generated_at: new Date().toISOString(),
    go_version: "go1.26.5",
    goos: "linux",
    goarch: "amd64",
    num_cpu: 8,
    gomaxprocs: 8,
    goroutines: 42,
    uptime_seconds: 3600,
    heap: { alloc_bytes: 8 * 1024 ** 2, in_use_bytes: 6 * 1024 ** 2, total_sys_bytes: 32 * 1024 ** 2, objects: 1234, stack_bytes: 512 * 1024 },
    gc: { cycles: 12, pause_total_ms: 4.5, recent_pause_count: 4, last_gc: new Date().toISOString(), recent_pause_min_ms: 0.1, recent_pause_p50_ms: 0.2, recent_pause_p75_ms: 0.3, recent_pause_max_ms: 0.4 },
    db_pool: { driver: "postgres", max_open: 10, open: 2, in_use: 1, idle: 1, wait_count: 0, wait_duration_ms: 0, max_idle_closed: 0, max_lifetime_closed: 0 },
  };
}

function aboutPayload() {
  return {
    generated_at: new Date().toISOString(),
    name: "Trajecta",
    version: "v3.3.1-2-g4e766d6",
    base_version: "v3.3.1",
    commits_since_tag: 2,
    commit: "4e766d6",
    build_date: "2026-10-16T00:00:00Z",
    branch: "main",
    go_version: "go1.26.5",
    goos: "linux",
    goarch: "amd64",
    repository: "https://github.com/kingfs/Trajecta",
    issues_url: "https://github.com/kingfs/Trajecta/issues",
    releases_url: "https://github.com/kingfs/Trajecta/releases",
    docs_url: "https://github.com/kingfs/Trajecta/tree/main/docs",
    license: "MIT",
    license_url: "https://github.com/kingfs/Trajecta/blob/main/LICENSE",
    update_check_enabled: true,
    // The server still returns the install id; the About page does not render it.
    install_id: "0123456789abcdef0123456789abcdef",
  };
}

function releaseCheckPayload() {
  return {
    checked_at: new Date().toISOString(),
    status: "update_available",
    current_version: "v3.3.1-2-g4e766d6",
    base_version: "v3.3.1",
    commits_since_tag: 2,
    latest_version: "v9.9.9",
    latest_name: "Trajecta 9.9.9",
    published_at: "2026-10-01T00:00:00Z",
    release_url: "https://github.com/kingfs/Trajecta/releases/tag/v9.9.9",
    notes: "### Added\n- a newer release",
    cached: false,
  };
}

function responsesFunctionExecutorsPayload() {
  return {
    enabled: true,
    timeout: "2s",
    max_result_bytes: 256,
    redaction: {
      arguments: true,
      output: true,
    },
    supported_types: ["static_response"],
    executors: [
      {
        name: "lookup_order",
        type: "static_response",
        enabled: true,
        output_configured: true,
      },
    ],
    warnings: [],
  };
}

function analysisPayload() {
  return {
    total: 1,
    items: [{
      id: 1,
      session_id: "sess-demo",
      kind: "session_summary",
      analyzer: "session_summary",
      analyzer_version: "0.1.0",
      input_ref: "session:sess-demo",
      output: { session_id: "sess-demo" },
      status: "completed",
      created_at: new Date().toISOString(),
    }],
  };
}

function analysisJobPayload(overrides = {}) {
  return {
    id: 101,
    job_type: "trace_reanalyze",
    target_type: "trace",
    target_id: "trace-routed",
    status: "completed",
    steps: ["reparse_observation", "scan_findings"],
    request: {},
    result: { findings: { count: 0 } },
    attempts: 1,
    created_at: new Date().toISOString(),
    updated_at: new Date().toISOString(),
    ...overrides,
  };
}

function probeFailurePayload() {
  return {
    channel_id: "openai-primary",
    status: "failed",
    failure_reason: "auth_error",
    retry_hint: "Verify the API key and custom authorization headers for this channel.",
    models: [],
    discovered_count: 0,
    enabled_count: 0,
    endpoint: "/v1/models",
    error_text: "upstream status: 401 Unauthorized",
    provider_probe: {
      provider_id: "openai-primary",
      base_url: "https://api.openai.example/v1",
      specified_api_type: "chat_completions",
      specified_protocol_family: "openai_compatible",
      checked_endpoints: [],
      status: "detected",
      suggested_api_type: "chat_completions",
      suggested_protocol_family: "openai_compatible",
      capabilities: ["chat_completions", "models"],
      confidence: 0.7,
    },
    started_at: new Date().toISOString(),
    completed_at: new Date().toISOString(),
    duration_ms: 12,
  };
}

function providerProbePreviewPayload() {
  return {
    provider_id: "OpenAI Primary",
    base_url: "https://api.openai.example/v1",
    specified_api_type: "chat_completions",
    specified_protocol_family: "openai_compatible",
    checked_endpoints: [],
    status: "detected",
    suggested_api_type: "chat_completions",
    suggested_protocol_family: "openai_compatible",
    capabilities: ["chat_completions", "models"],
    confidence: 0.7,
  };
}

function providerProbeBatchReportPayload() {
  return {
    reports: [
      {
        target_source: "channel",
        provider_id: "openai-primary",
        base_url: "https://api.openai.example/v1",
        specified_api_type: "chat_completions",
        specified_protocol_family: "openai_compatible",
        checked_endpoints: [],
        status: "detected",
        suggested_api_type: "responses",
        suggested_protocol_family: "openai_compatible",
        capabilities: ["chat_completions", "models"],
        confidence: 0.7,
      },
    ],
  };
}

// The incident the quick test exists for: the model answers Chat Completions but
// the endpoint never served `/v1/responses`, while the channel still declares
// Responses support for it. Both protocols are reported, one works and one does
// not, and the only actionable suggestion is the per-model disable.
function providerModelTestPayload(body) {
  const now = new Date().toISOString();
  return {
    channel_id: body.channel_id,
    model: body.model,
    wire_model: body.model,
    protocol_family: "openai_compatible",
    channel_enabled: true,
    model_enabled: true,
    model_state: "enabled",
    routable: true,
    declared: { chat_completions: true, responses: true, models: true },
    native_responses: false,
    status: "partial",
    started_at: now,
    completed_at: now,
    duration_ms: 402,
    results: [
      {
        protocol: "chat_completions",
        declared: true,
        method: "POST",
        path: "/v1/chat/completions",
        url: "https://api.openai.example/v1/chat/completions",
        status: "ok",
        http_status: 200,
        latency_ms: 314,
        error: "",
        hint: "",
      },
      {
        protocol: "responses",
        declared: true,
        method: "POST",
        path: "/v1/responses",
        url: "https://api.openai.example/v1/responses",
        status: "endpoint_not_supported",
        http_status: 404,
        latency_ms: 88,
        error: "404 page not found",
        hint: "The channel declares Responses support but the endpoint is not served.",
      },
    ],
    suggestions: [
      {
        kind: "disable_capability",
        capability: "responses",
        scope: "model",
        message: "Responses is not served for this model.",
      },
    ],
    warnings: [],
  };
}

function providerSetupValidatePayload(body) {
  return {
    normalized_config: {
      name: body.name || "OpenAI Primary",
      base_url: body.base_url,
      provider_preset: body.provider_preset || "openai",
      api_type: "chat_completions",
      mode: body.mode || "proxy",
      capabilities: { chat_completions: true, models: true },
      protocol_family: "openai_compatible",
      routing_profile: "openai_default",
      enabled: true,
      priority: body.priority ?? 100,
      weight: body.weight ?? 1,
      capacity_hint: body.capacity_hint ?? 1,
      model_discovery: body.model_discovery || "list_models",
    },
    probe: providerProbePreviewPayload(),
    secret: {
      api_key_hint: "sk-...cret",
      secret_storage_mode: "encrypted-local",
      redaction_guarantee: "api_key is never echoed; secret headers are redacted",
    },
  };
}

function trendItems() {
  const now = Date.now();
  return Array.from({ length: 6 }, (_, index) => ({
    time: new Date(now - (5 - index) * 60 * 60 * 1000).toISOString(),
    request_count: index + 1,
    failed_request: index === 4 ? 1 : 0,
    total_tokens: (index + 1) * 1000,
    missing_usage_request: 0,
    model_count: 1,
    rpm: index + 1,
    tpm: (index + 1) * 1000,
    avg_ttft_ms: 120 + index * 10,
    avg_duration_ms: 800 + index * 100,
  }));
}

function usageSummary(overrides = {}) {
  return {
    request_count: 0,
    success_request: 0,
    failed_request: 0,
    success_rate: 100,
    missing_usage_request: 0,
    total_tokens: 0,
    prompt_tokens: 0,
    completion_tokens: 0,
    cached_tokens: 0,
    avg_ttft: 0,
    avg_duration_ms: 0,
    current_rpm: 0,
    current_tpm: 0,
    avg_rpm: 0,
    avg_tpm: 0,
    last_seen: new Date().toISOString(),
    ...overrides,
  };
}


test("disabled channel preserves model choices without claiming availability", async ({ page }) => {
  await page.route("**/api/channels/openai-primary?*", (route) => {
    const payload = channelDetailPayload();
    payload.enabled = false;
    payload.models_usage.push({
      channel_id: "openai-primary",
      channel_name: "OpenAI Primary",
      model: "historical-model",
      enabled: false,
      channel_enabled: true,
      available: false,
      state: "removed",
      routable: false,
      source: "trace",
      summary: usageSummary(),
      interfaces: { chat_completions: false, native_responses: false, responses_via_chat: false, messages: false, generate_content: false },
    });
    return route.fulfill({ json: payload });
  });
  await page.goto("/providers/openai-primary");
  await expect(page.getByText("Channel disabled: all model routes are blocked. Model selections are preserved.")).toBeVisible();
  await expect(page.getByLabel("gpt-5 enabled", { exact: true })).toBeChecked();
  await expect(page.getByText("blocked: channel disabled").first()).toBeVisible();
  await expect(page.getByLabel("historical-model enabled", { exact: true })).toHaveCount(0);
  await expect(page.getByText("History only — add model to configure routing")).toBeVisible();
  await expect(page.locator(".provider-model-card").getByText("new", { exact: true })).toHaveCount(0);
});

// The per-model connectivity test. The result is inline on the card, one chip
// per protocol, and the "Responses 404s" case offers the one-click fix. The
// assertion is on the marker + words, not on colour: the chip has to read
// without it. The PATCH is captured to prove the button edits the model, not the
// channel, and carries only the capability switch.
test("model-card connectivity test shows per-protocol results and disables Responses", async ({ page }) => {
  await page.goto("/providers/openai-primary");
  const card = page.locator(".provider-model-card").filter({ hasText: "gpt-5" }).first();
  await card.getByRole("button", { name: "Test connectivity for gpt-5" }).click();

  const status = card.getByRole("status");
  await expect(status).toBeVisible();
  await expect(status).toContainText("Connectivity test");
  await expect(status).toContainText("partially working");
  // A working protocol: marker, name and latency.
  await expect(status).toContainText("✓ Chat Completions · 314 ms");
  // The failing one: marker, name, latency, HTTP status and the human reason.
  await expect(status).toContainText("✗ Responses · 88 ms · 404 endpoint not supported");
  await expect(status).toContainText("Chat works but this channel does not serve /v1/responses for this model.");
  await expect(status).toContainText("Responses is not served for this model.");

  const patchRequest = page.waitForRequest(
    (request) => request.method() === "PATCH" && new URL(request.url()).pathname === "/api/channels/openai-primary/models/gpt-5",
  );
  await status.getByRole("button", { name: "Disable Responses for this model" }).click();
  expect((await patchRequest).postDataJSON()).toEqual({ supports_responses: false });

  const notifications = page.getByRole("region", { name: /Notifications/ });
  await expect(notifications).toContainText("Responses support disabled for this model.");
  // The result stays on the card, now marked as applied, and the action is gone
  // so it cannot be fired twice.
  await expect(status.getByText("Responses support disabled for this model")).toBeVisible();
  await expect(status.getByRole("button", { name: "Disable Responses for this model" })).toHaveCount(0);
});

// An inconclusive 404 is not a failed endpoint: the backend leaves the declared
// capability untouched, so the chip has to show the neutral dash and
// "inconclusive" rather than a cross, and no disable-Responses action appears.
test("model-card connectivity test shows an inconclusive 404 as neutral", async ({ page }) => {
  await page.route("**/api/provider-model-test", (route) => {
    const body = route.request().postDataJSON();
    const payload = providerModelTestPayload(body);
    payload.status = "partial";
    payload.results[1] = {
      ...payload.results[1],
      status: "unknown",
      error: "404 page not found",
      hint: "the upstream answered 404 without a provider error body (reverse proxy or wrong path); capability was left unchanged",
    };
    payload.suggestions = [];
    return route.fulfill({ json: payload });
  });
  await page.goto("/providers/openai-primary");
  const card = page.locator(".provider-model-card").filter({ hasText: "gpt-5" }).first();
  await card.getByRole("button", { name: "Test connectivity for gpt-5" }).click();

  const status = card.getByRole("status");
  await expect(status).toBeVisible();
  await expect(status).toContainText("partially working");
  await expect(status).toContainText("✓ Chat Completions · 314 ms");
  await expect(status).toContainText("– Responses · 88 ms · 404 inconclusive");
  await expect(status).not.toContainText("✗ Responses");
  await expect(status.getByRole("button", { name: "Disable Responses for this model" })).toHaveCount(0);
});

// The realistic all-unknown case: only Responses is declared and the upstream
// answers with a plain 404, so the backend reports the whole probe as
// `inconclusive`. The block header must be neutral too, not just the chip. A
// v3.7.9-era backend reports the same payload as `failed`; the UI keeps that
// payload neutral when no chip is a definite failure.
test("model-card connectivity test shows an all-unknown report as inconclusive, not failed", async ({ page }) => {
  let backendStatus = "inconclusive";
  await page.route("**/api/provider-model-test", (route) => {
    const body = route.request().postDataJSON();
    const now = new Date().toISOString();
    return route.fulfill({
      json: {
        channel_id: body.channel_id,
        model: body.model,
        wire_model: body.model,
        protocol_family: "openai_compatible",
        channel_enabled: true,
        model_enabled: true,
        model_state: "enabled",
        routable: true,
        declared: { chat_completions: false, responses: true, models: true },
        native_responses: false,
        status: backendStatus,
        started_at: now,
        completed_at: now,
        duration_ms: 380,
        results: [
          {
            protocol: "responses",
            declared: true,
            method: "POST",
            path: "/v1/responses",
            url: "https://api.openai.example/v1/responses",
            status: "unknown",
            http_status: 404,
            latency_ms: 88,
            error: "404 page not found",
            hint: "the upstream answered 404 without a provider error body (reverse proxy or wrong path); capability was left unchanged",
          },
        ],
        suggestions: [],
        warnings: [],
      },
    });
  });

  for (const status of ["inconclusive", "failed"]) {
    backendStatus = status;
    await page.goto("/providers/openai-primary");
    const card = page.locator(".provider-model-card").filter({ hasText: "gpt-5" }).first();
    await card.getByRole("button", { name: "Test connectivity for gpt-5" }).click();

    const result = card.getByRole("status");
    await expect(result).toBeVisible();
    await expect(result).toContainText("Connectivity test");
    await expect(result).toContainText("inconclusive");
    await expect(result).not.toContainText("failed");
    await expect(result).toContainText("– Responses · 88 ms · 404 inconclusive");
    await expect(result).not.toContainText("✗");
    const chip = result.locator(".provider-model-test-chip");
    await expect(chip).toHaveCount(1);
    await expect(chip).not.toHaveClass(/danger|warning/);
    await expect(result.getByRole("button", { name: "Disable Responses for this model" })).toHaveCount(0);
  }
});

test("provider toggle failure is visible and preserves the displayed choice", async ({ page }) => {
  await page.route("**/api/channels/openai-primary", (route) => {
    if (route.request().method() === "PATCH") return route.fulfill({ status: 409, json: { error: "Upstreams are managed by YAML credentials" } });
    return route.fallback();
  });
  await page.goto("/providers");
  await page.getByLabel("OpenAI Primary enabled", { exact: true }).click();
  // The failure is reported through the toast layer now, which sonner exposes as
  // a polite live region rather than as `role="alert"`: it is a notification
  // beside the page, not a dialog over it.
  const notifications = page.getByRole("region", { name: /Notifications/ });
  await expect(notifications).toContainText("Upstreams are managed by YAML credentials");
  await expect(page.getByLabel("OpenAI Primary enabled", { exact: true })).toBeChecked();
});

// Collapsing the rail hides every label by design, but a previous version also
// hid the toggle itself and left no way to expand the sidebar again.
test("collapsed sidebar keeps a visible expand control", async ({ page, isMobile }) => {
  // Below 1000px the shell is always a rail, so the collapsed flag changes
  // nothing and the toggle is deliberately hidden there.
  test.skip(isMobile, "the rail is width-forced below 1000px");
  await page.addInitScript(() => {
    window.localStorage.setItem("trajecta.monitor.sidebar.collapsed", "true");
  });
  await page.goto("/overview");

  const shell = page.locator(".app-shell");
  await expect(shell).toHaveClass(/app-shell-collapsed/);

  const expand = page.getByRole("button", { name: "Expand sidebar" });
  await expect(expand).toBeVisible();
  await expand.click();

  await expect(shell).not.toHaveClass(/app-shell-collapsed/);
  const collapse = page.getByRole("button", { name: "Collapse sidebar" });
  await expect(collapse).toBeVisible();

  // The round trip is the regression: collapsing must stay reversible.
  await collapse.click();
  await expect(shell).toHaveClass(/app-shell-collapsed/);
  await expect(page.getByRole("button", { name: "Expand sidebar" })).toBeVisible();
});

test("quick navigation opens from the rail and the keyboard", async ({ page }) => {
  await page.goto("/overview");
  await page.getByRole("button", { name: "Quick navigation" }).click();

  const dialog = page.getByRole("dialog", { name: "Quick navigation" });
  await expect(dialog).toBeVisible();

  const search = page.getByRole("combobox");
  // The palette is built from the same declaration the rail draws, so routing
  // is offered again and opens the standalone page.
  await search.fill("routing");
  const routing = page.getByRole("option", { name: /Routing/ });
  await expect(routing).toBeVisible();
  await routing.click();
  await expect(page).toHaveURL(/\/routing$/);
  await expect(page.getByRole("heading", { name: "Routing", exact: true })).toBeVisible();

  await page.getByRole("button", { name: "Quick navigation" }).click();
  await search.fill("models");
  await expect(page.getByRole("option", { name: /Models/ })).toBeVisible();
  await page.keyboard.press("Enter");

  await expect(page).toHaveURL(/\/models$/);
  await expect(page.getByRole("heading", { name: "Models", exact: true })).toBeVisible();

  // The shortcut is the part that works from any route, so it gets its own
  // open/close round trip rather than relying on the rail button.
  await page.keyboard.press("Control+k");
  await expect(dialog).toBeVisible();
  await page.keyboard.press("Escape");
  await expect(dialog).toBeHidden();
});

// The account surface has been three shapes: a hand-positioned popover clamped
// to the rail, a centred modal, and now a panel anchored to the account button.
// The two properties below are the ones both earlier shapes got wrong - it opens
// upwards from the button, and it is wider than the rail it hangs off.
test("the account panel opens above the rail button and overflows the rail", async ({ page, isMobile }) => {
  test.skip(isMobile, "there is no rail on a phone for the panel to overflow");
  await page.goto("/overview");
  const trigger = page.getByRole("button", { name: "Account" }).first();
  const rail = page.locator(".app-sidebar");

  await trigger.click();
  const panel = page.getByRole("dialog", { name: "Account" });
  await expect(panel).toBeVisible();

  // A panel rather than a modal: no backdrop, and the page behind stays live.
  await expect(page.locator(".nav-modal-backdrop")).toHaveCount(0);
  expect(await page.evaluate(() => getComputedStyle(document.body).overflow)).not.toBe("hidden");

  const triggerBox = await trigger.boundingBox();
  const panelBox = await panel.boundingBox();
  const railBox = await rail.boundingBox();

  // Above the button it was opened from, with the gap `sideOffset` asks for.
  expect(panelBox.y + panelBox.height).toBeLessThanOrEqual(triggerBox.y + 1);
  expect(triggerBox.y - (panelBox.y + panelBox.height)).toBeLessThanOrEqual(16);
  // Flush with the button's left edge, or nudged inwards by the collision
  // padding when the button sits closer to the viewport edge than that padding
  // allows - which is what the 8px rail gutter makes it do. Never pushed the
  // other way, and never centred.
  expect(panelBox.x).toBeGreaterThanOrEqual(triggerBox.x);
  expect(panelBox.x - triggerBox.x).toBeLessThanOrEqual(12);
  // Wider than the rail, hanging over the page. This is the assertion the
  // clamped popover failed and the reason the modal existed in between.
  expect(panelBox.x + panelBox.width).toBeGreaterThan(railBox.x + railBox.width);
  // And still on screen: the flip/shift middleware owns that, not the CSS.
  const viewport = page.viewportSize();
  expect(panelBox.x).toBeGreaterThanOrEqual(0);
  expect(panelBox.x + panelBox.width).toBeLessThanOrEqual(viewport.width + 1);
  expect(panelBox.y).toBeGreaterThanOrEqual(0);

  await page.keyboard.press("Escape");
  await expect(panel).toHaveCount(0);
  await expect(trigger).toBeFocused();
});

// The panel is not a menu. It holds two radio groups, so the arrows belong to
// the group being read rather than moving between the panel's controls, and each
// pick reports itself as one of several rather than as an independent toggle.
test("the theme and language picks are radio groups with a roving tab stop", async ({ page }) => {
  await page.goto("/overview");
  await page.getByRole("button", { name: "Account" }).first().click();

  const panel = page.getByRole("dialog", { name: "Account" });
  const themes = panel.getByRole("radiogroup", { name: "Theme" });
  const languages = panel.getByRole("radiogroup", { name: "Language" });
  await expect(themes.getByRole("radio")).toHaveCount(3);
  await expect(languages.getByRole("radio")).toHaveCount(2);

  // Exactly one checked per group, which is the property a row of aria-pressed
  // buttons does not express.
  await expect(themes.getByRole("radio", { checked: true })).toHaveCount(1);
  await expect(languages.getByRole("radio", { checked: true })).toHaveCount(1);
  // The group is a single tab stop, so tabbing does not walk all five options.
  expect(await themes.getByRole("radio", { checked: true }).getAttribute("tabindex")).toBe("0");
  const unchecked = themes.getByRole("radio", { checked: false }).first();
  expect(await unchecked.getAttribute("tabindex")).toBe("-1");

  // The picks are strips now, so the arrow that moves within them is the
  // horizontal one, and each option is a glyph whose name comes from its label.
  await expect(themes.getByRole("radio", { name: "Light" })).toBeVisible();
  await expect(languages.getByRole("radio", { name: "English" })).toBeVisible();

  // Arrow keys move the selection inside the group without leaving the panel,
  // and picking does not dismiss it: both picks can be set in one visit.
  const before = await themes.getByRole("radio", { checked: true }).getAttribute("aria-label");
  await themes.getByRole("radio", { checked: true }).focus();
  // Held across a frame rather than sent as an instant press: Radix moves focus
  // from a deferred callback and only selects the item it lands on if the arrow
  // is still down when that runs. A real key press always spans that gap.
  await page.keyboard.down("ArrowRight");
  await page.waitForTimeout(100);
  await page.keyboard.up("ArrowRight");
  await expect
    .poll(async () => themes.getByRole("radio", { checked: true }).getAttribute("aria-label"))
    .not.toBe(before);
  await expect(panel).toBeVisible();

  await expect(page.locator("html")).toHaveAttribute("data-theme", /^(light|dark)$/);
});

// Trace rows carry nine metrics; the chips show the icon and the number only and
// keep the label plus the unformatted value in the hover tooltip.
test("trace metric chips hide the label in the tooltip and scale their values", async ({ page }) => {
  await page.goto("/traces");

  await expect(page.locator(".trace-row").first()).toBeVisible();
  // No chip renders its label any more; the label lives in the title attribute.
  await expect(page.locator(".latency-metric-label, .mini-token-label, .token-badge-label")).toHaveCount(0);
  await expect(page.getByTitle(/^total duration · 1,200 ms$/)).toHaveAttribute("title", /^total duration · [\d,]+ ms$/);

  // 125000 ms renders as minutes, 1000 ms stays in seconds.
  await expect(page.getByTitle(/^total duration · 125,000 ms$/)).toHaveText("2m 5s");
  await expect(page.getByTitle(/^time to first token · 1,000 ms$/)).toHaveText("1s");

  // 112055 tok/s compacts to "112k tok/s" while the raw number stays on hover.
  await expect(page.getByTitle(/^prefill speed · 112,055 tok\/s$/)).toHaveText("112k tok/s");

  // Token counts keep their own formatting, with the operand pair on hover.
  await expect(page.getByTitle(/^cache hit rate · 46\.16% \(96,055 \/ 208,110\)$/)).toHaveText("46.2%");
  await expect(page.getByTitle(/^input tokens · 112,055$/)).toHaveText("112.1K");
  await expect(page.getByTitle(/^cached tokens · 96,055$/)).toHaveText("96.1K");
});

// The trace detail toolbar reuses the same chips, plus the cache hit rate that
// used to exist only on the request rows.
test("trace detail toolbar shows token chips and the cache rate", async ({ page }) => {
  await page.goto("/traces/trace-routed");

  const toolbar = page.locator(".detail-toolbar-tokens");
  await expect(toolbar.locator(".token-badge")).toHaveCount(5);
  await expect(toolbar.locator(".token-badge-label")).toHaveCount(0);
  await expect(toolbar.getByTitle(/^input tokens · [\d,]+$/)).toBeVisible();
  await expect(toolbar.getByTitle(/^total tokens · [\d,]+$/)).toBeVisible();
  await expect(toolbar.getByTitle(/^cache hit rate · .*% \([\d,]+ \/ [\d,]+\)$/)).toBeVisible();
});

// Messages live in per-language chunks that are fetched on demand. Before the
// split every Chinese and English string was inlined in the entry chunk, so both
// languages were downloaded by every reader.
function recordLocaleChunks(page) {
  const locales = [];
  page.on("request", (request) => {
    const match = new URL(request.url()).pathname.match(/\/(zh-CN|en)-[A-Za-z0-9_-]+\.js$/);
    if (match) {
      locales.push(match[1]);
    }
  });
  return locales;
}

test("only the active language chunk is fetched", async ({ page }) => {
  const locales = recordLocaleChunks(page);
  await page.goto("/overview");
  await expect(page.getByRole("heading", { name: "Overview" })).toBeVisible();
  expect(locales).toContain("en");
  expect(locales).not.toContain("zh-CN");
});

test("pinning the other language fetches only that chunk", async ({ page }) => {
  await page.addInitScript(() => {
    window.localStorage.setItem("trajecta.monitor.language", "zh-CN");
  });
  const locales = recordLocaleChunks(page);
  await page.goto("/overview");
  await expect(page.getByRole("heading", { name: "概览" })).toBeVisible();
  expect(locales).toContain("zh-CN");
  expect(locales).not.toContain("en");
});

// Switching at runtime loads the other chunk and re-renders without a reload.
// Desktop only: the mobile project's emulated viewport scales pointer
// coordinates against a 412px document inside an 826px layout viewport, so
// Playwright's click lands on the dialog container instead of the button.
// elementFromPoint at the button's own centre does resolve to the button, so
// this is an emulation artifact rather than a hit-testing bug.
test("switching language at runtime loads the other chunk", async ({ page, isMobile }) => {
  test.skip(isMobile, "mobile emulation scales click coordinates off the button");
  const locales = recordLocaleChunks(page);
  await page.goto("/overview");
  await expect(page.getByRole("heading", { name: "Overview" })).toBeVisible();

  await page.getByRole("button", { name: "Account" }).first().click();
  await page.getByRole("dialog", { name: "Account" }).getByRole("radio", { name: "中文" }).click();
  await page.keyboard.press("Escape");

  await expect(page.getByRole("heading", { name: "概览" })).toBeVisible();
  expect(locales).toContain("zh-CN");
});

// The traffic page is the one windowed view that starts on 全部: it answers
// "where is that request I recorded", so the range has to reach both tabs'
// requests, and switching it has to re-ask the server rather than filter a page
// the browser already holds.
test("the traffic range reaches both tabs' requests", async ({ page }) => {
  const asked = [];
  page.on("request", (request) => {
    const url = new URL(request.url());
    if (url.pathname === "/api/traces" || url.pathname === "/api/sessions") {
      asked.push(`${url.pathname}?${url.searchParams.get("window")}`);
    }
  });

  await page.goto("/traces");
  await expect(page.getByRole("heading", { name: "Traffic" })).toBeVisible();
  await expect.poll(() => asked.some((entry) => entry === "/api/traces?today")).toBe(true);

  await page.getByRole("radiogroup").getByRole("radio", { name: "Last 7 days", exact: true }).click();
  // `page` is dropped with the range: page 3 of 全部 is not page 3 of 近 7 天.
  await expect.poll(() => asked.some((entry) => entry === "/api/traces?7d")).toBe(true);
  await expect(page).toHaveURL(/window=7d/);

  await page.getByRole("tab", { name: /Sessions|会话/ }).click();
  await expect.poll(() => asked.some((entry) => entry === "/api/sessions?7d")).toBe(true);
});

// The filter bar still applies through the URL, and the new chip row makes the
// applied filters visible and removable without opening the form. Dropping one
// chip keeps the others and the time window; clearing them all keeps the range.
test("traffic filters surface as removable chips and keep the window", async ({ page }) => {
  await page.goto("/traces?q=gpt-5&provider=openai&window=7d");
  const bar = page.locator('[data-slot="requests-filters"]');
  const chips = bar.locator(".filter-chip");
  await expect(chips).toHaveCount(2);
  await expect(chips.nth(0)).toContainText("Search: gpt-5");
  // The provider dimension keeps the `provider` parameter; its label is
  // "Provider" now that channels have their own filter.
  await expect(chips.nth(1)).toContainText("Provider: openai");

  await chips.nth(1).click();
  await expect(page).not.toHaveURL(/provider=/);
  await expect(page).toHaveURL(/q=gpt-5/);
  await expect(page).toHaveURL(/window=7d/);
  await expect(chips).toHaveCount(1);

  await bar.getByRole("button", { name: "Clear filters" }).click();
  await expect(bar).toHaveCount(0);
  await expect(page).toHaveURL(/window=7d/);
  await expect(page).not.toHaveURL(/q=/);
});

// The filter selects are API-driven: their options are the distinct values the
// server saw in the selected window, not a static list. Switching the range
// re-reads that payload and the options change with it.
test("traffic filter options follow the selected window", async ({ page }) => {
  const optionReads = [];
  await page.route("**/api/traces/filter-options*", (route) => {
    const windowValue = new URL(route.request().url()).searchParams.get("window");
    optionReads.push(windowValue);
    const payload = traceFilterOptionsPayload(windowValue);
    if (windowValue === "7d") {
      return route.fulfill({
        json: {
          ...payload,
          channels: [{ value: "azure-fallback", label: "Azure Fallback", count: 4 }],
          models: [{ value: "claude-sonnet-4-5", label: "claude-sonnet-4-5", count: 4 }],
        },
      });
    }
    return route.fulfill({ json: payload });
  });

  await page.goto("/traces");
  await expect.poll(() => optionReads).toContain("today");
  await page.getByRole("button", { name: "Channel" }).click();
  const content = page.locator('[data-slot="multi-select-content"]');
  await expect(content).toBeVisible();
  await expect(content.getByRole("checkbox", { name: "OpenAI Primary" })).toBeVisible();
  await expect(content.getByRole("checkbox", { name: "Azure Fallback" })).toBeVisible();
  await page.keyboard.press("Escape");
  await expect(content).toHaveCount(0);

  await page.getByRole("radiogroup").getByRole("radio", { name: "Last 7 days", exact: true }).click();
  await expect.poll(() => optionReads).toContain("7d");
  await page.getByRole("button", { name: "Channel" }).click();
  await expect(content.getByRole("checkbox", { name: "Azure Fallback" })).toBeVisible();
  await expect(content.getByRole("checkbox", { name: "OpenAI Primary" })).toHaveCount(0);
  await page.keyboard.press("Escape");
});

// Multi-select writes repeated parameters (`?channel=a&channel=b`, OR on the
// server), resets the page, and every selected value gets its own removable
// chip whose text is the API option's label, not the raw channel id.
test("multi-value filters use repeated parameters and removable chips", async ({ page }) => {
  const listParams = [];
  page.on("request", (request) => {
    const url = new URL(request.url());
    if (request.method() === "GET" && url.pathname === "/api/traces") {
      listParams.push(url.searchParams);
    }
  });

  await page.goto("/traces?page=4");
  await page.getByRole("button", { name: "Channel" }).click();
  const content = page.locator('[data-slot="multi-select-content"]');
  await content.getByRole("checkbox", { name: "OpenAI Primary" }).click();
  await content.getByRole("checkbox", { name: "Azure Fallback" }).click();
  // Picking several values keeps the popover open.
  await expect(content).toBeVisible();
  await page.keyboard.press("Escape");

  await expect(page).toHaveURL(/channel=openai-primary/);
  await expect(page).toHaveURL(/channel=azure-fallback/);
  await expect(page).not.toHaveURL(/page=4/);
  await expect
    .poll(() =>
      listParams.some(
        (params) =>
          params.getAll("channel").join(",") === "openai-primary,azure-fallback" && params.get("page") === "1",
      ),
    )
    .toBe(true);
  await expect(page.getByRole("button", { name: "Channel 2 selected" })).toBeVisible();

  const chips = page.locator('[data-slot="requests-filters"] .filter-chip');
  await expect(chips).toHaveCount(2);
  await expect(chips.nth(0)).toContainText("Channel: OpenAI Primary");
  await expect(chips.nth(1)).toContainText("Channel: Azure Fallback");

  await chips.nth(0).click();
  await expect(page).not.toHaveURL(/channel=openai-primary/);
  await expect(page).toHaveURL(/channel=azure-fallback/);
  await expect(chips).toHaveCount(1);
  await expect.poll(() => listParams.some((params) => params.getAll("channel").join(",") === "azure-fallback")).toBe(true);
});

// Two toggles in the same task must build on each other instead of both
// starting from the pre-click selection. The URL update is asynchronous, so
// computing the second toggle from the stale prop would drop the first value.
test("two rapid toggles in one multi-select keep both values", async ({ page }) => {
  await page.goto("/traces");
  await page.getByRole("button", { name: "Channel" }).click();
  const content = page.locator('[data-slot="multi-select-content"]');
  await expect(content.getByRole("checkbox", { name: "OpenAI Primary" })).toBeVisible();
  await content.evaluate((root) => {
    const boxes = [...root.querySelectorAll('[role="checkbox"]')];
    for (const label of ["OpenAI Primary", "Azure Fallback"]) {
      const box = boxes.find((el) => el.getAttribute("aria-label") === label);
      box?.click();
    }
  });
  await expect(page).toHaveURL(/channel=openai-primary/);
  await expect(page).toHaveURL(/channel=azure-fallback/);
  await expect(page.getByRole("button", { name: "Channel 2 selected" })).toBeVisible();
});

// Harness and parse status are multi-selects too; their option labels come
// from the payload (harness) and the locale table (observation status).
test("harness and parse status filters are multi-selects", async ({ page }) => {
  const listParams = [];
  page.on("request", (request) => {
    const url = new URL(request.url());
    if (request.method() === "GET" && url.pathname === "/api/traces") {
      listParams.push(url.searchParams);
    }
  });

  await page.goto("/traces");
  await page.getByRole("button", { name: "Harness" }).click();
  const content = page.locator('[data-slot="multi-select-content"]');
  await content.getByRole("checkbox", { name: "Codex CLI" }).click();
  await content.getByRole("checkbox", { name: "Claude Code" }).click();
  await page.keyboard.press("Escape");

  await page.getByRole("button", { name: "Observation status" }).click();
  await content.getByRole("checkbox", { name: "parse failed" }).click();
  await page.keyboard.press("Escape");

  await expect(page).toHaveURL(/harness=codex-cli/);
  await expect(page).toHaveURL(/harness=claude-code/);
  await expect(page).toHaveURL(/observation=failed/);
  await expect
    .poll(() =>
      listParams.some(
        (params) =>
          params.getAll("harness").join(",") === "codex-cli,claude-code" &&
          params.getAll("observation").join(",") === "failed",
      ),
    )
    .toBe(true);
  const chips = page.locator('[data-slot="requests-filters"] .filter-chip');
  await expect(chips.nth(0)).toContainText("Harness: Codex CLI");
  await expect(chips.nth(1)).toContainText("Harness: Claude Code");
  await expect(chips.nth(2)).toContainText("Observation status: parse failed");
});

// A failed filter-options read is local to the selects: the list still loads
// and each dropdown says why it is empty.
test("a failing filter-options read does not block the traffic list", async ({ page }) => {
  await page.route("**/api/traces/filter-options*", (route) =>
    route.fulfill({ status: 500, json: { error: "filters unavailable" } }),
  );
  await page.goto("/traces");
  await expect(page.locator(".trace-row").first()).toBeVisible();
  await page.getByRole("button", { name: "Channel" }).click();
  const content = page.locator('[data-slot="multi-select-content"]');
  await expect(content.getByRole("alert")).toContainText("Unable to load options");
  await expect(content.getByRole("alert")).toContainText("filters unavailable");
});

// The sessions tab shares the same filters: same multi-selects, repeated
// parameters on `/api/sessions`, and the project chip still separate.
test("the sessions tab uses the same multi-select filters", async ({ page }) => {
  const sessionParams = [];
  page.on("request", (request) => {
    const url = new URL(request.url());
    if (request.method() === "GET" && url.pathname === "/api/sessions") {
      sessionParams.push(url.searchParams);
    }
  });
  await page.goto("/traces?tab=sessions&project=%2Fwork%2Fdemo");
  await expect(page.getByRole("heading", { name: "Recent sessions" })).toBeVisible();
  await expect(page.locator(".filter-chip-row")).toContainText("/work/demo");

  await page.getByRole("button", { name: "Model" }).click();
  const content = page.locator('[data-slot="multi-select-content"]');
  await content.getByRole("checkbox", { name: "gpt-5" }).click();
  await page.keyboard.press("Escape");

  await expect(page).toHaveURL(/tab=sessions/);
  await expect(page).toHaveURL(/model=gpt-5/);
  await expect(page).toHaveURL(/project=%2Fwork%2Fdemo/);
  await expect
    .poll(() =>
      sessionParams.some(
        (params) =>
          params.get("model") === "gpt-5" && params.get("project") === "/work/demo" && params.get("window") === "today",
      ),
    )
    .toBe(true);
  const chips = page.locator('[data-slot="requests-filters"] .filter-chip');
  await expect(chips).toHaveCount(1);
  await expect(chips.first()).toContainText("Model: gpt-5");
});

// The pager is a navigation landmark, not a bordered fieldset, and its
// previous/next/first/last buttons drive the URL page parameter.
test("the traffic pager is a nav without a fieldset and pages through results", async ({ page }) => {
  const base = traceListPayload();
  const pages = [];
  await page.route(/\/api\/traces(\?|$)/, (route) => {
    const pageNumber = Number(new URL(route.request().url()).searchParams.get("page") || "1");
    pages.push(pageNumber);
    return route.fulfill({ json: { ...base, page: pageNumber, total: 120, total_pages: 3 } });
  });
  await page.goto("/traces");
  const pager = page.locator('[data-slot="data-pagination"]');
  await expect(pager).toBeVisible();
  await expect(pager).toHaveJSProperty("tagName", "NAV");
  await expect(pager.locator("fieldset")).toHaveCount(0);
  await expect(pager).toHaveCSS("border-top-width", "0px");
  await expect(pager.getByRole("button", { name: "Previous" })).toBeDisabled();
  await expect(pager.getByRole("button", { name: "Next" })).toBeEnabled();

  await pager.getByRole("button", { name: "Next" }).click();
  await expect.poll(() => pages).toContain(2);
  await expect(page).toHaveURL(/page=2/);
  await expect(pager.getByLabel("Page number")).toHaveValue("2");

  await pager.getByRole("button", { name: "Last page" }).click();
  await expect.poll(() => pages).toContain(3);
  await expect(page).toHaveURL(/page=3/);
  await expect(pager.getByLabel("Page number")).toHaveValue("3");
  await expect(pager.getByRole("button", { name: "Next" })).toBeDisabled();

  await pager.getByRole("button", { name: "First page" }).click();
  await expect.poll(() => pages).toContain(1);
  await expect(page).toHaveURL(/page=1/);
  await expect(pager.getByLabel("Page number")).toHaveValue("1");
});

// The trigger has a 180px floor, so a short label alone left the chevron
// floating right after the label with a large empty gap to the right. The
// content wrapper must fill the remaining width and hold the icon at the
// right padding edge, like the other select primitives.
test("filter select triggers pin the chevron to the right padding edge", async ({ page }) => {
  await page.goto("/traces");
  const trigger = page.locator('[data-slot="multi-select-trigger"]').first();
  await expect(trigger).toBeVisible();
  await expect(trigger).toContainText("Channel");
  const layout = await trigger.evaluate((element) => {
    const box = element.getBoundingClientRect();
    const content = element.querySelector("span");
    const label = content?.querySelector("span");
    const icon = element.querySelector("svg")?.getBoundingClientRect();
    const contentBox = content?.getBoundingClientRect();
    const labelBox = label?.getBoundingClientRect();
    return {
      width: box.width,
      rightPadding: box.right - icon.right,
      contentRight: contentBox ? contentBox.right : 0,
      iconLeft: icon.left,
      labelToChevron: icon.left - labelBox.right,
    };
  });
  expect(layout.width).toBeGreaterThanOrEqual(180);
  // border 1 + px-3 12 = 13px to the button's right edge.
  expect(layout.rightPadding).toBeGreaterThanOrEqual(10);
  expect(layout.rightPadding).toBeLessThanOrEqual(16);
  // The label stays on the left while the chevron moves to the far edge.
  expect(layout.labelToChevron).toBeGreaterThan(60);
  expect(layout.contentRight).toBeLessThanOrEqual(layout.iconLeft + 1);
});

// A long deep-linked value must not push the chevron out of the trigger or
// overflow the control; the label/summary truncate inside the 180px floor.
test("filter select triggers truncate long selected values before the chevron", async ({ page }) => {
  const longValue = "channel-with-a-very-long-identifier-0123456789abcdef";
  await page.goto(`/traces?window=all&channel=${longValue}`);
  const trigger = page.locator('[data-slot="multi-select-trigger"]').first();
  await expect(trigger).toContainText("Channel");
  const layout = await trigger.evaluate((element) => {
    const box = element.getBoundingClientRect();
    const icon = element.querySelector("svg")?.getBoundingClientRect();
    return {
      width: box.width,
      rightPadding: box.right - icon.right,
      scrollWidth: element.scrollWidth,
      clientWidth: element.clientWidth,
    };
  });
  expect(layout.width).toBeGreaterThanOrEqual(180);
  expect(layout.width).toBeLessThanOrEqual(261);
  expect(layout.rightPadding).toBeGreaterThanOrEqual(10);
  expect(layout.rightPadding).toBeLessThanOrEqual(16);
  expect(layout.scrollWidth).toBeLessThanOrEqual(layout.clientWidth + 1);
});

// The list is paged at 50 rows, but a page can carry more (an export or a
// future keyset view). Above the threshold the table windows the rows so the
// DOM stays bounded while the same row component renders them; scrolling
// reaches the last row of the page.
test("a page above the virtual threshold renders only a window of request rows", async ({ page }) => {
  const base = traceListPayload();
  const items = Array.from({ length: 220 }, (_, index) => ({
    ...base.items[0],
    id: `trace-${index}`,
    recorded_at: new Date(Date.now() - index * 1000).toISOString(),
  }));
  await page.route(/\/api\/traces(\?|$)/, (route) =>
    route.fulfill({ json: { ...base, items, total: 220, total_pages: 5 } }),
  );

  await page.goto("/traces");
  const table = page.locator('[data-slot="requests-table"]');
  await expect(table.locator(".trace-row").first()).toBeVisible();
  await expect(table.locator('.trace-row[data-index="0"]')).toBeVisible();
  await expect.poll(async () => table.locator(".trace-row").count()).toBeLessThan(220);
  expect(await table.locator(".trace-row").count()).toBeGreaterThan(0);

  const scroller = page.locator(".request-list-scroll");
  await expect(scroller).toBeVisible();
  await scroller.evaluate((element) => {
    element.scrollTop = element.scrollHeight;
  });
  await expect(table.locator('.trace-row[data-index="219"]')).toBeVisible();
});

// The table is one grid whose single track must be bounded by the container,
// not by the widest unbreakable text in a row. A long secret-shaped preview or
// a long session id used to expand that auto track to 527px inside a 308px
// phone card and clip the route and action links behind overflow-hidden.
test("a long unbroken preview or session id does not clip the table on a phone", async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 });
  const base = traceListPayload();
  const row = {
    ...base.items[0],
    request_preview: `sk-proj-${"A".repeat(120)}`,
    session_id: `session-${"x".repeat(72)}`,
  };
  await page.route(/\/api\/traces(\?|$)/, (route) =>
    route.fulfill({ json: { ...base, items: [row], total: 1, total_pages: 1 } }),
  );
  await page.goto("/traces");
  const table = page.locator('[data-slot="requests-table"]');
  await expect(table.locator(".trace-row").first()).toBeVisible();
  const requestFit = await table.evaluate((root) => {
    const row = root.querySelector("article.trace-row");
    const links = [...root.querySelectorAll(".trace-row-actions a")];
    const box = root.getBoundingClientRect();
    return {
      clientW: root.clientWidth,
      scrollW: root.scrollWidth,
      rowW: row.getBoundingClientRect().width,
      linksInside: links.every((link) => {
        const rect = link.getBoundingClientRect();
        return rect.width > 0 && rect.right <= box.right + 1;
      }),
    };
  });
  expect(requestFit.scrollW, JSON.stringify(requestFit)).toBeLessThanOrEqual(requestFit.clientW + 1);
  expect(requestFit.rowW, JSON.stringify(requestFit)).toBeLessThanOrEqual(requestFit.clientW + 1);
  expect(requestFit.linksInside, JSON.stringify(requestFit)).toBe(true);

  const sessions = sessionListPayload();
  await page.route(/\/api\/sessions(\?|$)/, (route) =>
    route.fulfill({
      json: { ...sessions, items: [{ ...sessions.items[0], session_id: `session-${"y".repeat(84)}` }], total: 1 },
    }),
  );
  await page.goto("/traces?tab=sessions");
  const sessionsTable = page.locator('[data-slot="sessions-table"]');
  await expect(sessionsTable.locator(".session-row").first()).toBeVisible();
  const sessionFit = await sessionsTable.evaluate((root) => {
    const row = root.querySelector("article.session-row");
    const links = [...root.querySelectorAll("a")];
    const box = root.getBoundingClientRect();
    return {
      clientW: root.clientWidth,
      scrollW: root.scrollWidth,
      rowW: row.getBoundingClientRect().width,
      linksInside: links.every((link) => link.getBoundingClientRect().right <= box.right + 1),
    };
  });
  expect(sessionFit.scrollW, JSON.stringify(sessionFit)).toBeLessThanOrEqual(sessionFit.clientW + 1);
  expect(sessionFit.rowW, JSON.stringify(sessionFit)).toBeLessThanOrEqual(sessionFit.clientW + 1);
  expect(sessionFit.linksInside, JSON.stringify(sessionFit)).toBe(true);
});

// The console has no refresh timers: the unread badge and every list are
// refetched because the server said their topic changed. This drives the socket
// the way the server does and counts the requests that follow, because "the page
// updated" is not enough - a poll would also update it eventually.
test("a realtime topic message refetches the reads that belong to it", async ({ page }) => {
  const sockets = [];
  await page.routeWebSocket(/\/api\/events\/ws/, (ws) => {
    sockets.push(ws);
    // Playwright's mock socket is connected to the page, not to a server, so the
    // subscribe messages the page sends arrive here; nothing has to answer them.
    ws.onMessage(() => {});
  });

  const tracesRequests = [];
  let listTraces = 0;
  let optionReads = 0;
  page.on("request", (request) => {
    const path = new URL(request.url()).pathname;
    if (path === "/api/traces") {
      listTraces += 1;
      tracesRequests.push(listTraces);
    }
    if (path === "/api/traces/filter-options") {
      optionReads += 1;
    }
  });

  await page.goto("/traces");
  await expect(page.getByRole("heading", { name: "Traffic" })).toBeVisible();
  await expect.poll(() => listTraces).toBeGreaterThan(0);
  await expect.poll(() => optionReads).toBeGreaterThan(0);
  const afterLoad = listTraces;
  const optionsAfterLoad = optionReads;

  // A topic the page does not read must not wake it up.
  for (const socket of sockets) {
    socket.send(JSON.stringify({ topic: "system" }));
  }
  await page.waitForTimeout(400);
  expect(listTraces, "an unrelated topic refetched the trace list").toBe(afterLoad);
  expect(optionReads, "an unrelated topic refetched the filter options").toBe(optionsAfterLoad);

  // The topic it does read must: both the list and the filter-options read
  // (a sub-resource of the trace collection, not a snapshot) refresh.
  for (const socket of sockets) {
    socket.send(JSON.stringify({ topic: "traffic" }));
  }
  await expect.poll(() => listTraces, { timeout: 5_000 }).toBeGreaterThan(afterLoad);
  await expect.poll(() => optionReads, { timeout: 5_000 }).toBeGreaterThan(optionsAfterLoad);
});

// The rail and the Overview page show the same unread count. The page used to
// ask for it with its own analytics window, so one screen fired two summary
// requests and the two badges could disagree.
test("the overview and the rail share one global event-summary request", async ({ page }) => {
  const summaries = [];
  page.on("request", (request) => {
    const url = new URL(request.url());
    if (url.pathname === "/api/events/summary") {
      summaries.push(url.searchParams.get("window"));
    }
  });

  await page.goto("/overview");
  await expect(page.getByRole("heading", { name: "Overview" })).toBeVisible();
  await expect.poll(() => summaries.length).toBeGreaterThan(0);
  // No timer and no push runs here, so a second entry would be a second mount
  // with a different URL, which is exactly the duplication this pins.
  await page.waitForTimeout(300);
  expect(summaries).toEqual(["all"]);
});

// The onboarding checklist is its own read on the Overview and its collapse
// preference is per signed-in user. Local no-auth fixtures name that user
// "local", so the key is pinned here as well as in the real-server suite.
test("the overview onboarding checklist links each step and remembers its collapse", async ({ page }) => {
  await page.goto("/overview");
  await expect(page.getByRole("heading", { name: "Get started" })).toBeVisible();
  const panel = page.locator(".onboarding-checklist");
  await expect(panel).toBeVisible();
  await expect(panel.locator("[data-onboarding-step]")).toHaveCount(3);
  await expect(panel.getByText("2 of 3 done")).toBeVisible();
  await expect(panel.locator('[data-onboarding-step="channel"]')).toHaveAttribute("data-done", "true");
  await expect(panel.locator('[data-onboarding-step="token"]')).toHaveAttribute("data-done", "false");
  await expect(panel.locator('[data-onboarding-step="trace"]')).toHaveAttribute("data-done", "true");
  await expect(panel.getByRole("link", { name: "Go to channels" })).toHaveAttribute("href", "/channels");
  await expect(panel.getByRole("link", { name: "Manage tokens" })).toHaveAttribute("href", "/connect?tab=tokens");
  await expect(panel.getByRole("link", { name: "View first trace" })).toHaveAttribute("href", "/traces/trace-routed");

  const toggle = panel.getByRole("button", { name: "Collapse" });
  await expect(toggle).toHaveAttribute("aria-expanded", "true");
  await toggle.click();
  await expect(panel.getByRole("button", { name: "Expand" })).toHaveAttribute("aria-expanded", "false");
  await expect(page.locator("#overview-onboarding-steps")).toBeHidden();
  expect(await page.evaluate(() => window.localStorage.getItem("trajecta.monitor.onboarding.collapsed.local"))).toBe("true");

  await page.reload();
  await expect(panel).toBeVisible();
  await expect(panel.getByRole("button", { name: "Expand" })).toHaveAttribute("aria-expanded", "false");
  await expect(page.locator("#overview-onboarding-steps")).toBeHidden();
  await panel.getByRole("button", { name: "Expand" }).click();
  await expect(panel.getByRole("button", { name: "Collapse" })).toHaveAttribute("aria-expanded", "true");
  await expect(page.locator("#overview-onboarding-steps")).toBeVisible();
  expect(await page.evaluate(() => window.localStorage.getItem("trajecta.monitor.onboarding.collapsed.local"))).toBe("false");
});

test("a completed onboarding checklist hides itself and the one-way marker keeps it hidden", async ({ page }) => {
  let payload = onboardingCompletedPayload();
  await page.route("**/api/onboarding", (route) => route.fulfill({ json: payload }));

  await page.goto("/overview");
  await expect(page.getByRole("heading", { name: "Overview" })).toBeVisible();
  await expect(page.locator(".onboarding-checklist")).toHaveCount(0);
  await expect(page.locator("#overview-onboarding-steps")).toHaveCount(0);
  expect(await page.evaluate(() => window.localStorage.getItem("trajecta.monitor.onboarding.completed.local"))).toBe("true");

  // Even if the live facts later regress, the completed marker keeps the
  // checklist out of the Overview.
  payload = onboardingPayload();
  await page.reload();
  await expect(page.getByRole("heading", { name: "Overview" })).toBeVisible();
  await expect(page.locator(".onboarding-checklist")).toHaveCount(0);
  await expect(page.locator("#overview-onboarding-steps")).toHaveCount(0);
});

// The overview strip is four summary cells: requests/success, total request
// time/TTFT/p95, RPM and TPM. Failure counts live in the review queue and the
// peak values are annotated on the trend curves instead of crowding the strip.
test("the overview KPI strip keeps only summary readings", async ({ page }) => {
  const failure = {
    id: "trace-failure",
    recorded_at: "2026-12-20T10:00:00Z",
    model: "gpt-5",
    provider: "openai",
    operation: "chat.completions",
    endpoint: "/v1/chat/completions",
    method: "POST",
    url: "https://example.test/v1/chat/completions",
    status_code: 500,
    duration_ms: 1200,
    ttft_ms: 120,
    total_tokens: 120,
    prompt_tokens: 100,
    completion_tokens: 20,
    cached_tokens: 0,
    is_stream: false,
    observation: { status: "parsed" },
  };
  await page.route(/\/api\/overview\?/, (route) =>
    route.fulfill({
      json: {
        window: "today",
        refreshed_at: "2026-12-20T10:00:00Z",
        summary: {
          request_count: 9876,
          success_request: 9500,
          failed_request: 376,
          success_rate: 96.2,
          total_tokens: 824018077,
          avg_ttft_ms: 500,
          avg_duration_ms: 15000,
          p95_ttft_ms: 2000,
          p95_duration_ms: 30000,
          stream_count: 7,
          session_count: 42,
          current_rpm: 3,
          current_tpm: 2500,
          avg_rpm: 2.5,
          avg_tpm: 100,
          peak_rpm: 9,
          peak_tpm: 9000,
        },
        timeline: [
          {
            time: "2026-12-20T09:00:00Z",
            request_count: 100,
            failed_request: 4,
            total_tokens: 1000,
            avg_ttft_ms: 100,
            avg_duration_ms: 1000,
            rpm: 2.5,
            tpm: 100,
          },
          {
            time: "2026-12-20T10:00:00Z",
            request_count: 900,
            failed_request: 20,
            total_tokens: 9000,
            avg_ttft_ms: 400,
            avg_duration_ms: 12000,
            rpm: 15,
            tpm: 150,
          },
        ],
        breakdown: {
          models: [],
          providers: [],
          endpoints: [],
          upstreams: [],
          routing_failure_reasons: [],
          finding_categories: [],
        },
        attention: {
          recent_failures: [failure, { ...failure, id: "trace-failure-2" }],
          high_risk_findings: [],
          routing_failures: [],
          slow_traces: [],
        },
      },
    }),
  );

  await page.goto("/overview");

  const strip = page.locator('[data-slot="stat-strip"]').first();
  await expect(strip.locator('[data-slot="stat"]')).toHaveCount(4);
  await expect(strip).toContainText("Requests");
  await expect(strip).toContainText("9.9K");
  await expect(strip).toContainText("96.2% · 9.5K successful");
  await expect(strip).toContainText("42 active sessions");
  await expect(strip).not.toContainText("Failed");
  await expect(strip).not.toContainText("recent failures");
  await expect(strip).toContainText("Avg total request time");
  await expect(strip).toContainText("15s");
  await expect(strip).toContainText("Avg TTFT 0.5s");
  await expect(strip).toContainText("p95 total 30s");
  await expect(strip).not.toContainText("p95 2s");
  await expect(strip).toContainText("RPM (r/m)");
  await expect(strip).toContainText("window avg 2.5");
  await expect(strip).toContainText("TPM (t/m)");
  await expect(strip).toContainText("Tokens 824M");
  await expect(strip).toContainText("window avg 100");
  await expect(strip).not.toContainText("peak 9");
  await expect(strip).not.toContainText("peak 9K");
  const statValue = (label) => strip.locator('[data-slot="stat"]').filter({ hasText: label }).locator("strong");
  await expect(statValue("RPM (r/m)")).toHaveText("3");
  await expect(statValue("TPM (t/m)")).toHaveText("2.5K");

  // Peak markers live on the larger trend charts.
  const activity = page.locator("section").filter({ has: page.getByRole("heading", { name: "Workspace activity" }) });
  await expect(activity.getByText("Peak 900", { exact: true })).toBeVisible();
  await expect(activity.getByText("Peak 20", { exact: true })).toBeVisible();
  await expect(activity.getByText("Requests: Peak 900; Failed: Peak 20", { exact: true })).toHaveCount(1);
  await activity.getByRole("radio", { name: "Tokens", exact: true }).click();
  await expect(activity.getByText("Peak 9K", { exact: true })).toBeVisible();
  await activity.getByRole("radio", { name: "Rate", exact: true }).click();
  await expect(activity.locator(".usage-chart-panel")).toHaveCount(2);
  await expect(activity.getByText("Peak 15", { exact: true })).toBeVisible();
  await expect(activity.getByText("Peak 150", { exact: true })).toBeVisible();
  await expect(activity.getByText("Busiest minute: 9", { exact: true })).toBeVisible();
  await expect(activity.getByText("Busiest minute: 9K", { exact: true })).toBeVisible();
  await expect(activity.getByText("RPM (r/m): Peak 15", { exact: true })).toHaveCount(1);
  await expect(activity.getByText("TPM (t/m): Peak 150", { exact: true })).toHaveCount(1);
  const latency = page.locator("section").filter({ has: page.getByRole("heading", { name: "TTFT and latency" }) });
  await expect(latency.getByText("Peak 0.4s", { exact: true })).toBeVisible();
  await expect(latency.getByText("Peak 12s", { exact: true })).toBeVisible();

  // The three trend views are switchable, every chart stays visible, and all
  // six breakdown dimensions remain selectable.
  await expect(activity.getByRole("radio")).toHaveCount(3);
  await expect(page.getByRole("heading", { name: "TTFT and latency" })).toBeVisible();
  await expect(page.getByRole("heading", { name: "Needs review" })).toBeVisible();
  const breakdown = page.locator("section").filter({ has: page.getByRole("heading", { name: "Top breakdowns" }) });
  await expect(breakdown.getByRole("radio")).toHaveCount(6);
  const overflow = await page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth);
  expect(overflow, `the overview overflows at ${page.viewportSize().width}px`).toBeLessThanOrEqual(1);
});

// The overview review rail is a short list of destinations, not a second copy
// of the traffic table: request rows show time plus session/trace id and the
// finding row shows time plus severity and trace id.
test("the overview review queue links compactly to traces", async ({ page }) => {
  const failure = {
    id: "trace-failure",
    session_id: "session-failure",
    recorded_at: "2026-12-20T10:00:00Z",
    model: "gpt-5",
    provider: "openai",
    operation: "chat.completions",
    endpoint: "/v1/chat/completions",
    method: "POST",
    url: "https://example.test/v1/chat/completions",
    status_code: 500,
    duration_ms: 1200,
    ttft_ms: 120,
    total_tokens: 120,
    prompt_tokens: 100,
    completion_tokens: 20,
    cached_tokens: 0,
    is_stream: false,
    observation: { status: "parsed" },
  };
  const slow = {
    ...failure,
    id: "trace-slow",
    session_id: "session-slow",
    recorded_at: "2026-12-20T09:00:00Z",
    model: "gpt-4o",
    status_code: 200,
    duration_ms: 90000,
  };
  await page.route(/\/api\/overview\?/, (route) =>
    route.fulfill({
      json: {
        window: "today",
        refreshed_at: "2026-12-20T10:00:00Z",
        summary: {
          request_count: 3,
          success_request: 2,
          failed_request: 1,
          success_rate: 66.7,
          total_tokens: 208350,
          avg_ttft_ms: 120,
          avg_duration_ms: 1200,
          p95_ttft_ms: 400,
          p95_duration_ms: 4000,
          stream_count: 1,
          session_count: 2,
          current_rpm: 0,
          current_tpm: 0,
          avg_rpm: 0.5,
          avg_tpm: 950,
          peak_rpm: 2,
          peak_tpm: 4000,
        },
        timeline: [],
        breakdown: {
          models: [],
          providers: [],
          endpoints: [],
          upstreams: [],
          routing_failure_reasons: [],
          finding_categories: [],
        },
        attention: {
          recent_failures: [failure],
          slow_traces: [slow],
          high_risk_findings: [
            {
              id: "finding-1",
              trace_id: "trace-finding",
              category: "credential",
              severity: "critical",
              confidence: 0.9,
              title: "Credential-shaped value in the request",
              evidence_path: "request.body.messages[0].content",
              node_id: "node-1",
              detector: "secretmask",
              detector_version: "1",
              created_at: "2026-12-20T10:01:00Z",
            },
          ],
          routing_failures: [
            {
              trace_id: "trace-routing",
              model: "gpt-5",
              endpoint: "/v1/responses",
              recorded_at: "2026-12-20T10:02:00Z",
              reason: "no_healthy_upstream",
              status_code: 503,
            },
          ],
        },
      },
    }),
  );

  await page.goto("/overview");

  const review = page.locator("section").filter({ has: page.getByRole("heading", { name: "Needs review" }) });
  await expect(review).toBeVisible();
  await expect(review.locator(".overview-queue-row")).toHaveCount(4);
  await expect(review.locator(".trace-row")).toHaveCount(0);
  await expect(review).not.toContainText("gpt-5");
  await expect(review).not.toContainText("gpt-4o");

  const failureRow = review.locator(".overview-queue-row").filter({ hasText: "trace-failure" });
  await expect(failureRow).toContainText("session-failure");
  await expect(failureRow).toHaveAttribute("href", /\/traces\/trace-failure\?.*focus=failure/);

  const slowRow = review.locator(".overview-queue-row").filter({ hasText: "trace-slow" });
  await expect(slowRow).toContainText("session-slow");
  await expect(slowRow).toHaveAttribute("href", "/traces/trace-slow?view=overview");

  const findingLink = review.locator(".overview-queue-row").filter({ hasText: "Critical" });
  await expect(findingLink).toContainText("trace-finding");
  await expect(findingLink).toHaveAttribute("href", /\/traces\/trace-finding\?.*node=/);

  const routingRow = review.locator(".overview-queue-row").filter({ hasText: "trace-routing" });
  await expect(routingRow).toHaveAttribute("href", /\/traces\/trace-routing\?.*focus=failure/);

  // The rest of the page still renders after the review rail.
  await expect(page.getByRole("heading", { name: "Top breakdowns" })).toBeVisible();
  await expect(page.getByRole("heading", { name: "TTFT and latency" })).toBeVisible();
});

// The API usage quality panel (#121) is the Overview's endpoint/model/provider
// quality read. It starts on endpoints sorted by requests, shows the summary
// strip, the four labelled hotspot lists, the per-group rows and a switchable
// trend chart, all from one /api/usage/endpoints read.
test("the overview endpoint quality panel shows summary, hotspots, rows and trend", async ({ page }) => {
  await page.goto("/overview");
  const panel = page.locator(".usage-quality-panel");
  await expect(panel).toBeVisible();
  await expect(panel.getByRole("heading", { name: "Endpoint quality", exact: true })).toBeVisible();

  const dimensions = panel.getByRole("radiogroup", { name: "Dimension" });
  await expect(dimensions.getByRole("radio", { name: "Endpoint", exact: true })).toHaveAttribute("aria-checked", "true");
  await expect(dimensions.getByRole("radio", { name: "Model", exact: true })).toBeVisible();
  await expect(dimensions.getByRole("radio", { name: "Provider", exact: true })).toBeVisible();
  const sorts = panel.getByRole("radiogroup", { name: "Sort by" });
  await expect(sorts.getByRole("radio", { name: "Requests", exact: true })).toHaveAttribute("aria-checked", "true");
  await expect(sorts.getByRole("radio", { name: "Tokens", exact: true })).toBeVisible();
  await expect(sorts.getByRole("radio", { name: "Failures", exact: true })).toBeVisible();
  await expect(sorts.getByRole("radio", { name: "Latency", exact: true })).toBeVisible();

  const summary = panel.locator('[data-slot="stat-strip"]');
  await expect(summary.locator('[data-slot="stat"]')).toHaveCount(5);
  await expect(summary).toContainText("13");
  await expect(summary).toContainText("12 succeeded · 1 failed");
  await expect(summary).toContainText("92.3%");
  await expect(summary).toContainText("2K");

  // Hotspots are clearly labelled per metric and show the top entry's value.
  const hotspotGroup = (name) =>
    panel.locator(".usage-quality-hotspots > div").filter({ has: page.getByRole("heading", { name, exact: true }) });
  await expect(hotspotGroup("Top 5 by requests").locator(".usage-quality-chip")).toHaveCount(3);
  await expect(hotspotGroup("Top 5 by tokens").locator(".usage-quality-chip")).toHaveCount(3);
  await expect(hotspotGroup("Top 5 by failures").locator(".usage-quality-chip")).toHaveCount(1);
  await expect(hotspotGroup("Top 5 by p95 latency").locator(".usage-quality-chip")).toHaveCount(3);
  await expect(hotspotGroup("Top 5 by requests").locator(".usage-quality-chip").first()).toContainText("/v1/chat/completions");
  await expect(hotspotGroup("Top 5 by requests").locator(".usage-quality-chip").first()).toContainText("10");
  await expect(hotspotGroup("Top 5 by p95 latency").locator(".usage-quality-chip").first()).toContainText("/v1/messages");
  await expect(hotspotGroup("Top 5 by p95 latency").locator(".usage-quality-chip").first()).toContainText("2.4s");

  // Rows carry requests/share, success rate/failures, avg/p95 duration and
  // TTFT, and tokens/share, with the filtered traffic link beside each row.
  const rows = panel.locator(".usage-quality-row");
  await expect(rows).toHaveCount(3);
  const first = rows.nth(0);
  await expect(first).toContainText("/v1/chat/completions");
  await expect(first).toContainText("share 76.9%");
  await expect(first).toContainText("90.0%");
  await expect(first).toContainText("1 failed");
  await expect(first).toContainText("0.9s");
  await expect(first).toContainText("p95 1.5s");
  await expect(first).toContainText("0.2s");
  await expect(first).toContainText("p95 0.4s");
  await expect(first).toContainText("1.6K");
  await expect(first).toContainText("share 80.0%");
  const traffic = first.getByRole("link", { name: "View /v1/chat/completions in traffic" });
  await expect(traffic).toBeVisible();
  await expect(traffic).toHaveAttribute("href", "/traces?q=%2Fv1%2Fchat%2Fcompletions");

  // The compact trend chart switches between requests/failures, TTFT/latency
  // and success rate without a second read.
  const trend = panel.locator(".usage-quality-trend");
  const trendSwitch = trend.getByRole("radiogroup", { name: "Quality trend metric" });
  await expect(trend.locator(".recharts-line")).toHaveCount(2);
  await trendSwitch.getByRole("radio", { name: "TTFT and latency", exact: true }).click();
  await expect(trend.locator(".recharts-line")).toHaveCount(2);
  await trendSwitch.getByRole("radio", { name: "Success rate", exact: true }).click();
  await expect(trend.locator(".recharts-line")).toHaveCount(1);
});

test("endpoint quality re-queries on dimension, sort and page changes", async ({ page }) => {
  const reads = [];
  page.on("request", (request) => {
    const url = new URL(request.url());
    if (request.method() === "GET" && url.pathname.startsWith("/api/usage/")) {
      reads.push(url);
    }
  });

  await page.goto("/overview");
  const panel = page.locator(".usage-quality-panel");
  await expect(panel.locator(".usage-quality-row")).toHaveCount(3);
  await expect
    .poll(() => reads.findLast((url) => url.pathname === "/api/usage/endpoints")?.searchParams.get("page_size"))
    .toBe("20");
  const initial = reads.findLast((url) => url.pathname === "/api/usage/endpoints");
  expect(initial.searchParams.get("window")).toBe("today");
  expect(initial.searchParams.get("page")).toBe("1");
  expect(initial.searchParams.get("sort")).toBe("requests");
  expect(initial.searchParams.has("endpoint")).toBe(false);

  const dimensions = panel.getByRole("radiogroup", { name: "Dimension" });
  const sorts = panel.getByRole("radiogroup", { name: "Sort by" });

  // Model dimension: the same window, the model's own shares and rows.
  await dimensions.getByRole("radio", { name: "Model", exact: true }).click();
  await expect
    .poll(() => reads.some((url) => url.pathname === "/api/usage/models" && url.searchParams.get("sort") === "requests"))
    .toBe(true);
  const modelRow = panel.locator(".usage-quality-row").first();
  await expect(modelRow).toContainText("gpt-5");
  await expect(modelRow).toContainText("61.5%");
  await expect(modelRow).toContainText("87.5%");
  await expect(modelRow).toContainText("share 80.0%");

  // Sorting reorders the rows (latency puts claude-sonnet-4-5 first; failures
  // puts the only failing row, gpt-5, first) and sends the sort parameter.
  await sorts.getByRole("radio", { name: "Latency", exact: true }).click();
  await expect
    .poll(() => reads.some((url) => url.pathname === "/api/usage/models" && url.searchParams.get("sort") === "latency"))
    .toBe(true);
  await expect(panel.locator(".usage-quality-row").first()).toContainText("claude-sonnet-4-5");
  await sorts.getByRole("radio", { name: "Failures", exact: true }).click();
  await expect
    .poll(() => reads.some((url) => url.pathname === "/api/usage/models" && url.searchParams.get("sort") === "failures"))
    .toBe(true);
  await expect(panel.locator(".usage-quality-row").first()).toContainText("gpt-5");
  await expect(panel.locator(".usage-quality-row").nth(1)).toContainText("claude-sonnet-4-5");

  // Providers: 22 matching groups make two pages; the pager appears only then
  // and moving to page 2 requests and renders the remainder.
  const manyProviders = Array.from({ length: 22 }, (_, index) => ({
    label: `provider-${String(index + 1).padStart(2, "0")}`,
    request_count: 22 - index,
    success_request: 22 - index,
    failed_request: 0,
    total_tokens: 100 * (22 - index),
    avg_ttft_ms: 100,
    avg_duration_ms: 500,
    p95_ttft_ms: 200,
    p95_duration_ms: 1000,
  }));
  await page.route(/\/api\/usage\/providers(\?|$)/, (route) =>
    route.fulfill({ json: usageQualityPayload(new URL(route.request().url()), { allItems: manyProviders }) }),
  );
  await dimensions.getByRole("radio", { name: "Provider", exact: true }).click();
  await expect
    .poll(() => reads.some((url) => url.pathname === "/api/usage/providers" && url.searchParams.get("page") === "1"))
    .toBe(true);
  await expect(panel.getByText("22 groups", { exact: true })).toBeVisible();
  await expect(panel.locator(".usage-quality-row")).toHaveCount(20);
  await expect(panel.locator(".usage-quality-row").first()).toContainText("provider-01");
  const next = panel.getByRole("button", { name: "Next", exact: true });
  await expect(next).toBeVisible();
  await next.click();
  await expect
    .poll(() => reads.some((url) => url.pathname === "/api/usage/providers" && url.searchParams.get("page") === "2"))
    .toBe(true);
  await expect(panel.locator(".usage-quality-row")).toHaveCount(2);
  await expect(panel.locator(".usage-quality-row").first()).toContainText("provider-21");
  await expect(panel.locator(".usage-quality-row").nth(1)).toContainText("provider-22");
  await expect(panel.getByLabel("Page number")).toHaveValue("2");
});

// Clicking a row or a hotspot chip drills into that slice: the same filter
// parameter the API takes narrows the summary, rows and timeline, the active
// chip shows what is applied, and the filtered traffic link keeps the window.
test("drilling into an endpoint filters the slice and clearing restores it", async ({ page }) => {
  const reads = [];
  page.on("request", (request) => {
    const url = new URL(request.url());
    if (request.method() === "GET" && url.pathname.startsWith("/api/usage/")) {
      reads.push(url);
    }
  });

  await page.goto("/overview");
  const panel = page.locator(".usage-quality-panel");
  await expect(panel.locator(".usage-quality-row")).toHaveCount(3);
  const rows = panel.locator(".usage-quality-row");
  const firstRow = rows.first();
  await expect(firstRow.getByRole("button")).toHaveAttribute("aria-pressed", "false");

  // Drill from a row on the 7-day window: the link to traffic keeps window=7d.
  await page.getByRole("radiogroup", { name: "Overview window" }).getByRole("radio", { name: "Last 7 days", exact: true }).click();
  await expect
    .poll(() =>
      reads.some((url) => url.pathname === "/api/usage/endpoints" && url.searchParams.get("window") === "7d"),
    )
    .toBe(true);
  await expect(firstRow.getByRole("link", { name: "View /v1/chat/completions in traffic" })).toHaveAttribute(
    "href",
    "/traces?q=%2Fv1%2Fchat%2Fcompletions&window=7d",
  );

  await firstRow.getByRole("button").click();
  await expect
    .poll(() => reads.some((url) => url.pathname === "/api/usage/endpoints" && url.searchParams.get("endpoint") === "/v1/chat/completions"))
    .toBe(true);
  await expect(panel.locator(".usage-quality-row")).toHaveCount(1);
  await expect(panel.locator(".usage-quality-row").first().getByRole("button")).toHaveAttribute("aria-pressed", "true");
  const applied = panel.locator('[data-slot="usage-quality-filters"]');
  await expect(applied.getByRole("button", { name: /Endpoint: \/v1\/chat\/completions/ })).toBeVisible();
  await expect(applied.getByRole("link", { name: "View filtered traffic" })).toHaveAttribute(
    "href",
    "/traces?q=%2Fv1%2Fchat%2Fcompletions&window=7d",
  );
  const summary = panel.locator('[data-slot="stat-strip"]');
  await expect(summary).toContainText("10");
  await expect(summary).toContainText("90.0%");
  await expect(summary).toContainText("1.6K");

  // Clicking the active row again toggles the filter off.
  await panel.locator(".usage-quality-row").first().getByRole("button").click();
  await expect(panel.locator(".usage-quality-row")).toHaveCount(3);
  await expect(panel.locator('[data-slot="usage-quality-filters"]')).toHaveCount(0);

  // A hotspot chip drills too, and the applied chip's remove button clears it.
  const latencyGroup = panel
    .locator(".usage-quality-hotspots > div")
    .filter({ has: page.getByRole("heading", { name: "Top 5 by p95 latency", exact: true }) });
  await latencyGroup.locator(".usage-quality-chip").first().click();
  await expect
    .poll(() => reads.some((url) => url.pathname === "/api/usage/endpoints" && url.searchParams.get("endpoint") === "/v1/messages"))
    .toBe(true);
  await expect(panel.locator(".usage-quality-row")).toHaveCount(1);
  await expect(panel.locator(".usage-quality-row").first()).toContainText("/v1/messages");
  const appliedMessage = panel.locator('[data-slot="usage-quality-filters"]');
  await expect(appliedMessage.getByRole("button", { name: /Endpoint: \/v1\/messages/ })).toBeVisible();
  await expect(summary).toContainText("2");
  await expect(summary).toContainText("100.0%");
  await appliedMessage.getByRole("button", { name: /Endpoint: \/v1\/messages/ }).click();
  await expect(panel.locator(".usage-quality-row")).toHaveCount(3);
  await expect(panel.locator('[data-slot="usage-quality-filters"]')).toHaveCount(0);
});

// Empty, filtered-empty and error states: a failed read says so with the
// server's message and recovers on Retry; a slice with no rows still shows the
// active filter and its clear action.
test("endpoint quality reports empty and error states and recovers", async ({ page }) => {
  const usageEndpoint = /\/api\/usage\/endpoints/;
  await page.route(usageEndpoint, (route) =>
    route.fulfill({ json: usageQualityPayload(new URL(route.request().url()), { allItems: [] }) }),
  );
  await page.goto("/overview");
  const panel = page.locator(".usage-quality-panel");
  const empty = panel.locator(".usage-quality-empty");
  await expect(empty).toContainText("No usage yet");
  await expect(empty).toContainText("No client-visible requests were recorded in this window.");
  await expect(panel.locator('[data-slot="stat-strip"]')).toHaveCount(0);
  await page.unroute(usageEndpoint);

  let failing = true;
  await page.route(usageEndpoint, (route) => {
    const url = new URL(route.request().url());
    if (failing) {
      return route.fulfill({ status: 500, json: { error: "usage index unavailable" } });
    }
    if (url.searchParams.get("endpoint")) {
      return route.fulfill({ json: usageQualityPayload(url, { allItems: [] }) });
    }
    return route.fulfill({ json: usageQualityPayload(url) });
  });
  await page.reload();
  const alert = panel.getByRole("alert");
  await expect(alert).toContainText("Unable to load endpoint quality");
  await expect(alert).toContainText("usage index unavailable");
  await expect(panel.locator(".usage-quality-row")).toHaveCount(0);

  failing = false;
  await alert.getByRole("button", { name: "Retry", exact: true }).click();
  await expect(panel.locator(".usage-quality-row")).toHaveCount(3);

  // Filter to a slice the mock answers with no rows: the chip stays visible and
  // Clear filters restores the list.
  await panel.locator(".usage-quality-row").first().getByRole("button").click();
  await expect(panel.locator('[data-slot="usage-quality-filters"]').getByRole("button", { name: /Endpoint: \/v1\/chat\/completions/ })).toBeVisible();
  await expect(panel.locator(".usage-quality-empty")).toContainText("No matching usage");
  await expect(panel.locator(".usage-quality-empty")).toContainText("Clear the drill-down filter or widen the window to see other traffic.");
  await panel.locator('[data-slot="usage-quality-filters"]').getByRole("button", { name: "Clear filters", exact: true }).click();
  await expect(panel.locator(".usage-quality-row")).toHaveCount(3);
  await expect(panel.locator('[data-slot="usage-quality-filters"]')).toHaveCount(0);
});

// The panel has to fit a phone (no horizontal overflow from the summary strip,
// hotspot chips or row metric grids) and to refetch when the traffic topic
// pushes, which is what mapping /api/usage under the traffic topic buys.
test("endpoint quality fits a phone and refetches on a traffic push", async ({ page, isMobile }) => {
  const reads = [];
  page.on("request", (request) => {
    const url = new URL(request.url());
    if (request.method() === "GET" && url.pathname === "/api/usage/endpoints") {
      reads.push(url);
    }
  });

  await page.goto("/overview");
  const panel = page.locator(".usage-quality-panel");
  await expect(panel).toBeVisible();
  await expect(panel.locator(".usage-quality-row")).toHaveCount(3);
  await expect(panel.locator(".usage-quality-trend .recharts-line")).toHaveCount(2);

  const viewport = page.viewportSize();
  const box = await panel.boundingBox();
  expect(box.x, "the panel starts inside the viewport").toBeGreaterThanOrEqual(-1);
  expect(box.x + box.width, "the panel ends inside the viewport").toBeLessThanOrEqual(viewport.width + 1);
  const overflow = await page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth);
  expect(overflow, `the overview overflows at ${isMobile ? "mobile" : "desktop"} width`).toBeLessThanOrEqual(1);

  await expect.poll(() => realtimeSubscribed).toBe(true);
  const before = reads.length;
  await pushRealtimeTopic("traffic");
  await expect.poll(() => reads.length, { timeout: 3000 }).toBeGreaterThan(before);
});

// The overview half reads the windowed traffic aggregates, the health half reads
// the all-time pipeline state. Each page asks for one, so neither pays for the
// scans the other needs.
test("the overview and the legacy data-health address ask for only their own sections", async ({ page }) => {
  const sections = [];
  page.on("request", (request) => {
    const url = new URL(request.url());
    if (url.pathname === "/api/overview") {
      sections.push(url.searchParams.get("sections"));
    }
  });

  await page.goto("/overview");
  await expect(page.getByRole("heading", { name: "Overview" })).toBeVisible();
  await expect.poll(() => sections.length).toBeGreaterThan(0);
  expect(sections.at(-1)).toBe("traffic");

  // The old health tab is now part of Analysis; the address still lands there
  // and still asks for the health section only.
  await page.goto("/audit?tab=health");
  await expect(page.getByRole("heading", { name: "Quality" })).toBeVisible();
  await expect.poll(() => sections.length).toBeGreaterThan(1);
  expect(sections.at(-1)).toBe("health");
});

// The date formatters hardcoded "zh-CN", so the English console printed
// Chinese-ordered dates under English labels. They resolve the language when they
// format, so a switch re-formats the rows already on screen rather than waiting
// for the next fetch.
test("the rendered timestamps are formatted in the active language", async ({ page, isMobile }) => {
  test.skip(isMobile, "mobile emulation scales click coordinates off the account button");
  await page.goto("/traces");
  const stamp = page.locator(".trace-subline").first();
  await expect(stamp).toBeVisible();
  // English: day first, and a meridiem on the time.
  await expect(stamp).toHaveText(/^\d{2}\/\d{2}\/\d{4}, \d{2}:\d{2}:\d{2}\s?(AM|PM)$/);

  await page.getByRole("button", { name: "Account" }).first().click();
  await page.getByRole("dialog", { name: "Account" }).getByRole("radio", { name: "中文" }).click();
  await page.keyboard.press("Escape");

  // Chinese: year first, 24-hour, and no meridiem.
  await expect(stamp).toHaveText(/^\d{4}\/\d{2}\/\d{2} \d{2}:\d{2}:\d{2}$/);
});

// i18next is configured with single-brace interpolation and with both the key
// and namespace separators disabled, because the keys are flat names that
// contain dots. Each of these is a case that configuration exists for, observed
// through the rendered UI rather than through the module.
test("flat dotted keys and single-brace interpolation render through the UI", async ({ page }) => {
  await page.goto("/traces");

  // A dotted key resolves literally, not as a path into a nested object.
  await expect(page.getByTitle(/^total duration · /).first()).toBeVisible();
  // Interpolation uses single braces. The usage tab of `/models` renders
  // providers.missingUsage, which passes a `count`; there is no plural key, so
  // i18next must resolve the base key rather than falling back to the key name.
  await page.goto("/models?tab=usage");
  await expect(page.getByText(/^1 missing usage$/).first()).toBeVisible();
  // The remaining edge cases - a message whose whole value is a brace pair, and
  // a key no language defines - have no screen that renders them on demand, so
  // they live in tests-unit/i18n.test.js instead.
});

// recharts and its dependency tree are about 360 kB, a third of the bundle, and
// only four pages draw a chart. They are a lazy chunk now, so the entry stays
// free of them and a reader who never opens a chart page never downloads them.
test("the chart library is a lazy chunk fetched only where a chart is drawn", async ({ page }) => {
  const charts = [];
  page.on("response", (response) => {
    if (/\/ChartsImpl-[A-Za-z0-9_-]+\.js$/.test(new URL(response.url()).pathname)) {
      charts.push(response.url());
    }
  });

  // The events page has no chart on it.
  await page.goto("/events");
  await expect(page.getByRole("heading", { name: "Events", exact: true })).toBeVisible();
  expect(charts).toEqual([]);

  // The channels usage tab draws charts; the default configuration tab draws
  // none, and the placeholder is replaced by the real thing once the chunk
  // resolves.
  await page.goto("/channels");
  await expect(page.getByRole("heading", { name: "Channels", exact: true })).toBeVisible();
  await expect(page.locator('[data-slot="channel-row"]')).toHaveCount(1);
  expect(charts).toEqual([]);
  await page.goto("/channels?tab=usage");
  await expect(page.locator(".recharts-surface").first()).toBeVisible();
  expect(charts.length).toBe(1);
  // The models usage tab draws from the same chart module.
  await page.goto("/models?tab=usage");
  await expect(page.locator(".recharts-surface").first()).toBeVisible();
});

// Every write handler used to bump a per-page `refreshTick` counter that the
// reads were keyed on. That counter is gone: a write now invalidates the query
// cache. If invalidation did not reach the read, the page would silently keep
// showing pre-write data, so the refetch itself is what this asserts.
test("a write refetches the read it invalidates", async ({ page }) => {
  const listReads = [];
  page.on("request", (request) => {
    const url = new URL(request.url());
    if (url.pathname === "/api/events" && request.method() === "GET") {
      listReads.push(url.search);
    }
  });

  await page.goto("/events");
  await expect(page.getByText("analysis job failed").first()).toBeVisible();
  expect(listReads.length).toBe(1);

  await page.getByRole("button", { name: "Mark all read" }).click();
  await expect.poll(() => listReads.length).toBe(2);
});


// The tab strip used to declare role="tablist" and a roving tabindex without
// implementing any of the keyboard behaviour that goes with them, so with only
// the active tab focusable the other tabs on a page could only be reached with
// a mouse. Radix implements the pattern; these three assertions are the parts
// of it that would silently regress.
test("page tabs are reachable and operable from the keyboard", async ({ page }) => {
  await page.goto("/traces");
  const requests = page.getByRole("tab", { name: "Requests" });
  const sessions = page.getByRole("tab", { name: "Sessions" });

  // The strip is one stop in the tab order: Radix makes the list itself the tab
  // stop and moves focus to the active tab when it is entered, so the triggers
  // carry tabindex="-1" until then. Tab therefore reaches the strip, and lands
  // on the tab that is selected rather than on the first one.
  await expect(page.getByRole("tablist")).toHaveAttribute("tabindex", "0");
  await expect(sessions).toHaveAttribute("tabindex", "-1");
  await page.getByRole("tablist").focus();
  await expect(requests).toBeFocused();

  await page.keyboard.press("ArrowRight");

  await expect(sessions).toBeFocused();
  await expect(sessions).toHaveAttribute("aria-selected", "true");
  await expect(page).toHaveURL(/\/traces\?tab=sessions$/);

  // Home and End are part of the pattern too.
  await page.keyboard.press("Home");
  await expect(requests).toBeFocused();
  await expect(page).toHaveURL(/\/traces$/);
});

// Radix activates a tab on pointer-down, then focus can activate it again and
// a click handler runs after that. The quality and system pages make their
// canonical default tab depend on the incoming URL, so the trailing click used
// to delete `?tab=` after the tab had flashed in and drop the reader back on
// Issues / Runtime. A normal click also spans a frame between down and up;
// Playwright's instantaneous click did not catch it.
test("a normal mouse click on a quality or system tab stays on that tab", async ({ page }) => {
  const slowClick = async (locator) => {
    const box = await locator.boundingBox();
    expect(box).not.toBeNull();
    const x = box.x + box.width / 2;
    const y = box.y + box.height / 2;
    await page.mouse.move(x, y);
    await page.mouse.down();
    await page.waitForTimeout(140);
    await page.mouse.up();
    await page.waitForTimeout(300);
  };

  await page.goto("/audit");
  const security = page.getByRole("tab", { name: "Security" });
  await expect(security).toBeVisible();
  const historyBefore = await page.evaluate(() => history.length);
  await slowClick(security);
  await expect(page).toHaveURL(/\/audit\?tab=security$/);
  await expect(security).toHaveAttribute("aria-selected", "true");
  await expect.poll(() => page.evaluate(() => history.length)).toBe(historyBefore + 1);

  // Re-selecting the active tab keeps the canonical `?tab=` instead of
  // deleting it and reverting to Issues.
  await slowClick(security);
  await expect(page).toHaveURL(/\/audit\?tab=security$/);
  await expect(security).toHaveAttribute("aria-selected", "true");
  await expect.poll(() => page.evaluate(() => history.length)).toBe(historyBefore + 1);

  await page.goto("/system");
  const database = page.getByRole("tab", { name: "Database", exact: true });
  await expect(database).toBeVisible();
  // The strip scrolls horizontally on a phone. With seven System tabs the
  // Database tab can sit past the right edge, so bring it into view before
  // driving raw pointer coordinates at its box.
  await database.scrollIntoViewIfNeeded();
  const systemHistory = await page.evaluate(() => history.length);
  await slowClick(database);
  await expect(page).toHaveURL(/\/system\?tab=database$/);
  await expect(database).toHaveAttribute("aria-selected", "true");
  await expect.poll(() => page.evaluate(() => history.length)).toBe(systemHistory + 1);

  // A page with a static default (Traffic) still pushes one history entry per
  // click; pointer-down, focus and click must not each push the same URL.
  await page.goto("/traces");
  const sessions = page.getByRole("tab", { name: "Sessions" });
  await expect(sessions).toBeVisible();
  const trafficHistory = await page.evaluate(() => history.length);
  await slowClick(sessions);
  await expect(page).toHaveURL(/\/traces\?tab=sessions$/);
  await expect(sessions).toHaveAttribute("aria-selected", "true");
  await expect.poll(() => page.evaluate(() => history.length)).toBe(trafficHistory + 1);

  // A legacy address still lands on its merged tab, and switching away works.
  await page.goto("/system?tab=slow");
  await expect(page.getByRole("tab", { name: "Database", exact: true })).toHaveAttribute("aria-selected", "true");
  await page.getByRole("tab", { name: "Network proxy" }).click();
  await expect(page).toHaveURL(/\/system\?tab=network$/);
  await expect(page.getByRole("tab", { name: "Network proxy" })).toHaveAttribute("aria-selected", "true");
});

// The toolbar icon buttons were `<button className="icon-button">` and are the
// button primitive now. The primitive's variant has to keep the box the class
// described - a 32px square with no fill and the subtle hairline - because a
// variant edit is invisible in review and would only show up as a toolbar whose
// icons sit slightly differently from the text buttons beside them.
test("the migrated icon buttons keep the icon-button box", async ({ page }) => {
  await page.goto("/providers/openai-primary");
  const icon = page.getByRole("button", { name: "Edit channel" });
  await expect(icon).toBeVisible();

  const box = await icon.evaluate((element) => {
    const style = getComputedStyle(element);
    return {
      width: style.width,
      height: style.height,
      background: style.backgroundColor,
      border: style.borderTopColor,
      radius: style.borderRadius,
    };
  });
  expect(box.width).toBe("32px");
  expect(box.height).toBe("32px");
  // No fill: `.icon-button` set `background: transparent` over the shared shell.
  expect(box.background).toBe("rgba(0, 0, 0, 0)");
  // `--border-subtle` rather than the `--border` of the text button.
  const subtle = await page.evaluate(() => {
    const probe = document.createElement("div");
    probe.style.borderTopColor = "var(--border-subtle)";
    document.body.append(probe);
    const colour = getComputedStyle(probe).borderTopColor;
    probe.remove();
    return colour;
  });
  expect(box.border).toBe(subtle);
});

// The window strips used to declare role="tablist" over a row of plain
// buttons: no role="tab" child, no aria-selected, no tabpanel, so the strip
// announced itself as a widget whose parts it could not describe. They are
// radio groups now - one choice out of a few - and these are the parts of that
// pattern an edit could quietly drop.
test("the window strips are radio groups with a checked option", async ({ page }) => {
  await page.goto("/channels?tab=usage");
  const strip = page.getByRole("radiogroup", { name: "Channel analytics window" });
  await expect(strip).toBeVisible();
  const today = strip.getByRole("radio", { name: "Today", exact: true });
  await expect(today).toHaveAttribute("aria-checked", "true");

  const week = strip.getByRole("radio", { name: "Last 7 days", exact: true });
  await week.click();
  await expect(week).toHaveAttribute("aria-checked", "true");
  await expect(today).toHaveAttribute("aria-checked", "false");
  await expect(page).toHaveURL(/window=7d/);

  // Arrows move and select, which is the radio pattern rather than the tab one;
  // the strip is horizontal, so they are the horizontal pair.
  await week.focus();
  await page.keyboard.press("ArrowRight");
  await expect(strip.getByRole("radio", { name: "Last 30 days", exact: true })).toHaveAttribute("aria-checked", "true");
  await expect(page).toHaveURL(/window=30d/);

  // The labels are translated and therefore wider than the raw option values
  // they replaced, which on a phone is enough to push the strip past the edge of
  // the header it now lives in: the track wraps rather than widening the page.
  const viewport = page.viewportSize();
  const stripBox = await strip.boundingBox();
  expect(Math.round(stripBox.x)).toBeGreaterThanOrEqual(0);
  expect(Math.round(stripBox.x + stripBox.width)).toBeLessThanOrEqual(viewport.width + 1);
  const overflow = await page.evaluate(() => document.documentElement.scrollWidth - window.innerWidth);
  expect(overflow).toBeLessThanOrEqual(1);
});

// A hand-rolled modal handled Escape and the backdrop, and left everything else
// to the reader: focus stayed on the page behind it, Tab could walk out, and
// the background kept scrolling. Radix does all of it, so all of it is asserted.
test("dialogs trap focus, close on Escape and restore focus to the trigger", async ({ page }) => {
  await page.goto("/providers");
  const account = page.getByRole("button", { name: "Account" }).first();
  await account.click();
  // The password form is a dialog, not a panel: it is a page-level interruption
  // with a submit button, so it keeps the focus trap and the scroll lock.
  await page.getByRole("dialog", { name: "Account" }).getByRole("button", { name: "Change password" }).click();

  const dialog = page.getByRole("dialog", { name: "Change password" });
  await expect(dialog).toBeVisible();
  // Focus moved into the dialog rather than staying on the page behind it.
  await expect(dialog.locator(":focus")).toHaveCount(1);
  // The page behind cannot scroll while a modal is open.
  expect(await page.evaluate(() => getComputedStyle(document.body).overflow)).toBe("hidden");

  await page.keyboard.press("Escape");
  await expect(dialog).toHaveCount(0);
  // Focus goes back to the button that opened the form, so the reader is not
  // dropped at the top of the page.
  await expect(account).toBeFocused();
});

// The provider edit form on the channel detail page was the last dialog still
// written by hand - a `createPortal` into `.nav-modal-backdrop` with no focus
// trap and no focus restore - so it is the one that a future edit could quietly
// leave behind when the shared primitive changes.
test("the channel edit dialog is the shared dialog primitive", async ({ page }) => {
  await page.goto("/providers/openai-primary");
  const trigger = page.getByRole("button", { name: "Edit channel" }).first();
  await trigger.click();

  const dialog = page.getByRole("dialog", { name: "Edit channel" });
  await expect(dialog).toBeVisible();
  await expect(dialog.locator(":focus")).toHaveCount(1);
  // It keeps its own width rather than the default card's 560px. Below 720px the
  // viewport is the cap, which is what `min(720px, 100%)` means.
  const width = await dialog.evaluate((e) => ({
    actual: parseFloat(getComputedStyle(e).width),
    cap: Math.min(720, window.innerWidth),
  }));
  expect(Math.round(width.actual)).toBe(Math.round(width.cap));

  await page.keyboard.press("Escape");
  await expect(dialog).toHaveCount(0);
  await expect(trigger).toBeFocused();
});



// A background that is too dark to be a light-mode surface, reported with the
// selector that produced it. Chromium reports a colour declared in OKLCH back as
// `oklch()`, so the lightness is read from it directly; anything else is
// converted. Shared so a new surface cannot be added to the app without a way to
// sweep it by the same rule.
async function darkSurfaces(page, selectors) {
  return page.evaluate((selectors) => {
    const lightness = (colour) => (colour === "rgba(0, 0, 0, 0)" ? null : window.__oklabLightness(colour));
    const out = [];
    for (const selector of selectors) {
      for (const el of document.querySelectorAll(selector)) {
        const background = getComputedStyle(el).backgroundColor;
        if (background === "rgba(0, 0, 0, 0)" || background === "transparent") continue;
        const l = lightness(background);
        if (l !== null && l < 0.7) out.push(`${selector} -> ${background}`);
      }
    }
    return [...new Set(out)];
  }, selectors);
}

// The palette is generated OKLCH: custom properties in two theme blocks that
// `applyTheme()` and an inline script in index.html select between. None of that
// is visible to a build, so these assert the two ways it can silently break -
// a colour syntax the browser rejects, which leaves the property empty, and a
// theme that is not the one the reader asked for.
// The light-theme overrides used to be written twice: once for
// `data-theme="light"` and once inside `@media (prefers-color-scheme: light)`
// for `data-theme="system"`. Resolving the theme in JavaScript left the second
// copy unreachable, and folding the two together is the kind of edit that can
// hand one component another's declaration. This sweeps every route in light
// mode and asserts that nothing that should be a light surface came out dark:
// the panels, cards, tables, filters, buttons and tags are all near-white.
test("no light-mode surface resolves dark on any route", async ({ page }) => {
  await page.emulateMedia({ colorScheme: "light" });
  const ROUTES = ["/overview", "/traces", "/events", "/audit", "/models", "/channels", "/routing", "/connect", "/system", "/about"];
  // Elements with no intentional dark state. `.ghost-button.active`, `.badge-live`
  // and the accent fills are deliberately inverted or coloured and are excluded.
  const SURFACES = [
    "header",
    // The page sections: `.panel` and `.icon-button` are gone from the markup,
    // so they are named by what replaced them rather than left in the list
    // matching nothing.
    '[data-slot="panel"]',
    '[data-slot="card"]',
    ".stat-card",
    ".trace-table",
    ".filter-bar",
    ".ghost-button:not(.active)",
    ".inline-tag",
    ".detail-meta-pill",
    ".provider-model-card",
    ".model-catalog-row",
    '[data-slot="model-inventory"]',
    ".timeline-card",
    ".payload-card",
    ".breakdown-card",
  ];
  const offenders = [];
  for (const route of ROUTES) {
    await page.goto(route);
    await expect(page.locator("main, .auth-screen, .app-shell").first()).toBeVisible();
    const found = await darkSurfaces(page, SURFACES);
    if (found.length) offenders.push(`${route}: ${found.join(", ")}`);
  }
  expect(offenders).toEqual([]);
});

// The account panel is only in the document while it is open, so the route sweep
// above cannot see it. It is a new surface on new tokens, which is exactly the
// shape of thing that came out dark in light mode before.
test("the account panel is a light surface in light mode", async ({ page }) => {
  await page.emulateMedia({ colorScheme: "light" });
  await page.goto("/overview");
  await page.getByRole("button", { name: "Account" }).first().click();
  const panel = page.getByRole("dialog", { name: "Account" });
  await expect(panel).toBeVisible();

  expect(await darkSurfaces(page, ['[role="dialog"][aria-label="Account"]', '[role="dialog"][aria-label="Account"] .account-avatar'])).toEqual([]);

  // And the panel's own text is the light theme's foreground, not the dark one.
  const colours = await panel.evaluate((el) => ({
    background: getComputedStyle(el).backgroundColor,
    text: getComputedStyle(el.querySelector("strong")).color,
  }));
  expect(colours.background).not.toBe(colours.text);
  // Dark ink on a light surface, read from whichever colour space Chromium
  // reports - the tokens resolve to hex now, so the serialisation is rgb().
  const { r, g, b } = await panel.evaluate((el) => window.__paint(getComputedStyle(el.querySelector("strong")).color));
  const ink = [r, g, b];
  expect(Math.max(...ink)).toBeLessThan(90);
});

test("each theme resolves to real colours", async ({ page }) => {
  const seen = {};
  for (const scheme of ["dark", "light"]) {
    await page.emulateMedia({ colorScheme: scheme });
    await page.goto("/overview");
    await expect(page.getByRole("heading", { name: "Overview", exact: true }).first()).toBeVisible();
    const state = await page.evaluate(() => {
      const root = getComputedStyle(document.documentElement);
      return {
        attribute: document.documentElement.dataset.theme,
        colorScheme: root.colorScheme,
        canvas: root.getPropertyValue("--bg-canvas").trim(),
        text: root.getPropertyValue("--text-primary").trim(),
        // color-mix() output, so a rejected value would read as an empty string.
        border: root.getPropertyValue("--border").trim(),
        bodyBackground: getComputedStyle(document.body).backgroundColor,
        // Read where the colour resolves: the body fill is a `color-mix()`, so
        // its computed string is `oklab(...)` and only the browser can say what
        // that is worth as light.
        bodyBrightness: (() => {
          const { r, g, b } = window.__paint(getComputedStyle(document.body).backgroundColor);
          return (r + g + b) / 255;
        })(),
      };
    });
    expect(state.attribute).toBe(scheme);
    expect(state.colorScheme).toBe(scheme);
    for (const token of ["canvas", "text", "border"]) {
      expect(state[token], `--${token} is empty in the ${scheme} theme`).not.toBe("");
    }
    expect(state.bodyBackground).not.toBe("rgba(0, 0, 0, 0)");
    seen[scheme] = state;
  }
  // Dark really is the darker of the two, not just a differently named theme.
  expect(seen.dark.bodyBrightness).toBeLessThan(seen.light.bodyBrightness);
});

// A stored preference beats the OS setting, in either direction.
test("the stored theme preference overrides the system one", async ({ page }) => {
  await page.emulateMedia({ colorScheme: "light" });
  await page.addInitScript(() => window.localStorage.setItem("trajecta.monitor.theme", "dark"));
  await page.goto("/overview");
  await expect(page.locator("html")).toHaveAttribute("data-theme", "dark");
});

test("following the system theme picks up a change while the page is open", async ({ page }) => {
  await page.emulateMedia({ colorScheme: "dark" });
  await page.goto("/overview");
  await expect(page.locator("html")).toHaveAttribute("data-theme", "dark");
  await page.emulateMedia({ colorScheme: "light" });
  await expect(page.locator("html")).toHaveAttribute("data-theme", "light");
});

// The tab underline is one element shared by the strip: motion's `layoutId`
// moves it between triggers rather than each trigger owning a copy. These assert
// the arrangement the animation depends on, which a CSS-only regression would
// not catch - a per-trigger underline would look identical standing still.
test("the tab strip shares a single indicator, under the active tab", async ({ page }) => {
  await page.goto("/traces");
  const under = async () => page.evaluate(() =>
    [...document.querySelectorAll("[data-tab-indicator]")].map((e) => e.parentElement.textContent.trim()),
  );
  // The strip renders after the page's first data request, so poll rather than
  // reading the DOM the instant the document is ready.
  await expect.poll(under).toEqual(["Requests"]);
  const requests = await page.evaluate(() => document.querySelector("[data-tab-indicator]")?.getBoundingClientRect().width);
  const tabWidth = await page.getByRole("tab", { name: "Requests" }).evaluate((e) => e.getBoundingClientRect().width);
  expect(Math.round(requests)).toBe(Math.round(tabWidth));

  await page.getByRole("tab", { name: "Sessions" }).click();
  await expect(page).toHaveURL(/tab=sessions$/);
  // Still exactly one, and it has followed the selection.
  await expect.poll(under).toEqual(["Sessions"]);
});

test("reduced motion turns the dialog animation off", async ({ page }) => {
  await page.emulateMedia({ reducedMotion: "reduce" });
  await page.goto("/providers");
  // The channel form rather than the account panel: the reduced-motion rule is
  // about the dialog keyframes, and the account surface is a popover with none.
  await page.getByRole("button", { name: "New channel" }).click();
  const content = page.locator(".nav-modal");
  await expect(content).toBeVisible();
  expect(await content.evaluate((e) => getComputedStyle(e).animationName)).toBe("none");
  // And the dialog still closes, which is the part an exit animation can break.
  await page.keyboard.press("Escape");
  await expect(content).toHaveCount(0);
});






// The text controls were styled by one element rule in the legacy sheet, which
// fifty-five sites relied on without saying so. They are the input primitive
// now, and this pins the box the rule produced: 32px tall, the sunken surface
// rather than the card surface, and the plain border at rest.
test("the migrated inputs keep the form-control box", async ({ page }) => {
  await page.goto("/traces");
  const input = page.getByRole("searchbox").first();
  await expect(input).toBeVisible();

  const box = await input.evaluate((element) => {
    const style = getComputedStyle(element);
    return {
      height: style.height,
      background: style.backgroundColor,
      border: style.borderTopColor,
      radius: style.borderRadius,
      // A filter input keeps its width floor; the classes that used to carry
      // the three floors are utilities on the primitive now.
      minWidth: style.minWidth,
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
  expect(box.height).toBe("32px");
  expect(box.background).toBe(tokens.surface);
  expect(box.border).toBe(tokens.border);
  // `.filter-input-wide` was a 260px floor and `.filter-input` a 180px one.
  expect(box.minWidth).toBe("260px");
  // The category filters are multi-select triggers now; they keep the 180px
  // floor and the same 32px box, and show the field name instead of a
  // placeholder.
  const select = page.locator('[data-slot="multi-select-trigger"]').first();
  await expect(select).toContainText("Channel");
  await expect(select).toHaveCSS("min-width", "180px");
  await expect(select).toHaveCSS("height", "32px");
});

// A native select can carry an empty-string option and show its label; Radix
// treats "" as "nothing is selected" and shows the placeholder instead, so the
// option that used to be <option value="">Inherit</option> is an item with an
// empty value plus a placeholder carrying the same label. This is the part of
// that translation an edit could quietly get wrong.
test("the migrated selects keep the empty option and its label", async ({ page }) => {
  await page.goto("/models");
  await page.getByRole("link", { name: /gpt-5/i }).first().click();
  await expect(page.getByRole("heading", { name: "gpt-5" })).toBeVisible();

  // The tri-state overrides are advanced material now: auto-detection writes
  // them, so the manual selects live behind a disclosure that starts closed.
  await page.getByRole("button", { name: /Advanced overrides/ }).click();
  const responses = page.getByRole("combobox", { name: "Responses" });
  await expect(responses).toBeVisible();
  await responses.click();
  await page.getByRole("option", { name: "Unsupported" }).click();
  await expect(responses).toHaveText(/Unsupported/);

  await responses.click();
  await page.getByRole("option", { name: "Inherit" }).click();
  await expect(responses).toHaveText(/Inherit/);
  await expect(responses).toHaveAttribute("aria-expanded", "false");
});

/*
 * Every route, and every tab of every route, rendered for real.
 *
 * The routing inspector shipped with a bare `error` identifier in a JSX
 * condition. Opening the inspector threw a ReferenceError on the first render,
 * the error boundary caught it, and the reader got "Unable to render this page"
 * instead of a form. Nothing here noticed: the suite visited the page that owned
 * the inspector, which defaulted to a different tab, and no test ever asked for
 * the one that crashed. The inspector is a tab of the standalone Routing page
 * now, so the sweep below reaches it directly.
 *
 * So this walks the routes and the tabs the app declares and asserts the two
 * things a crashed page fails at - it has no page title, and it complains on
 * the console. It is deliberately cheap: a page that renders is the whole
 * assertion.
 */
test("every route and every tab renders without reaching the error boundary", async ({ page }) => {
  const PAGES = [
    ["/overview", []],
    ["/traces", ["requests", "sessions"]],
    ["/events", []],
    ["/audit", ["issues", "security", "lineage", "analysis", "xir"]],
    ["/channels", ["config", "usage"]],
    ["/models", ["square", "usage", "aliases"]],
    ["/routing", ["strategy", "limits", "inspector"]],
    ["/connect", ["clients", "tokens"]],
    ["/system", ["runtime", "services", "network", "database", "queue", "tools", "operation-audits"]],
    ["/about", []],
  ];
  for (const [path, tabs] of PAGES) {
    for (const tab of [null, ...tabs]) {
      const url = tab ? `${path}?tab=${tab}` : path;
      const errors = [];
      const collect = (message) => {
        // The harness answers an endpoint this mock does not stub with a 404, and
        // Chromium reports that on the console. It means the mock is incomplete,
        // not that the page failed, and seven routes hit one.
        if (message.type() === "error" && !message.text().includes("Failed to load resource")) {
          errors.push(message.text());
        }
      };
      const collectCrash = (error) => errors.push(`uncaught: ${error.message || error}`);
      page.on("console", collect);
      page.on("pageerror", collectCrash);
      await page.goto(url);
      // The boundary renders an h2, so a missing h1 is the crash itself.
      await expect.soft(page.locator("h1"), `${url} renders a page title`).toBeVisible();
      await expect.soft(page.getByText("Unable to render this page"), `${url} stays off the boundary`).toHaveCount(0);
      // A page whose panels throw after their first response has not thrown yet.
      await page.waitForTimeout(150);
      expect.soft(errors, `${url} logs no render error`).toEqual([]);
      page.off("console", collect);
      page.off("pageerror", collectCrash);
    }
  }
});

// The page sections were `.panel` elements: a flush frame with its padding on
// the header/body, a 12px radius, and a section element directly under the page
// body. All three are easy to lose in a migration to a primitive, and none of
// them would fail a functional test.
test("the panel sections keep the panel box", async ({ page }) => {
  await page.goto("/audit");
  const panel = page.locator('[data-slot="panel"]').first();
  await expect(panel).toBeVisible();
  const box = await panel.evaluate((element) => {
    const style = getComputedStyle(element);
    return {
      padding: style.padding,
      radius: style.borderRadius,
      shadow: style.boxShadow,
      margin: style.marginBottom,
      tag: element.tagName,
    };
  });
  // The panel frame carries the padding on its header/body now, so the frame
  // itself is flush; the design-system shell keeps the 12px radius and draws no
  // shadow (the border is the separation).
  expect(box.padding).toBe("0px");
  expect(box.radius).toBe("12px");
  expect(box.shadow).toBe("none");
  // The surface stays a <section>: a panel is not a reason to flatten the
  // document outline.
  expect(box.tag).toBe("SECTION");
  // A section directly under the page body hugs the bottom of the page.
  expect(box.margin).toBe("0px");
});

// The Panel title wrapper owns the title typography, so anything a page nests
// beside its <h2> inherits that weight by default. A subtitle is body copy and
// must not turn bold just because it moved into the header.
test("panel subtitles keep the body text weight", async ({ page }) => {
  await page.goto("/audit?tab=analysis");
  const subtitle = page.locator('[data-slot="panel-head"]').first().locator("p");
  await expect(subtitle).toBeVisible();
  await expect(subtitle).toHaveCSS("font-weight", "400");
});

// The project and suppression filters moved onto the collapsible FilterBar in
// the same change that moved their panels to Panel. Below 900px the fields fold
// behind the count toggle; desktop keeps them in the row.
test("the project and suppression filters fold on a phone", async ({ page, isMobile }) => {
  const now = "2026-12-21T00:00:00Z";
  await page.route(/\/api\/projects\/detection/, (route) =>
    route.fulfill({
      json: { declared: 0, rejected: 0, by_reason: [], by_harness: [], recent: [], window: "all", refreshed_at: now },
    }),
  );
  await page.route(/\/api\/projects(\?|$)/, (route) =>
    route.fulfill({
      json: {
        items: [],
        page: 1,
        page_size: 50,
        total: 0,
        total_pages: 1,
        identified_sessions: 0,
        total_sessions: 0,
        window: "all",
        refreshed_at: now,
      },
    }),
  );
  await page.route(/\/api\/project-aliases/, (route) => route.fulfill({ json: { items: [] } }));
  await page.route(/\/api\/secret-mappings/, (route) =>
    route.fulfill({ json: { items: [], total: 0, total_pages: 1, available: true, store: {} } }),
  );
  await page.route(/\/api\/secret-suppressions/, (route) =>
    route.fulfill({ json: { items: [], total: 0, total_pages: 1, rules: [], available: true } }),
  );

  const checkCollapse = async () => {
    const bar = page.locator('[data-slot="filter-bar"]').first();
    const fields = bar.locator('[data-slot="filter-bar-fields"]');
    const toggle = bar.getByRole("button", { name: /^Filters \(0\)$/ });
    if (isMobile) {
      await expect(toggle).toBeVisible();
      await expect(fields).toBeHidden();
      await toggle.click();
      await expect(toggle).toHaveAttribute("aria-expanded", "true");
      await expect(fields).toBeVisible();
    } else {
      await expect(toggle).toBeHidden();
      await expect(fields).toBeVisible();
    }
  };

  await page.goto("/traces?tab=projects");
  await expect(page.getByRole("heading", { name: "Project list" })).toBeVisible();
  await checkCollapse();

  await page.goto("/audit?tab=suppressions");
  await expect(page.getByRole("heading", { name: "Suppression list" })).toBeVisible();
  await checkCollapse();
});

// The merge dialog reads the unfiltered all-time project list, but that scan is
// expensive on a large deployment and the page itself only shows the selected
// window. For an admin the request must stay parked until the merge dialog is
// actually open; otherwise every project page load pays for all-time traffic.
test("the projects page requests all-time merge targets only while the merge dialog is open", async ({ page }) => {
  const now = "2026-12-21T00:00:00Z";
  const project = (root, sessions) => ({
    root,
    root_key: root,
    session_count: sessions,
    request_count: sessions * 4,
    total_tokens: sessions * 1000,
    first_seen: "2026-12-20T00:00:00Z",
    last_seen: now,
    sources: ["codex"],
    path_count: 1,
  });
  const todayProjects = [project("/work/alpha", 2), project("/work/beta", 1)];
  const allProjects = [...todayProjects, project("/work/gamma", 5)];
  const listPayload = (window, items, pageSize = 50) => ({
    items,
    page: 1,
    page_size: pageSize,
    total: items.length,
    total_pages: 1,
    identified_sessions: items.reduce((sum, item) => sum + item.session_count, 0),
    total_sessions: 10,
    window,
    refreshed_at: now,
  });

  const projectRequests = [];
  // Hold the all-time response so the loading state is observable, and release
  // it only after the test has checked the disabled select.
  let releaseTargets;
  const targetsGate = new Promise((resolve) => {
    releaseTargets = resolve;
  });

  // Registered in the test body, after beforeEach's catch-all: Playwright runs
  // the last matching route first, so these replace the generic 404s here.
  await page.route("**/api/auth/me", (route) => route.fulfill({ json: { username: "admin", role: "admin" } }));
  await page.route(/\/api\/projects\/detection/, (route) =>
    route.fulfill({
      json: { declared: 0, rejected: 0, by_reason: [], by_harness: [], recent: [], window: "today", refreshed_at: now },
    }),
  );
  await page.route(/\/api\/project-aliases/, (route) => route.fulfill({ json: { items: [] } }));
  await page.route(/\/api\/projects(\?|$)/, async (route) => {
    const url = new URL(route.request().url());
    projectRequests.push(url);
    const window = url.searchParams.get("window");
    if (window === "all") {
      await targetsGate;
      return route.fulfill({
        json: listPayload("all", allProjects, Number(url.searchParams.get("page_size") ?? 50)),
      });
    }
    return route.fulfill({ json: listPayload(window ?? "", todayProjects) });
  });

  await page.goto("/traces?tab=projects");
  await expect(page.getByRole("heading", { name: "Project list" })).toBeVisible();
  await expect(page.locator(".project-row")).toHaveCount(2);
  // The admin-only button proves /api/auth/me resolved and canAdmin is true.
  await expect(page.getByRole("button", { name: "Backfill history" })).toBeVisible();
  // Give an eager auxiliary request time to surface before asserting absence.
  await page.waitForTimeout(250);
  expect(projectRequests.some((url) => url.searchParams.get("window") === "today")).toBe(true);
  expect(projectRequests.some((url) => url.searchParams.get("window") === "all")).toBe(false);

  // Opening the merge dialog is the trigger.
  await page.locator(".project-row").first().getByRole("button", { name: "Merge" }).click();
  const dialog = page.locator(".project-merge-modal");
  await expect(dialog).toBeVisible();
  const select = dialog.locator("#project-merge-target");
  await expect(select).toBeDisabled();
  await expect(select.locator("option")).toHaveText(["Loading projects…"]);
  await expect.poll(() => projectRequests.filter((url) => url.searchParams.get("window") === "all").length).toBe(1);
  const allRequest = projectRequests.find((url) => url.searchParams.get("window") === "all");
  expect(allRequest.searchParams.get("page")).toBe("1");
  expect(allRequest.searchParams.get("page_size")).toBe("200");

  releaseTargets();
  await expect(select).toBeEnabled();
  // The source project is excluded from its own target list.
  await expect(select.locator("option")).toHaveText(["Select the target project", "/work/beta", "/work/gamma"]);

  // Closing and reopening reuses the loaded targets and does not duplicate the
  // request per render.
  await dialog.getByRole("button", { name: "Cancel" }).click();
  await expect(dialog).toHaveCount(0);
  await page.locator(".project-row").first().getByRole("button", { name: "Merge" }).click();
  await expect(dialog).toBeVisible();
  await expect(select).toBeEnabled();
  await expect(select.locator("option")).toHaveText(["Select the target project", "/work/beta", "/work/gamma"]);
});

// One heading layer per page. A page used to stack a group eyebrow ("监控")
// over the title over a description of the page, which repeated the sidebar and
// pushed the content down; the range control that used to sit in whichever
// panel happened to own it now sits at the right of the title.
test("every page has one heading layer and its range control in the header", async ({ page }) => {
  const WINDOWED = ["/overview", "/events", "/traces", "/channels?tab=usage", "/models?tab=usage"];
  // Data health reports the parse pipeline over every indexed trace, not a
  // window of traffic, so it deliberately has no range control. The model
  // square and the channel configuration tab are catalogues with no time
  // dimension either; only their usage tabs are windowed.
  const PLAIN = ["/models", "/channels", "/audit?tab=health", "/system", "/connect"];
  for (const route of [...WINDOWED, ...PLAIN]) {
    await page.goto(route);
    const header = page.locator(".page-header");
    await expect(header, `${route} has a page header`).toHaveCount(1);
    // Exactly one heading, and no eyebrow and no subtitle in the header. The
    // rail-group label that briefly sat above the title is gone for the same
    // reason the eyebrow before it was: the rail already marks where the reader
    // is, so a second name for the same thing was one more line to read.
    await expect(page.locator("h1"), `${route} has one page title`).toHaveCount(1);
    await expect(header.locator(".eyebrow, .page-header-subtitle"), `${route} stacks no second layer`).toHaveCount(0);
    await expect(header.locator(".page-header-eyebrow"), `${route} keeps the header one line`).toHaveCount(0);
    // One line means the title plus, at most, the page's own control cluster -
    // never a third block of text.
    expect(await header.evaluate((element) => element.children.length), `${route} keeps the title first`).toBeLessThanOrEqual(2);
    const range = header.getByRole("radiogroup");
    if (WINDOWED.includes(route)) {
      await expect(range, `${route} offers a time range in the header`).toHaveCount(1);
    } else {
      await expect(range, `${route} has no time range`).toHaveCount(0);
    }
    // The server timestamp chip that used to sit next to the title is gone.
    await expect(header.locator(".badge")).toHaveCount(0);
  }
});

/*
 * The palette is judged by numbers rather than by eye, because "light mode is
 * one flat sheet" is exactly the kind of thing an eye adapts to. Two properties
 * have to hold in both themes: a card is separated from the canvas it sits on,
 * and a border is separated from the card. The thresholds are just above the
 * gap that made the old light palette unreadable - a 9% hairline on white.
 */
test("both themes keep their surfaces and borders legible", async ({ page }) => {
  const seen = {};
  for (const scheme of ["light", "dark"]) {
    await page.emulateMedia({ colorScheme: scheme });
    await page.goto("/overview");
    await expect(page.locator('[data-slot="panel"]').first()).toBeVisible();
    seen[scheme] = await page.evaluate(() => {
      const toRgb = (colour) => {
        const { r, g, b } = window.__paint(colour);
        return [r, g, b];
      };
      const root = getComputedStyle(document.documentElement);
      const card = document.querySelector('[data-slot="panel"]');
      const cardStyle = getComputedStyle(card);
      return {
        canvas: toRgb(getComputedStyle(document.body).backgroundColor),
        card: toRgb(cardStyle.backgroundColor),
        border: toRgb(cardStyle.borderTopColor),
        text: toRgb(cardStyle.color),
        darkClass: document.documentElement.classList.contains("dark"),
      };
    });
    expect(seen[scheme].darkClass, `${scheme} selects the ${scheme} scales`).toBe(scheme === "dark");
  }
  // Sum of channel differences, which is enough to compare like with like.
  const gap = (a, b) => a.reduce((sum, value, index) => sum + Math.abs(value - b[index]), 0);
  for (const scheme of ["light", "dark"]) {
    const { canvas, card, border, text } = seen[scheme];
    for (const [name, value] of Object.entries({ canvas, card, border, text })) {
      expect(value, `${scheme} ${name} resolves to a real colour`).not.toBeNull();
    }
    expect(gap(card, canvas), `${scheme}: a card separates from the canvas`).toBeGreaterThanOrEqual(12);
    expect(gap(border, card), `${scheme}: a border separates from the card`).toBeGreaterThanOrEqual(45);
    expect(gap(text, card), `${scheme}: text separates from the card`).toBeGreaterThanOrEqual(300);
  }
});

// The three socket states are one glyph each, and the glyph says which one it
// is without a word beside it: the rail has the width for an icon and the
// tooltip carries the sentence.
test("the sidebar reports the socket state in one glyph", async ({ page, isMobile }) => {
  await page.goto("/overview");
  await openRail(page, isMobile);
  const status = page.locator(".realtime-indicator");
  await expect(status).toHaveCount(1);
  await expect(status).toHaveAttribute("aria-label", "Live push data");
  await expect(status).toHaveAttribute("data-status", "connected");
  await expect(status).toHaveAttribute("title", "Live push data");
  // One glyph, not an icon and a word.
  await expect(status).toHaveText("");
});

test("a socket that cannot stay open reports the retry, not the connection", async ({ page, isMobile }) => {
  await page.routeWebSocket(/\/api\/events\/ws/, (socket) => socket.close());
  await page.goto("/overview");
  await openRail(page, isMobile);
  const status = page.locator(".realtime-indicator");
  await expect(status).toHaveAttribute("data-status", "retrying");
  await expect(status).toHaveAttribute("aria-label", "Disconnected, reconnecting…");
});

// The speed column is one wrapping row of chips now. Stacked one per line it
// made the row twice as tall as the token column beside it.
test("the request row's latency chips sit on one wrapping line", async ({ page }) => {
  await page.goto("/traces");
  const stack = page.locator(".latency-metric-stack").first();
  await expect(stack).toBeVisible();
  const layout = await stack.evaluate((element) => {
    const style = getComputedStyle(element);
    return { direction: style.flexDirection, wrap: style.flexWrap };
  });
  expect(layout).toEqual({ direction: "row", wrap: "wrap" });

  const rows = async () => {
    const tops = await stack.locator(".latency-metric").evaluateAll((chips) =>
      chips.map((chip) => Math.round(chip.getBoundingClientRect().top)),
    );
    const counts = new Map();
    for (const top of tops) {
      counts.set(top, (counts.get(top) || 0) + 1);
    }
    return [...counts.values()];
  };

  // Wide enough for the four chips in one row, which is the difference from the
  // one-per-line stack they used to be. How wide "wide enough" is, though, is a
  // property of the font the renderer resolved rather than of the viewport: the
  // same four strings measure 407px in the fonts this repository is developed
  // against and 438px in DejaVu Sans, which is what a Linux CI runner resolves
  // the generic families to, while the column at 1920px is 426px. Pinning the
  // viewport therefore asserted that the runner's font was not 5% wider than the
  // developer's, and it failed on DejaVu by 13px. The viewport is grown until
  // the measured content fits instead: a wrapping row always gets there, and a
  // stack that is a column - the regression this test exists for - never does.
  for (const width of [1920, 2200, 2600, 3200]) {
    await page.setViewportSize({ width, height: 900 });
    await page.waitForTimeout(150);
    if ((await rows()).length === 1) {
      break;
    }
  }
  expect(await rows()).toEqual([4]);

  // Narrower, they wrap - and still fill each row rather than falling back to a
  // single column. Below 1100px the whole row stacks, so this width is the one
  // that exercises the wrap.
  await page.setViewportSize({ width: 1250, height: 900 });
  await page.waitForTimeout(150);
  const wrapped = await rows();
  // Fewer rows than chips, and at least one row holding two of them: that is
  // the difference from one chip per line.
  expect(wrapped.length).toBeGreaterThan(1);
  expect(wrapped.length).toBeLessThan(4);
  expect(Math.max(...wrapped)).toBeGreaterThan(1);
});

// A token total is a magnitude, not a count: 824018077 is 824M, and the exact
// figure stays in the hover.
test("the sessions panel scales its token total", async ({ page }) => {
  await page.goto("/traces?tab=sessions");
  const card = page.locator(".stat-card", { hasText: "Tokens" }).first();
  await expect(card.locator("strong")).toHaveText("824M");
  await expect(card).toHaveAttribute("title", "824,018,077");
});

// A button the app does not paint is painted by the browser: `appearance:
// button` draws the platform's own border and background, which is the grey
// slab and the outline the account panel was reported for.
test("the account panel's rows carry no native button chrome", async ({ page }) => {
  await page.goto("/overview");
  await page.getByRole("button", { name: "Account" }).first().click();
  // Every row, including the radio items: Radix renders those as buttons too,
  // it just overrides their role, and the native chrome is an element-wide
  // problem rather than a role-wide one.
  const panel = page.getByRole("dialog", { name: "Account" });
  const appearances = await panel.locator("button").evaluateAll((elements) =>
    elements.map((element) => getComputedStyle(element).appearance),
  );
  expect(appearances.length).toBeGreaterThanOrEqual(7);
  for (const [index, appearance] of appearances.entries()) {
    expect(appearance, `row ${index} keeps the native appearance`).toBe("none");
  }

  // The two rows that are actions rather than choices draw nothing of their
  // own: no border, and a transparent background until they are hovered.
  for (const name of ["Change password", "Sign out"]) {
    const chrome = await panel.getByRole("button", { name }).evaluate((element) => {
      const style = getComputedStyle(element);
      return { border: style.borderTopWidth, background: style.backgroundColor };
    });
    expect(chrome, `${name} still draws native chrome`).toEqual({ border: "0px", background: "rgba(0, 0, 0, 0)" });
  }
});

// The dynamic half of the system page is a chart fed by the server's own
// samples: the host response carries the trend and the realtime tick is what
// makes the open tab fetch the next point.
test("the host panel draws the utilisation trend, the throughput trend and two rings", async ({ page }) => {
  await page.goto("/system");
  // CPU and memory share a chart because they share a unit; throughput does not,
  // so it is a second chart rather than a second y-axis.
  const charts = page.locator(".line-chart-card");
  await expect(charts).toHaveCount(2);
  await expect(charts.first().locator(".recharts-line")).toHaveCount(2);
  await expect(page.getByText("CPU usage", { exact: true }).first()).toBeVisible();
  await expect(page.getByText("Memory", { exact: true }).first()).toBeVisible();
  await expect(page.getByText("The server samples every 5 seconds while this page is open")).toBeVisible();

  // The throughput chart plots the rates the host endpoint reports, and the
  // history carries them so the line has a shape rather than a single point.
  const network = charts.last();
  await expect(network.locator(".recharts-line")).toHaveCount(2);
  await expect(page.getByText("Rx rate", { exact: true }).first()).toBeVisible();
  await expect(page.getByText("Tx rate", { exact: true }).first()).toBeVisible();

  // The ring folds the two mounts on the same device, so the machine reads
  // 70 GiB of 150 GiB rather than counting the container layer twice.
  const donut = page.locator(".system-gauge--disk .usage-donut");
  await expect(donut).toBeVisible();
  // The formatter separates the number from the sign with a non-breaking space.
  await expect(donut.locator(".usage-donut-center strong")).toContainText("46.7");
  await expect(donut.locator(".usage-donut-center span")).toHaveText("70.0 GiB / 150 GiB");
  await expect(donut.locator(".recharts-pie-sector")).toHaveCount(2);
});

test("the system page does not report thread or handle counts", async ({ page }) => {
  // Neither the merged runtime tab nor the old server address brings back the
  // process internals that were deliberately dropped.
  for (const tab of ["", "?tab=server"]) {
    await page.goto(`/system${tab}`);
    await expect(page.getByRole("heading", { name: "System" })).toBeVisible();
    await expect(page.getByText("Threads", { exact: true })).toHaveCount(0);
    await expect(page.getByText("Open FDs", { exact: true })).toHaveCount(0);
  }
});

// The chart is live because of the topic, not because of a timer: the server
// says the host sample changed, the page refetches, and the ring grows. This
// drives the socket by hand, so a broken topic or a missing registry entry fails
// here rather than in a reader's browser.
test("a pushed sample adds a point to the system chart", async ({ page }) => {
  let samples = 3;
  await page.route("**/api/system/host", (route) => {
    const payload = systemHostPayload();
    payload.history = payload.history.slice(0, samples);
    return route.fulfill({ json: payload });
  });

  let socket = null;
  await page.routeWebSocket(/\/api\/events\/ws/, (mock) => {
    socket = mock;
  });

  await page.goto("/system");
  const line = page.locator(".recharts-line-curve").first();
  await expect(line).toBeVisible();
  // A monotone series draws with cubic segments rather than straight lines, so
  // the segment count is every move or curve in the path.
  const segments = async () => ((await line.getAttribute("d"))?.match(/[LC]/g) || []).length;
  const before = await segments();

  await expect.poll(() => socket !== null).toBe(true);
  samples = 6;
  socket.send(JSON.stringify({ topic: "system" }));

  await expect.poll(segments, { timeout: 8_000 }).toBeGreaterThan(before);
});

// The system page grew two charts, and a chart is the easiest thing on a page to
// let past the viewport: the ring and the trend both have to fit the phone.
test("the system page's charts fit the viewport", async ({ page }) => {
  for (const viewport of [{ width: 1440, height: 900 }, { width: 390, height: 844 }]) {
    await page.setViewportSize(viewport);
    await page.goto("/system");
    await expect(page.locator(".usage-donut").first()).toBeVisible();
    const overflow = await page.evaluate(() => document.documentElement.scrollWidth - window.innerWidth);
    expect(overflow, `the ${viewport.width}px layout overflows`).toBeLessThanOrEqual(1);
  }
});

// The request row is a table now: the route (provider, upstream and routing
// context) has its own column, the model name links to the model page, and the
// tag group keeps only the protocol and the exceptions worth interrupting a
// scan for. The session id lives in its own column and the happy-path parse
// status draws nothing.
test("a request row shows the protocol, the target and the exceptions only", async ({ page }) => {
  await page.goto("/traces");
  const row = page.locator(".trace-row").first();
  await expect(row).toBeVisible();

  // trace-routed: provider openai, upstream openai-primary, no exchange kind, no
  // observation, not streaming. One tag for the surface; the target lives in
  // the route column with links to its upstream, channel and routing contexts.
  await expect(row.locator(".trace-tag-group .inline-tag")).toHaveText(["resp"]);
  await expect(row.getByTitle("openai · openai-primary")).toHaveCount(1);
  await expect(row.locator(".trace-route-upstream")).toHaveText("openai-primary");
  await expect(row.locator(".trace-route-upstream")).toHaveAttribute("href", "/upstreams/openai-primary?model=gpt-5");
  await expect(row.locator(".trace-route-channel")).toHaveAttribute("href", "/channels?q=openai");
  await expect(row.locator(".trace-route-routing")).toHaveAttribute("href", "/routing");
  await expect(row.locator(".trace-model-name")).toHaveAttribute("href", "/models/gpt-5");

  // The session tag is gone (the id has its own column), and so is the
  // happy-path parse tag.
  await expect(row.getByText("Sessions", { exact: true })).toHaveCount(0);
  await expect(row.getByText("parsed", { exact: true })).toHaveCount(0);

  // A streaming row still says so. The streaming fixture is the third row, and
  // it carries a session id too, which no longer gets a tag of its own: the
  // protocol and the stream.
  const streaming = page.locator(".trace-row").nth(2);
  await expect(streaming.locator(".trace-tag-group .inline-tag")).toHaveText(["resp", "stream"]);
  await expect(streaming.locator(".trace-route-upstream")).toHaveText("openai-primary");
});

// The rail carries the running version and a link to the repository, which is
// what most consoles of this kind put at the foot of their navigation. The href
// is the assertion that matters: it comes from /api/about, so a hard-coded or
// drifted URL would show up here rather than as a dead link in production.
test("the rail carries the version and the repository link", async ({ page, isMobile }) => {
  await page.goto("/overview");
  await expect(page.getByRole("heading", { name: "Overview" })).toBeVisible();
  await openRail(page, isMobile);

  await expect(page.getByRole("link", { name: "Open the About page" })).toHaveAttribute("href", "/about");

  const repository = page.getByRole("link", { name: "Open the repository on GitHub" });
  await expect(repository).toHaveAttribute("href", "https://github.com/kingfs/Trajecta");
  await expect(repository).toHaveAttribute("target", "_blank");

  // The version text is the first thing the narrow rail gives up, so it is only
  // asserted where there is a column to draw it in.
  if (!isMobile) {
    await expect(page.getByRole("link", { name: "Open the About page" })).toContainText("v3.3.1-2-g4e766d6");
  }
});

test("the About page reports the build and opens the release check only on request", async ({ page }) => {
  await page.goto("/about");
  await expect(page.getByRole("heading", { name: "About", exact: true })).toBeVisible();
  // Scoped to the content column: the rail footer also carries the version, and
  // on a narrow viewport that copy is hidden, so an unscoped `.first()` would
  // pick the invisible one.
  const content = page.locator("#main-content");
  await expect(content.getByText("v3.3.1-2-g4e766d6").first()).toBeVisible();
  await expect(content.getByText("Go version", { exact: true })).toBeVisible();
  await expect(content.getByText("go1.26.5", { exact: true })).toBeVisible();
  await expect(content.getByText("Platform", { exact: true })).toBeVisible();
  await expect(content.getByText("linux/amd64", { exact: true })).toBeVisible();

  // The version string already embeds the release tag and commit; showing them
  // as separate cells duplicated the same identity. Branch and license remain
  // out of the page's fact row.
  await expect(content.getByText("Commit", { exact: true })).toHaveCount(0);
  await expect(content.getByText("Tag", { exact: true })).toHaveCount(0);
  await expect(content.getByText("4e766d6", { exact: true })).toHaveCount(0);
  await expect(content.getByText("v3.3.1", { exact: true })).toHaveCount(0);
  await expect(content.getByText("Branch")).toHaveCount(0);
  await expect(content.getByText("License")).toHaveCount(0);
  await expect(page.locator(".about-badges")).toHaveCount(0);

  // Every project link the API published, which is the half of the page a
  // reader arrives for when something is wrong.
  await expect(page.getByRole("link", { name: /GitHub repository/ })).toHaveAttribute("href", "https://github.com/kingfs/Trajecta");
  await expect(page.getByRole("link", { name: /Issues/ })).toHaveAttribute("href", "https://github.com/kingfs/Trajecta/issues");
  await expect(page.getByRole("link", { name: /Documentation/ })).toHaveAttribute("href", "https://github.com/kingfs/Trajecta/tree/main/docs");

  // The check is user-initiated: opening the page must not have asked, and the
  // result section no longer sits on the page repeating the running version.
  expect(releaseCheckReads, "the page asks for a release on its own").toEqual([]);
  await expect(page.getByRole("heading", { name: "Version updates" })).toHaveCount(0);

  await page.getByRole("button", { name: "Check for updates" }).click();
  await expect(page.getByRole("dialog")).toBeVisible();
  await expect(page.getByText("Version v9.9.9 is available")).toBeVisible();
  await expect(page.getByText("Running")).toBeVisible();
  await expect(page.getByText("Latest")).toBeVisible();
  expect(releaseCheckReads.length).toBe(1);
});

// The release card used to have its own no-release state; the dialog keeps that
// answer without putting the result back on the page.
test("the About page says when the project has no release yet", async ({ page }) => {
  await page.route("**/api/version/latest", (route) =>
    route.fulfill({
      json: {
        ...releaseCheckPayload(),
        status: "no_release",
        latest_version: "",
        latest_name: "",
        release_url: "",
        notes: "",
        error: "this project has not published a GitHub release yet",
      },
    }),
  );

  await page.goto("/about");
  await page.getByRole("button", { name: "Check for updates" }).click();
  await expect(page.getByRole("dialog")).toBeVisible();
  await expect(page.getByText("No GitHub release yet")).toBeVisible();
  await expect(page.getByText("This project has not published a GitHub release")).toBeVisible();
  await expect(page.getByRole("dialog").getByRole("link", { name: "Releases" })).toHaveAttribute(
    "href",
    "https://github.com/kingfs/Trajecta/releases",
  );
});


// The identity block and the project links are the two things a reader comes to
// this page for, and both are easy to render invisibly - a gradient that does
// not resolve, a pill with no border, a link list collapsed to nothing.
test("the About page draws its identity block and every project link", async ({ page }) => {
  await page.goto("/about");
  await expect(page.getByRole("heading", { name: "About", exact: true })).toBeVisible();

  const mark = page.locator(".about-mark");
  await expect(mark).toBeVisible();
  await expect(mark).toHaveText("T");
  // Filled rather than an outline: a transparent background and no image means
  // the mark's fill failed to resolve and the letter is sitting on the bare card.
  const markPaint = await mark.evaluate((node) => {
    const style = getComputedStyle(node);
    return { image: style.backgroundImage, color: style.backgroundColor };
  });
  expect(markPaint.image !== "none" || markPaint.color !== "rgba(0, 0, 0, 0)").toBe(true);

  // Repository, releases, issues, documentation.
  await expect(page.locator(".about-link")).toHaveCount(4);
  await expect(page.locator(".about-link").first()).toHaveCSS("border-radius", "999px");

  // One copy in the content column: the fact row. (The rail footer is a second,
  // which is why this is scoped to #main-content.)
  await expect(page.locator("#main-content").getByText("v3.3.1-2-g4e766d6")).toHaveCount(1);
});

// The page is a grid of values, and several of them - the build date, the commit
// hash - have no space to break at. Widening the document is how that goes
// wrong, and it only shows up at a narrow width.
test("the About page does not widen the document", async ({ page, isMobile }) => {
  await page.goto("/about");
  await expect(page.getByRole("heading", { name: "About", exact: true })).toBeVisible();

  const overflow = await page.evaluate(
    () => document.documentElement.scrollWidth - document.documentElement.clientWidth,
  );
  expect(overflow, `the document overflows by ${overflow}px at ${isMobile ? "mobile" : "desktop"} width`).toBeLessThanOrEqual(1);
});

// The footer is a new row inside the rail's account block. The rail is a fixed
// width and clips its contents, so a footer wider than the rail reads as a
// rendering fault rather than as a control.
test("the rail footer stays inside the rail", async ({ page, isMobile }) => {
  test.skip(isMobile, "there is no rail on a phone; the footer is in the drawer");
  await page.goto("/overview");
  await expect(page.getByRole("heading", { name: "Overview" })).toBeVisible();

  const footer = page.locator(".nav-footer");
  await expect(footer).toBeVisible();
  const railBox = await page.locator(".app-sidebar").boundingBox();
  const footerBox = await footer.boundingBox();
  expect(footerBox.x).toBeGreaterThanOrEqual(railBox.x - 1);
  expect(footerBox.x + footerBox.width).toBeLessThanOrEqual(railBox.x + railBox.width + 1);
});

// The foot of the rail is one row: the build, the socket state and the
// repository link. Stacked, the socket's single glyph cost a whole extra row and
// the block read as a gap rather than a footer, so all three share a line.
test("the rail footer keeps the build, the socket state and the repository on one row", async ({ page, isMobile }) => {
  await page.goto("/overview");
  await expect(page.getByRole("heading", { name: "Overview" })).toBeVisible();
  await openRail(page, isMobile);

  const footer = page.locator(".nav-footer");
  await expect(footer.locator(".realtime-indicator")).toHaveCount(1);
  const height = await footer.evaluate((element) => element.getBoundingClientRect().height);
  expect(height, "the footer is one line tall, not a column of rows").toBeLessThanOrEqual(30);

  const rows = await Promise.all(
    [".nav-version", ".realtime-indicator", ".nav-github"].map(async (selector) => {
      const box = await footer.locator(selector).boundingBox();
      return box.y + box.height / 2;
    }),
  );
  // Same line: every glyph's vertical centre is within a pixel of the others'.
  for (const centre of rows.slice(1)) {
    expect(Math.abs(centre - rows[0]), "all three glyphs share a baseline").toBeLessThanOrEqual(1);
  }
});

// The narrow viewport gets the collapsed rail by media query, and the toggle that
// gets there on a desktop is hidden. Both are the same 72px column, so the same
// three glyphs have to survive in it, side by side and unpadded.
test("the collapsed rail keeps the three footer glyphs on one row", async ({ page, isMobile }) => {
  test.skip(isMobile, "the narrow viewport is already the collapsed rail");
  await page.goto("/overview");
  await expect(page.getByRole("heading", { name: "Overview" })).toBeVisible();

  const footer = page.locator(".nav-footer");
  await page.getByRole("button", { name: "Collapse sidebar" }).click();
  await expect(page.getByRole("link", { name: "Open the About page" })).toBeVisible();
  await expect(page.getByRole("link", { name: "Open the repository on GitHub" })).toBeVisible();
  await expect(page.locator(".realtime-indicator")).toBeVisible();

  const rail = await page.locator(".app-sidebar").boundingBox();
  const box = await footer.boundingBox();
  expect(box.x).toBeGreaterThanOrEqual(rail.x - 1);
  expect(box.x + box.width).toBeLessThanOrEqual(rail.x + rail.width + 1);

  // Three 18px glyphs inside the 56px of content the 72px column leaves: each one
  // has to stay inside the rail rather than being clipped by its overflow.
  for (const selector of [".nav-version", ".realtime-indicator", ".nav-github"]) {
    const glyph = await page.locator(selector).boundingBox();
    expect(glyph.x, `${selector} starts inside the rail`).toBeGreaterThanOrEqual(rail.x - 1);
    expect(glyph.x + glyph.width, `${selector} ends inside the rail`).toBeLessThanOrEqual(rail.x + rail.width + 1);
  }
});
