import { expect, test } from "@playwright/test";

test.beforeEach(async ({ page }) => {
  // The Monitor UI defaults to Chinese when no language is persisted, while
  // this suite asserts English labels. Pin the language for every test.
  await page.addInitScript(() => {
    window.localStorage.setItem("trajecta.monitor.language", "en");
  });
});

test("real monitor server renders seeded model and channel data", async ({ page }) => {
  await page.goto("/models");
  await expect(page.getByRole("heading", { name: "Models", exact: true })).toBeVisible();
  await expect(page.getByRole("tab", { name: "Inventory", selected: true })).toBeVisible();
  const row = page.locator('[data-slot="model-row"]').filter({ hasText: "gpt-5" });
  await expect(row).toBeVisible();
  await expect(row.getByRole("link", { name: /gpt-5/i })).toBeVisible();
  // The inventory names the vendor preset, the same fact the channel row stores.
  await expect(row).toContainText("openai");

  await page.getByRole("link", { name: /gpt-5/i }).first().click();
  await expect(page.getByRole("heading", { name: "gpt-5", exact: true })).toBeVisible();
  await expect(page.getByText("Facts and description")).toBeVisible();
  // The channel the model is declared on, named the way the operator configured it.
  await expect(page.getByText("OpenAI Primary")).toBeVisible();
  await expect(page.getByText("Protocols", { exact: true }).first()).toBeVisible();

  await page.goto("/channels/openai-primary");
  await expect(page.getByRole("heading", { name: "OpenAI Primary" })).toBeVisible();
  await expect(page.getByText("encrypted-local").first()).toBeVisible();
  await expect(page.getByRole("button", { name: "Test connection" })).toBeVisible();
});

// The rewritten channel page exposes the read-only overview, the model list and
// the probe action. Editing the channel and mutating individual models is not
// on this page yet (tracked as a GAP on the port); the probe itself is exercised
// against the real handler and its discovery reaches the HTTP response.
test("real monitor server probes a channel through the rewritten detail page", async ({ page }) => {
  await page.goto("/channels/openai-primary");
  const probing = page.waitForResponse(
    (response) =>
      response.url().endsWith("/api/channels/openai-primary/probe") && response.request().method() === "POST",
  );
  await page.getByRole("button", { name: "Test connection" }).click();
  const response = await probing;
  expect(response.ok()).toBeTruthy();
  const body = await response.json();
  expect(body.status).toBe("success");
  expect(body.models).toContain("gpt-new-real");
  await expect(page.getByRole("region", { name: /Notifications/ })).toContainText("Probe finished");
});

test("real monitor server shows probe failure details", async ({ page }) => {
  await page.goto("/channels/broken-auth");
  await expect(page.getByRole("heading", { name: "Broken Auth" })).toBeVisible();

  const probing = page.waitForResponse(
    (response) => response.url().endsWith("/api/channels/broken-auth/probe") && response.request().method() === "POST",
  );
  await page.getByRole("button", { name: "Test connection" }).click();
  const response = await probing;
  const body = await response.json();
  expect(body.failure_reason).toBe("not_found");

  // The rewritten page reads the persisted outcome from the channel record.
  await page.reload();
  await expect(page.getByText(/Last probe: failed/i)).toBeVisible();
  await expect(page.getByText("upstream status: 404 Not Found")).toBeVisible();
});

test("real monitor server serves the standalone routing page", async ({ page }) => {
  await page.goto("/routing");
  await expect(page.getByRole("heading", { name: "Routing", exact: true })).toBeVisible();
  await expect(page.getByRole("tab", { name: "Strategy", selected: true })).toBeVisible();
  await expect(page.getByText("Responses strategy")).toBeVisible();
  await page.getByRole("tab", { name: "Inspector" }).click();
  await expect(page.getByRole("tab", { name: "Inspector", selected: true })).toBeVisible();
  await expect(page.getByRole("button", { name: "Inspect" })).toBeVisible();
});

