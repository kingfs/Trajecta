import { expect, test } from "@playwright/test";

// The channel-plugin surface: the plugins page's vendor cards and detail sheet,
// the enable/disable flow (including the in-use conflict sheet with rendered
// interpolation), and the creation dialog's plan selector with its link button
// into the same sheet. Every endpoint is mocked and the write bodies are
// captured, so "one plugin card, one channel, one key, both protocol endpoints"
// is proven from the requests.
let pluginPatches = [];
let channelCreates = [];
let pluginState;
let catalogOverride = null;

function alibabaPlugin(overrides = {}) {
  return {
    id: "alibaba",
    name: "Alibaba Bailian-China",
    name_zh: "阿里百炼-中国",
    region: "cn",
    description: "Pay-as-you-go DashScope endpoints.",
    description_zh: "按量付费 DashScope 端点。",
    docs_url: "https://help.aliyun.com/zh/model-studio/",
    keys_url: "https://bailian.console.aliyun.com",
    enabled: false,
    preset: {
      id: "alibaba",
      name: "Alibaba Bailian-China",
      name_zh: "阿里百炼-中国",
      kind: "vendor",
      region: "cn",
      endpoints: {
        chat_completions: "https://dashscope.aliyuncs.com/compatible-mode/v1",
        messages: "https://dashscope.aliyuncs.com/apps/anthropic",
      },
      protocols: ["chat_completions", "messages"],
      auth: { mode: "api_key", header: "Authorization", scheme: "Bearer" },
      models: { list_path: "/models", protocol: "chat_completions" },
      plans: [
        {
          id: "coding",
          name: "Coding Plan",
          name_zh: "Coding Plan",
          description: "Subscription coding plan with a dedicated sk-sp- key.",
          description_zh: "订阅制编程套餐：专用 sk-sp- key。",
          endpoints: {
            chat_completions: "https://coding.dashscope.aliyuncs.com/v1",
            messages: "https://coding.dashscope.aliyuncs.com/apps/anthropic",
          },
          key_prefix: "sk-sp-",
          coding: true,
          no_list: true,
        },
        {
          id: "token",
          name: "Token Plan",
          endpoints: {
            chat_completions: "https://token-plan.cn-beijing.maas.aliyuncs.com/compatible-mode/v1",
            messages: "https://token-plan.cn-beijing.maas.aliyuncs.com/apps/anthropic",
          },
          key_prefix: "sk-sp-",
          no_list: true,
        },
      ],
    },
    ...overrides,
  };
}

function catalogPayload() {
  const preset = alibabaPlugin().preset;
  return { items: pluginState.enabled ? [preset] : [] };
}

function openaiPlugin() {
  return {
    id: "openai",
    name: "OpenAI",
    name_zh: "OpenAI",
    region: "",
    description: "First-party OpenAI API.",
    description_zh: "OpenAI 官方 API。",
    docs_url: "https://platform.openai.com/docs",
    keys_url: "https://platform.openai.com/api-keys",
    enabled: false,
    preset: {
      id: "openai",
      name: "OpenAI",
      kind: "vendor",
      endpoints: { chat_completions: "https://api.openai.com/v1", responses: "https://api.openai.com/v1" },
      protocols: ["chat_completions", "responses"],
      auth: { mode: "api_key", header: "Authorization", scheme: "Bearer" },
      models: { list_path: "/models", protocol: "chat_completions" },
      plans: [],
    },
  };
}

