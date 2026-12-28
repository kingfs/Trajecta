import { expect, test } from "@playwright/test";

// On a phone the rail lives in a drawer behind the bar's menu button; a test
// that reaches for rail chrome opens it first.
async function openRail(page, isMobile) {
  if (!isMobile) {
    return;
  }
  await page.getByRole("button", { name: "Primary navigation" }).click();
  await expect(page.getByRole("dialog", { name: "Primary navigation" })).toBeVisible();
}

// The channel page's auto-detection surface: the terminology rename, the
// simplified create form, the computed interface chips, the per-model detect
// action, the enable-triggered detect and the channel-wide detect. Every
// endpoint the page reads or writes is mocked, and the captured detect requests
// are asserted directly so "the button calls the right thing with the right
// body" is proven rather than inferred from the DOM.
let detectRequests = [];

function interfaceObject(overrides = {}) {
  return {
    chat_completions: false,
    native_responses: false,
    responses_via_chat: false,
    messages: false,
    generate_content: false,
    ...overrides,
  };
}


const CHANNEL_DEFAULTS = {
  description: "",
  api_type: "chat_completions",
  plugin_enabled: true,
  protocol_family: "openai_compatible",
  routing_profile: "openai_default",
  secret_storage_mode: "encrypted-local",
  proxy: { enabled: false, http_proxy: "", https_proxy: "", no_proxy: "" },
  enabled: true,
  priority: 100,
  weight: 1,
  capacity_hint: 1,
  model_discovery: "list_models",
  model_count: 0,
  enabled_model_count: 0,
};

function fullChannel(channel = {}) {
  return {
    ...CHANNEL_DEFAULTS,
    created_at: new Date().toISOString(),
    updated_at: new Date().toISOString(),
    ...channel,
  };
}

function channelListPayload() {
  return {
    refreshed_at: new Date().toISOString(),
    items: [
      fullChannel({
        id: "openai-primary",
        name: "OpenAI Primary",
        provider_preset: "openai",
        source: "manual",
        enabled: true,
        mode: "proxy",
        base_url: "https://api.openai.example/v1",
        model_count: 3,
        enabled_model_count: 2,
        summary: usageSummary({ request_count: 12, failed_request: 1, total_tokens: 23000, success_rate: 90 }),
        trends: [
          {
            time: "2026-12-24T00:00:00.000Z",
            request_count: 4,
            failed_request: 0,
            missing_usage_request: 0,
            total_tokens: 7000,
            model_count: 1,
            rpm: 4,
            tpm: 7000,
            avg_ttft_ms: 120,
            avg_duration_ms: 800,
          },
          {
            time: "2026-12-24T01:00:00.000Z",
            request_count: 8,
            failed_request: 1,
            missing_usage_request: 0,
            total_tokens: 16000,
            model_count: 1,
            rpm: 8,
            tpm: 16000,
            avg_ttft_ms: 160,
            avg_duration_ms: 1200,
          },
        ],
        last_probe_status: "success",
      }),
    ],
  };
}

function channelDetailPayload() {
  return fullChannel({
    id: "openai-primary",
    name: "OpenAI Primary",
    provider_preset: "openai",
    source: "manual",
    enabled: true,
    mode: "proxy",
    api_type: "chat_completions",
    protocol_family: "openai_compatible",
    base_url: "https://api.openai.example/v1",
    secret_storage_mode: "encrypted-local",
    api_key_hint: "sk-...test",
    headers: {},
    model_count: 3,
    enabled_model_count: 2,
    summary: usageSummary({ request_count: 12, failed_request: 1, missing_usage_request: 0, total_tokens: 23000, success_rate: 90 }),
    trends: [],
    recent_failures: [],
    recent_probe_runs: [],
    models_usage: [
      {
        channel_id: "openai-primary",
        channel_name: "OpenAI Primary",
        model: "gpt-5",
        enabled: true,
        channel_enabled: true,
        available: true,
        state: "unverified",
        routable: true,
        source: "manual",
        summary: usageSummary(),
        interfaces: interfaceObject({ chat_completions: true, native_responses: true }),
      },
      {
        channel_id: "openai-primary",
        channel_name: "OpenAI Primary",
        model: "gpt-4.1",
        enabled: true,
        channel_enabled: true,
        available: true,
        state: "unverified",
        routable: true,
        source: "manual",
        summary: usageSummary(),
        interfaces: interfaceObject({ chat_completions: true, responses_via_chat: true, messages: true }),
      },
      {
        // Discovered but disabled, and never detected: the card shows the
        // unknown chip until the operator enables it.
        channel_id: "openai-primary",
        channel_name: "OpenAI Primary",
        model: "gpt-new",
        enabled: false,
        channel_enabled: true,
        available: false,
        state: "disabled",
        routable: true,
        source: "discovered",
        summary: usageSummary(),
        interfaces: interfaceObject({}),
      },
    ],
  });
}

