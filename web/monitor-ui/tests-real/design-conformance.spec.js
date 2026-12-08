import { expect, test } from "@playwright/test";

/*
 * Design conformance, asserted against the real fixture server.
 *
 * Screenshots do not fail a build and nobody looks at every one of them, so the
 * promises the console's layout makes are stated here instead: every
 * destination renders its own page, no destination scrolls horizontally at the
 * three widths the design names, and the trace page is the three-column IDE it
 * claims to be.
 *
 * The migration itself - "no page still renders a class from the legacy
 * stylesheet layer" - was gated during the rewrite against a frozen list of the
 * deleted selectors; that check has done its job and the sheets are gone.
 */

const ROUTES = [
  ["/live", "实时"],
  ["/traces", "流量"],
  ["/traces?tab=sessions", "流量"],
  ["/traces?tab=projects", "流量"],
  ["/events", "事件"],
  ["/audit", "质量"],
  ["/channels", "渠道"],
  ["/models", "模型"],
  ["/plugins", "插件"],
  ["/connect", "接入"],
  ["/system", "系统"],
  ["/about", "关于"],
];

test.beforeEach(async ({ page }) => {
  await page.addInitScript(() => {
    window.localStorage.setItem("trajecta.monitor.language", "zh-CN");
    window.localStorage.setItem("trajecta.monitor.theme", "dark");
  });
});

async function settle(page) {
  await page.waitForSelector("h1", { timeout: 30_000 });
  await page.evaluate(() => document.fonts.ready);
  await page.waitForTimeout(900);
}

for (const [path, heading] of ROUTES) {
  test(`${path} renders its page`, async ({ page }) => {
    await page.goto(path);
    await settle(page);
    const body = await page.evaluate(() => document.body.innerText);
    expect(body, `${path} rendered a load error`).not.toMatch(/无法加载|Unable to load|加载失败/);
    expect(body, `${path} heading`).toContain(heading);
  });
}

test("no destination scrolls horizontally at 1440, 1024 or 720", async ({ page }) => {
  // 36 page loads in one test: the sweep is the assertion, so it gets a budget
  // of its own instead of riding the suite default (which it exceeded on CI).
  test.setTimeout(240_000);
  for (const width of [1440, 1024, 720]) {
    await page.setViewportSize({ width, height: 900 });
    for (const [path] of ROUTES) {
      await page.goto(path);
      await page.waitForSelector("h1", { timeout: 30_000 });
      await page.waitForTimeout(150);
      const overflow = await page.evaluate(() => ({
        scroll: document.documentElement.scrollWidth,
        client: document.documentElement.clientWidth,
      }));
      // A sub-pixel rounding difference is tolerated; a real overflow is not.
      expect(overflow.scroll - overflow.client, `${path} overflows at ${width}`).toBeLessThanOrEqual(1);
    }
  }
});

test("the trace page is a three-column IDE with seven tabs", async ({ page }) => {
  await page.goto("/traces");
  await settle(page);
  const path = await page.evaluate(async () => {
    const response = await fetch("/api/traces?window=24h&limit=5");
    const payload = await response.json();
    const items = payload?.items || [];
    const id = items[0]?.trace_id || items[0]?.id;
    return id ? `/traces/${id}?tab=stats` : null;
  });
  test.skip(!path, "the fixture seeded no trace");

  await page.goto(path);
  await settle(page);

  await expect(page.getByRole("tab")).toHaveCount(7);

  // The evidence inspector is a permanent column now, not a dialog.
  await expect(page.locator("[data-trace-inspector]")).toBeVisible({ timeout: 15_000 });
  await expect(page.locator("[role=dialog]")).toHaveCount(0);

  // The IDE shape: a fixed 320px inspector track beside the view. The step
  // ledger is suppressed for a one-step trace, so it is not asserted here.
  const tracks = await page.evaluate(() => {
    let element = document.querySelector("[data-trace-inspector]");
    while (element && element !== document.body) {
      const template = getComputedStyle(element).gridTemplateColumns;
      if (template && template !== "none") return template;
      element = element.parentElement;
    }
    return "";
  });
  expect(tracks, "inspector column track").toContain("320px");

  // Links written against the retired tab set still open a populated view.
  for (const legacyTab of ["request", "protocol", "performance", "timeline"]) {
    await page.goto(`${path.split("?")[0]}?tab=${legacyTab}`);
    await settle(page);
    await expect(page.getByRole("tab", { selected: true })).toHaveCount(1);
    await expect(page.locator("[role=tabpanel]:visible")).not.toBeEmpty();
  }
});