test.beforeEach(async ({ page }) => {
  pluginPatches = [];
  channelCreates = [];
  pluginState = alibabaPlugin();
  catalogOverride = null;
  await page.addInitScript(() => {
    window.localStorage.setItem("trajecta.monitor.language", "en");
  });
  await page.routeWebSocket(/\/api\/events\/ws/, () => {});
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
    if (path === "/api/about") {
      return route.fulfill({ json: { version: "test", commit: "test", branch: "test", build_date: "2026-01-01", repository: "https://github.com/kingfs/Trajecta" } });
    }
    if (path === "/api/plugins" && method === "GET") {
      return route.fulfill({ json: { items: [pluginState, openaiPlugin()] } });
    }
    if (path === "/api/plugins/alibaba" && method === "PATCH") {
      const body = route.request().postDataJSON();
      pluginPatches.push(body);
      if (!body.enabled && pluginState.enabled_channel_count > 0 && !body.force) {
        return route.fulfill({
          status: 409,
          json: {
            error: "plugin_in_use",
            message: "plugin has enabled channels",
            enabled_channel_count: pluginState.enabled_channel_count,
            enabled_model_count: pluginState.enabled_model_count,
            channels: [{ id: "bailian-coding", name: "Bailian Coding", enabled: true, enabled_model_count: 2 }],
          },
        });
      }
      pluginState = { ...pluginState, enabled: Boolean(body.enabled) };
      return route.fulfill({ json: pluginState });
    }
    if (path === "/api/catalog/providers") {
      return route.fulfill({ json: catalogOverride || catalogPayload() });
    }
    if (path === "/api/provider-presets") {
      return route.fulfill({
        json: {
          items: ["alibaba"],
          presets: [{ id: "alibaba", name: "Alibaba Bailian-China", protocol_family: "openai_compatible", routing_profile: "openai_default", allowed_profiles: ["openai_default"], endpoints: alibabaPlugin().preset.endpoints, protocols: ["chat_completions", "messages"] }],
          defaults: { protocol_families: ["openai_compatible"], routing_profiles: ["openai_default"], model_discovery: ["list_models", "disabled"] },
        },
      });
    }
    if (path === "/api/channels" && method === "GET") {
      return route.fulfill({ json: { items: [] } });
    }
    if (path === "/api/channels" && method === "POST") {
      const body = route.request().postDataJSON();
      channelCreates.push(body);
      return route.fulfill({ json: { id: "created", ...body, summary: {}, trends: [] } });
    }
    return route.fulfill({ json: {} });
  });
});

// The plugin grid is cards, not links: the heading button and the Details button
// both open the same detail sheet.
function pluginCard(page, name) {
  return page.getByRole("article").filter({ hasText: name });
}

function detailSheet(page) {
  return page.getByRole("dialog");
}

// The page header action and the empty state both offer "New channel"; the
// header one is the topmost primary action in both cases.
async function openCreateDialog(page) {
  await page.getByRole("button", { name: "New channel", exact: true }).first().click();
}

test("plugin cards show vendor facts and open the detail sheet", async ({ page }) => {
  await page.goto("/plugins");
  const card = pluginCard(page, "Alibaba Bailian-China");
  await expect(card).toBeVisible();
  // The card carries the vendor facts, not channel-association stats.
  await expect(card.getByText("Pay-as-you-go DashScope endpoints.")).toBeVisible();
  await expect(card.getByRole("link", { name: "Docs" })).toBeVisible();
  await expect(card.getByRole("link", { name: "API keys" })).toBeVisible();
  await card.getByRole("button", { name: "Details", exact: true }).click();
  const sheet = detailSheet(page);
  await expect(sheet).toBeVisible();
  await expect(sheet.getByText("Supported interfaces")).toBeVisible();
  await expect(sheet.getByText("https://dashscope.aliyuncs.com/compatible-mode/v1")).toBeVisible();
  await expect(sheet.getByRole("heading", { name: "Plans" })).toBeVisible();
  await expect(sheet.getByText("Coding Plan").first()).toBeVisible();
  await expect(sheet.getByText("https://coding.dashscope.aliyuncs.com/apps/anthropic")).toBeVisible();
  await expect(sheet.getByText("sk-sp-…").first()).toBeVisible();
  await page.keyboard.press("Escape");
  await expect(sheet).toBeHidden();
});

