import { expect, test } from "@playwright/test";

/*
 * The channel detail page's API-key pool.
 *
 * Every request is mocked, and the pool state is mutated by the mock itself so
 * a mutation's refetch reads back the same server view the backend would
 * return. The tests cover the read-only primary-key row, the extra-key actions
 * (add, rename/replace, toggle, reorder, delete with confirmation), the legacy
 * payload without a `credentials` list, and the zh-CN labels.
 */

const CHANNEL_ID = "openai-primary";
const NOW = "2026-12-29T10:00:00Z";
const CHANNEL_PATH = `/api/channels/${CHANNEL_ID}`;
const CREDENTIALS_PATH = `${CHANNEL_PATH}/credentials`;
const ORDER_PATH = `${CREDENTIALS_PATH}/order`;

function channelPayload(state, channelID = CHANNEL_ID) {
  const payload = {
    id: channelID,
    name: "OpenAI Primary",
    description: "",
    source: "manual",
    base_url: "https://api.openai.example/v1",
    provider_preset: "openai",
    api_type: "chat_completions",
    mode: "responses_server",
    plugin_enabled: true,
    protocol_family: "openai_compatible",
    routing_profile: "openai_default",
    api_key_hint: state.legacyHint || "sk-...primary",
    secret_storage_mode: "encrypted-local",
    headers: {},
    proxy: { enabled: false, http_proxy: "", https_proxy: "", no_proxy: "" },
    enabled: state.enabled !== false,
    priority: 100,
    weight: 1,
    capacity_hint: 1,
    model_discovery: "list_models",
    model_count: 0,
    enabled_model_count: 0,
    created_at: NOW,
    updated_at: NOW,
    summary: {
      request_count: 0,
      success_request: 0,
      failed_request: 0,
      success_rate: 0,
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
    },
    trends: [],
    models_usage: [],
    recent_failures: [],
    recent_probe_runs: [],
    ...state.overrides,
  };
  // A legacy payload omits the whole field; the page must fall back to
  // `api_key_hint` for the primary-key row instead of crashing.
  if (state.credentials) {
    payload.credentials = state.credentials.map((credential) => ({ ...credential }));
  }
  return payload;
}

function primaryCredential(overrides = {}) {
  return {
    id: "default",
    name: "",
    api_key_hint: "sk-...primary",
    enabled: true,
    position: 0,
    primary: true,
    state: "active",
    ...overrides,
  };
}

function extraCredential(id, name, hint, overrides = {}) {
  return {
    id,
    name,
    api_key_hint: hint,
    enabled: true,
    position: 1,
    primary: false,
    state: "standby",
    ...overrides,
  };
}

function hintFor(apiKey) {
  return `sk-...${String(apiKey).slice(-4)}`;
}

