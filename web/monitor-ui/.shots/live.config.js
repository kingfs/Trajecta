import { defineConfig, devices } from "@playwright/test";

const baseURL = process.env.MONITOR_URL || "http://127.0.0.1:28081";

export default defineConfig({
  testDir: "/data/src/github.com/kingfs/Trajecta/.worktrees/console-2/web/monitor-ui/.shots",
  outputDir: "/data/src/github.com/kingfs/Trajecta/.worktrees/console-2/.scratch/gwtest/results",
  timeout: 90_000,
  expect: { timeout: 15_000 },
  reporter: [["list"]],
  workers: 1,
  use: { baseURL, trace: "retain-on-failure", screenshot: "only-on-failure" },
  projects: [{ name: "deployment", use: { ...devices["Desktop Chrome"], channel: undefined, viewport: { width: 1440, height: 900 } } }],
});
