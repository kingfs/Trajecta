import { defineConfig, devices } from "@playwright/test";

// UI measurement config: one Chromium project, both viewports driven inside the
// test so the output is a single JSON document.
//
//   cd web/monitor-ui && bunx playwright test --config playwright.ui-measure.config.js

const chromiumPath = (process.env.PLAYWRIGHT_CHROMIUM_EXECUTABLE || "").trim();
const launchOptions = chromiumPath ? { executablePath: chromiumPath } : {};
const baseURL = process.env.MONITOR_REAL_BASE_URL || "http://127.0.0.1:4184";
const serverURL = new URL(baseURL);
const serverAddr = `${serverURL.hostname}:${serverURL.port || "80"}`;

export default defineConfig({
  testDir: "./tools/ui_measure",
  testMatch: "**/*.capture.js",
  timeout: 120_000,
  reporter: [["list"]],
  use: {
    baseURL,
    colorScheme: "dark",
    launchOptions,
  },
  webServer: {
    command: `MONITOR_REAL_ADDR=${serverAddr} go run ./test-fixtures/monitor_real_server.go`,
    url: baseURL,
    reuseExistingServer: false,
    timeout: 180_000,
  },
  projects: [{ name: "ui-measure", use: { ...devices["Desktop Chrome"] } }],
});
