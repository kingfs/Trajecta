import { expect, test } from "@playwright/test";
import { mkdirSync } from "node:fs";
import { resolve } from "node:path";

/*
 * One screenshot per destination, against the real fixture server.
 *
 * The list is the navigation model plus the two detail pages that need a real
 * id: the newest trace and the first channel. A capture whose id cannot be
 * resolved is skipped rather than captured as an error page - the point is to
 * see the design, not to prove the fixture.
 */

const STATIC = [
  "/live",
  "/traces",
  "/traces?tab=sessions",
  "/traces?tab=projects",
  "/events",
  "/audit",
  "/channels",
  "/models",
  "/plugins",
  "/connect",
  "/system",
  "/about",
];

// Playwright runs with the package as the working directory.
const shots = resolve(process.cwd(), "../../.scratch/shots");
mkdirSync(shots, { recursive: true });

test.beforeEach(async ({ page }) => {
  await page.addInitScript(() => {
    window.localStorage.setItem("trajecta.monitor.language", "zh-CN");
    window.localStorage.setItem("trajecta.monitor.theme", "dark");
  });
});

async function settle(page) {
  await page.waitForSelector("nav", { timeout: 30_000 });
  await page.waitForSelector("h1", { timeout: 30_000 });
  await page.evaluate(() => document.fonts.ready);
  await page.waitForTimeout(1200);
}

async function capture(page, path, name) {
  await page.goto(path);
  await settle(page);
  const text = await page.evaluate(() => document.body.innerText);
  // Never keep a screenshot of a load error: it is a bug to report, not a design
  // to review.
  expect(text, `${name} rendered a load error`).not.toMatch(/Unable to load|无法加载|加载失败/);
  expect(text.length, `${name} rendered an empty page`).toBeGreaterThan(150);
  await page.screenshot({ path: `${shots}/${name}.png`, fullPage: false });
}

for (const path of STATIC) {
  const name = path.replace(/^\//, "").replace(/[/?=&]+/g, "-");
  test(`capture ${name}`, async ({ page }) => {
    await capture(page, path, name);
  });
}

async function firstPath(page, apiPath, build) {
  const value = await page.evaluate(async (path) => {
    const response = await fetch(path, { credentials: "include" });
    if (!response.ok) return null;
    return response.json();
  }, apiPath);
  return build(value);
}

test("capture trace detail", async ({ page }) => {
  await page.goto("/traces");
  await settle(page);
  const path = await firstPath(page, "/api/traces?window=24h&limit=5", (payload) => {
    const items = payload?.items || payload?.traces || [];
    const id = items[0]?.trace_id || items[0]?.id;
    return id ? `/traces/${id}?tab=stats` : null;
  });
  test.skip(!path, "no seeded trace");
  await capture(page, path, "trace-detail-stats");
});

test("capture trace conversation", async ({ page }) => {
  await page.goto("/traces");
  await settle(page);
  const path = await firstPath(page, "/api/traces?window=24h&limit=5", (payload) => {
    const items = payload?.items || payload?.traces || [];
    const id = items[0]?.trace_id || items[0]?.id;
    return id ? `/traces/${id}` : null;
  });
  test.skip(!path, "no seeded trace");
  await capture(page, path, "trace-detail-conversation");
});

test("capture channel detail", async ({ page }) => {
  await page.goto("/channels");
  await settle(page);
  const path = await firstPath(page, "/api/channels", (payload) => {
    const items = payload?.items || payload?.channels || [];
    const id = items[0]?.id || items[0]?.channel_id;
    return id ? `/channels/${id}` : null;
  });
  test.skip(!path, "no seeded channel");
  await capture(page, path, "channel-detail");
});

test("capture model detail", async ({ page }) => {
  await page.goto("/models");
  await settle(page);
  const path = await firstPath(page, "/api/model-square", (payload) => {
    const items = payload?.items || payload?.models || [];
    const model = items[0]?.model;
    return model ? `/models/${encodeURIComponent(model)}` : null;
  });
  test.skip(!path, "no seeded model");
  await capture(page, path, "model-detail");
});
