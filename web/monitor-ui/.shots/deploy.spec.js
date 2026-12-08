import { expect, test } from "@playwright/test";
import { mkdirSync } from "node:fs";

/*
 * Verification of the finished console against the live /data/gateway-test
 * deployment: the real Postgres (9,933 traces, 3,839 findings) and 2.7 GB of
 * real cassettes, served by the image built from this branch. Credentials come
 * from the deployment .env through the environment.
 */

const SHOTS = "/data/src/github.com/kingfs/Trajecta/.worktrees/console-2/.scratch/gwtest/shots";
mkdirSync(SHOTS, { recursive: true });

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

test.beforeEach(async ({ page, baseURL }) => {
  await page.addInitScript(() => {
    window.localStorage.setItem("trajecta.monitor.language", "zh-CN");
    window.localStorage.setItem("trajecta.monitor.theme", "dark");
  });
  const username = process.env.AUTH_USER;
  const password = process.env.AUTH_PASSWORD;
  const response = await page.request.post(`${baseURL}/api/auth/login`, {
    data: { username, password },
    headers: { Origin: baseURL },
  });
  expect(response.status(), "login").toBe(200);
});

async function settle(page, extra = 900) {
  await page.waitForSelector("h1", { timeout: 60_000 });
  await page.evaluate(() => document.fonts.ready);
  await page.waitForTimeout(extra);
}

const olderTrace = (page) =>
  page.evaluate(async () => {
    const response = await fetch("/api/traces?window=all&page=1&page_size=50&sort=time");
    const payload = await response.json();
    const row = (payload.items || []).find((item) => String(item.recorded_at || "").startsWith("2026-11"));
    return row ? row.id : null;
  });

for (const [path, heading] of ROUTES) {
  test(`route ${path} renders`, async ({ page }) => {
    await page.goto(path);
    await settle(page);
    const body = await page.evaluate(() => document.body.innerText);
    expect(body).not.toMatch(/无法加载|Unable to load|加载失败/);
    expect(body).toContain(heading);
    await page.screenshot({ path: `${SHOTS}/${path.replace(/^\//, "").replace(/[/?=&]+/g, "-")}.png` });
  });
}

test("no destination scrolls sideways at 1440, 1024, 720 or 412", async ({ page }) => {
  for (const width of [1440, 1024, 720, 412]) {
    await page.setViewportSize({ width, height: 900 });
    for (const [path] of ROUTES) {
      await page.goto(path);
      await settle(page, 500);
      const m = await page.evaluate(() => ({
        scroll: document.documentElement.scrollWidth,
        client: document.documentElement.clientWidth,
      }));
      expect(m.scroll - m.client, `${path} overflows at ${width} (${m.scroll} > ${m.client})`).toBeLessThanOrEqual(1);
    }
  }
});

test("the trace page is a three-column IDE with the measured waterfall and ledger", async ({ page }) => {
  await page.goto("/traces");
  await settle(page);
  const id = await page.evaluate(async () => {
    const response = await fetch("/api/traces?window=all&page=1&page_size=20&sort=-time");
    const payload = await response.json();
    const row = (payload.items || []).find((item) => item.is_stream === true);
    return row ? row.id : null;
  });
  expect(id, "a streamed trace").toBeTruthy();

  await page.goto(`/traces/${id}?tab=stats`);
  await settle(page, 1500);
  await expect(page.getByRole("tab")).toHaveCount(7);
  await expect(page.locator("[data-trace-inspector]")).toBeVisible();
  await expect(page.locator("[role=dialog]")).toHaveCount(0);
  const stats = await page.evaluate(() => document.body.innerText);
  expect(stats).toMatch(/排队|路由|上游|首字节|流式/);
  expect(stats).not.toMatch(/未记录分阶段耗时/);
  await page.screenshot({ path: `${SHOTS}/trace-stats.png` });

  await page.goto(`/traces/${id}?tab=raw`);
  await settle(page, 1500);
  const raw = await page.evaluate(() => document.body.innerText);
  const expected = await page.evaluate(async (traceID) => {
    const payload = await (await fetch(`/api/traces/${traceID}`)).json();
    return (payload.header || {}).meta || {};
  }, id);
  expect(raw).toMatch(/变换账本|别名|字节/);
  if (expected.transform?.alias) {
    expect(raw).toContain(expected.transform.alias.from);
    expect(raw).toContain(expected.transform.alias.to);
  }
  expect(raw).not.toMatch(/未记录请求变换/);
  await page.screenshot({ path: `${SHOTS}/trace-raw.png` });

  // The retired tab names still open a populated view.
  for (const legacy of ["request", "protocol", "performance", "timeline"]) {
    await page.goto(`/traces/${id}?tab=${legacy}`);
    await settle(page, 800);
    await expect(page.locator("[role=tabpanel]:visible")).not.toBeEmpty();
  }
});

