import fs from "node:fs";
import path from "node:path";
import zlib from "node:zlib";
import { expect, test } from "@playwright/test";

// UI measurement against the real Monitor fixture server. It records the
// numbers the page batches are judged on (page height, tab count, row height,
// touch targets) plus the first-load budget (JS gzip and LCP), into one JSON so
// two runs can be compared without re-running the browser by hand.
//
// Route paths follow the current Monitor routes: quality lives at /audit and
// events at /events. The trace detail path comes from the fixture's seeded
// trace so no id is hardcoded.

const VIEWPORTS = [
  { name: "desktop", width: 1440, height: 900 },
  { name: "mobile", width: 390, height: 844 },
];

test.beforeEach(async ({ page }) => {
  await page.addInitScript(() => {
    window.localStorage.setItem("trajecta.monitor.language", "en");
    window.__lcp = 0;
    try {
      new PerformanceObserver((list) => {
        for (const entry of list.getEntries()) {
          window.__lcp = entry.startTime;
        }
      }).observe({ type: "largest-contentful-paint", buffered: true });
    } catch {
      // The observer type is Chromium-only; the fixture server runs Chromium.
    }
  });
});

test("measures the eight core routes at both viewports", async ({ page }) => {
  const consoleErrors = [];
  page.on("console", (message) => {
    if (message.type() === "error") consoleErrors.push(message.text());
  });
  page.on("pageerror", (error) => consoleErrors.push(String(error)));
  const traces = await (await page.request.get("/api/traces?page_size=1")).json();
  const traceID = traces.items?.[0]?.id;
  expect(traceID, "fixture server must seed a trace").toBeTruthy();

  const routes = [
    { name: "overview", path: "/overview" },
    { name: "traces", path: "/traces" },
    { name: "trace-detail", path: `/traces/${traceID}` },
    { name: "events", path: "/events" },
    { name: "channels", path: "/channels" },
    { name: "models", path: "/models" },
    { name: "quality", path: "/audit" },
    { name: "system", path: "/system" },
  ];

  const report = {
    capturedAt: new Date().toISOString(),
    viewports: {},
    routes: [],
    bundle: {},
    perf: {},
  };

  for (const viewport of VIEWPORTS) {
    await page.setViewportSize({ width: viewport.width, height: viewport.height });
    for (const route of routes) {
      await page.goto(route.path, { waitUntil: "domcontentloaded" });
      await page.locator("h1, h2").first().waitFor({ state: "visible" });
      // Wait for the page's own data to replace its skeletons; a fixed sleep
      // measured the skeleton on the overview page and made two runs disagree.
      await page
        .waitForFunction(() => (document.querySelector("main")?.innerText.length ?? 0) > 200, null, { timeout: 8000 })
        .catch(() => {});
      await page.waitForTimeout(300);

      const metrics = await page.evaluate(() => {
        const main = document.querySelector("main");
        const rows = Array.from(document.querySelectorAll("tbody tr"));
        const firstRow = rows[0]?.getBoundingClientRect().height ?? 0;
        const interactive = Array.from(
          document.querySelectorAll('button, a[href], [role="button"], input, select, [role="tab"]'),
        );
        const small = interactive.filter((element) => {
          const rect = element.getBoundingClientRect();
          return rect.width > 0 && rect.height > 0 && (rect.width < 44 || rect.height < 44);
        }).length;
        return {
          pageHeight: document.documentElement.scrollHeight,
          scrollWidth: document.documentElement.scrollWidth,
          innerWidth: window.innerWidth,
          tabs: document.querySelectorAll('[role="tab"]').length,
          rowHeight: Math.round(firstRow),
          touchTargetsUnder44: small,
          interactiveCount: interactive.length,
          mainTextLength: main ? main.innerText.length : 0,
        };
      });

      // Overflow is recorded rather than asserted: the old UI has a known wide
      // system page, and this is a baseline tool, not a gate. The number is
      // still in the report so a regression shows up in the diff.
      expect(consoleErrors, `${route.name} must not log console errors: ${consoleErrors.join(" | ")}`).toEqual([]);
      report.routes.push({
        viewport: viewport.name,
        route: route.name,
        ...metrics,
        overflowsHorizontally: metrics.scrollWidth > metrics.innerWidth,
      });
    }

    const overview = report.routes.find((entry) => entry.viewport === viewport.name && entry.route === "overview");
    report.viewports[viewport.name] = {
      width: viewport.width,
      height: viewport.height,
      pageHeight: overview?.pageHeight ?? 0,
    };
  }

  // The LCP observed while the overview page was last loaded.
  report.perf.lcpMs = await page.evaluate(() => Math.round(window.__lcp || 0));

  const distDir = path.resolve("..", "..", "internal", "monitor", "ui", "dist", "assets");
  let total = 0;
  let entry = 0;
  let entryName = "";
  if (fs.existsSync(distDir)) {
    for (const name of fs.readdirSync(distDir)) {
      if (!name.endsWith(".js")) continue;
      const compressed = zlib.gzipSync(fs.readFileSync(path.join(distDir, name))).length;
      total += compressed;
      if (name.startsWith("index-") && compressed > entry) {
        entry = compressed;
        entryName = name;
      }
    }
  }
  report.bundle = {
    totalJsGzipBytes: total,
    firstLoadJsGzipBytes: entry || total,
    entry: entryName,
  };

  if (report.perf.lcpMs === 0) {
    // LCP can be 0 when the page had no paint event after the observer attached
    // (very fast local fixture); fall back to the navigation timing.
    report.perf.lcpMs = await page.evaluate(
      () => Math.round(performance.getEntriesByType("navigation")[0]?.domContentLoadedEventEnd ?? 1),
    );
  }

  const outputDir = path.join("tools", "ui_measure", "out");
  fs.mkdirSync(outputDir, { recursive: true });
  fs.writeFileSync(path.join(outputDir, "latest.json"), JSON.stringify(report, null, 2));
});