async function setup(page, state, language = "en", extraChannels = {}) {
  const channelStates = new Map([[CHANNEL_ID, state], ...Object.entries(extraChannels)]);
  await page.addInitScript((nextLanguage) => {
    window.localStorage.setItem("trajecta.monitor.language", nextLanguage);
  }, language);
  await page.routeWebSocket(/\/api\/events\/ws/, () => {
    // A socket that stays open and silent; the console reconnects otherwise.
  });
  // Match only real "/api/..." requests: a bare `**/api/**` glob also catches
  // Vite's `/src/lib/api/*.ts` modules when tests run against the dev server.
  await page.route(/^https?:\/\/[^/]+\/api\//, async (route) => {
    const url = new URL(route.request().url());
    const path = url.pathname;
    const method = route.request().method();

    if (path === "/api/auth/status") {
      return route.fulfill({ json: { auth_required: false } });
    }
    if (path === "/api/events/summary") {
      return route.fulfill({ json: { unread: 0, total: 0, by_severity: {} } });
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
    const channelMatch = path.match(/^\/api\/channels\/([^/]+)$/);
    if (channelMatch && method === "GET") {
      const channelID = decodeURIComponent(channelMatch[1]);
      const channelState = channelStates.get(channelID);
      if (channelState) {
        return route.fulfill({ json: channelPayload(channelState, channelID) });
      }
    }
    if (path === CREDENTIALS_PATH && method === "POST") {
      const body = route.request().postDataJSON();
      state.posts.push(body);
      const extras = state.credentials.filter((credential) => !credential.primary);
      const position = extras.reduce((max, credential) => Math.max(max, credential.position), 0) + 1;
      const id = `cred-added-${state.nextID}`;
      state.nextID += 1;
      state.credentials.push({
        id,
        name: body.name || "",
        api_key_hint: hintFor(body.api_key),
        enabled: body.enabled !== false,
        position,
        primary: false,
        state: body.enabled === false ? "disabled" : "standby",
      });
      return route.fulfill({ json: { ok: true } });
    }
    if (path === ORDER_PATH && method === "PUT") {
      const body = route.request().postDataJSON();
      state.orders.push(body);
      const extras = state.credentials.filter((credential) => !credential.primary);
      const byID = new Map(extras.map((credential) => [credential.id, credential]));
      const ordered = [];
      for (const id of body.credential_ids || []) {
        const credential = byID.get(id);
        if (credential) {
          ordered.push(credential);
          byID.delete(id);
        }
      }
      ordered.push(...byID.values());
      state.credentials = [...state.credentials.filter((credential) => credential.primary), ...ordered];
      state.credentials.forEach((credential, index) => {
        if (!credential.primary) {
          credential.position = index;
        }
      });
      return route.fulfill({ json: { ok: true } });
    }
    if (path.startsWith(`${CREDENTIALS_PATH}/`) && (method === "PATCH" || method === "DELETE")) {
      const credentialID = decodeURIComponent(path.slice(`${CREDENTIALS_PATH}/`.length));
      if (method === "PATCH") {
        const body = route.request().postDataJSON();
        state.patches.push({ credentialID, body });
        const target = state.credentials.find((credential) => credential.id === credentialID);
        if (target) {
          if (typeof body.name === "string") {
            target.name = body.name;
          }
          if (typeof body.api_key === "string" && body.api_key) {
            target.api_key_hint = hintFor(body.api_key);
          }
          if (typeof body.enabled === "boolean") {
            target.enabled = body.enabled;
            if (!body.enabled) {
              target.state = "disabled";
            } else if (target.state === "disabled") {
              target.state = "standby";
            }
          }
        }
        return route.fulfill({ json: { ok: true } });
      }
      state.deletes.push(credentialID);
      state.credentials = state.credentials.filter((credential) => credential.id !== credentialID);
      return route.fulfill({ json: { ok: true } });
    }
    if (path === "/api/channels" && method === "GET") {
      return route.fulfill({ json: { items: [channelPayload(state)], refreshed_at: NOW } });
    }
    return route.fulfill({ json: {} });
  });
}

function emptyState(credentials, overrides = {}) {
  return {
    credentials,
    overrides,
    legacyHint: "sk-...primary",
    enabled: true,
    nextID: 1,
    posts: [],
    patches: [],
    deletes: [],
    orders: [],
  };
}

test("channel key pool lists the primary key and extra keys with routing states", async ({ page }) => {
  const state = emptyState([
    primaryCredential(),
    extraCredential("cred-backup", "Backup", "sk-...backup", { position: 1 }),
    extraCredential("cred-rested", "Rested", "sk-...rested", {
      position: 2,
      state: "quota_rested",
      quota_rest_until: "2026-12-29T12:00:00Z",
      quota_rest_reason: "rate_limited",
    }),
    extraCredential("cred-offline", "Offline", "sk-...offline", { position: 3, enabled: false, state: "disabled" }),
  ]);
  await setup(page, state);
  await page.goto(`/channels/${CHANNEL_ID}`);

  await expect(page.getByRole("heading", { name: "API key pool" })).toBeVisible();
  await expect(page.getByText("3 extra keys")).toBeVisible();
  await expect(page.getByText("No additional keys")).toHaveCount(0);

  // The primary key is read-only here: no delete, toggle, edit or reorder.
  const primaryRow = page.locator(".channel-credential-primary");
  await expect(primaryRow).toContainText("Primary key");
  await expect(primaryRow).toContainText("sk-...primary");
  await expect(primaryRow).toContainText("Active");
  await expect(primaryRow).toContainText("The primary key is changed in Edit channel.");
  await expect(primaryRow.getByRole("button")).toHaveCount(0);
  await expect(primaryRow.getByRole("switch")).toHaveCount(0);

  const backupRow = page.locator(".channel-credential-row").filter({ hasText: "Backup" });
  await expect(backupRow).toContainText("sk-...backup");
  await expect(backupRow).toContainText("Standby");
  await expect(backupRow.getByRole("switch", { name: "Enable key Backup" })).toBeChecked();
  // First extra key cannot move up; the last one cannot move down.
  await expect(backupRow.getByRole("button", { name: "Move key Backup up" })).toBeDisabled();
  await expect(backupRow.getByRole("button", { name: "Move key Backup down" })).toBeEnabled();

  const restedRow = page.locator(".channel-credential-row").filter({ hasText: "Rested" });
  await expect(restedRow).toContainText("Quota cooldown");
  await expect(restedRow).toContainText("sk-...rested");
  await expect(restedRow).toContainText(/Rest until/);
  await expect(restedRow).toContainText("Reason: rate_limited");
  await expect(restedRow.getByRole("switch", { name: "Enable key Rested" })).toBeChecked();

  const offlineRow = page.locator(".channel-credential-row").filter({ hasText: "Offline" });
  await expect(offlineRow).toContainText("Disabled");
  await expect(offlineRow).toContainText("sk-...offline");
  await expect(offlineRow.getByRole("switch", { name: "Enable key Offline" })).not.toBeChecked();
  await expect(offlineRow.getByRole("button", { name: "Move key Offline down" })).toBeDisabled();
  await expect(offlineRow.getByRole("button", { name: "Move key Offline up" })).toBeEnabled();
});