test("the enable switch toggles without opening the detail sheet", async ({ page }) => {
  await page.goto("/plugins");
  const card = pluginCard(page, "Alibaba Bailian-China");
  const toggle = card.getByRole("switch");
  await expect(toggle).not.toBeChecked();
  await toggle.click();
  await expect(toggle).toBeChecked();
  await expect(detailSheet(page)).toHaveCount(0);
  expect(pluginPatches).toEqual([{ enabled: true }]);
});

test("disabling a plugin with enabled channels asks before hiding the cards", async ({ page }) => {
  pluginState = alibabaPlugin({ enabled: true, enabled_channel_count: 1, enabled_model_count: 2 });
  await page.goto("/plugins");
  const card = pluginCard(page, "Alibaba Bailian-China");
  await card.getByRole("switch").click();
  // The 409 opens the conflict sheet with the affected channel and rendered
  // (single-brace) interpolation.
  const sheet = page.getByRole("dialog");
  await expect(sheet.getByText('Disable "Alibaba Bailian-China"?')).toBeVisible();
  await expect(sheet.getByText("Bailian Coding")).toBeVisible();
  await expect(sheet.getByText("1 enabled channels and 2 enabled models currently use this plugin.")).toBeVisible();
  await expect(sheet.getByText("2 enabled models", { exact: true })).toBeVisible();
  await expect(sheet.getByRole("link", { name: "Disable channels first" })).toBeVisible();
  expect(pluginPatches).toEqual([{ enabled: false, force: false }]);
  // The operator acknowledges; the force flag is explicit.
  await sheet.getByRole("button", { name: "Disable anyway" }).click();
  await expect(page.getByRole("dialog")).toHaveCount(0);
  expect(pluginPatches).toEqual([{ enabled: false, force: false }, { enabled: false, force: true }]);
  await expect(card.getByRole("switch")).not.toBeChecked();
});

test("creating a channel from a plan sends one key and both protocol endpoints", async ({ page }) => {
  pluginState = alibabaPlugin({ enabled: true });
  await page.goto("/channels");
  await openCreateDialog(page);
  const dialog = page.getByRole("dialog");
  await expect(dialog.getByRole("heading", { name: "Create channel" })).toBeVisible();
  const catalogCard = dialog.getByRole("button", { name: /Alibaba Bailian-China/ });
  await catalogCard.click();
  await expect(catalogCard).toHaveAttribute("aria-pressed", "true");
  // The compact selection row carries the chosen vendor and the link into its
  // plugin sheet, without losing the form behind it.
  const viewPlugin = dialog.getByRole("button", { name: "View channel plugin details" });
  await expect(viewPlugin).toBeVisible();
  await viewPlugin.click();
  const sheet = page.getByRole("dialog", { name: "Alibaba Bailian-China" });
  await expect(sheet).toBeVisible();
  await expect(sheet.getByText("https://coding.dashscope.aliyuncs.com/v1")).toBeVisible();
  await page.keyboard.press("Escape");
  await expect(sheet).toBeHidden();
  // Switch to the coding plan.
  await dialog.getByRole("combobox").click();
  await page.getByRole("option", { name: "Coding Plan" }).click();
  await dialog.getByLabel("API key").fill("sk-sp-test-key");
  // The models guidance is the field's hint, not a separate line.
  await expect(dialog.getByText("Optional. One per line or comma-separated; they are created enabled on this channel.")).toBeVisible();
  await dialog.getByRole("button", { name: "Create channel" }).click();
  await expect(page.getByRole("dialog")).toHaveCount(0);
  expect(channelCreates).toHaveLength(1);
  const body = channelCreates[0];
  expect(body.provider_preset).toBe("alibaba");
  expect(body.plan).toBe("coding");
  expect(body.name).toBe("Alibaba Bailian-China");
  expect(body.base_url).toBe("https://coding.dashscope.aliyuncs.com/v1");
  expect(body.endpoints.messages).toBe("https://coding.dashscope.aliyuncs.com/apps/anthropic");
  expect(body.capabilities.messages).toBe(true);
  expect(body.capabilities.chat_completions).toBe(true);
  expect(body.api_key).toBe("sk-sp-test-key");
});