test("real monitor server serves trace detail and conversation for a routed trace", async ({ page }) => {
  const fixture = await page.request.get("/__fixture/state").then((response) => response.json());
  // The old request-info tab is an alias for the conversation now; the routing
  // decision stays visible in the summary strip above the tabs.
  await page.goto(`/traces/${fixture.routed_trace_id}?tab=request`);
  await expect(page.getByRole("heading", { name: "gpt-5", exact: true })).toBeVisible();
  await expect(page.getByRole("tab", { name: "Conversation", selected: true })).toBeVisible();
  const summary = page.locator('[data-slot="trace-summary"]');
  await expect(summary).toContainText("route target");
  await expect(summary).toContainText("openai");

  // The conversation reads the observation when its parse exists and falls back
  // to the recorded messages when it does not.
  await expect(page.locator("[data-conversation-step]").first()).toBeVisible();
  await expect(page.getByText("hello").first()).toBeVisible();
});

// The Raw tab's protocol view draws the parsed request as well as the parsed
// response. The API used to return one `tree`, which was the response tree, so
// this recording - four request messages and one response - read as though the
// parser had seen only the last turn.
test("real monitor server shows the parsed request and response", async ({ page }) => {
  const fixture = await page.request.get("/__fixture/state").then((response) => response.json());
  await page.goto(`/traces/${fixture.tools_trace_id}?tab=raw`);
  await page.getByRole("radio", { name: "Protocol", exact: true }).click();

  const request = page.getByRole("heading", { name: "Request", exact: true }).locator("..");
  const response = page.getByRole("heading", { name: "Response", exact: true }).locator("..");
  await expect(request).toBeVisible();
  await expect(response).toBeVisible();

  // The request half holds the whole conversation, not just the tool call that
  // ended it: each message carries the name the parser gave it and the sentence
  // it held, so the recorded text is readable without opening every level.
  await request.getByRole("button", { name: "Expand messages" }).click();
  const messages = request.locator(".json-node-children").first().locator(".json-node-row");
  await expect(messages).toHaveCount(4);
  await expect(messages.nth(0)).toContainText("message");
  await expect(messages.nth(0)).toContainText("system");
  await expect(messages.nth(0)).toContainText("You are a careful agent.");
  await expect(messages.nth(1)).toContainText("list the files");
  await expect(messages.nth(3)).toContainText("tool_result");
  await expect(messages.nth(3)).toContainText("permission denied");

  // The call the assistant made is nested inside the message that made it, which
  // is the shape the parser read - and the shape the conversation merges into one
  // card - rather than a node standing beside its message.
  await request.getByRole("button", { name: "Expand 2" }).click();
  await request.getByRole("button", { name: "Expand tool_calls" }).click();
  await expect(request.locator(".json-node-row").filter({ hasText: "exec_command" }).first()).toContainText("tool_call");

  // The response half is its own tree with the assistant's answer on the message
  // that gave it.
  await response.getByRole("button", { name: "Expand choices" }).click();
  await response.getByRole("button", { name: "Expand 0" }).click();
  const answered = response.locator(".json-node-row").filter({ has: page.locator(".json-node-key", { hasText: /^message$/ }) });
  await expect(answered).toContainText("I could not list the files.");
});

// The Responses API accepts a message in its shorthand form - no `type`, and a
// plain string as the content - and the recorder stores what the client sent. The
// parser used to read the absent type as an unknown node with no text, so a
// request that opened with a system prompt showed an anonymous `unknown` in the
// protocol view; the cassette this drives is written in that form.
test("real monitor server reads a shorthand Responses message as a message", async ({ page }) => {
  const fixture = await page.request.get("/__fixture/state").then((response) => response.json());
  await page.goto(`/traces/${fixture.shorthand_trace_id}?tab=raw`);
  await page.getByRole("radio", { name: "Protocol", exact: true }).click();

  const request = page.getByRole("heading", { name: "Request", exact: true }).locator("..");
  await request.getByRole("button", { name: "Expand input" }).click();
  const inputs = request.locator(".json-node-children").first().locator(".json-node-row");
  await expect(inputs).toHaveCount(2);
  await expect(inputs.nth(0)).toContainText("message");
  await expect(inputs.nth(0)).toContainText("system");
  await expect(inputs.nth(1)).toContainText("user");
  await expect(request).not.toContainText("unknown");

  // The sentence arrives with the message, as the text child the array form
  // produces, rather than being dropped with the type.
  await expect(inputs.nth(0)).toContainText("You are a careful agent.");
  await expect(inputs.nth(1)).toContainText("list the files");

  const response = page.getByRole("heading", { name: "Response", exact: true }).locator("..");
  await response.getByRole("button", { name: "Expand output" }).click();
  await expect(response.locator(".json-node-row").filter({ hasText: "message" }).first()).toContainText("I would list the files.");
});

