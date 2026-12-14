import { expect, test } from "@playwright/test";

// Visual regression against the real Monitor fixture server (Task 3.65).
// Determinism comes from three things: English locale, animations disabled, and
// a style that hides the fixture's generated ids/timestamps (they change every
// server start, the layout they sit in does not). A padding change still moves
// the layout, so the diff catches it.
const VIEWPORTS = [
  { name: "desktop", width: 1440, height: 900 },
  { name: "mobile", width: 390, height: 844 },
];

const ROUTES = [
  { name: "overview", path: "/overview" },
  { name: "traces", path: "/traces" },
  { name: "trace-detail", path: null }, // filled from the fixture trace
  { name: "sessions", path: "/traces?tab=sessions" },
  { name: "channels", path: "/channels" },
  { name: "models", path: "/models" },
  { name: "quality", path: "/quality" },
  { name: "system", path: "/system" },
];

test.beforeEach(async ({ page }) => {
  await page.addInitScript(() => {
    window.localStorage.setItem("trajecta.monitor.language", "en");
  });
});

test("captures the eight core routes at both viewports", async ({ page }) => {
  const traces = await (await page.request.get("/api/traces?limit=1")).json();
  const traceID = traces.items?.[0]?.id;
  expect(traceID, "fixture server must seed a trace").toBeTruthy();
  for (const viewport of VIEWPORTS) {
    await page.setViewportSize({ width: viewport.width, height: viewport.height });
    for (const route of ROUTES) {
      const path = route.path ?? `/traces/${encodeURIComponent(traceID)}`;
      await page.goto(path);
      await page.locator("h1, h2").first().waitFor({ state: "visible" });
      await page.addStyleTag({
        content: `
          *, *::before, *::after { animation: none !important; transition: none !important; caret-color: transparent !important; }
          a[href^="/traces/"], a[href^="/sessions/"], .mono, .tabular-nums, time { visibility: hidden !important; }
        `,
      });
      await expect(page).toHaveScreenshot(`${route.name}-${viewport.name}.png`, {
        fullPage: true,
        animations: "disabled",
        maxDiffPixelRatio: 0.001,
      });
    }
  }
});