function modelDetailPayload() {
  return {
    model: {
      model: "gpt-5",
      display_name: "gpt-5",
      provider_count: 1,
      channel_count: 2,
      enabled_channel_count: 2,
      channels: ["openai-primary", "backup-channel"],
      summary: usageSummary({ request_count: 12 }),
      today: usageSummary({ request_count: 4 }),
    },
    trends: [],
    facts: undefined,
    available_channel_count: 2,
    refreshed_at: new Date().toISOString(),
    window: "24h",
    channels: [
      {
        channel_id: "openai-primary",
        channel_name: "OpenAI Primary",
        model: "gpt-5",
        source: "manual",
        enabled: true,
        channel_enabled: true,
        available: true,
        state: "unverified",
        routable: true,
        interfaces: interfaceObject({ chat_completions: true, native_responses: true }),
        supports_responses: true,
        supports_chat_completions: true,
        summary: usageSummary({ request_count: 10 }),
      },
      {
        channel_id: "backup-channel",
        channel_name: "Backup",
        model: "gpt-5",
        source: "manual",
        enabled: true,
        channel_enabled: true,
        available: true,
        state: "unverified",
        routable: true,
        interfaces: interfaceObject({ chat_completions: true, responses_via_chat: true }),
        summary: usageSummary({ request_count: 2 }),
      },
    ],
  };
}

function detectPayload(body) {
  const now = new Date().toISOString();
  const base = {
    channel_id: body.channel_id,
    overwrite: body.overwrite === true,
    duration_ms: 210,
    started_at: now,
    completed_at: now,
    warnings: [],
  };
  if (!body.model) {
    // Detect-all: one item per enabled model.
    return {
      ...base,
      items: [
        {
          model: "gpt-5",
          wire_model: "gpt-5",
          protocol_family: "openai_compatible",
          protocols: [{ protocol: "chat_completions", status: "ok", http_status: 200, latency_ms: 120 }],
          applied: { supports_chat_completions: true, supports_responses: true },
          skipped_reason: "",
        },
        {
          model: "gpt-4.1",
          wire_model: "gpt-4.1",
          protocol_family: "openai_compatible",
          protocols: [{ protocol: "chat_completions", status: "ok", http_status: 200, latency_ms: 90 }],
          applied: { supports_chat_completions: true, supports_responses: false },
          skipped_reason: "",
        },
      ],
    };
  }
  return {
    ...base,
    items: [
      {
        model: body.model,
        wire_model: body.model,
        protocol_family: "openai_compatible",
        protocols: [
          { protocol: "chat_completions", status: "ok", method: "POST", path: "/v1/chat/completions", http_status: 200, latency_ms: 120 },
          { protocol: "responses", status: "endpoint_not_supported", method: "POST", path: "/v1/responses", http_status: 404, latency_ms: 14 },
        ],
        applied: { supports_chat_completions: true, supports_responses: false },
        skipped_reason: body.model === "gpt-new" ? "model has no detectable interface" : "",
      },
    ],
  };
}

test.beforeEach(async ({ page }) => {
  detectRequests = [];
  // The smoke suite's convention: the console defaults to Chinese, so pin the
  // language the English assertions are written in.
  await page.addInitScript(() => {
    window.localStorage.setItem("trajecta.monitor.language", "en");
  });
  await page.routeWebSocket(/\/api\/events\/ws/, () => {
    // A socket that stays open and silent; the console reconnects otherwise.
  });
  await page.route("**/api/**", async (route) => {
    const url = new URL(route.request().url());
    const path = url.pathname;
    const method = route.request().method();

    if (path === "/api/auth/status") {
      return route.fulfill({ json: { auth_required: false } });
    }
    if (path === "/api/events/summary") {
      return route.fulfill({ json: { unread: 0, total: 0, by_severity: {} } });
    }
    if (path === "/api/channels" && method === "GET") {
      return route.fulfill({ json: channelListPayload() });
    }
    if (path === "/api/channels" && method === "POST") {
      return route.fulfill({ json: channelDetailPayload() });
    }
    if (path === "/api/channels/openai-primary" && method === "GET") {
      return route.fulfill({ json: channelDetailPayload() });
    }
    if (path === "/api/channels/openai-primary" && method === "PATCH") {
      return route.fulfill({ json: { ...channelDetailPayload(), ...route.request().postDataJSON() } });
    }
    if (path === "/api/channels/openai-primary/models/gpt-new" && method === "PATCH") {
      return route.fulfill({ json: { model: "gpt-new", enabled: route.request().postDataJSON().enabled, source: "discovered" } });
    }
    if (path === "/api/provider-presets") {
      return route.fulfill({
        json: {
          items: ["openai"],
          presets: [{ id: "openai", protocol_family: "openai_compatible", routing_profile: "openai_default", allowed_profiles: ["openai_default"] }],
          defaults: { protocol_families: ["openai_compatible"], routing_profiles: ["openai_default"], model_discovery: ["list_models"] },
        },
      });
    }
    if (path === "/api/provider-model-detect" && method === "POST") {
      const body = route.request().postDataJSON();
      detectRequests.push(body);
      // The channel already owns the credential; a detect request must never
      // carry it.
      expect(JSON.stringify(body)).not.toContain("sk-test-secret");
      expect(JSON.stringify(body)).not.toMatch(/api[_-]?key|authorization/i);
      return route.fulfill({ json: detectPayload(body) });
    }
    if (path === "/api/models/gpt-5" && method === "GET") {
      return route.fulfill({ json: modelDetailPayload() });
    }
    if (path === "/api/models/gpt-5/spec-lookup") {
      return route.fulfill({ json: {} });
    }
    // Any other read (sidebar counts and the like) answers an empty payload so
    // the page under test is the only thing the assertions can see.
    return route.fulfill({ json: {} });
  });
});