test("channel key pool adds, renames, replaces, toggles, reorders and deletes extra keys", async ({ page }) => {
  const state = emptyState([
    primaryCredential(),
    extraCredential("cred-backup", "Backup", "sk-...backup", { position: 1 }),
    extraCredential("cred-rested", "Rested", "sk-...rested", { position: 2 }),
  ]);
  await setup(page, state);
  await page.goto(`/channels/${CHANNEL_ID}`);
  await expect(page.getByRole("heading", { name: "API key pool" })).toBeVisible();

  // Add: only the hint comes back; the plaintext key never appears in the DOM.
  await page.getByLabel("Key name").fill("Added");
  await page.getByLabel("New key").fill("sk-new-secret-value");
  const addRequest = page.waitForRequest((request) => request.method() === "POST" && new URL(request.url()).pathname === CREDENTIALS_PATH);
  await page.getByRole("button", { name: "Add key" }).click();
  expect((await addRequest).postDataJSON()).toEqual({ name: "Added", api_key: "sk-new-secret-value" });
  await expect(page.getByRole("button", { name: "Edit key Added" })).toBeVisible();
  await expect(page.getByLabel("Key name")).toHaveValue("");
  await expect(page.getByLabel("New key")).toHaveValue("");
  await expect(page.getByLabel("Key name")).not.toHaveValue("sk-new-secret-value");
  await expect(page.locator("body")).not.toContainText("sk-new-secret-value");
  await expect(page.locator(".channel-credential-row").filter({ hasText: "Added" })).toContainText("sk-...alue");

  // Toggle the new key off; the mock reflects the server's disabled state.
  const addedRow = page.locator(".channel-credential-row").filter({ hasText: "Added" });
  const toggleRequest = page.waitForRequest(
    (request) => request.method() === "PATCH" && new URL(request.url()).pathname === `${CREDENTIALS_PATH}/cred-added-1`,
  );
  await addedRow.getByRole("switch", { name: "Enable key Added" }).click();
  expect((await toggleRequest).postDataJSON()).toEqual({ enabled: false });
  await expect(addedRow).toContainText("Disabled");

  // Rename without replacing the key: the PATCH carries no api_key.
  await addedRow.getByRole("button", { name: "Edit key Added" }).click();
  await addedRow.getByLabel("Key name").fill("Added renamed");
  const renameRequest = page.waitForRequest(
    (request) => request.method() === "PATCH" && new URL(request.url()).pathname === `${CREDENTIALS_PATH}/cred-added-1`,
  );
  await addedRow.getByRole("button", { name: "Save" }).click();
  expect((await renameRequest).postDataJSON()).toEqual({ name: "Added renamed" });
  const renamedRow = page.locator(".channel-credential-row").filter({ hasText: "Added renamed" });
  await expect(renamedRow.getByRole("button", { name: "Edit key Added renamed" })).toBeVisible();
  await expect(renamedRow).toContainText("sk-...alue");

  // Replace the key: the replacement is sent once and only its new hint renders.
  await renamedRow.getByRole("button", { name: "Edit key Added renamed" }).click();
  await renamedRow.getByLabel("Replacement key").fill("sk-replacement-secret");
  const replaceRequest = page.waitForRequest(
    (request) => request.method() === "PATCH" && new URL(request.url()).pathname === `${CREDENTIALS_PATH}/cred-added-1`,
  );
  await renamedRow.getByRole("button", { name: "Save" }).click();
  expect((await replaceRequest).postDataJSON()).toEqual({ name: "Added renamed", api_key: "sk-replacement-secret" });
  await expect(renamedRow.getByRole("button", { name: "Edit key Added renamed" })).toBeVisible();
  await expect(renamedRow).toContainText("sk-...cret");
  await expect(page.locator("body")).not.toContainText("sk-replacement-secret");

  // Move the added key one slot up: the PUT carries every extra key's id in
  // the new order, never the primary key.
  const orderRequest = page.waitForRequest((request) => request.method() === "PUT" && new URL(request.url()).pathname === ORDER_PATH);
  await renamedRow.getByRole("button", { name: "Move key Added renamed up" }).click();
  expect((await orderRequest).postDataJSON()).toEqual({ credential_ids: ["cred-backup", "cred-added-1", "cred-rested"] });
  await expect
    .poll(() => page.locator(".channel-credential-row:not(.channel-credential-primary) strong").allTextContents())
    .toEqual(["Backup", "Added renamed", "Rested"]);

  // Delete asks first, then removes the row through the confirmed request.
  const deleteRequest = page.waitForRequest(
    (request) => request.method() === "DELETE" && new URL(request.url()).pathname === `${CREDENTIALS_PATH}/cred-added-1`,
  );
  await renamedRow.getByRole("button", { name: "Delete key Added renamed" }).click();
  const dialog = page.getByRole("alertdialog");
  await expect(dialog).toBeVisible();
  await expect(dialog).toContainText("Delete key Added renamed?");
  await expect(dialog).toContainText("Key sk-...cret will be removed from the pool");
  await dialog.getByRole("button", { name: "Confirm" }).click();
  await deleteRequest;
  await expect(page.locator(".channel-credential-row").filter({ hasText: "Added renamed" })).toHaveCount(0);
  await expect(page.getByText("2 extra keys")).toBeVisible();
});

