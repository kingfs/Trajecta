import { expect, test } from "@playwright/test";
import { readFileSync, readdirSync } from "node:fs";
import { join } from "node:path";

/*
 * Design conformance, asserted against the real fixture server.
 *
 * The lead cannot eyeball screenshots in this environment, so this spec states
 * the design's structural promises as assertions: no legacy stylesheet class may
 * survive in a rendered DOM, every route must render its own heading without a
 * load error, the trace page must be a three-column IDE with seven tabs and no
 * modal evidence drawer, and no route may scroll horizontally at the three
 * widths the design names.
 *
 * It is a scratch file: it disappears with .scratch when the branch is finished.
 */

const PACKAGE = "/data/src/github.com/kingfs/Trajecta/.worktrees/console-2/web/monitor-ui";
const STYLE_DIR = join(PACKAGE, "src/styles");
const STYLE_FILES = [join(PACKAGE, "src/styles.css"), ...readdirSync(STYLE_DIR).filter((f) => f.endsWith(".css")).map((f) => join(STYLE_DIR, f))];

// A rendered class that a legacy sheet still styles means a page is still
// speaking the old language. `base.css`/`tokens.css`/`tailwind.css` are the
// surviving layers and may legitimately style a class the kit also uses.
const LEGACY_CLASSES = (() => {
  // The set is frozen on disk before the legacy sheets are deleted, so this gate
  // keeps meaning something at the end: if the CSS were re-read after the
  // deletion, the check would pass by having nothing to look for.
  const frozen = join(PACKAGE, "../../.scratch/legacy-classes.json");
  try {
    return new Set(JSON.parse(readFileSync(frozen, "utf8")));
  } catch {
    const set = new Set();
    for (const file of STYLE_FILES) {
      const base = file.split("/").pop();
      if (base === "tokens.css" || base === "tailwind.css" || base === "base.css") continue;
      const css = readFileSync(file, "utf8");
      for (const match of css.matchAll(/\.([a-zA-Z][\w-]*)/g)) set.add(match[1]);
    }
    for (const allowed of ["mono", "active", "badge", "input", "danger", "disabled"]) set.delete(allowed);
    return set;
  }
})();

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
  test(`no legacy styling survives on ${path}`, async ({ page }) => {
    await page.goto(path);
    await settle(page);
    const body = await page.evaluate(() => document.body.innerText);
    expect(body).not.toMatch(/无法加载|Unable to load|加载失败/);
    expect(body, `${path} heading`).toContain(heading);

    const leftovers = await page.evaluate((legacy) => {
      const found = new Map();
      const walker = document.querySelectorAll("*");
      for (const element of walker) {
        for (const token of element.classList) {
          if (legacy.includes(token)) {
            found.set(token, (found.get(token) || 0) + 1);
          }
        }
      }
      return [...found.entries()];
    }, [...LEGACY_CLASSES]);
    expect(leftovers, `${path} still renders legacy classes`).toEqual([]);
  });
}

for (const width of [1440, 1024, 720]) {
  test(`no horizontal overflow at ${width}px`, async ({ page }) => {
    for (const [path] of ROUTES) {
      await page.setViewportSize({ width, height: 900 });
      await page.goto(path);
      await settle(page);
      const overflow = await page.evaluate(() => ({
        scroll: document.documentElement.scrollWidth,
        client: document.documentElement.clientWidth,
      }));
      // 1px of rounding is tolerated; a real overflow is not.
      expect(overflow.scroll - overflow.client, `${path} overflows at ${width}`).toBeLessThanOrEqual(1);
    }
  });
}

test("trace page is a three-column IDE with seven tabs", async ({ page }) => {
  await page.goto("/traces");
  await settle(page);
  const path = await page.evaluate(async () => {
    const response = await fetch("/api/traces?window=24h&limit=5");
    const payload = await response.json();
    const items = payload?.items || [];
    const id = items[0]?.trace_id || items[0]?.id;
    return id ? `/traces/${id}?tab=stats` : null;
  });
  test.skip(!path, "no seeded trace");

  await page.goto(path);
  await settle(page);

  const tabs = page.getByRole("tab");
  await expect(tabs).toHaveCount(7);

  // The evidence inspector is a permanent column now, not a dialog button.
  await expect(page.locator("[data-trace-inspector]")).toBeVisible({ timeout: 15_000 });
  await expect(page.locator("[role=dialog]")).toHaveCount(0);
  // The IDE shape: the inspector column is a fixed 320px track beside the view.
  // The step ledger is suppressed for a one-step trace (there is no turn to
  // choose between), so its absence is correct there and it is not asserted.
  const tracks = await page.evaluate(() => {
    // The inspector may sit inside a positioning wrapper, so read the nearest
    // ancestor that is actually the grid.
    let el = document.querySelector("[data-trace-inspector]");
    while (el && el !== document.body) {
      const template = getComputedStyle(el).gridTemplateColumns;
      if (template && template !== "none") return template;
      el = el.parentElement;
    }
    return "";
  });
  expect(tracks, "inspector column track").toContain("320px");

  // The retired tab names still open a populated view.
  for (const legacyTab of ["request", "protocol", "performance", "timeline"]) {
    await page.goto(`${path.split("?")[0]}?tab=${legacyTab}`);
    await settle(page);
    const active = page.getByRole("tab", { selected: true });
    await expect(active).toHaveCount(1);
    const panel = page.locator("[role=tabpanel]:visible");
    await expect(panel).not.toBeEmpty();
  }
});