test("channels use channel terminology and a two-mode create form", async ({ page, isMobile }) => {
  await page.goto("/channels");
  await expect(page.getByRole("heading", { name: "Channels", exact: true })).toBeVisible();
  // The default tab is channel configuration: no time window, no analytics.
  await expect(page.getByRole("tab", { name: "Channel configuration" })).toHaveAttribute("aria-selected", "true");
  await expect(page.getByRole("tab", { name: "Live usage" })).toBeVisible();
  await expect(page.getByRole("radiogroup", { name: "Channel analytics window" })).toHaveCount(0);
  await openRail(page, isMobile);
  await expect(page.getByRole("link", { name: "Channels", exact: true }).first()).toBeVisible();
  if (isMobile) {
    // The drawer is a modal overlay; close it before reaching into the page.
    await page.keyboard.press("Escape");
    await expect(page.getByRole("dialog", { name: "Primary navigation" })).toHaveCount(0);
  }
  await expect(page.getByRole("button", { name: "New channel" })).toBeVisible();

  await page.getByRole("button", { name: "New channel" }).click();
  await expect(page.getByRole("heading", { name: "Create channel" })).toBeVisible();
  const dialog = page.locator(".provider-create-modal");
  // Two explicit modes: a built-in provider whose endpoint is already known,
  // and a fully custom channel whose base URL and protocols the operator sets.
  await expect(page.getByRole("tab", { name: "Official providers" })).toHaveAttribute("aria-selected", "true");
  await expect(page.getByRole("tab", { name: "Custom channel" })).toBeVisible();
  await expect(dialog.getByLabel("Name")).toBeVisible();
  await expect(dialog.getByLabel("API key")).toBeVisible();
  await expect(dialog.getByRole("switch", { name: "Enabled" })).toBeVisible();
  await expect(dialog.getByLabel("Models")).toBeVisible();
  await expect(dialog.getByText("Built-in providers")).toBeVisible();
  // The official mode does not ask for a URL in the primary form; the catalog
  // supplies it and Advanced options can override it.
  await expect(dialog.getByLabel("Base URL")).toHaveCount(0);

  await dialog.getByRole("tab", { name: "Custom channel" }).click();
  await expect(dialog.getByRole("tab", { name: "Custom channel" })).toHaveAttribute("aria-selected", "true");
  await expect(dialog.getByLabel("Base URL")).toBeVisible();
  await expect(dialog.getByLabel("API key")).toBeVisible();
  await expect(dialog.getByRole("group", { name: "Supported protocols" })).toBeVisible();
  // Custom channels carry no separate protocol-family picker: the checked
  // protocols are the configuration of record.
  await expect(dialog.getByLabel("Protocol family")).toHaveCount(0);
  await expect(dialog.getByLabel("Chat Completions")).toBeVisible();
  await expect(dialog.getByLabel("Responses")).toBeVisible();
  await expect(dialog.getByLabel("Anthropic Messages")).toBeVisible();
  await expect(dialog.getByLabel("Gemini generateContent")).toBeVisible();
  await expect(dialog.getByLabel("Models")).toBeVisible();
  await expect(dialog.getByRole("switch", { name: "Enabled" })).toBeVisible();
});

test("custom channel create sends manual protocols and models", async ({ page }) => {
  await page.goto("/channels");
  await page.getByRole("button", { name: "New channel" }).click();
  const dialog = page.locator(".provider-create-modal");
  await dialog.getByRole("tab", { name: "Custom channel" }).click();
  await dialog.getByLabel("Name").fill("My custom provider");
  await dialog.getByLabel("Base URL").fill("https://custom.example/v1");
  await dialog.getByLabel("API key").fill("sk-custom");
  // Start from Chat only; switch to Anthropic Messages to prove the manual
  // protocol selection reaches the create payload.
  await dialog.getByLabel("Chat Completions").uncheck();
  await dialog.getByLabel("Anthropic Messages").check();
  await dialog.getByLabel("Models").fill("custom-a\ncustom-b");
  const requestPromise = page.waitForRequest(
    (request) => request.method() === "POST" && new URL(request.url()).pathname === "/api/channels",
  );
  await dialog.getByRole("button", { name: "Create channel" }).click();
  const body = (await requestPromise).postDataJSON();
  expect(body.provider_preset).toBe("");
  expect(body.base_url).toBe("https://custom.example/v1");
  expect(body.api_key).toBe("sk-custom");
  // The API surface is derived from the checked protocols: Messages only means
  // an anthropic_messages channel with the anthropic routing profile.
  expect(body.protocol_family).toBe("anthropic_messages");
  expect(body.api_type).toBe("messages");
  expect(body.routing_profile).toBe("anthropic_default");
  expect(body.models).toEqual(["custom-a", "custom-b"]);
  expect(body.capabilities.messages).toBe(true);
  expect(body.capabilities.chat_completions).toBe(false);
  await expect(page).toHaveURL(/channels\/openai-primary/);
});

