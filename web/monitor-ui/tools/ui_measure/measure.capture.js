import fs from "node:fs";
import path from "node:path";
import zlib from "node:zlib";
import { expect, test } from "@playwright/test";

// UI measurement against the real Monitor fixture server. It records the
// numbers the page batches are judged on (page height, tab count, row height,
// touch targets) plus the first-load budget (JS gzip and LCP), into one JSON so
// two runs can be compared without re-running the browser by hand.
//
// CI gates on the core routes rendering and logging no console errors. Layout
// numbers (horizontal overflow in particular) are recorded, not asserted: the
// System page has a known overflow and the report is meant for comparison.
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
      const errorsBefore = consoleErrors.length;
      let headingVisible = false;
      let renderError = null;
      let metrics = null;

      // One broken route must not hide the measurements of the others: record
      // its failure, keep measuring, and fail the run through soft assertions
      // after the report has been written.
      try {
        const response = await page.goto(route.path, { waitUntil: "domcontentloaded" });
        if (!response?.ok()) {
          renderError = `navigation failed: HTTP ${response?.status() ?? "no response"}`;
        }
        headingVisible = await page
          .locator("h1, h2")
          .first()
          .waitFor({ state: "visible", timeout: 15_000 })
          .then(() => true)
          .catch(() => false);
        if (!headingVisible) {
          renderError = renderError ?? "no visible h1/h2 heading";
        }
        // Wait for the page's own data to replace its skeletons; a fixed sleep
        // measured the skeleton on the overview page and made two runs disagree.
        await page
          .waitForFunction(() => (document.querySelector("main")?.innerText.length ?? 0) > 200, null, { timeout: 8000 })
          .catch(() => {});
        await page.waitForTimeout(300);

        metrics = await page.evaluate(() => {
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
      } catch (error) {
        renderError = error instanceof Error ? error.message : String(error);
      }

      const routeConsoleErrors = consoleErrors.slice(errorsBefore);
      const entry = {
        viewport: viewport.name,
        route: route.name,
        ...metrics,
        headingVisible,
        consoleErrors: routeConsoleErrors,
        ...(renderError ? { renderError } : {}),
      };
      if (metrics) {
        // Overflow is recorded rather than asserted: the old UI has a known
        // wide system page, and the report is a baseline for comparison.
        entry.overflowsHorizontally = metrics.scrollWidth > metrics.innerWidth;
      }
      if (route.name === "overview" && metrics) {
        // The onboarding checklist is a default Overview read; a 503 on its
        // endpoint used to replace it with the in-panel error fallback while
        // the route itself still rendered. Pin that the loaded checklist, its
        // three steps and the collapse control are actually on screen.
        await expect.soft(page.locator(".onboarding-checklist")).toBeVisible();
        await expect.soft(page.locator(".onboarding-checklist [data-onboarding-step]")).toHaveCount(3);
        await expect.soft(page.locator(".onboarding-checklist").getByRole("button", { name: /^(Collapse|Expand)$/ })).toBeVisible();
      }
      report.routes.push(entry);

      // Soft assertions keep the run going so every route still lands in the
      // report; Playwright reports all failures at the end.
      expect.soft(renderError, `${viewport.name}/${route.name} must render: ${renderError ?? ""}`).toBeNull();
      expect.soft(headingVisible, `${viewport.name}/${route.name} must show a visible heading`).toBe(true);
      expect
        .soft(
          routeConsoleErrors,
          `${viewport.name}/${route.name} must not log console errors: ${routeConsoleErrors.join(" | ")}`,
        )
        .toEqual([]);
      if (metrics) {
        expect
          .soft(metrics.mainTextLength, `${viewport.name}/${route.name} must render main content`)
          .toBeGreaterThan(200);
      }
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

  const failedRoutes = report.routes.filter((route) => route.renderError);
  const overflowRoutes = report.routes.filter((route) => route.overflowsHorizontally);
  report.summary = {
    expectedRoutes: VIEWPORTS.length * routes.length,
    measuredRoutes: report.routes.filter((route) => typeof route.pageHeight === "number").length,
    failedRoutes: failedRoutes.map((route) => `${route.viewport}/${route.route}`),
    consoleErrorCount: consoleErrors.length,
    overflowRoutes: overflowRoutes.map((route) => `${route.viewport}/${route.route}`),
  };

  const outputDir = path.join(packageRoot, "tools", "ui_measure", "out");
  fs.mkdirSync(outputDir, { recursive: true });
  const reportPath = path.join(outputDir, "latest.json");
  fs.writeFileSync(reportPath, JSON.stringify(report, null, 2));

  console.log(
    [
      `UI measure report: ${reportPath}`,
      `Routes measured: ${report.summary.measuredRoutes}/${report.summary.expectedRoutes}`,
      `Console errors: ${report.summary.consoleErrorCount}`,
      `Horizontal overflow (recorded, not gated): ${report.summary.overflowRoutes.join(", ") || "none"}`,
      `JS gzip bytes: total=${report.bundle.totalJsGzipBytes} first-load=${report.bundle.firstLoadJsGzipBytes}`,
    ].join("\n"),
  );
});
