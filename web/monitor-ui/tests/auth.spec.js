import { expect, test } from "@playwright/test";

const sessionCookie = "trajecta_monitor_session=test-browser-session";
const user = { username: "operator", role: "viewer", scope: "all" };

// Exercise browser-managed HttpOnly cookies, not a localStorage token or a mock
// that authorizes every request. These routes model the Monitor auth contract.
let realtimeSockets = [];

async function mockAuth(page, { acceptLoginCookie = true, logoutStatus = 200, abortLogout = false, loginStatus = 200 } = {}) {
  const requests = [];
  let sessionValid = false;
  let checkFailure = 0;
  await page.routeWebSocket(/\/api\/events\/ws/, (socket) => {
    realtimeSockets.push(socket);
  });
  await page.route("**/api/**", async (route) => {
    const request = route.request();
    const path = new URL(request.url()).pathname;
    const headers = await request.allHeaders();
    requests.push({ path, headers, method: request.method() });
    const authenticated = sessionValid && headers.cookie?.includes(sessionCookie);
    if (path === "/api/auth/status") return route.fulfill({ json: { auth_required: true } });
    if (path === "/api/auth/check" || path === "/api/auth/me") {
      if (checkFailure) return route.fulfill({ status: checkFailure, json: { error: "temporarily unavailable" } });
      return route.fulfill({
        status: authenticated ? 200 : 401,
        json: authenticated ? (path.endsWith("/me") ? user : { ok: true }) : { error: "unauthorized" },
      });
    }
    if (path === "/api/auth/login") {
      expect(request.method()).toBe("POST");
      if (loginStatus !== 200) {
        return route.fulfill({ status: loginStatus, json: { error: "invalid username or password" } });
      }
      expect(request.postDataJSON()).toEqual({ username: "operator", password: "test-password" });
      sessionValid = acceptLoginCookie;
      return route.fulfill({
        headers: acceptLoginCookie ? { "Set-Cookie": `${sessionCookie}; Path=/api; HttpOnly; SameSite=Lax` } : {},
        json: { ok: true },
      });
    }
    if (path === "/api/auth/logout") {
      expect(request.method()).toBe("POST");
      if (abortLogout) return route.abort("failed");
      if (logoutStatus === 200) sessionValid = false;
      return route.fulfill({
        status: logoutStatus,
        headers: logoutStatus === 200 ? { "Set-Cookie": "trajecta_monitor_session=; Path=/api; HttpOnly; SameSite=Lax; Max-Age=0" } : {},
        json: logoutStatus === 200 ? { ok: true } : { error: "Logout temporarily unavailable" },
      });
    }
    return route.fulfill({ status: authenticated ? 200 : 401, json: authenticated ? {} : { error: "unauthorized" } });
  });
  return Object.assign(requests, {
    expireSession() {
      sessionValid = false;
    },
    failChecks(status) {
      checkFailure = status;
    },
  });
}

async function submitLogin(page) {
  await page.goto("/overview");
  await expect(page.getByRole("heading", { name: "Sign in", exact: true })).toBeVisible();
  await page.getByLabel("Username", { exact: true }).fill("operator");
  await page.getByLabel("Password", { exact: true }).fill("test-password");
  await page.getByRole("button", { name: "Sign in", exact: true }).click();
}

async function openSignOut(page) {
  await expect(page.getByRole("main")).toBeVisible();
  await page.getByRole("button", { name: "Account", exact: true }).click();
  await page.getByRole("button", { name: "Sign out", exact: true }).click();
}

test.beforeEach(async ({ page }) => {
  realtimeSockets = [];
  await page.addInitScript(() => localStorage.setItem("trajecta.monitor.language", "en"));
});

test("a first visit without a session is a quiet sign-in screen", async ({ page }) => {
  await mockAuth(page);
  await page.goto("/overview");
  await expect(page.getByRole("heading", { name: "Sign in", exact: true })).toBeVisible();
  await expect(page.getByRole("alert")).toHaveCount(0);
  await expect(page.getByRole("button")).toHaveCount(1);
  await expect(page.locator("body")).not.toContainText(/token/i);
  await expect(page.locator("body")).not.toContainText(/HttpOnly|cookie/i);
  await expect(page.getByLabel("Username", { exact: true })).toBeFocused();
});

test("rejected credentials show an actionable error rather than a token error", async ({ page }) => {
  await mockAuth(page, { loginStatus: 401 });
  await submitLogin(page);
  await expect(page.getByText("Incorrect username or password.", { exact: true })).toBeVisible();
  await expect(page.getByRole("main")).toHaveCount(0);
});

test("login 200 without an accepted cookie cannot enter the application", async ({ page, context }) => {
  const requests = await mockAuth(page, { acceptLoginCookie: false });
  await submitLogin(page);
  await expect(page.getByText("This browser did not keep the session. Check its cookie settings and try again.", { exact: true })).toBeVisible();
  await expect(page.getByRole("heading", { name: "Sign in", exact: true })).toBeVisible();
  await expect(page.getByRole("main")).toHaveCount(0);
  expect(requests.some(({ path }) => path === "/api/auth/me")).toBe(true);
  expect((await context.cookies()).some(({ name }) => name === "trajecta_monitor_session")).toBe(false);
  expect(await page.evaluate(() => localStorage.getItem("trajecta.monitor.token"))).toBeNull();
});