test("channel detail shows interface chips, detects one model and auto-detects on enable", async ({ page }) => {
  await page.goto("/channels/openai-primary");
  await expect(page.getByRole("heading", { name: "OpenAI Primary" })).toBeVisible();

  // Header union over the enabled models: chat + native Responses from gpt-5,
  // local Responses from gpt-4.1.
  const headerChips = page.locator(".detail-title-block .channel-interface-chips");
  await expect(headerChips).toContainText("Chat Completions");
  await expect(headerChips).toContainText("Native Responses");
  await expect(headerChips).toContainText("Responses via local runtime");

  // Per-model chips, and the unknown chip for a never-detected model.
  const gpt5Card = page.locator(".provider-model-card").filter({ hasText: "gpt-5" }).first();
  await expect(gpt5Card.locator(".channel-interface-chips")).toContainText("Native Responses");
  const gptNewCard = page.locator(".provider-model-card").filter({ hasText: "gpt-new" }).first();
  await expect(gptNewCard.locator(".channel-interface-chips")).toContainText("Interface not detected");

  // Switching a model on triggers the fill-only detect after the PATCH. This
  // runs before any action that raises a toast: on the mobile viewport a
  // bottom toast can cover the card and swallow the click.
  const detectAfterEnable = page.waitForRequest(
    (request) =>
      request.method() === "POST" &&
      new URL(request.url()).pathname === "/api/provider-model-detect" &&
      request.postDataJSON()?.model === "gpt-new" &&
      request.postDataJSON()?.overwrite === false,
  );
  await page.getByRole("switch", { name: "gpt-new enabled" }).click();
  assertDetectBody((await detectAfterEnable).postDataJSON(), { channel_id: "openai-primary", model: "gpt-new", overwrite: false });

  // The toolbar action detects every enabled model with only the channel id.
  const detectAllRequest = page.waitForRequest(
    (request) => request.method() === "POST" && new URL(request.url()).pathname === "/api/provider-model-detect" && !request.postDataJSON()?.model,
  );
  await page.getByRole("button", { name: "Detect interfaces of enabled models" }).click();
  const detectAllBody = (await detectAllRequest).postDataJSON();
  assertDetectBody(detectAllBody, { channel_id: "openai-primary", overwrite: false });
  expect("model" in detectAllBody).toBe(false);
  const notifications = page.getByRole("region", { name: /Notifications/ });
  await expect(notifications).toContainText("applied");
  await expect(page.locator("[data-sonner-toast]")).toHaveCount(0, { timeout: 10_000 });

  // Explicit per-model detect: overwrite=true, and the result is inline.
  await gpt5Card.getByRole("button", { name: "Detect interfaces for gpt-5" }).click();
  await expect.poll(() => detectRequests.some((body) => body.model === "gpt-5" && body.overwrite === true)).toBe(true);
  assertDetectBody(detectRequests.findLast((body) => body.model === "gpt-5" && body.overwrite === true), {
    channel_id: "openai-primary",
    model: "gpt-5",
    overwrite: true,
  });
  const detectStatus = gpt5Card.getByRole("status");
  await expect(detectStatus).toBeVisible();
  await expect(detectStatus).toContainText("Interface detection");
  await expect(detectStatus).toContainText("1 applied");
  await expect(detectStatus).toContainText("Overwrites existing interface flags");
  await expect(detectStatus).toContainText("Chat Completions · 120 ms");
  await expect(detectStatus).toContainText("Responses · 14 ms · 404 endpoint not supported");
});

test("model detail shows interface chips, re-detects, and hides the tri-state overrides", async ({ page }) => {
  await page.goto("/models/gpt-5");
  await expect(page.getByRole("heading", { name: "gpt-5" })).toBeVisible();

  const primaryCard = page.locator(".model-config-card").filter({ hasText: "openai-primary" }).first();
  await expect(primaryCard.locator(".channel-interface-chips").first()).toContainText("Native Responses");

  // The tri-state overrides are a disclosure, collapsed by default.
  await expect(primaryCard.getByLabel("Responses")).toHaveCount(0);
  await expect(primaryCard.getByRole("button", { name: "Advanced overrides (rarely changed)" })).toBeVisible();
  await primaryCard.getByRole("button", { name: "Advanced overrides (rarely changed)" }).click();
  await expect(primaryCard.getByText("These tri-state values override what auto-detection wrote. Keep them at inherit unless a model needs a manual correction.")).toBeVisible();
  await expect(primaryCard.getByLabel("Responses")).toBeVisible();

  // Re-detect writes this model's interfaces on this one channel.
  await primaryCard.getByRole("button", { name: "Re-detect interfaces openai-primary" }).click();
  await expect.poll(() => detectRequests.length).toBeGreaterThan(0);
  assertDetectBody(detectRequests.at(-1), { channel_id: "openai-primary", model: "gpt-5", overwrite: true });
  await expect(primaryCard.getByRole("status")).toContainText("Interface detection");
});

