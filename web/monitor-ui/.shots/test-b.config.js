import { defineConfig, devices } from "@playwright/test";

// The suite lanes run against a preview server of the ALREADY BUILT dist on a
// port of their own. 4173 is held by a foreign process in this sandbox and the
// repo config would reuse it (`reuseExistingServer`), which silently tests
// somebody else's build; and rebuilding would race the other lane's build.
const baseURL = "http://127.0.0.1:4211";

export default defineConfig({
  testDir: "/data/src/github.com/kingfs/Trajecta/.worktrees/console-2/web/monitor-ui/tests",
  outputDir: "/data/src/github.com/kingfs/Trajecta/.worktrees/console-2/.scratch/test-a-results",
  timeout: 30_000,
  expect: { timeout: 5_000 },
  reporter: [["list"]],
  use: { baseURL, trace: "retain-on-failure", screenshot: "only-on-failure" },
  webServer: {
    command: "bunx vite preview --host 127.0.0.1 --port 4211 --strictPort",
    cwd: "/data/src/github.com/kingfs/Trajecta/.worktrees/console-2/web/monitor-ui",
    url: baseURL,
    reuseExistingServer: false,
    timeout: 120_000,
  },
  projects: [{ name: "desktop", use: { ...devices["Desktop Chrome"], channel: undefined } }],
});
