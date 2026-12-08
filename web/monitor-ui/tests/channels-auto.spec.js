import { expect, test } from "@playwright/test";

// The channel page's auto-detection surface: the terminology rename, the
// two-mode create form, the model table's interface chips, the per-model detect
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

function channelListPayload() {
  return {
    items: [
      {
        id: "openai-primary",
        name: "OpenAI Primary",
        provider_preset: "openai",
        source: "manual",
        enabled: true,
        mode: "proxy",
        base_url: "https://api.openai.example/v1",
        model_count: 3,
        enabled_model_count: 2,
        summary: { request_count: 12, failed_request: 1, total_tokens: 23000, success_rate: 90 },
        trends: [],
        last_probe_status: "success",
      },
    ],
  };
}

function channelDetailPayload() {
  return {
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
    summary: { request_count: 12, failed_request: 1, missing_usage_request: 0, total_tokens: 23000, success_rate: 90 },
    trends: [],
    recent_failures: [],
    recent_probe_runs: [],
    models_usage: [
      {
        model: "gpt-5",
        enabled: true,
        source: "manual",
        summary: {},
        interfaces: interfaceObject({ chat_completions: true, native_responses: true }),
      },
      {
        model: "gpt-4.1",
        enabled: true,
        source: "manual",
        summary: {},
        interfaces: interfaceObject({ chat_completions: true, responses_via_chat: true, messages: true }),
      },
      {
        // Discovered but disabled, and never detected: the row shows the
        // unknown chip until the operator enables it.
        model: "gpt-new",
        enabled: false,
        source: "discovered",
        summary: {},
      },
    ],
  };
}

