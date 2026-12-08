import { expect, test } from "@playwright/test";

// The session ATIF export lives in the page header now (the old collapsed
// "ATIF session trajectory" preview block is gone: the default export itself
// carries the client-visible trajectory, so a second preview read of the same
// bytes only bought a slower page). What the spec still pins is the part an
// operator depends on: nothing is re-parsed until the export is clicked, the
// download is authenticated with the session cookie, and a failed export names
// the server's reason and leaves the button usable for a retry.
const session = {
  summary: { session_id: "export-session", session_source: "header.session_id", request_count: 1, providers: [] },
  traces: [], timeline: [], analysis: [],
};

const record = {
  schema_version: "ATIF-v1.8",
  session_id: "export-session",
  agent: { name: "unknown", version: "unknown" },
  steps: [{ step_id: 1, source: "user", message: "hello" }],
  extra: { warnings: [] },
};

test.beforeEach(async ({ page, context, baseURL }) => {
  await context.addCookies([{ name: "trajecta_monitor_session", value: "test-monitor-session", url: baseURL, httpOnly: true, sameSite: "Lax" }]);
  await page.addInitScript(() => {
    localStorage.setItem("trajecta.monitor.language", "en");
  });
  await page.route("**/api/**", async (route) => {
    const path = new URL(route.request().url()).pathname;
    if (path === "/api/auth/status") return route.fulfill({ json: { auth_required: false } });
    if (path === "/api/sessions/export-session") return route.fulfill({ json: session });
    return route.fulfill({ json: {} });
  });
});

test("session ATIF export requires a click and downloads authenticated JSONL", async ({ page }) => {
  const reads = [];
  await page.route("**/api/sessions/export-session/trajectory", async (route) => {
    reads.push(await route.request().allHeaders());
    await route.fulfill({ contentType: "application/x-ndjson", body: JSON.stringify(record) + "\n" });
  });
  // The ATIF export re-parses every cassette of the session, so it is read only
  // when the button is clicked. What is asserted first is that opening the page
  // reads nothing.
  await page.goto("/sessions/export-session");
  const button = page.getByRole("button", { name: "Export trajectory (ATIF)" });
  await expect(button).toBeEnabled();
  expect(reads, "the page must not re-parse the session on mount").toHaveLength(0);

  const downloadPromise = page.waitForEvent("download");
  await button.click();
  const download = await downloadPromise;
  expect(download.suggestedFilename()).toBe("session-export-session.atif.jsonl");
  const stream = await download.createReadStream();
  let body = "";
  for await (const chunk of stream) body += chunk.toString();
  expect(body).toBe(JSON.stringify(record) + "\n");
  await expect(page.getByRole("region", { name: /Notifications/ })).toContainText("Trajectory downloaded. One complete session per JSONL line.");
  expect(reads).toHaveLength(1);
  expect(reads.every((headers) => headers.cookie?.includes("trajecta_monitor_session=test-monitor-session"))).toBe(true);
  expect(reads.every((headers) => headers.authorization === undefined)).toBe(true);
});

test("session ATIF export shows a failure and allows retry", async ({ page }) => {
  await page.route("**/api/sessions/export-session/trajectory", (route) => route.fulfill({ status: 404, json: { error: "Session has no recorded requests" } }));
  await page.goto("/sessions/export-session");
  const button = page.getByRole("button", { name: "Export trajectory (ATIF)" });
  await button.click();
  // The mutation reports the server's own message, not the dictionary fallback.
  await expect(page.getByRole("region", { name: /Notifications/ })).toContainText("Session has no recorded requests");
  await expect(button).toBeEnabled();
});
