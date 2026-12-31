import { expect, test } from "@playwright/test";

/*
 * The System page's service-status tab and the project-detection health panel.
 *
 * The service-status tab has to read the process, database and queue facts the
 * page already owns: "Running" is only allowed when the response actually
 * proves it, an unsupported database is shown as not applicable, and a
 * missing fact or failed read is shown as unknown rather than a green check.
 * The summary belongs to this tab instead of following every tab.
 */

const queue = {
  parse_max_attempts: 3,
  backfill_enabled: true,
  backfill_batch_size: 2,
  backfill_interval_ms: 5000,
  backfill_chunk_size: 1000,
  backfill_low_watermark: 200,
  backfill_scope: "declarers",
  queue: { fresh_queued: 4, backfill_queued: 120, running: 1, failed: 7, attributed: 315 },
  backfill: { project_through: "2026-11-20T10:00:00Z", completed_at: null },
  runtime_attached: true,
};

const detection = {
  declared: 12,
  rejected: 3,
  by_reason: [{ label: "placeholder", count: 1 }],
  by_harness: [
    { harness: "claude-code", declared: 10, rejected: 2 },
    { harness: "codex", declared: 2, rejected: 1 },
  ],
  recent: [],
  window: "all",
  refreshed_at: "2026-12-20T10:00:00Z",
};

async function mockAuthentication(page) {
  await page.addInitScript(() => {
    localStorage.setItem("trajecta.monitor.language", "en");
    localStorage.setItem("trajecta.monitor.token", "test-monitor-jwt");
  });
  await page.route("**/api/**", async (route) => {
    const url = new URL(route.request().url());
    if (url.pathname === "/api/auth/status") return route.fulfill({ json: { auth_required: false } });
    if (url.pathname === "/api/auth/me") return route.fulfill({ json: { username: "local", role: "local" } });
    if (url.pathname === "/api/settings/network-proxy") {
      return route.fulfill({ json: { enabled: false, http_proxy: "", https_proxy: "", no_proxy: "" } });
    }
    if (url.pathname === "/api/settings/analysis-queue") return route.fulfill({ json: queue });
    if (url.pathname === "/api/projects/detection") return route.fulfill({ json: detection });
    if (url.pathname === "/api/projects/backfill" && route.request().method() === "POST") {
      return route.fulfill({ json: { queued: 2, window: "all" } });
    }
    if (url.pathname === "/api/system/runtime") {
      return route.fulfill({
        json: {
          go_version: "go1.26.5",
          goos: "linux",
          goarch: "amd64",
          uptime_seconds: 3600,
          db_pool: { driver: "postgres", in_use: 1, max_open: 10 },
        },
      });
    }
    if (url.pathname === "/api/system/host") {
      return route.fulfill({
        json: {
          process: {
            pid: 4321,
            rss_bytes: 64 * 1024 ** 2,
            cpu_percent: 1.5,
            started_at: "2026-12-20T09:00:00Z",
          },
        },
      });
    }
    if (url.pathname === "/api/system/db") {
      return route.fulfill({
        json: {
          driver: "postgres",
          supported: true,
          unsupported: false,
          server: { version: "PostgreSQL 17.2" },
          database: { size_bytes: 5 * 1024 ** 3 },
          activity: { sessions: 2, total_sessions: 5 },
        },
      });
    }
    return route.fulfill({ json: {} });
  });
}

function servicePanel(page, name) {
  return page
    .locator('[data-slot="service-status"] > section')
    .filter({ has: page.getByRole("heading", { name, exact: true }) });
}