test("saving the image input refreshes the model page badge", async ({ page }) => {
  // Start unset (auto) and let the specific PATCH mutate the GET payload so
  // the assertion can tell a real refresh from the card's local form state.
  let imageSupported = null;
  const modelDetailWithImage = () => {
    const payload = modelDetailPayload();
    const channel = { ...payload.channels[0] };
    if (imageSupported === null) {
      delete channel.supports_image;
    } else {
      channel.supports_image = imageSupported;
    }
    payload.channels[0] = channel;
    return payload;
  };
  await page.route(/\/api\/models\/gpt-5(?:\?.*)?$/, async (route) => {
    if (route.request().method() !== "GET") {
      return route.fallback();
    }
    return route.fulfill({ json: modelDetailWithImage() });
  });
  await page.route("**/api/channels/openai-primary/models/gpt-5", async (route) => {
    if (route.request().method() !== "PATCH") {
      return route.fallback();
    }
    const body = route.request().postDataJSON();
    imageSupported = body.supports_image === undefined ? null : body.supports_image;
    const response = { model: "gpt-5", display_name: "gpt-5", source: "manual", enabled: true };
    if (imageSupported !== null) {
      response.supports_image = imageSupported;
    }
    return route.fulfill({ json: response });
  });

  await page.goto("/models/gpt-5");
  await expect(page.getByRole("heading", { name: "gpt-5" })).toBeVisible();
  await expect(page.locator(".detail-tag-group").getByText("Vision", { exact: true })).toHaveCount(0);

  const primaryCard = page.locator(".model-config-card").filter({ hasText: "openai-primary" }).first();
  await primaryCard.getByRole("button", { name: "Advanced overrides (rarely changed)" }).click();
  await primaryCard.getByRole("combobox", { name: "Image input" }).click();
  await page.getByRole("option", { name: "Supported", exact: true }).click();
  const patched = page.waitForResponse(
    (response) =>
      response.request().method() === "PATCH" &&
      new URL(response.url()).pathname === "/api/channels/openai-primary/models/gpt-5",
  );
  await primaryCard.getByRole("button", { name: "Save", exact: true }).click();
  await patched;

  await expect(page.locator(".detail-tag-group").getByText("Vision", { exact: true })).toBeVisible();
  await expect(primaryCard.locator(".channel-interface-chips").getByText("Vision", { exact: true })).toBeVisible();
});

test("Chinese console calls the surface 渠道", async ({ page }) => {
  await page.addInitScript(() => {
    window.localStorage.setItem("trajecta.monitor.language", "zh-CN");
  });
  await page.goto("/channels");
  await expect(page.getByRole("heading", { name: "渠道", exact: true })).toBeVisible();
  await expect(page.getByRole("tab", { name: "渠道配置" })).toHaveAttribute("aria-selected", "true");
  await expect(page.getByRole("tab", { name: "实时统计" })).toBeVisible();
  await expect(page.getByRole("button", { name: "新增渠道" })).toBeVisible();

  await page.goto("/channels/openai-primary");
  await expect(page.getByRole("heading", { name: "OpenAI Primary" })).toBeVisible();
  await expect(page.getByRole("list", { name: "渠道接口" })).toBeVisible();
  await expect(page.locator(".provider-model-card").filter({ hasText: "gpt-5" }).first().getByRole("button", { name: "识别 gpt-5 的接口" })).toBeVisible();
  await expect(page.getByText("启用该模型时会自动识别 Chat Completions 与 Responses 接口。").first()).toBeVisible();
});

test("channel list filters by URL query and clears an empty result", async ({ page }) => {
  await page.goto("/channels");
  const search = page.getByPlaceholder("Search channels, models or presets");

  await search.fill("openai");
  await expect(page).toHaveURL(/[?&]q=openai/);
  await expect(page.locator('[data-slot="channel-row"]')).toHaveCount(1);

  await search.fill("no-such-channel");
  await expect(page).toHaveURL(/[?&]q=no-such-channel/);
  await expect(page.getByText("No matching channel")).toBeVisible();
  await expect(page.getByText('No channel matches "no-such-channel".')).toBeVisible();
  await page.getByRole("button", { name: "Clear search" }).click();
  await expect(page).not.toHaveURL(/[?&](q|status)=/);
  await expect(page.locator('[data-slot="channel-row"]')).toHaveCount(1);
  // The old status dropdown is gone: disabled channels live in their own
  // collapsible section instead.
  await expect(page.getByLabel("Status")).toHaveCount(0);
});

test("config tab fetches channel configuration without usage or analytics", async ({ page }) => {
  const channelQueries = [];
  const catalogRequests = [];
  page.on("request", (request) => {
    const url = new URL(request.url());
    if (url.pathname === "/api/channels" && request.method() === "GET") channelQueries.push(url.search);
    if (url.pathname === "/api/provider-presets" || url.pathname === "/api/catalog/providers") catalogRequests.push(url.pathname);
  });
  await page.goto("/channels");
  await expect(page.locator('[data-slot="channel-row"]')).toHaveCount(1);
  await expect.poll(() => channelQueries.some((search) => search.includes("include_usage=0"))).toBe(true);
  await expect(page.getByRole("radiogroup", { name: "Channel analytics window" })).toHaveCount(0);
  await expect(page.locator('[data-slot="stat-strip"]')).toHaveCount(0);
  await expect(page.locator(".recharts-surface")).toHaveCount(0);
  await expect(page.locator('[data-slot="channel-row"] .detail-meta-pill')).toHaveCount(0);
  // The preset and provider catalogues load only when the create dialog opens.
  expect(catalogRequests).toEqual([]);
  await page.getByRole("button", { name: "New channel" }).click();
  await expect(page.locator(".provider-create-modal")).toBeVisible();
  await expect.poll(() => catalogRequests.slice().sort()).toEqual(["/api/catalog/providers", "/api/provider-presets"]);
});

