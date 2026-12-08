import { test } from "@playwright/test";

test("what the connect wizard shows in this deployment", async ({ page, baseURL }) => {
  await page.addInitScript(() => window.localStorage.setItem("trajecta.monitor.language", "zh-CN"));
  const username = process.env.AUTH_USER;
  const password = process.env.AUTH_PASSWORD;
  await page.request.post(`${baseURL}/api/auth/login`, { data: { username, password }, headers: { Origin: baseURL } });
  await page.goto("/connect");
  await page.waitForSelector("h1", { timeout: 60_000 });
  await page.waitForTimeout(3000);
  const state = await page.evaluate(() => ({
    about: null,
    inputs: [...document.querySelectorAll("input")].map((i) => ({ value: i.value, label: i.getAttribute("aria-label") || i.placeholder })),
    text: document.body.innerText.slice(0, 1200),
  }));
  const about = await page.evaluate(async () => (await fetch("/api/about")).json());
  console.log("PROXY_BASE_URL", about.proxy_base_url);
  console.log("INPUTS", JSON.stringify(state.inputs));
  console.log("TEXT_START");
  console.log(state.text);
});
