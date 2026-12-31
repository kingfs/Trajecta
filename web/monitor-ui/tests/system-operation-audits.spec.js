import { expect, test } from "@playwright/test";

/*
 * The Operation Audit tab on the System page.
 *
 * The endpoint is an admin-only keyset list over the append-only management
 * audit table. This spec pins the parts a reader interacts with: the safe
 * columns render (including token actors and an empty error/change summary),
 * filters become the exact query params the endpoint accepts, "Load more"
 * follows `next_cursor` and appends instead of replacing, and empty/error
 * states stay distinguishable from a list that is merely still loading.
 */

const auditPageOne = {
  id: "audit-1",
  occurred_at: "2026-12-20T10:00:00Z",
  source: "monitor",
  actor_user_id: 1,
  actor_username: "admin",
  actor_role: "admin",
  actor_token_id: 0,
  actor_token_prefix: "",
  action: "channel.update",
  target_type: "channel",
  target_id: "openai-primary",
  target_label: "OpenAI Primary",
  outcome: "success",
  error_code: "",
  http_method: "PATCH",
  route_pattern: "/api/channels/{id}",
  request_id: "req-1",
  client_ip: "127.0.0.1",
  user_agent: "Mozilla/5.0 (Test Browser)",
  change_summary: { channel_id: "openai-primary", enabled: true },
  created_at: "2026-12-20T10:00:00Z",
};

const auditPageTwo = {
  id: "audit-2",
  occurred_at: "2026-12-20T09:30:00Z",
  source: "cli",
  actor_user_id: 0,
  actor_username: "deploy",
  actor_role: "",
  actor_token_id: 0,
  actor_token_prefix: "",
  action: "channel.model.update",
  target_type: "channel_model",
  target_id: "openai-primary/gpt-5",
  target_label: "",
  outcome: "failure",
  error_code: "invalid_model",
  http_method: "",
  route_pattern: "",
  request_id: "req-2",
  client_ip: "10.0.0.8",
  user_agent: "trajecta/1.2",
  change_summary: {},
  created_at: "2026-12-20T09:30:00Z",
};

const auditPageThree = {
  id: "audit-3",
  occurred_at: "2026-12-20T09:00:00Z",
  source: "mcp",
  actor_user_id: 0,
  actor_username: "",
  actor_role: "",
  actor_token_id: 7,
  actor_token_prefix: "sk-abc123",
  action: "model_alias.delete",
  target_type: "model_alias",
  target_id: "alias:gpt-4",
  target_label: "GPT-4 alias",
  outcome: "denied",
  error_code: "forbidden",
  http_method: "DELETE",
  route_pattern: "/api/model-aliases/{id}",
  request_id: "req-3",
  client_ip: "192.168.1.20",
  user_agent: "mcp-client/0.9",
  change_summary: { alias_key: "gpt-4" },
  created_at: "2026-12-20T09:00:00Z",
};

let auditRequests = [];

function auditResponse(url, items, extra = {}) {
  return {
    items,
    total: extra.total ?? 3,
    limit: Number(url.searchParams.get("limit") || "50"),
    has_more: extra.has_more ?? false,
    ...(extra.next_cursor ? { next_cursor: extra.next_cursor } : {}),
    refreshed_at: "2026-12-20T10:05:00Z",
  };
}