test("the catalog search box only appears with nine or more cards", async ({ page }) => {
  pluginState = alibabaPlugin({ enabled: true });
  await page.goto("/channels");
  await openCreateDialog(page);
  const dialog = page.getByRole("dialog");
  // Only the catalog cards declare aria-pressed in this dialog.
  const catalogCards = dialog.locator("button[aria-pressed]");
  await expect(catalogCards).toHaveCount(1);
  // A small catalog needs no search box, and the redundant hints are gone.
  await expect(dialog.getByRole("searchbox")).toHaveCount(0);
  await expect(dialog.getByText("Pick a built-in provider.", { exact: false })).toHaveCount(0);
  await expect(dialog.getByText("Select a provider above", { exact: false })).toHaveCount(0);
  // Nine cards bring the search box back. A fresh page load resets the query
  // cache, so the catalog is refetched through the override.
  catalogOverride = {
    items: Array.from({ length: 9 }, (_, i) => ({ ...alibabaPlugin().preset, id: `vendor-${i}`, name: `Vendor ${i}`, name_zh: `厂商 ${i}` })),
  };
  // A full navigation (not reload) also drops the `?new=1` the first open
  // wrote into the URL, so the dialog is not already up.
  await page.goto("/channels");
  await openCreateDialog(page);
  await expect(catalogCards).toHaveCount(9);
  const search = dialog.getByRole("searchbox");
  await expect(search).toBeVisible();
  await search.fill("Vendor 3");
  await expect(catalogCards).toHaveCount(1);
  await expect(catalogCards.first()).toContainText("Vendor 3");
});

test("an empty catalog points the operator to the plugins page", async ({ page }) => {
  await page.goto("/channels");
  await openCreateDialog(page);
  const dialog = page.getByRole("dialog");
  await expect(dialog.getByText("The official catalog is empty: no channel plugin is enabled yet.")).toBeVisible();
  await dialog.getByRole("link", { name: "Enable plugins" }).click();
  await expect(page).toHaveURL(/\/plugins$/);
});

test("the search box filters plugins by either language name", async ({ page }) => {
  await page.goto("/plugins");
  const cards = page.getByRole("article");
  await expect(cards).toHaveCount(2);
  const search = page.getByRole("searchbox");
  await search.fill("百炼");
  await expect(cards).toHaveCount(1);
  await expect(cards.first()).toContainText("Alibaba Bailian-China");
  await search.fill("OPENAI");
  await expect(cards).toHaveCount(1);
  await expect(cards.first()).toContainText("OpenAI");
  await search.fill("no-such-vendor");
  await expect(cards).toHaveCount(0);
  await expect(page.getByText("No plugin matches the search")).toBeVisible();
  await search.fill("");
  await expect(cards).toHaveCount(2);
});

test("Chinese console shows the short vendor-region card and sheet", async ({ page }) => {
  await page.addInitScript(() => {
    window.localStorage.setItem("trajecta.monitor.language", "zh-CN");
  });
  await page.goto("/plugins");
  const card = pluginCard(page, "阿里百炼-中国");
  await expect(card).toBeVisible();
  await expect(card.getByText("中国", { exact: true })).toBeVisible();
  await expect(card.getByText("按量付费 DashScope 端点。")).toBeVisible();
  await expect(card.getByRole("link", { name: "文档" })).toBeVisible();
  await expect(card.getByRole("link", { name: "API Key 管理" })).toBeVisible();
  await card.getByRole("button", { name: "详情", exact: true }).click();
  const sheet = detailSheet(page);
  await expect(sheet.getByText("支持的接口")).toBeVisible();
  await expect(sheet.getByText("套餐", { exact: true })).toBeVisible();
  await expect(sheet.getByText("订阅制编程套餐：专用 sk-sp- key。")).toBeVisible();
});