test("a historical cassette degrades honestly", async ({ page }) => {
  await page.goto("/traces");
  await settle(page);
  const id = await olderTrace(page);
  test.skip(!id, "no pre-ledger cassette");
  await page.goto(`/traces/${id}?tab=stats`);
  await settle(page, 1200);
  expect(await page.evaluate(() => document.body.innerText)).toMatch(/未记录分阶段耗时|首字节/);
  await page.goto(`/traces/${id}?tab=raw`);
  await settle(page, 1200);
  const raw = await page.evaluate(() => document.body.innerText);
  expect(raw).toMatch(/未记录请求变换|请求按原样发出/);
});

test("the inbox triages from the UI and the decision survives", async ({ page }) => {
  await page.goto("/audit");
  await settle(page, 1500);
  const fingerprint = await page.evaluate(async () => {
    const payload = await (await fetch("/api/findings?limit=5&page=1")).json();
    return (payload.items || [])[0]?.fingerprint || null;
  });
  expect(fingerprint).toBeTruthy();

  const written = await page.evaluate(async (fp) => {
    const response = await fetch("/api/findings/triage", {
      method: "POST",
      credentials: "include",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ fingerprints: [fp], status: "read" }),
    });
    return response.status;
  }, fingerprint);
  expect(written).toBe(200);

  const triaged = await page.evaluate(async (fp) => {
    const payload = await (await fetch("/api/findings?limit=50&page=1")).json();
    return (payload.items || []).find((item) => item.fingerprint === fp)?.triage?.status || null;
  }, fingerprint);
  expect(triaged).toBe("read");

  const cleared = await page.evaluate(async (fp) => {
    const response = await fetch("/api/findings/triage", {
      method: "POST",
      credentials: "include",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ fingerprints: [fp], status: "open" }),
    });
    return response.status;
  }, fingerprint);
  expect(cleared).toBe(200);
});

test("the model square states no traffic in 7d rather than a fabricated 0%", async ({ page }) => {
  await page.goto("/models");
  await settle(page, 1500);
  expect(await page.evaluate(() => document.body.innerText)).toMatch(/近 7 天无流量|7 天无流量|无流量/);
});

test("the connect wizard verifies what it can and says what it cannot", async ({ page }) => {
  await page.goto("/connect");
  await settle(page, 2500);
  const body = await page.evaluate(() => document.body.innerText);
  expect(body).toMatch(/鉴权已开启|鉴权已关闭/);
  expect(body).toMatch(/可用渠道/);
});

test("the marketplace and the system dashboard are the designed shapes", async ({ page }) => {
  await page.goto("/plugins");
  await settle(page, 1200);
  expect(await page.locator("article").count()).toBeGreaterThan(10);

  await page.goto("/system");
  await settle(page, 1200);
  await expect(page.getByRole("tab")).toHaveCount(0);
  const body = await page.evaluate(() => document.body.innerText);
  for (const name of ["主机", "进程", "数据库", "慢查询", "分析队列", "出站代理", "服务端工具"]) {
    expect(body).toContain(name);
  }
  await page.goto("/system?tab=queue");
  await settle(page, 1200);
  await expect(page.locator("[role=dialog]")).toHaveCount(1);
});