test.beforeEach(async ({ page }) => {
  auditRequests = [];
  await page.addInitScript(() => {
    localStorage.setItem("trajecta.monitor.language", "en");
    localStorage.setItem("trajecta.monitor.token", "test-monitor-jwt");
  });
  await page.route("**/api/**", async (route) => {
    const url = new URL(route.request().url());
    if (url.pathname === "/api/auth/status") return route.fulfill({ json: { auth_required: false } });
    if (url.pathname === "/api/auth/me") return route.fulfill({ json: { username: "admin", role: "admin", scope: "all" } });
    if (url.pathname === "/api/system/runtime") {
      return route.fulfill({ json: { go_version: "go1.26.5", goos: "linux", goarch: "amd64" } });
    }
    if (url.pathname === "/api/system/db") {
      return route.fulfill({ json: { driver: "postgres", supported: true, unsupported: false } });
    }
    if (url.pathname === "/api/settings/analysis-queue") {
      return route.fulfill({ json: { runtime_attached: true } });
    }
    if (url.pathname === "/api/operation-audits") {
      auditRequests.push(Object.fromEntries(url.searchParams.entries()));
      const q = url.searchParams.get("q");
      if (q === "no-match") {
        return route.fulfill({ json: { items: [], total: 0, limit: 50, has_more: false, refreshed_at: "2026-12-20T10:05:00Z" } });
      }
      if (q === "bad-filter") {
        return route.fulfill({ status: 400, json: { error: "invalid since parameter" } });
      }
      if (url.searchParams.get("cursor") === "cursor-2") {
        return route.fulfill({ json: auditResponse(url, [auditPageThree]) });
      }
      return route.fulfill({
        json: auditResponse(url, [auditPageOne, auditPageTwo], { has_more: true, next_cursor: "cursor-2" }),
      });
    }
    return route.fulfill({ json: {} });
  });
});

async function revealFilters(page, isMobile) {
  if (isMobile) {
    await page.getByRole("button", { name: /^Filters \(\d+\)$/ }).click();
  }
}

test("the operation audit tab renders the safe columns and appends the next cursor page", async ({ page }) => {
  await page.goto("/system?tab=operation-audits&limit=2");
  await expect(page.getByRole("tab", { name: "Operation Audit", selected: true })).toBeVisible();
  await expect(page.getByRole("heading", { name: "Operation Audit", exact: true })).toBeVisible();
  await expect(page.getByText("3 entries", { exact: true })).toBeVisible();

  // The table uses the same framed card, tinted header and reset sort control
  // as the other console lists; the sort affordance must not inherit the
  // browser's native button chrome.
  const table = page.locator('[data-slot="data-table"]');
  await expect(table).toHaveCSS("border-top-width", "1px");
  await expect(table).toHaveCSS("border-top-left-radius", "16px");
  const actionHeader = table.locator("thead th", { hasText: "Action" }).first();
  const actionSort = actionHeader.getByRole("button", { name: "Action", exact: true });
  await expect(actionSort).toHaveCSS("appearance", "none");
  await expect(actionSort).toHaveCSS("background-color", "rgba(0, 0, 0, 0)");
  await expect(actionSort).toHaveCSS("border-top-width", "0px");

  // The first request uses the URL's limit and sends no cursor.
  await expect.poll(() => auditRequests.length).toBe(1);
  expect(auditRequests[0]).toEqual({ limit: "2" });

  const rows = page.locator('[data-slot="data-table"] tbody tr');
  await expect(rows).toHaveCount(2);
  const first = rows.nth(0);
  await expect(first).toContainText("OpenAI Primary");
  await expect(first).toContainText("channel · openai-primary");
  await expect(first).toContainText("channel.update");
  await expect(first).toContainText("Monitor");
  await expect(first).toContainText("admin");
  await expect(first).toContainText("Admin");
  await expect(first).toContainText("Success");
  await expect(first).toContainText("PATCH");
  await expect(first).toContainText("/api/channels/{id}");
  await expect(first).toContainText("req-1");
  await expect(first).toContainText("127.0.0.1");
  await expect(first).toContainText("Mozilla/5.0 (Test Browser)");
  await expect(first).toContainText('{"channel_id":"openai-primary","enabled":true}');

  // The change summary is escaped JSON, and its full form is behind a native
  // disclosure instead of being interpolated as markup.
  await first.getByText("View full JSON").click();
  await expect(first.locator("pre")).toContainText('"channel_id": "openai-primary"');
  await expect(first.locator("pre")).toContainText('"enabled": true');

  // CLI rows fall back to an em dash for the HTTP fields they do not carry and
  // render an empty change summary without a disclosure.
  const second = rows.nth(1);
  await expect(second).toContainText("CLI");
  await expect(second).toContainText("Failure");
  await expect(second).toContainText("invalid_model");
  await expect(second).toContainText("deploy");
  await expect(second.locator("details")).toHaveCount(0);

  await expect(page.getByText("Showing 2 of 3")).toBeVisible();
  await expect(page.getByText("More entries available")).toBeVisible();
  await page.getByRole("button", { name: "Load more" }).click();

  await expect.poll(() => auditRequests.length).toBe(2);
  expect(auditRequests[1]).toEqual({ limit: "2", cursor: "cursor-2" });

  // "Load more" appends, so the first page stays on screen and the token actor
  // from page two joins the table.
  await expect(rows).toHaveCount(3);
  await expect(rows.nth(2)).toContainText("sk-abc123 · #7");
  await expect(rows.nth(2)).toContainText("Denied");
  await expect(rows.nth(2)).toContainText("forbidden");
  await expect(rows.nth(2)).toContainText("GPT-4 alias");
  await expect(page.getByText("All 3 entries loaded")).toBeVisible();
  await expect(page.getByRole("button", { name: "Load more" })).toHaveCount(0);
});

