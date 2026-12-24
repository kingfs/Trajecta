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
  await expect(page.getByRole("link", { name: /gpt-5/i })).toBeVisible();
  // The square names the channel the way the operator configured it; the id is
  // on the detail page's support row.
  await expect(page.getByText("OpenAI Primary").first()).toBeVisible();

  await page.getByRole("link", { name: /gpt-5/i }).first().click();
  await expect(page.getByRole("heading", { name: "gpt-5" })).toBeVisible();
  await expect(page.getByText("Channel coverage")).toBeVisible();
  await expect(page.getByRole("link", { name: /openai-primary manual callable/i })).toBeVisible();

  await page.goto("/channels/openai-primary");
  await expect(page.getByRole("heading", { name: "OpenAI Primary" })).toBeVisible();
  await expect(page.getByText("encrypted-local").first()).toBeVisible();
  await expect(page.getByText("rate limited")).toBeVisible();

  await page.getByRole("button", { name: "Edit channel" }).click();
  await expect(page.getByRole("heading", { name: "Edit channel" })).toBeVisible();
  // The preset is a listbox now, so it shows the option's label rather than a
  // DOM value.
  await expect(page.getByLabel("Channel preset")).toHaveText("openai");
  await page.getByRole("button", { name: "Advanced options" }).click();
  await expect(page.locator("textarea")).toContainText("Authorization: ***");
  await expect(page.locator("textarea")).toContainText("X-Test: visible");
});

test("real monitor server supports probe and manual model mutation", async ({ page }) => {
  await page.goto("/channels/openai-primary");

  await page.getByPlaceholder("Add model manually").fill("gpt-manual-real");
  await page.getByRole("button", { name: "Add model" }).click();
  await expect(page.getByText("gpt-manual-real")).toBeVisible();

  await page.getByRole("button", { name: "Probe" }).click();
  await expect(page.getByText("Probe passed").first()).toBeVisible();
  const discoveredCard = page.locator(".provider-model-card").filter({ hasText: "gpt-new-real" });
  await expect(discoveredCard.getByText("probe discovered")).toBeVisible();
  await expect(discoveredCard.getByText("Disabled")).toBeVisible();
  await page.getByRole("button", { name: "Enable discovered (1)" }).click();
  await expect(page.getByText("gpt-new-real")).toBeVisible();
});

test("real monitor server shows probe failure guidance", async ({ page }) => {
  await page.goto("/channels/broken-auth");
  await expect(page.getByRole("heading", { name: "Broken Auth" })).toBeVisible();

  await page.getByRole("button", { name: "Probe" }).click();
  await expect(page.getByText("not_found").first()).toBeVisible();
  await expect(page.getByText(/Check the base URL/i).first()).toBeVisible();
});

test("real monitor server renders the standalone routing page", async ({ page }) => {
  await page.goto("/routing");
  await expect(page).toHaveURL(/\/routing$/);
  await expect(page.getByRole("heading", { name: "Routing", exact: true })).toBeVisible();
  await expect(page.getByRole("tab", { name: "Strategy", selected: true })).toBeVisible();
  await expect(page.getByLabel("Responses strategy")).toHaveText(/auto/);
  await page.getByRole("tab", { name: "Inspector" }).click();
  await expect(page).toHaveURL(/\/routing\?tab=inspector$/);
  await expect(page.getByText("No dry run yet")).toBeVisible();
});

