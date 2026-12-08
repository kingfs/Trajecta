import { test } from "@playwright/test";

test("what exactly fails for a cross-origin proxy probe", async ({ page, baseURL }) => {
  const username = process.env.AUTH_USER;
  const password = process.env.AUTH_PASSWORD;
  await page.request.post(`${baseURL}/api/auth/login`, { data: { username, password }, headers: { Origin: baseURL } });
  await page.goto("/about");
  await page.waitForSelector("h1", { timeout: 60_000 });
  const result = await page.evaluate(async () => {
    const attempts = [];
    const tryFetch = async (label, init) => {
      try {
        const response = await fetch("http://127.0.0.1:28080/v1/models", init);
        attempts.push({ label, ok: true, status: response.status, type: response.type });
      } catch (error) {
        attempts.push({ label, ok: false, name: error?.name, message: String(error?.message || error) });
      }
    };
    await tryFetch("no-cors accept", { mode: "no-cors", cache: "no-store", headers: { Accept: "application/json" } });
    await tryFetch("no-cors plain", { mode: "no-cors", cache: "no-store" });
    await tryFetch("cors", { mode: "cors", cache: "no-store" });
    await tryFetch("same-origin text", { mode: "cors", cache: "no-store" });
    return attempts;
  });
  console.log("PROBE", JSON.stringify(result, null, 1));
});