test("sortable audit headers cycle ascending, descending and the server order", async ({ page }) => {
  await page.goto("/system?tab=operation-audits");
  await expect(page.getByRole("heading", { name: "Operation Audit", exact: true })).toBeVisible();
  await expect.poll(() => auditRequests.length).toBe(1);

  const rows = page.locator('[data-slot="data-table"] tbody tr');
  await expect(rows).toHaveCount(2);
  const actionHeader = page.locator('[data-slot="data-table"] thead th', { hasText: "Action" }).first();
  const actionSort = actionHeader.getByRole("button", { name: "Action", exact: true });

  // The API returns newest first, so channel.update precedes channel.model.update.
  await expect(actionHeader).toHaveAttribute("aria-sort", "none");
  await expect(rows.nth(0)).toContainText("channel.update");
  await expect(rows.nth(1)).toContainText("channel.model.update");

  await actionSort.click();
  await expect(actionHeader).toHaveAttribute("aria-sort", "ascending");
  await expect(rows.nth(0)).toContainText("channel.model.update");
  await expect(rows.nth(1)).toContainText("channel.update");

  await actionSort.click();
  await expect(actionHeader).toHaveAttribute("aria-sort", "descending");
  await expect(rows.nth(0)).toContainText("channel.update");
  await expect(rows.nth(1)).toContainText("channel.model.update");

  // A third click clears the sort and restores the order received from the API.
  await actionSort.click();
  await expect(actionHeader).toHaveAttribute("aria-sort", "none");
  await expect(rows.nth(0)).toContainText("channel.update");
  await expect(rows.nth(1)).toContainText("channel.model.update");
});