test("real monitor server serves trace routing links", async ({ page }) => {
  const fixture = await page.request.get("/__fixture/state").then((response) => response.json());
  // The routing decision is the request's own fact, so it lives on the request
  // tab now that the first tab is the conversation alone.
  await page.goto(`/traces/${fixture.routed_trace_id}?tab=request`);
  await expect(page.getByRole("heading", { name: "Selected route target" })).toBeVisible();
  await expect(page.getByRole("link", { name: "Open Channel" })).toHaveAttribute("href", "/channels/openai-primary");
  await expect(page.getByRole("link", { name: "Open Upstream" })).toHaveAttribute("href", "/upstreams/openai-primary");

  // The conversation reads the trace whether or not its observation has been
  // parsed: the parsed steps when there are nodes, the recorded messages when
  // there are not.
  await page.getByRole("tab", { name: "Conversation" }).click();
  await expect(page.locator(".conversation-list, .message-list")).toBeVisible();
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

// The protocol tab draws the parsed request as well as the parsed response. The
// API used to return one `tree`, which was the response tree, so this recording -
// four request messages and one response - read as though the parser had seen
// only the last turn.
test("real monitor server shows the parsed request and response", async ({ page }) => {
  const fixture = await page.request.get("/__fixture/state").then((response) => response.json());
  await page.goto(`/traces/${fixture.tools_trace_id}?tab=protocol`);

  const request = page.locator(".protocol-section").first();
  const response = page.locator(".protocol-section").nth(1);
  await expect(request.getByRole("heading", { name: "Parsed request" })).toBeVisible();
  // Both halves are readable at once: the trees are collapsed, so the response
  // is not below the end of a forty-message request.
  await expect(response.getByRole("heading", { name: "Parsed response" })).toBeInViewport();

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
// protocol tab; the cassette this drives is written in that form.
test("real monitor server reads a shorthand Responses message as a message", async ({ page }) => {
  const fixture = await page.request.get("/__fixture/state").then((response) => response.json());
  await page.goto(`/traces/${fixture.shorthand_trace_id}?tab=protocol`);

  const request = page.locator(".protocol-section").first();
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

  const response = page.locator(".protocol-section").nth(1);
  await response.getByRole("button", { name: "Expand output" }).click();
  await expect(response.locator(".json-node-row").filter({ hasText: "message" }).first()).toContainText("I would list the files.");
});

// The 工具调用 tab with a real cassette. This recording calls a tool without
// declaring one, which is the case the tab used to answer with "no declared
// tools": the call is still a tool this request involved, so it gets a row, and
// its input and the output that answered it are read out of the recorded
// messages rather than out of a declaration that is not there.
test("real monitor server lists a called tool that was never declared", async ({ page }) => {
  const fixture = await page.request.get("/__fixture/state").then((response) => response.json());
  await page.goto(`/traces/${fixture.tools_trace_id}?tab=tools`);

  const row = page.locator(".tool-row");
  await expect(row).toHaveCount(1);
  await expect(row).toContainText("exec_command");
  await expect(row).toContainText("undeclared");
  await expect(row).toContainText("1 call");

  await row.getByRole("button", { name: /View 1 calls/ }).click();
  const dialog = page.getByRole("dialog");
  await expect(dialog).toContainText("ls -la");
  await expect(dialog).toContainText("permission denied");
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

// The Overview's onboarding checklist is its own read against the real server.
// The fixture has an enabled channel with routable models and seeded traces but
// no API token for the anonymous test principal, so the channel and trace steps
// are done and the token step is the next action. The response must be a 200
// (the earlier fixture had no auth store and this route answered 503).
test("real monitor server renders the overview onboarding checklist", async ({ page }) => {
  const fixture = await page.request.get("/__fixture/state").then((response) => response.json());
  const onboardingResponse = page.waitForResponse((response) => new URL(response.url()).pathname === "/api/onboarding");
  await page.goto("/overview");
  expect((await onboardingResponse).status()).toBe(200);

  await expect(page.getByRole("heading", { name: "Get started" })).toBeVisible();
  const panel = page.locator(".onboarding-checklist");
  await expect(panel.locator("[data-onboarding-step]")).toHaveCount(3);
  await expect(panel.getByText("2 of 3 done")).toBeVisible();
  await expect(panel.locator('[data-onboarding-step="channel"]')).toHaveAttribute("data-done", "true");
  await expect(panel.locator('[data-onboarding-step="token"]')).toHaveAttribute("data-done", "false");
  await expect(panel.locator('[data-onboarding-step="trace"]')).toHaveAttribute("data-done", "true");
  await expect(panel.getByRole("link", { name: "Go to channels" })).toHaveAttribute("href", "/channels");
  await expect(panel.getByRole("link", { name: "Manage tokens" })).toHaveAttribute("href", "/connect?tab=tokens");
  await expect(panel.getByRole("link", { name: "View first trace" })).toHaveAttribute(
    "href",
    `/traces/${fixture.shorthand_trace_id}`,
  );

  // Manual collapse is remembered per signed-in user across a reload.
  await panel.getByRole("button", { name: "Collapse" }).click();
  await expect(page.locator("#overview-onboarding-steps")).toBeHidden();
  expect(await page.evaluate(() => window.localStorage.getItem("trajecta.monitor.onboarding.collapsed.anonymous-test"))).toBe(
    "true",
  );
  await expect.poll(() => page.locator(".onboarding-checklist").getByRole("button", { name: "Expand" }).count()).toBe(1);

  await page.reload();
  await expect(panel.getByRole("button", { name: "Expand" })).toHaveAttribute("aria-expanded", "false");
  await expect(page.locator("#overview-onboarding-steps")).toBeHidden();
  await panel.getByRole("button", { name: "Expand" }).click();
  await expect(page.locator("#overview-onboarding-steps")).toBeVisible();
  expect(await page.evaluate(() => window.localStorage.getItem("trajecta.monitor.onboarding.collapsed.anonymous-test"))).toBe(
    "false",
  );
});
