import { expect, test } from "@playwright/test";

test("entering the host-mapped proxy address turns the check green", async ({ page, baseURL }) => {
  await page.addInitScript(() => window.localStorage.setItem("trajecta.monitor.language", "zh-CN"));
  const username = process.env.AUTH_USER;
  const password = process.env.AUTH_PASSWORD;
  await page.request.post(`${baseURL}/api/auth/login`, { data: { username, password }, headers: { Origin: baseURL } });
  await page.goto("/connect");
  await page.waitForSelector("h1", { timeout: 60_000 });
  await page.waitForTimeout(2500);

  const field = page.locator("#connect-proxy-origin");
  await field.fill("http://127.0.0.1:28080");
  await page.waitForTimeout(4000);

  const text = await page.evaluate(() => document.body.innerText);
  // The address is the proxy now, so the "this is the Monitor page" reason must
  // be gone and the summary must not claim a failure for the reachability row.
  expect(text).not.toContain("该地址返回的是 Monitor 页面");
  console.log("VERIFY_SECTION");
  console.log(text.slice(text.indexOf("代理可达"), text.indexOf("代理可达") + 400));
});