function modelDetailPayload() {
  return {
    model: {
      display_name: "gpt-5",
      enabled_channel_count: 2,
      channel_count: 2,
      summary: { request_count: 12, failed_request: 0, missing_usage_request: 0, total_tokens: 23000 },
    },
    trends: [],
    channels: [
      {
        channel_id: "openai-primary",
        source: "manual",
        enabled: true,
        interfaces: interfaceObject({ chat_completions: true, native_responses: true }),
        supports_responses: true,
        supports_chat_completions: true,
        summary: { request_count: 10, failed_request: 0, missing_usage_request: 0, total_tokens: 20000 },
      },
      {
        channel_id: "backup-channel",
        source: "manual",
        enabled: true,
        interfaces: interfaceObject({ chat_completions: true, responses_via_chat: true }),
        supports_responses: null,
        supports_chat_completions: null,
        summary: { request_count: 2, failed_request: 0, missing_usage_request: 0, total_tokens: 3000 },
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
    if (path === "/api/catalog/providers") {
      return route.fulfill({ json: { items: [] } });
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

async function openCreateDialog(page) {
  // The header action and the empty-state action are both "New channel".
  await page.getByRole("button", { name: "New channel", exact: true }).first().click();
  const dialog = page.getByRole("dialog");
  await expect(dialog.getByRole("heading", { name: "Create channel" })).toBeVisible();
  return dialog;
}

function modelRow(page, model) {
  return page.getByRole("row").filter({ hasText: model });
}

test("channels use channel terminology and a two-mode create form", async ({ page }) => {
  await page.goto("/channels");
  await expect(page.getByRole("heading", { name: "Channels", exact: true })).toBeVisible();
  await expect(page.getByRole("link", { name: "Channels", exact: true }).first()).toBeVisible();
  await expect(page.getByRole("button", { name: "New channel", exact: true })).toHaveCount(1);

  const dialog = await openCreateDialog(page);
  // Two explicit modes: a built-in provider whose endpoint is already known,
  // and a fully custom channel whose base URL and protocols the operator sets.
  await expect(dialog.getByRole("radio", { name: "Official providers" })).toHaveAttribute("aria-checked", "true");
  await expect(dialog.getByRole("radio", { name: "Custom channel" })).toBeVisible();
  await expect(dialog.getByLabel("Name")).toBeVisible();
  await expect(dialog.getByLabel("API key")).toBeVisible();
  await expect(dialog.getByRole("switch", { name: "Enabled" })).toBeVisible();
  await expect(dialog.getByLabel("Models")).toBeVisible();
  await expect(dialog.getByText("Built-in providers")).toBeVisible();
  // The official mode does not ask for a URL in the primary form; the catalog
  // supplies it and Advanced options can override it.
  await expect(dialog.getByLabel("Base URL")).toHaveCount(0);

  await dialog.getByRole("radio", { name: "Custom channel" }).click();
  await expect(dialog.getByRole("radio", { name: "Custom channel" })).toHaveAttribute("aria-checked", "true");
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
  const dialog = await openCreateDialog(page);
  await dialog.getByRole("radio", { name: "Custom channel" }).click();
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

  // The models table carries the interface facts, per row: chat + native
  // Responses from gpt-5, local Responses from gpt-4.1.
  const gpt5Row = modelRow(page, "gpt-5");
  await expect(gpt5Row.getByText("Chat Completions", { exact: true })).toBeVisible();
  await expect(gpt5Row.getByText("Native Responses", { exact: true })).toBeVisible();
  const gpt41Row = modelRow(page, "gpt-4.1");
  await expect(gpt41Row.getByText("Responses via local runtime", { exact: true })).toBeVisible();
  await expect(gpt41Row.getByText("Messages", { exact: true })).toBeVisible();
  // A never-detected discovered model shows the unknown chip.
  await expect(modelRow(page, "gpt-new").getByText("Interface not detected", { exact: true })).toBeVisible();

  // Switching a model on triggers the fill-only detect after the PATCH. This
  // runs before any action that raises a toast: on the mobile viewport a
  // bottom toast can cover the row and swallow the click.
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

  // Explicit per-model detect: overwrite=true, and the result opens in the
  // model inspector sheet beside the table.
  await gpt5Row.getByRole("button", { name: "Detect interfaces for gpt-5" }).click();
  await expect.poll(() => detectRequests.some((body) => body.model === "gpt-5" && body.overwrite === true)).toBe(true);
  assertDetectBody(detectRequests.findLast((body) => body.model === "gpt-5" && body.overwrite === true), {
    channel_id: "openai-primary",
    model: "gpt-5",
    overwrite: true,
  });
  const sheet = page.getByRole("dialog");
  await expect(sheet.getByRole("heading", { name: "gpt-5" })).toBeVisible();
  // The panel title sits above the live result, not inside it.
  await expect(sheet.getByText("Interface detection")).toBeVisible();
  const detectStatus = sheet.getByRole("status");
  await expect(detectStatus).toContainText("1 applied");
  await expect(detectStatus).toContainText("Overwrites existing interface flags");
  await expect(detectStatus).toContainText("Chat Completions · 120 ms");
  await expect(detectStatus).toContainText("Responses · 14 ms · 404 endpoint not supported");
});

test("model detail shows interface chips, re-detects, and hides the tri-state overrides", async ({ page }) => {
  await page.goto("/models/gpt-5");
  await expect(page.getByRole("heading", { name: "gpt-5" })).toBeVisible();

  // Each channel is one availability row; its interface badges are the union of
  // what auto-detection wrote for this model on that channel.
  const primaryRow = page.locator("li").filter({ hasText: "openai-primary" }).first();
  await expect(primaryRow.getByText("Native Responses", { exact: true })).toBeVisible();

  // The tri-state overrides are a disclosure inside the per-channel config,
  // collapsed by default.
  await primaryRow.getByRole("button", { name: "Configure" }).click();
  await expect(primaryRow.getByLabel("Responses")).toHaveCount(0);
  await expect(primaryRow.getByRole("button", { name: "Advanced overrides (rarely changed)" })).toBeVisible();
  await primaryRow.getByRole("button", { name: "Advanced overrides (rarely changed)" }).click();
  await expect(primaryRow.getByText("These tri-state values override what auto-detection wrote. Keep them at inherit unless a model needs a manual correction.")).toBeVisible();
  await expect(primaryRow.getByLabel("Responses")).toBeVisible();

  // Re-detect writes this model's interfaces on this one channel.
  await primaryRow.getByRole("button", { name: "Re-detect interfaces openai-primary" }).click();
  await expect.poll(() => detectRequests.length).toBeGreaterThan(0);
  assertDetectBody(detectRequests.at(-1), { channel_id: "openai-primary", model: "gpt-5", overwrite: true });
  await expect(primaryRow.getByRole("status")).toContainText("Interface detection");
});

test("Chinese console calls the surface 渠道", async ({ page }) => {
  await page.addInitScript(() => {
    window.localStorage.setItem("trajecta.monitor.language", "zh-CN");
  });
  await page.goto("/channels");
  await expect(page.getByRole("heading", { name: "渠道", exact: true })).toBeVisible();
  await expect(page.getByRole("button", { name: "新增渠道" }).first()).toBeVisible();

  await page.goto("/channels/openai-primary");
  await expect(page.getByRole("heading", { name: "OpenAI Primary" })).toBeVisible();
  await expect(page.getByRole("columnheader", { name: "渠道接口" })).toBeVisible();
  const gpt5Row = modelRow(page, "gpt-5");
  await expect(gpt5Row.getByText("原生 Responses", { exact: true })).toBeVisible();
  await expect(gpt5Row.getByRole("button", { name: "识别 gpt-5 的接口" })).toBeVisible();
  await expect(page.getByText("启用该模型时会自动识别 Chat Completions 与 Responses 接口。").first()).toBeVisible();
});

function assertDetectBody(body, expected) {
  expect(body).toEqual(expected);
}