test("filters become the endpoint query and reset returns to the default page", async ({ page, isMobile }) => {
  await page.goto("/system?tab=operation-audits");
  await expect(page.getByRole("heading", { name: "Operation Audit", exact: true })).toBeVisible();
  await expect.poll(() => auditRequests.length).toBe(1);
  expect(auditRequests[0]).toEqual({ limit: "50" });

  await revealFilters(page, isMobile);
  await page.getByLabel("Search").fill("ops");
  await page.getByLabel("Source").selectOption("cli");
  await page.getByLabel("Outcome").selectOption("failure");
  await page.getByLabel("Actor").fill("deploy");
  await page.getByLabel("Action").fill("channel.model.update");
  await page.getByLabel("Target type").fill("channel_model");
  await page.getByLabel("Target ID").fill("openai-primary/gpt-5");
  await page.getByLabel("Since").fill("2026-12-01");
  await page.getByLabel("Until").fill("2026-12-31");
  await page.getByLabel("Page size").fill("25");
  await page.getByRole("button", { name: "Apply", exact: true }).click();

  await expect.poll(() => auditRequests.length).toBe(2);
  expect(auditRequests[1]).toEqual({
    q: "ops",
    source: "cli",
    outcome: "failure",
    actor: "deploy",
    action: "channel.model.update",
    target_type: "channel_model",
    target_id: "openai-primary/gpt-5",
    since: "2026-12-01",
    until: "2026-12-31",
    limit: "25",
  });
  const appliedURL = new URL(page.url());
  expect(appliedURL.pathname).toBe("/system");
  expect(appliedURL.searchParams.get("tab")).toBe("operation-audits");
  expect(appliedURL.searchParams.get("q")).toBe("ops");
  expect(appliedURL.searchParams.get("source")).toBe("cli");
  expect(appliedURL.searchParams.get("limit")).toBe("25");
  await expect(page.getByText("Showing 2 of 3")).toBeVisible();

  await page.getByRole("button", { name: "Reset", exact: true }).click();
  // Reset returns to the canonical unfiltered URL. The unfiltered first page is
  // still fresh in the query cache, so the table reuses it instead of issuing a
  // redundant request; the URL and the form are the assertion here.
  await expect.poll(() => new URL(page.url()).searchParams.get("q")).toBeNull();
  const resetURL = new URL(page.url());
  expect(resetURL.searchParams.get("tab")).toBe("operation-audits");
  expect(resetURL.searchParams.get("limit")).toBeNull();
  expect(resetURL.searchParams.get("source")).toBeNull();
  await expect(page.getByLabel("Search")).toHaveValue("");
  await expect(page.getByLabel("Source")).toHaveValue("");
  await expect(page.getByLabel("Page size")).toHaveValue("50");
  await expect(page.locator('[data-slot="data-table"] tbody tr')).toHaveCount(2);
});

test("out-of-range page sizes are clamped before the request", async ({ page, isMobile }) => {
  await page.goto("/system?tab=operation-audits");
  await expect(page.getByRole("heading", { name: "Operation Audit", exact: true })).toBeVisible();
  await expect.poll(() => auditRequests.length).toBe(1);

  await revealFilters(page, isMobile);
  const limit = page.getByLabel("Page size");

  // 500 -> 200: the browser's native max must not block the submit before
  // applyFilters can clamp the value and the request is issued.
  await limit.fill("500");
  await page.getByRole("button", { name: "Apply", exact: true }).click();
  await expect.poll(() => auditRequests.length).toBe(2);
  expect(auditRequests[1]).toEqual({ limit: "200" });
  await expect(limit).toHaveValue("200");
  expect(new URL(page.url()).searchParams.get("limit")).toBe("200");

  // 0 -> 1: same for the lower bound.
  await limit.fill("0");
  await page.getByRole("button", { name: "Apply", exact: true }).click();
  await expect.poll(() => auditRequests.length).toBe(3);
  expect(auditRequests[2]).toEqual({ limit: "1" });
  await expect(limit).toHaveValue("1");
  expect(new URL(page.url()).searchParams.get("limit")).toBe("1");
});

test("an empty filtered result offers a reset and a rejected query is an error", async ({ page }) => {
  await page.goto("/system?tab=operation-audits&q=no-match");
  await expect(page.getByText("No operation audits match these filters")).toBeVisible();
  const emptyState = page.locator('[data-slot="empty-state"]').first();
  await emptyState.getByRole("button", { name: "Reset" }).click();
  await expect.poll(() => auditRequests.at(-1)).toEqual({ limit: "50" });
  await expect(page.locator('[data-slot="data-table"] tbody tr')).toHaveCount(2);

  await page.goto("/system?tab=operation-audits&q=bad-filter");
  await expect(page.getByText("Loading operation audits failed")).toBeVisible();
  await expect(page.getByText("invalid since parameter")).toBeVisible();
  await expect(page.getByRole("button", { name: "Retry" })).toBeVisible();
});