test("channel key pool uses the singular count and quota handover copy for one extra key", async ({ page }) => {
  const state = emptyState([primaryCredential(), extraCredential("cred-only", "Only extra", "sk-...only", { position: 1 })]);
  await setup(page, state);
  await page.goto(`/channels/${CHANNEL_ID}`);

  await expect(page.getByRole("heading", { name: "API key pool" })).toBeVisible();
  await expect(page.getByText("1 extra key", { exact: true })).toBeVisible();
  await expect(page.getByText("1 extra keys")).toHaveCount(0);
  await expect(page.locator(".channel-credentials-panel")).toContainText(
    "The primary key leads the queue; after its quota is exhausted, the pool hands over to the extra keys in order.",
  );
});

test("channel key pool clears add and edit drafts when the route switches channels", async ({ page }) => {
  const state = emptyState([primaryCredential(), extraCredential("cred-only", "Only extra", "sk-...only", { position: 1 })]);
  const secondState = emptyState([primaryCredential({ api_key_hint: "sk-...second" })], { name: "Second Channel" });
  await setup(page, state, "en", { "second-channel": secondState });
  await page.goto(`/channels/${CHANNEL_ID}`);
  await expect(page.getByRole("heading", { name: "API key pool" })).toBeVisible();

  await page.getByLabel("Key name").fill("Leaked draft");
  await page.getByLabel("New key").fill("sk-draft-leak");
  const onlyRow = page.locator(".channel-credential-row").filter({ hasText: "Only extra" });
  await onlyRow.getByRole("button", { name: "Edit key Only extra" }).click();
  await onlyRow.getByLabel("Key name").fill("Leaked edit");
  await expect(onlyRow.getByLabel("Replacement key")).toBeVisible();

  // Client-side route change: the page stays mounted, so the panel must reset
  // on the channel id instead of carrying drafts and edit mode across channels.
  await page.evaluate(() => {
    window.history.pushState({}, "", "/channels/second-channel");
    window.dispatchEvent(new PopStateEvent("popstate"));
  });
  await expect(page.getByRole("heading", { level: 1, name: "Second Channel" })).toBeVisible();
  await expect(page.getByRole("heading", { name: "API key pool" })).toBeVisible();
  await expect(page.getByLabel("Key name")).toHaveValue("");
  await expect(page.getByLabel("New key")).toHaveValue("");
  await expect(page.getByLabel("Replacement key")).toHaveCount(0);
  await expect(page.locator("body")).not.toContainText("Leaked draft");
  await expect(page.locator("body")).not.toContainText("Leaked edit");
  await expect(page.locator("body")).not.toContainText("sk-draft-leak");
});