test("the service-status tab reads process, database and queue state from their APIs", async ({ page }) => {
  await mockAuthentication(page);
  await page.goto("/system?tab=services");

  await expect(page.getByRole("tab", { name: "Service status", selected: true })).toBeVisible();
  const processPanel = servicePanel(page, "Process");
  const databasePanel = servicePanel(page, "Database");
  const queuePanel = servicePanel(page, "Queue");
  await expect(processPanel.locator(".service-status-tag")).toHaveText("Running");
  await expect(databasePanel.locator(".service-status-tag")).toHaveText("Running");
  await expect(queuePanel.locator(".service-status-tag")).toHaveText("Running");

  // The tab is a status hub: it shows the key facts and links to the detail tabs.
  await expect(processPanel).toContainText("4,321");
  await expect(processPanel).toContainText("go1.26.5");
  await expect(processPanel.getByRole("link", { name: "Open runtime" })).toHaveAttribute("href", "/system?tab=runtime");
  await expect(databasePanel).toContainText("PostgreSQL 17.2");
  await expect(databasePanel.getByRole("link", { name: "Open database statistics" })).toHaveAttribute("href", "/system?tab=database");
  await expect(queuePanel).toContainText("315");
  await expect(queuePanel.getByRole("link", { name: "Adjust queue policy" })).toHaveAttribute("href", "/system?tab=queue");

  // The status summary no longer follows every tab.
  await page.goto("/system?tab=runtime");
  await expect(page.locator('[data-slot="service-status"]')).toHaveCount(0);
  await page.goto("/system?tab=network");
  await expect(page.locator('[data-slot="service-status"]')).toHaveCount(0);
});

test("a response without the expected facts is shown as unknown", async ({ page }) => {
  await mockAuthentication(page);
  await page.route("**/api/system/runtime", (route) => route.fulfill({ json: {} }));
  await page.route("**/api/system/db", (route) => route.fulfill({ json: {} }));
  await page.route("**/api/settings/analysis-queue", (route) => route.fulfill({ json: {} }));

  await page.goto("/system?tab=services");

  await expect(servicePanel(page, "Process").locator(".service-status-tag")).toHaveText("Unknown");
  await expect(servicePanel(page, "Database").locator(".service-status-tag")).toHaveText("Unknown");
  await expect(servicePanel(page, "Queue").locator(".service-status-tag")).toHaveText("Unknown");
});

test("an unsupported database and a detached queue have their own states", async ({ page }) => {
  await mockAuthentication(page);
  await page.route("**/api/system/db", (route) =>
    route.fulfill({ json: { driver: "sqlite", supported: false, unsupported: true, reason: "postgres only" } }),
  );
  await page.route("**/api/settings/analysis-queue", (route) =>
    route.fulfill({ json: { ...queue, runtime_attached: false } }),
  );

  await page.goto("/system?tab=services");

  const processPanel = servicePanel(page, "Process");
  const databasePanel = servicePanel(page, "Database");
  const queuePanel = servicePanel(page, "Queue");
  await expect(processPanel.locator(".service-status-tag")).toHaveText("Running");
  await expect(databasePanel.locator(".service-status-tag")).toHaveText("Not applicable");
  await expect(databasePanel).toContainText("Running on sqlite; PostgreSQL statistics are unavailable.");
  await expect(queuePanel.locator(".service-status-tag")).toHaveText("Saved only (no worker here)");
  // The detached override must keep the rest of the queue snapshot, proving the
  // route spreads the module fixture rather than shadowing it.
  await expect(queuePanel).toContainText("315");
});

test("the queue tab shows project-detection health and starts a backfill", async ({ page }) => {
  await mockAuthentication(page);
  const backfills = [];
  page.on("request", (request) => {
    if (request.method() === "POST" && request.url().includes("/api/projects/backfill")) {
      backfills.push(request.url());
    }
  });

  await page.goto("/system?tab=queue");

  const panel = page
    .locator("section")
    .filter({ has: page.getByRole("heading", { name: "Project detection health" }) });
  await expect(panel).toBeVisible();
  await expect(panel.getByText("Declared: 12", { exact: true })).toBeVisible();
  await expect(panel.getByText("Rejected: 3", { exact: true })).toBeVisible();
  await expect(panel.getByText("claude-code")).toBeVisible();
  await expect(panel.getByText("10 / 2")).toBeVisible();
  await expect(panel.getByRole("link", { name: "Projects" })).toHaveAttribute("href", "/traces?tab=projects");

  await page.getByRole("button", { name: "Backfill history" }).click();
  await expect.poll(() => backfills.length).toBe(1);
  await expect(page.getByText("Backfill started")).toBeVisible();
});
