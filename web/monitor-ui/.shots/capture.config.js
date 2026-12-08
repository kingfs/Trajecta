import { defineConfig, devices } from "@playwright/test";

// The lead's visual pass: every route rendered against the real Monitor fixture
// server (synthetic channels, models, traces and cassettes - no recorded traffic
// is exposed), captured into .scratch/shots for review. Kept out of the tracked
// tree on purpose; deleted before the branch is finished.
const baseURL = "http://127.0.0.1:4283";
const serverURL = new URL(baseURL);

export default defineConfig({
  testDir: "/data/src/github.com/kingfs/Trajecta/.worktrees/console-2/web/monitor-ui/.shots",
  testMatch: "**/*.{capture,spec}.js",
  timeout: 90_000,
  fullyParallel: false,
  workers: 1,
  reporter: [["list"]],
  outputDir: "../../.scratch/shots-results",
  use: { baseURL, colorScheme: "dark" },
  webServer: {
    command: `MONITOR_REAL_ADDR=${serverURL.host} go run ./test-fixtures/monitor_real_server.go`,
    cwd: "/data/src/github.com/kingfs/Trajecta/.worktrees/console-2/web/monitor-ui",
    url: baseURL,
    reuseExistingServer: false,
    timeout: 240_000,
  },
  projects: [
    {
      name: "routes",
      use: {
        ...devices["Desktop Chrome"],
        viewport: { width: 1440, height: 900 },
        deviceScaleFactor: 1,
        channel: undefined,
      },
    },
  ],
});
