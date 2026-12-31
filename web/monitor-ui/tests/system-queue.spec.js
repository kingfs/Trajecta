import { expect, test } from "@playwright/test";

/*
 * The analysis queue panel on the System page.
 *
 * The page is a status view: transport mode/connection, parse and backfill
 * ledger counts, and the live JetStream state of each work topic. Runtime
 * policy (retry bound and backfill pacing) lives in a configuration dialog, and
 * the deployment-level NATS access is shown read-only with the Compose snippet
 * because changing it requires a restart.
 */

const queueFixture = () => ({
  parse_max_attempts: 3,
  backfill_enabled: true,
  backfill_batch_size: 2,
  backfill_interval_ms: 5000,
  backfill_chunk_size: 1000,
  backfill_low_watermark: 200,
  backfill_scope: "declarers",
  queue: {
    fresh_queued: 4,
    fresh_running: 1,
    backfill_queued: 120,
    backfill_running: 0,
    running: 1,
    failed: 7,
    attributed: 315,
    analysis_queued: 3,
    analysis_running: 2,
    oldest_queued_age_seconds: 420,
    oldest_parse_queued_age_seconds: 420,
    oldest_analysis_queued_age_seconds: 95,
    stuck_running_threshold_seconds: 1800,
    stuck_running: 2,
    stuck_parse_running: 1,
    stuck_analysis_running: 1,
  },
  backfill: { project_through: "2026-11-20T10:00:00Z", completed_at: null },
  runtime_attached: true,
  stats: {
    transport: { mode: "external", stream_prefix: "trajecta", connected: true, external_url: "nats://nats:4222" },
    topics: [
      {
        topic: "parse.fresh",
        stream: "trajecta_parse_fresh",
        subject: "trajecta.parse.fresh",
        messages: 4,
        bytes: 2048,
        consumers: 1,
        consumer: "trajecta_parse_fresh_parse_workers",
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
        consumer: "trajecta_parse_backfill_parse_workers",
        pending: 120,
        ack_pending: 0,
        redelivered: 0,
      },
      {
        topic: "analysis",
        stream: "trajecta_analysis",
        subject: "trajecta.analysis",
        messages: 2,
        bytes: 512,
        consumers: 1,
        consumer: "trajecta_analysis_analysis_workers",
        pending: 0,
        ack_pending: 2,
        redelivered: 1,
      },
    ],
  },
});

let queueState;

test.beforeEach(async ({ page }) => {
  queueState = queueFixture();
  await page.addInitScript(() => {
    localStorage.setItem("trajecta.monitor.language", "en");
    localStorage.setItem("trajecta.monitor.token", "test-monitor-jwt");
  });
  await page.route("**/api/**", async (route) => {
    const request = route.request();
    const url = new URL(request.url());
    const lightQueue = () => {
      const { stats, ...light } = queueState;
      return light;
    };
    if (url.pathname === "/api/auth/status") return route.fulfill({ json: { auth_required: false } });
    if (url.pathname === "/api/auth/me") return route.fulfill({ json: { username: "local", role: "local" } });
    if (url.pathname === "/api/settings/analysis-queue" && request.method() === "PATCH") {
      const patch = JSON.parse(request.postData() || "{}");
      queueState = { ...queueState, ...patch };
      return route.fulfill({ json: lightQueue() });
    }
    if (url.pathname === "/api/settings/analysis-queue") {
      return route.fulfill({ json: url.searchParams.get("include_stats") === "1" ? queueState : lightQueue() });
    }
    if (url.pathname === "/api/settings/analysis-queue/reset-backfill") {
      queueState = { ...queueState, backfill: {} };
      return route.fulfill({ json: lightQueue() });
    }
    if (url.pathname === "/api/projects/detection") {
      return route.fulfill({
        json: { declared: 0, rejected: 0, by_reason: [], by_harness: [], recent: [], window: "all", refreshed_at: "2026-12-20T10:00:00Z" },
      });
    }
    return route.fulfill({ json: {} });
  });
});

test("the queue page shows transport state, topic statistics and opens the configuration dialog", async ({ page }) => {
  const statusReads = [];
  page.on("request", (request) => {
    if (request.method() === "GET" && request.url().includes("/api/settings/analysis-queue")) {
      statusReads.push(new URL(request.url()).searchParams.get("include_stats"));
    }
  });
  await page.goto("/system?tab=queue");

  const statusPanel = page.locator("section").filter({ has: page.getByRole("heading", { name: "Queue status" }) });
  await expect(statusPanel).toBeVisible();
  await expect(statusPanel).toContainText("External queue");
  await expect(statusPanel).toContainText("Active");
  await expect(statusPanel).toContainText("Connected");
  await expect(statusPanel).toContainText("nats://nats:4222");
  await expect(statusPanel).toContainText("trajecta");
  await expect(statusPanel.getByRole("button", { name: "Edit configuration" })).toBeVisible();

  await expect(page.getByRole("heading", { name: "Queue and topic statistics" })).toBeVisible();
  await expect(page.getByRole("heading", { name: "Backlog and stuck running" })).toBeVisible();
  await expect(page.getByText("Oldest queued wait", { exact: true })).toBeVisible();
  await expect(page.getByText("7m", { exact: true }).first()).toBeVisible();
  await expect(page.getByText("Stuck running", { exact: true })).toBeVisible();
  await expect(page.getByText("parse 1 · analysis 1 · over 30m")).toBeVisible();
  await expect(page.getByText("parse 7m · analysis 1m 35s")).toBeVisible();
  await expect(page.getByText(/trajecta analyze recover-stuck/)).toBeVisible();
  const topicRows = page.locator(".system-table-row--topic");
  await expect(topicRows).toHaveCount(3);
  await expect(topicRows.nth(0)).toContainText("parse.fresh");
  await expect(topicRows.nth(0)).toContainText("trajecta_parse_fresh");
  await expect(topicRows.nth(2)).toContainText("analysis");
  await expect(page.getByRole("heading", { name: "Historical backfill" })).toBeVisible();
  await expect(page.getByRole("button", { name: "Re-run the historical sweep" })).toBeVisible();
  // The live topic table depends on the opt-in broker statistics read.
  expect(statusReads).toContain("1");

  // The policy form is in the dialog now, not inline on the page.
  await expect(page.locator("#queue-parse-max-attempts")).toHaveCount(0);
  await page.getByRole("button", { name: "Edit configuration" }).click();
  const dialog = page.getByRole("dialog", { name: "Queue configuration" });
  await expect(dialog).toBeVisible();
  await expect(dialog.getByRole("heading", { name: "Runtime policy" })).toBeVisible();
  await expect(dialog.getByRole("heading", { name: "Deployment access (read-only)" })).toBeVisible();
  await expect(dialog.getByText("TRAJECTA_QUEUE_MODE=external")).toBeVisible();
  await expect(dialog.locator("#queue-parse-max-attempts")).toHaveValue("3");
  await dialog.getByRole("button", { name: "Cancel" }).click();
  await expect(dialog).toHaveCount(0);
});