test("logout 500 keeps the authenticated screen and reports the failure", async ({ page, context }) => {
  await mockAuth(page, { logoutStatus: 500 });
  await submitLogin(page);
  await openSignOut(page);
  await expect(page.getByRole("region", { name: /Notifications/ })).toContainText("Logout temporarily unavailable");
  await expect(page.getByRole("main")).toBeVisible();
  await expect(page.getByRole("heading", { name: "Sign in", exact: true })).toHaveCount(0);
  expect((await context.cookies()).some(({ name }) => name === "trajecta_monitor_session")).toBe(true);
});

test("logout network failure keeps the authenticated screen and reports the failure", async ({ page, context }) => {
  await mockAuth(page, { abortLogout: true });
  await submitLogin(page);
  await openSignOut(page);
  await expect(page.getByRole("region", { name: /Notifications/ })).toContainText(/fetch/i);
  await expect(page.getByRole("main")).toBeVisible();
  await expect(page.getByRole("heading", { name: "Sign in", exact: true })).toHaveCount(0);
  expect((await context.cookies()).some(({ name }) => name === "trajecta_monitor_session")).toBe(true);
});

test("successful cookie login and logout return to the sign-in screen", async ({ page, context }) => {
  const requests = await mockAuth(page);
  await submitLogin(page);
  await expect(page.getByRole("main")).toBeVisible();
  const cookie = (await context.cookies()).find(({ name }) => name === "trajecta_monitor_session");
  expect(cookie?.httpOnly).toBe(true);
  expect(await page.evaluate(() => document.cookie)).not.toContain("trajecta_monitor_session");
  await openSignOut(page);
  await expect(page.getByRole("heading", { name: "Sign in", exact: true })).toBeVisible();
  await expect(page.getByRole("alert")).toHaveCount(0);
  await expect(page.getByRole("main")).toHaveCount(0);
  expect((await context.cookies()).some(({ name }) => name === "trajecta_monitor_session")).toBe(false);
  expect(requests.every(({ headers }) => headers.authorization === undefined)).toBe(true);
  expect(await page.evaluate(() => localStorage.getItem("trajecta.monitor.token"))).toBeNull();
  await page.reload();
  await expect(page.getByRole("heading", { name: "Sign in", exact: true })).toBeVisible();
});

test("startup removes the legacy localStorage token without using it or removing preferences", async ({ page }) => {
  await page.addInitScript(() => localStorage.setItem("trajecta.monitor.token", "legacy-browser-token"));
  const requests = await mockAuth(page);
  await page.goto("/overview");
  await expect(page.getByRole("heading", { name: "Sign in", exact: true })).toBeVisible();
  expect(await page.evaluate(() => localStorage.getItem("trajecta.monitor.token"))).toBeNull();
  expect(await page.evaluate(() => localStorage.getItem("trajecta.monitor.language"))).toBe("en");
  expect(requests.every(({ headers }) => headers.authorization === undefined)).toBe(true);
});

test("a due realtime lease revalidates the cookie and ends the UI on a definitive 401", async ({ page }) => {
  const auth = await mockAuth(page);
  await submitLogin(page);
  await expect(page.getByRole("main")).toBeVisible();
  await expect.poll(() => realtimeSockets.length).toBeGreaterThan(0);
  const checksBefore = auth.filter(({ path }) => path === "/api/auth/check").length;

  auth.expireSession();
  realtimeSockets.at(-1).close({ code: 4001, reason: "session reauthentication required" });

  await expect(page.getByRole("heading", { name: "Sign in", exact: true })).toBeVisible();
  await expect(page.getByText("Your session has expired. Sign in again.", { exact: true })).toBeVisible();
  await expect(page.getByRole("main")).toHaveCount(0);
  expect(auth.filter(({ path }) => path === "/api/auth/check").length).toBeGreaterThan(checksBefore);
});

test("a transient revalidation failure keeps a live console signed in", async ({ page }) => {
  const auth = await mockAuth(page);
  await submitLogin(page);
  await expect(page.getByRole("main")).toBeVisible();
  await expect.poll(() => realtimeSockets.length).toBeGreaterThan(0);
  const checksBefore = auth.filter(({ path }) => path === "/api/auth/check").length;

  auth.failChecks(503);
  realtimeSockets.at(-1).close({ code: 1001, reason: "server restart" });

  await expect.poll(() => auth.filter(({ path }) => path === "/api/auth/check").length).toBeGreaterThan(checksBefore);
  await expect(page.getByRole("main")).toBeVisible();
  await expect(page.getByRole("heading", { name: "Sign in", exact: true })).toHaveCount(0);
  await expect(page.getByRole("alert")).toHaveCount(0);
});