// The conversation is built from the Observation IR, and the IR for a real
// trace is produced by the real parser reading the real cassette. This is the
// test that says the shape the UI expects is the shape the parser emits: a chat
// tool call arrives nested under `function`, and the conversation has to show
// its arguments and the result that answers it, not an empty card.
test("real monitor server renders a parsed tool call as one conversation step", async ({ page }) => {
  const fixture = await page.request.get("/__fixture/state").then((response) => response.json());
  await page.goto(`/traces/${fixture.tools_trace_id}`);

  // The call is a child of the assistant message in the IR, so the message is
  // the step and the call is the action inside it.
  await expect(page.locator("[data-conversation-step]")).toHaveCount(4);
  const call = page.locator("[data-conversation-call]");
  await expect(call).toHaveCount(1);
  await expect(call).toContainText("exec_command");
  await expect(call).toContainText("ls -la");
  // The result is merged into the call rather than standing beside it.
  await expect(call).toContainText("permission denied");
  await expect(page.locator('[data-conversation-step][data-kind="tool_result"]')).toHaveCount(0);
  await expect(page.locator('[data-conversation-step]').nth(3)).toContainText("I could not list the files.");
  // The nested call is new markup in a flex column, so the widest thing on the
  // page is checked rather than assumed.
  const overflow = await page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth);
  expect(overflow).toBeLessThanOrEqual(1);
});

// The console has no refresh timers: a page becomes fresh because the server
// pushed a topic at it. This drives the real Go server rather than a mock - the
// socket the browser opens is the one the binary serves, and the write that
// triggers the push is made out of band through the HTTP API, so the frame
// cannot be an echo of something the page itself did.
test("real monitor server pushes a store change to the console socket", async ({ page }) => {
  // The listeners are attached the moment the socket is created. Waiting for
  // the creation event and attaching afterwards loses the subscription frame:
  // the page sends it from `onopen`, which can happen before the test's next
  // line runs.
  const sent = [];
  const received = [];
  page.on("websocket", (socket) => {
    if (!socket.url().includes("/api/events/ws")) {
      return;
    }
    socket.on("framesent", (frame) => sent.push(String(frame.payload)));
    socket.on("framereceived", (frame) => received.push(String(frame.payload)));
  });

  await page.goto("/traces");
  await expect(page.getByRole("heading", { name: "Traffic" })).toBeVisible();

  // The browser has to tell the server what it is showing, or there is nothing
  // to push to it.
  await expect
    .poll(() => sent.some((payload) => payload.includes("traffic")), { timeout: 8_000 })
    .toBe(true);

  const traceID = (await (await page.request.get("/api/traces?page_size=1")).json())?.items?.[0]?.id;
  expect(traceID, "the fixture server seeded no traces").toBeTruthy();

  const listRequests = [];
  page.on("request", (request) => {
    if (new URL(request.url()).pathname === "/api/traces") {
      listRequests.push(Date.now());
    }
  });
  const before = listRequests.length;

  // A reanalysis writes an analysis run, which is a traffic change. Nothing in
  // the page asked for it, so a refetch afterwards can only come from the push.
  const response = await page.request.post(`/api/traces/${encodeURIComponent(traceID)}/reanalyze`, { data: {} });
  expect(response.ok(), `reanalyze answered ${response.status()}`).toBeTruthy();

  await expect
    .poll(() => received.some((payload) => payload.includes("traffic")), { timeout: 10_000 })
    .toBe(true);
  await expect.poll(() => listRequests.length, { timeout: 10_000 }).toBeGreaterThan(before);
});
