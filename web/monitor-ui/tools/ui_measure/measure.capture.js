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

test("measures the eight core routes at both viewports", async ({ page }, testInfo) => {
  const packageRoot = path.dirname(testInfo.config.configFile);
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
          // Read the LCP while this route is still the document on screen. A
          // later page.goto replaces window.__lcp with the next route's paint.
          lcpMs: Math.round(
            window.__lcp ||
              performance.getEntriesByType("navigation")[0]?.domContentLoadedEventEnd ||
              0,
          ),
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

  // First-load LCP is the overview page at the mobile viewport (the last
  // overview measurement); every route keeps its own value in report.routes.
  const overviews = report.routes.filter((entry) => entry.route === "overview");
  const mobileOverview = overviews.find((entry) => entry.viewport === "mobile") ?? overviews.at(-1);
  report.perf = {
    lcpMs: mobileOverview?.lcpMs ?? 0,
    overviewLcpMsByViewport: Object.fromEntries(overviews.map((entry) => [entry.viewport, entry.lcpMs])),
  };

  const distDir = path.resolve(packageRoot, "..", "..", "internal", "monitor", "ui", "dist", "assets");
  let total = 0;
  let firstLoad = 0;
  let entry = 0;
  let entryName = "";
  let firstLoadNames = new Set();

  const indexHtmlPath = path.resolve(distDir, "..", "index.html");
  if (fs.existsSync(indexHtmlPath)) {
    const html = fs.readFileSync(indexHtmlPath, "utf8");
    // index.html preloads every chunk the first route needs; summing only the
    // entry chunk understated the first-load budget by an order of magnitude.
    firstLoadNames = new Set(
      Array.from(html.matchAll(/(?:src|href)="\/assets\/([^"]+\.js)"/g), (match) => match[1]),
    );
    const entryMatch = html.match(/<script[^>]+src="\/assets\/([^"]+\.js)"/);
    if (entryMatch) entryName = entryMatch[1];
  }

  if (fs.existsSync(distDir)) {
    for (const name of fs.readdirSync(distDir)) {
      if (!name.endsWith(".js")) continue;
      const compressed = zlib.gzipSync(fs.readFileSync(path.join(distDir, name))).length;
      total += compressed;
      if (firstLoadNames.has(name)) firstLoad += compressed;
      if (name === entryName) {
        entry = compressed;
      } else if (!entryName && name.startsWith("index-") && compressed > entry) {
        entry = compressed;
        entryName = name;
      }
    }
  }
  if (firstLoad === 0) {
    firstLoad = entry || total;
  }
  report.bundle = {
    totalJsGzipBytes: total,
    firstLoadJsGzipBytes: firstLoad,
    entry: entryName,
    firstLoadChunks: [...firstLoadNames].sort(),
  };

  const outputDir = path.join(packageRoot, "tools", "ui_measure", "out");
  fs.mkdirSync(outputDir, { recursive: true });
  fs.writeFileSync(path.join(outputDir, "latest.json"), JSON.stringify(report, null, 2));
});