test("disabled channels live in a collapsed section and re-enable into the active list", async ({ page }) => {
  let channels = [
    fullChannel({
      id: "openai-primary",
      name: "OpenAI Primary",
      provider_preset: "openai",
      source: "manual",
      enabled: true,
      mode: "proxy",
      base_url: "https://api.openai.example/v1",
      model_count: 3,
      enabled_model_count: 2,
      last_probe_status: "success",
    }),
    fullChannel({
      id: "legacy-disabled",
      name: "Legacy Disabled",
      provider_preset: "openai",
      source: "manual",
      enabled: false,
      mode: "proxy",
      base_url: "https://legacy.example/v1",
      model_count: 2,
      enabled_model_count: 0,
    }),
  ];
  await page.route(/\/api\/channels(\?.*)?$/, async (route) => {
    if (route.request().method() !== "GET") return route.fallback();
    return route.fulfill({ json: { refreshed_at: new Date().toISOString(), items: channels } });
  });
  await page.route("**/api/channels/legacy-disabled", async (route) => {
    if (route.request().method() !== "PATCH") return route.fallback();
    const body = route.request().postDataJSON();
    channels = channels.map((channel) => (channel.id === "legacy-disabled" ? { ...channel, ...body } : channel));
    return route.fulfill({ json: channels.find((channel) => channel.id === "legacy-disabled") });
  });

  await page.goto("/channels");
  const activeTable = page.locator('[data-slot="channels-table"]');
  await expect(activeTable.locator('[data-slot="channel-row"]')).toHaveCount(1);
  const disabledToggle = page.getByRole("button", { name: /Disabled channels \(1\)/ });
  await expect(disabledToggle).toHaveAttribute("aria-expanded", "false");
  await expect(page.getByText("Legacy Disabled")).toHaveCount(0);
  await expect(page.locator('[data-slot="channels-disabled-table"]')).toHaveCount(0);

  await disabledToggle.click();
  await expect(disabledToggle).toHaveAttribute("aria-expanded", "true");
  const disabledTable = page.locator('[data-slot="channels-disabled-table"]');
  await expect(disabledTable.locator('[data-slot="channel-row"]')).toHaveCount(1);
  await expect(disabledTable.getByText("Legacy Disabled")).toBeVisible();

  const patched = page.waitForRequest(
    (request) => request.method() === "PATCH" && new URL(request.url()).pathname === "/api/channels/legacy-disabled",
  );
  await disabledTable.getByRole("switch", { name: "Legacy Disabled enabled" }).click();
  expect((await patched).postDataJSON()).toEqual({ enabled: true });
  await expect(activeTable.locator('[data-slot="channel-row"]')).toHaveCount(2);
  await expect(activeTable.getByText("Legacy Disabled")).toBeVisible();
  await expect(page.locator('[data-slot="channels-disabled"]')).toHaveCount(0);
});

test("searching expands and shows matching disabled channels", async ({ page }) => {
  const channels = [
    fullChannel({
      id: "openai-primary",
      name: "OpenAI Primary",
      provider_preset: "openai",
      source: "manual",
      enabled: true,
      mode: "proxy",
      base_url: "https://api.openai.example/v1",
      model_count: 3,
      enabled_model_count: 2,
    }),
    fullChannel({
      id: "legacy-disabled",
      name: "Legacy Disabled",
      provider_preset: "openai",
      source: "manual",
      enabled: false,
      mode: "proxy",
      base_url: "https://legacy.example/v1",
      model_count: 2,
      enabled_model_count: 0,
    }),
  ];
  await page.route(/\/api\/channels(\?.*)?$/, async (route) => {
    if (route.request().method() !== "GET") return route.fallback();
    return route.fulfill({ json: { refreshed_at: new Date().toISOString(), items: channels } });
  });
  await page.goto("/channels");
  const search = page.getByPlaceholder("Search channels, models or presets");
  const disabledToggle = page.getByRole("button", { name: /Disabled channels \(1\)/ });
  await expect(disabledToggle).toHaveAttribute("aria-expanded", "false");

  await search.fill("legacy");
  await expect(page).toHaveURL(/[?&]q=legacy/);
  await expect(disabledToggle).toHaveAttribute("aria-expanded", "true");
  await expect(page.locator('[data-slot="channel-row"]')).toHaveCount(1);
  await expect(page.getByText("Legacy Disabled")).toBeVisible();
  // The active list is empty, and the empty state points at the disabled match
  // below instead of claiming there is no match at all.
  await expect(page.getByText("No matching enabled channel", { exact: true })).toBeVisible();
  await expect(page.getByText("No matching channel", { exact: true })).toHaveCount(0);

  await page.getByRole("button", { name: "Clear search" }).click();
  await expect(disabledToggle).toHaveAttribute("aria-expanded", "false");
});

test("plugin-disabled and zero-model channels stay in the active list", async ({ page }) => {
  const channels = [
    fullChannel({
      id: "plugin-off",
      name: "Plugin Off",
      provider_preset: "openai",
      plugin_enabled: false,
      source: "manual",
      enabled: true,
      mode: "proxy",
      base_url: "https://plugin-off.example/v1",
      model_count: 2,
      enabled_model_count: 0,
      last_probe_status: "success",
    }),
  ];
  await page.route(/\/api\/channels(\?.*)?$/, async (route) => {
    if (route.request().method() !== "GET") return route.fallback();
    return route.fulfill({ json: { refreshed_at: new Date().toISOString(), items: channels } });
  });
  await page.goto("/channels");
  const table = page.locator('[data-slot="channels-table"]');
  await expect(table.locator('[data-slot="channel-row"]')).toHaveCount(1);
  await expect(table.getByText("Plugin disabled", { exact: true })).toBeVisible();
  await expect(table.getByRole("link", { name: "Enable plugins" })).toHaveAttribute("href", "/plugins");
  await expect(table.getByText("0 / 2", { exact: true })).toBeVisible();
  await expect(page.locator('[data-slot="channels-disabled"]')).toHaveCount(0);
});