test("saving the dialog sends only retained fields and refreshes the page", async ({ page }) => {
  const patches = [];
  page.on("request", (request) => {
    if (request.method() === "PATCH" && request.url().includes("/api/settings/analysis-queue")) {
      patches.push(JSON.parse(request.postData() || "{}"));
    }
  });

  await page.goto("/system?tab=queue");
  await page.getByRole("button", { name: "Edit configuration" }).click();
  const dialog = page.getByRole("dialog", { name: "Queue configuration" });
  await expect(dialog).toBeVisible();
  // The retired polling controls are gone, not merely disabled.
  await expect(page.locator("#queue-parse-batch, #queue-parse-interval, #queue-analysis-batch, #queue-analysis-interval")).toHaveCount(0);
  await expect(page.getByText("Fresh lane")).toHaveCount(0);
  await expect(page.getByText("Reanalysis queue")).toHaveCount(0);

  await dialog.locator("#queue-backfill-batch").fill("40");
  await dialog.locator("#queue-parse-max-attempts").fill("5");
  await dialog.getByRole("button", { name: "Save", exact: true }).click();

  await expect(dialog).toHaveCount(0);
  await expect(page.getByText("Queue settings saved and applied")).toBeVisible();
  expect(patches).toHaveLength(1);
  expect(patches[0]).toEqual({
    parse_max_attempts: 5,
    backfill_enabled: true,
    backfill_batch_size: 40,
    backfill_interval_ms: 5000,
    backfill_chunk_size: 1000,
    backfill_low_watermark: 200,
    backfill_scope: "declarers",
  });
  for (const [key, value] of Object.entries(patches[0])) {
    const isNumber = key.startsWith("backfill_") && key !== "backfill_enabled" && key !== "backfill_scope";
    if (isNumber) expect(typeof value, `${key} must be a number`).toBe("number");
  }
  expect(typeof patches[0].parse_max_attempts).toBe("number");
  expect(Object.keys(patches[0]).sort()).toEqual([
    "backfill_batch_size",
    "backfill_chunk_size",
    "backfill_enabled",
    "backfill_interval_ms",
    "backfill_low_watermark",
    "backfill_scope",
    "parse_max_attempts",
  ]);

  // The save invalidates the status read, so the page shows the new value.
  const backfillPanel = page.locator("section").filter({ has: page.getByRole("heading", { name: "Historical backfill" }) });
  await expect(backfillPanel.locator(".system-fact").filter({ hasText: "Backfill batch size" })).toContainText("40");
});

test("re-running the sweep clears the cursor after a confirmation", async ({ page }) => {
  const resets = [];
  page.on("request", (request) => {
    if (request.method() === "POST" && request.url().includes("/reset-backfill")) resets.push(request.url());
  });

  await page.goto("/system?tab=queue");
  await page.getByRole("button", { name: "Re-run the historical sweep" }).click();

  const dialog = page.getByRole("alertdialog");
  await expect(dialog).toBeVisible();
  await expect(
    dialog.getByText(
      "Re-running queues history again from the newest trace (parse only; nothing already attributed is changed). Continue?",
    ),
  ).toBeVisible();
  await dialog.getByRole("button", { name: /^confirm$/i }).click();

  await expect.poll(() => resets.length).toBe(1);
  await expect(page.getByText("The sweep has not started yet")).toBeVisible();
});

test("embedded transport and unavailable broker statistics still render the queue page", async ({ page }) => {
  queueState.stats = {
    transport: { mode: "embedded", stream_prefix: "custom", connected: false, embedded_store_dir: "/app/data/traces/queue" },
    topics: [],
    error: "dial nats://REDACTED:REDACTED@nats:4222 failed",
  };
  await page.goto("/system?tab=queue");

  const statusPanel = page.locator("section").filter({ has: page.getByRole("heading", { name: "Queue status" }) });
  await expect(statusPanel).toContainText("Embedded queue");
  await expect(statusPanel).toContainText("Not connected");
  await expect(statusPanel).toContainText("/app/data/traces/queue");
  await expect(statusPanel).toContainText("custom");
  await expect(page.getByText("Queue statistics unavailable")).toBeVisible();
  await expect(page.getByText("dial nats://REDACTED:REDACTED@nats:4222 failed")).toBeVisible();
  await expect(page.getByRole("button", { name: "Edit configuration" })).toBeVisible();
});