test("channel key pool marks only the busy row and shows a pending spinner during a write", async ({ page }) => {
  const state = emptyState([
    primaryCredential(),
    extraCredential("cred-backup", "Backup", "sk-...backup", { position: 1 }),
    extraCredential("cred-second", "Second", "sk-...second", { position: 2 }),
  ]);
  await setup(page, state);
  let releaseToggle;
  const toggleGate = new Promise((resolve) => {
    releaseToggle = resolve;
  });
  await page.route("**/api/channels/openai-primary/credentials/cred-backup", async (route) => {
    if (route.request().method() === "PATCH") {
      await toggleGate;
    }
    await route.fallback();
  });
  await page.goto(`/channels/${CHANNEL_ID}`);
  const backupRow = page.locator(".channel-credential-row").filter({ hasText: "Backup" });
  const secondRow = page.locator(".channel-credential-row").filter({ hasText: "Second" });
  await expect(backupRow).toHaveAttribute("aria-busy", "false");

  await backupRow.getByRole("switch", { name: "Enable key Backup" }).click();
  await expect(backupRow).toHaveAttribute("aria-busy", "true");
  await expect(backupRow.getByRole("switch", { name: "Enable key Backup" })).toBeDisabled();
  await expect(backupRow.locator("svg.animate-spin")).toHaveCount(1);
  await expect(secondRow).toHaveAttribute("aria-busy", "false");

  releaseToggle();
  await expect(backupRow).toHaveAttribute("aria-busy", "false");
  await expect(backupRow).toContainText("Disabled");
});

test("channel key pool falls back to the primary key when credentials are absent", async ({ page }) => {
  const state = emptyState(null, { api_key_hint: "sk-...legacy" });
  state.legacyHint = "sk-...legacy";
  state.enabled = false;
  await setup(page, state);
  await page.goto(`/channels/${CHANNEL_ID}`);

  await expect(page.getByRole("heading", { name: "API key pool" })).toBeVisible();
  await expect(page.getByText("0 extra keys")).toBeVisible();
  const primaryRow = page.locator(".channel-credential-primary");
  await expect(primaryRow).toContainText("Primary key");
  await expect(primaryRow).toContainText("sk-...legacy");
  await expect(primaryRow).toContainText("Disabled");
  await expect(primaryRow.getByRole("button")).toHaveCount(0);
  await expect(page.getByText("No additional keys")).toBeVisible();
  await expect(page.getByText("This channel payload does not list additional keys; only the primary key is shown.")).toBeVisible();
  await expect(page.getByRole("button", { name: "Add key" })).toBeVisible();
});

test("channel key pool labels every state and action in zh-CN", async ({ page }) => {
  const state = emptyState([
    primaryCredential(),
    extraCredential("cred-backup", "Backup", "sk-...backup", { position: 1 }),
    extraCredential("cred-rested", "Rested", "sk-...rested", {
      position: 2,
      state: "quota_rested",
      quota_rest_until: "2026-12-29T12:00:00Z",
      quota_rest_reason: "rate_limited",
    }),
    extraCredential("cred-offline", "Offline", "sk-...offline", { position: 3, enabled: false, state: "disabled" }),
  ]);
  await setup(page, state, "zh-CN");
  await page.goto(`/channels/${CHANNEL_ID}`);

  await expect(page.getByRole("heading", { name: "API Key 池" })).toBeVisible();
  await expect(page.getByText("3 个额外密钥")).toBeVisible();
  const primaryRow = page.locator(".channel-credential-primary");
  await expect(primaryRow).toContainText("主密钥");
  await expect(primaryRow).toContainText("使用中");
  await expect(primaryRow).toContainText("主密钥请在“编辑渠道”中修改。");
  await expect(page.locator(".channel-credential-row").filter({ hasText: "Backup" })).toContainText("待命");
  const restedRow = page.locator(".channel-credential-row").filter({ hasText: "Rested" });
  await expect(restedRow).toContainText("额度冷却中");
  await expect(restedRow).toContainText(/冷却至/);
  await expect(restedRow).toContainText("原因：rate_limited");
  await expect(page.locator(".channel-credential-row").filter({ hasText: "Offline" })).toContainText("已停用");

  await expect(page.getByRole("button", { name: "添加密钥" })).toBeVisible();
  await expect(page.getByLabel("新密钥")).toBeVisible();
  await expect(page.getByRole("button", { name: "删除密钥 Backup" })).toBeVisible();
  await expect(page.getByRole("button", { name: "上移密钥 Rested" })).toBeVisible();
  await expect(page.getByRole("button", { name: "下移密钥 Rested" })).toBeVisible();
});