test("usage tab shows trend charts, statistics, window toggle and links to channel detail", async ({ page }) => {
  const channelQueries = [];
  page.on("request", (request) => {
    const url = new URL(request.url());
    if (url.pathname === "/api/channels" && request.method() === "GET") channelQueries.push(url.search);
  });
  await page.goto("/channels?tab=usage");
  await expect(page.getByRole("tab", { name: "Live usage" })).toHaveAttribute("aria-selected", "true");
  const trendToggle = page.getByRole("radiogroup", { name: "Trend" });
  await expect(trendToggle).toBeVisible();
  await expect(trendToggle.getByRole("radio", { name: "Tokens", exact: true })).toHaveAttribute("aria-checked", "true");
  await expect(page.locator(".recharts-surface").first()).toBeVisible();
  // Charts come first, then the summary strip, then the usage cards.
  const order = await page.evaluate(() => {
    const chart = document.querySelector('[data-slot="panel"]');
    const stats = document.querySelector('[data-slot="stat-strip"]');
    const card = document.querySelector('[data-slot="channel-usage-card"]');
    if (!chart || !stats || !card) return false;
    const follows = (first, second) => Boolean(first.compareDocumentPosition(second) & Node.DOCUMENT_POSITION_FOLLOWING);
    return follows(chart, stats) && follows(stats, card);
  });
  expect(order).toBe(true);
  const strip = page.locator('[data-slot="stat-strip"]');
  await expect(strip).toContainText("Channels");
  await expect(strip).toContainText("12");
  await expect(strip).toContainText("23K");
  const card = page.locator('[data-slot="channel-usage-card"]').first();
  await expect(card).toContainText("OpenAI Primary");
  await expect(card).toHaveAttribute("href", "/channels/openai-primary");

  // Switching dimension swaps the chart set: one tokens chart, or a pair for
  // requests/failures, rate and TTFT/latency.
  const chartHeadings = page.locator(".usage-chart-panel .breakdown-title");
  await trendToggle.getByRole("radio", { name: "Requests and failures", exact: true }).click();
  await expect(page.locator(".usage-chart-panel")).toHaveCount(2);
  await expect(page.locator(".recharts-line")).toHaveCount(2);
  await expect(chartHeadings).toHaveText(["Requests", "Failed"]);
  await trendToggle.getByRole("radio", { name: "Rate", exact: true }).click();
  await expect(page.locator(".usage-chart-panel")).toHaveCount(2);
  await expect(chartHeadings).toHaveText(["RPM (req/min)", "TPM (tok/min)"]);
  await trendToggle.getByRole("radio", { name: "TTFT and latency", exact: true }).click();
  await expect(page.locator(".usage-chart-panel")).toHaveCount(2);
  await expect(chartHeadings).toHaveText(["Avg TTFT", "Latency"]);
  await trendToggle.getByRole("radio", { name: "Tokens", exact: true }).click();
  await expect(page.locator(".usage-chart-panel")).toHaveCount(1);
  await expect(page.locator(".recharts-line")).toHaveCount(1);
  await expect(chartHeadings).toHaveText(["Tokens"]);

  const windowToggle = page.getByRole("radiogroup", { name: "Channel analytics window" });
  await expect(windowToggle).toBeVisible();
  await windowToggle.getByRole("radio", { name: "Last 7 days", exact: true }).click();
  await expect(page).toHaveURL(/[?&]window=7d/);
  await expect.poll(() => channelQueries.some((search) => search.includes("window=7d"))).toBe(true);
  await expect(card).toHaveAttribute("href", "/channels/openai-primary?window=7d");
  await card.click();
  await expect(page).toHaveURL(/\/channels\/openai-primary\?window=7d$/);
  await expect(page.getByRole("heading", { name: "OpenAI Primary" })).toBeVisible();
});

test("usage tab skips empty trend charts", async ({ page }) => {
  const channels = [
    fullChannel({
      id: "openai-primary",
      name: "OpenAI Primary",
      provider_preset: "openai",
      source: "manual",
      enabled: true,
      mode: "proxy",
      base_url: "https://api.openai.example/v1",
      model_count: 3,
      enabled_model_count: 2,
      summary: usageSummary({ request_count: 12, failed_request: 1, total_tokens: 23000 }),
      trends: [],
    }),
  ];
  await page.route(/\/api\/channels(\?.*)?$/, async (route) => {
    if (route.request().method() !== "GET") return route.fallback();
    return route.fulfill({ json: { refreshed_at: new Date().toISOString(), items: channels } });
  });
  await page.goto("/channels?tab=usage");
  await expect(page.locator('[data-slot="channel-usage-card"]')).toHaveCount(1);
  await expect(page.getByText("No trend data")).toBeVisible();
  await expect(page.locator(".recharts-surface")).toHaveCount(0);
});

test("usage tab omits zero-usage channels from charts, totals and cards", async ({ page }) => {
  const channels = [
    fullChannel({
      id: "openai-primary",
      name: "OpenAI Primary",
      provider_preset: "openai",
      source: "manual",
      enabled: true,
      mode: "proxy",
      base_url: "https://api.openai.example/v1",
      model_count: 3,
      enabled_model_count: 2,
      summary: usageSummary({ request_count: 12, failed_request: 1, total_tokens: 23000 }),
      trends: [
        {
          time: "2026-12-24T00:00:00.000Z",
          request_count: 12,
          failed_request: 1,
          missing_usage_request: 0,
          total_tokens: 23000,
          model_count: 1,
          rpm: 12,
          tpm: 23000,
          avg_ttft_ms: 120,
          avg_duration_ms: 900,
        },
      ],
    }),
    fullChannel({
      id: "idle-config",
      name: "Idle Config",
      provider_preset: "openai",
      source: "manual",
      enabled: true,
      mode: "proxy",
      base_url: "https://idle.example/v1",
      model_count: 1,
      enabled_model_count: 1,
      summary: usageSummary(),
      trends: [],
    }),
    fullChannel({
      id: "idle-grid",
      name: "Idle Grid",
      provider_preset: "openai",
      source: "manual",
      enabled: true,
      mode: "proxy",
      base_url: "https://grid.example/v1",
      model_count: 1,
      enabled_model_count: 1,
      summary: usageSummary(),
      trends: [
        {
          time: "2026-12-24T00:00:00.000Z",
          request_count: 0,
          failed_request: 0,
          missing_usage_request: 0,
          total_tokens: 0,
          model_count: 0,
          rpm: 0,
          tpm: 0,
          avg_ttft_ms: 0,
          avg_duration_ms: 0,
        },
      ],
    }),
  ];
  await page.route(/\/api\/channels(\?.*)?$/, async (route) => {
    if (route.request().method() !== "GET") return route.fallback();
    return route.fulfill({ json: { refreshed_at: new Date().toISOString(), items: channels } });
  });
  await page.goto("/channels?tab=usage");
  await expect(page.locator('[data-slot="channel-usage-card"]')).toHaveCount(1);
  await expect(page.locator('[data-slot="channel-usage-card"]')).toContainText("OpenAI Primary");
  await expect(page.getByText("Idle Config")).toHaveCount(0);
  await expect(page.getByText("Idle Grid")).toHaveCount(0);
  const strip = page.locator('[data-slot="stat-strip"]');
  await expect(strip.locator('[data-slot="stat"]').filter({ hasText: "Channels" }).locator("strong")).toHaveText("1");
  await expect(strip).toContainText("23K");
  // The default Token chart draws one line: only the busy channel is a series.
  await expect(page.locator(".recharts-surface").first()).toBeVisible();
  await expect(page.locator(".recharts-line")).toHaveCount(1);
});

test("usage tab shows a compact empty state when no channel has usage", async ({ page }) => {
  const channels = [
    fullChannel({
      id: "idle-config",
      name: "Idle Config",
      provider_preset: "openai",
      source: "manual",
      enabled: true,
      mode: "proxy",
      base_url: "https://idle.example/v1",
      model_count: 1,
      enabled_model_count: 1,
      summary: usageSummary(),
      trends: [],
    }),
  ];
  await page.route(/\/api\/channels(\?.*)?$/, async (route) => {
    if (route.request().method() !== "GET") return route.fallback();
    return route.fulfill({ json: { refreshed_at: new Date().toISOString(), items: channels } });
  });
  await page.goto("/channels?tab=usage");
  await expect(page.getByText("No usage in this window")).toBeVisible();
  await expect(page.getByText("No channel recorded traffic in the selected window.")).toBeVisible();
  await expect(page.locator('[data-slot="channel-usage-card"]')).toHaveCount(0);
  await expect(page.locator('[data-slot="stat-strip"]')).toHaveCount(0);
  await expect(page.getByRole("radiogroup", { name: "Trend" })).toHaveCount(0);
  await expect(page.locator(".recharts-surface")).toHaveCount(0);
});

test("channel table header aligns with rows and stays inside the panel", async ({ page, isMobile }) => {
  test.skip(isMobile, "the table header is only laid out at the desktop breakpoint");
  for (const width of [1280, 1024]) {
    await page.setViewportSize({ width, height: 900 });
    await page.goto("/channels");
    const table = page.locator('[data-slot="channels-table"]');
    await expect(table.locator('[data-slot="channel-row"]')).toHaveCount(1);
    const metrics = await table.evaluate((element) => {
      const header = element.querySelector(":scope > div");
      const row = element.querySelector('[data-slot="channel-row"]');
      const rect = (node) => {
        const box = node.getBoundingClientRect();
        return { x: box.x, width: box.width };
      };
      return {
        width: element.getBoundingClientRect().width,
        scrollWidth: element.scrollWidth,
        header: rect(header),
        headerCells: [...header.children].map(rect),
        rowCells: [...row.children].map(rect),
      };
    });
    expect(metrics.scrollWidth, `table fits at ${width}px`).toBeLessThanOrEqual(Math.ceil(metrics.width) + 1);
    expect(metrics.header.width, `header fits at ${width}px`).toBeLessThanOrEqual(Math.ceil(metrics.width) + 1);
    // Three columns: name, models, actions. The enabled state sits on the name
    // line beside the switch and the probe result on the model line, so there
    // is no status column to align.
    expect(metrics.headerCells).toHaveLength(3);
    for (let index = 0; index < metrics.headerCells.length; index += 1) {
      expect(metrics.headerCells[index].x, `column ${index} starts at ${width}px`).toBeCloseTo(metrics.rowCells[index].x, 0);
      expect(metrics.headerCells[index].width, `column ${index} width at ${width}px`).toBeCloseTo(
        metrics.rowCells[index].width,
        0,
      );
    }
  }
});

function assertDetectBody(body, expected) {
  expect(body).toEqual(expected);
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
    ...overrides,
  };
}
