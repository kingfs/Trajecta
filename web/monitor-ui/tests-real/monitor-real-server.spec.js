import { expect, test } from "@playwright/test";

test.beforeEach(async ({ page }) => {
  // The Monitor UI defaults to Chinese when no language is persisted, while
  // this suite asserts English labels. Pin the language for every test.
  await page.addInitScript(() => {
    window.localStorage.setItem("trajecta.monitor.language", "en");
  });
});

/*
 * The parsed exchange is one panel with two halves. The outer panel owns both
 * headings, so each half is the innermost section that owns one - the same
 * shape the protocol tree is asserted through in `monitor-smoke.spec.js`.
 */
function protocolSection(page, name) {
  return page.locator("section").filter({ has: page.getByRole("heading", { name, exact: true }) }).last();
}

test("real monitor server renders seeded model and channel data", async ({ page }) => {
  await page.goto("/models");
  await expect(page.getByRole("heading", { name: "Models", exact: true })).toBeVisible();
  await expect(page.getByRole("link", { name: /gpt-5/i })).toBeVisible();
  // The square counts the channels that declare the model; the channel's own
  // name is on the detail page's availability row.
  await expect(page.getByText("1/1 channels available").first()).toBeVisible();

  await page.getByRole("link", { name: /gpt-5/i }).first().click();
  await expect(page.getByRole("heading", { name: "gpt-5" })).toBeVisible();
  await expect(page.getByText("Channel availability")).toBeVisible();
  // The row names the channel the way the operator configured it, keeps the id
  // beside it, and states that it can serve this model right now.
  const channelRow = page.getByRole("listitem").filter({ hasText: "OpenAI Primary" });
  await expect(channelRow.getByRole("link", { name: "OpenAI Primary" })).toBeVisible();
  await expect(channelRow.getByText("openai-primary")).toBeVisible();
  await expect(channelRow.getByText("Callable")).toBeVisible();

  await page.goto("/channels/openai-primary");
  await expect(page.getByRole("heading", { name: "OpenAI Primary" })).toBeVisible();
  // The live strip states how the credential is stored.
  await expect(page.getByText("encrypted-local").first()).toBeVisible();
  // The last failures are the probes tab's record, which is where a 429 shows.
  await page.getByRole("tab", { name: "Probes" }).click();
  await expect(page.getByText("rate limited")).toBeVisible();

  await page.getByRole("button", { name: "Edit channel" }).click();
  await expect(page.getByRole("heading", { name: "Edit channel" })).toBeVisible();
  // The preset is a native select now, so the selected option's value is the
  // fact; the label is the control's name.
  await expect(page.getByLabel("Channel preset")).toHaveValue("openai");
  await page.getByRole("button", { name: "Advanced options" }).click();
  await expect(page.locator("textarea")).toContainText("Authorization: ***");
  await expect(page.locator("textarea")).toContainText("X-Test: visible");
});

test("real monitor server supports probe and manual model mutation", async ({ page }) => {
  await page.goto("/channels/openai-primary");

  await page.getByPlaceholder("Add model manually").fill("gpt-manual-real");
  await page.getByRole("button", { name: "Add model" }).click();
  await expect(page.getByRole("row").filter({ hasText: "gpt-manual-real" })).toBeVisible();

  await page.getByRole("button", { name: "Probe channel" }).click();
  // The probe's own summary is the record of what the sync changed.
  await expect(page.getByText("Synced: 1 added, 0 removed, 3 total.")).toBeVisible();
  // A discovered model is a row in the same table, with the source the probe
  // gave it and the state it starts in.
  const discoveredRow = page.getByRole("row").filter({ hasText: "gpt-new-real" });
  await expect(discoveredRow.getByText("probe discovered")).toBeVisible();
  await expect(discoveredRow.getByText("Disabled")).toBeVisible();
  await page.getByRole("button", { name: "Enable discovered (1)" }).click();
  await expect(page.getByRole("row").filter({ hasText: "gpt-new-real" }).getByText("Enabled")).toBeVisible();
});

test("real monitor server shows probe failure guidance", async ({ page }) => {
  await page.goto("/channels/broken-auth");
  await expect(page.getByRole("heading", { name: "Broken Auth" })).toBeVisible();

  await page.getByRole("button", { name: "Probe channel" }).click();
  await expect(page.getByText("not_found").first()).toBeVisible();
  await expect(page.getByText(/Check the base URL/i).first()).toBeVisible();
});

test("real monitor server folds routing settings into the channel page", async ({ page }) => {
  await page.goto("/routing");
  await expect(page).toHaveURL(/\/channels$/);
  await expect(page.getByRole("heading", { name: "Channels", exact: true })).toBeVisible();
  // The routing controls and the dry-run inspector are the channel detail
  // page's routing tab now, so they are reachable from the channel they act on.
  await page.goto("/channels/openai-primary?tab=routing");
  await expect(page.getByText("Routing settings").first()).toBeVisible();
  await expect(page.getByText("Route inspector")).toBeVisible();
});

test("real monitor server serves trace routing links", async ({ page }) => {
  const fixture = await page.request.get("/__fixture/state").then((response) => response.json());
  // The routing decision is the request's own fact, so it lives in the evidence
  // inspector beside the exchange now that the first tab is the conversation
  // alone. The inspector names the target the router chose, the channel that
  // serves it, and the policy that chose it.
  await page.goto(`/traces/${fixture.routed_trace_id}?tab=request`);
  const inspector = page.getByRole("region", { name: "Evidence inspector" });
  await expect(inspector.getByText("Routing decision")).toBeVisible();
  await expect(inspector.getByText("Selected target")).toBeVisible();
  await expect(inspector.getByText("openai-primary").first()).toBeVisible();
  await expect(inspector.getByText("p2c")).toBeVisible();

  // The conversation reads the trace whether or not its observation has been
  // parsed: the parsed steps when there are nodes, the recorded messages when
  // there are not.
  await page.getByRole("tab", { name: "Conversation" }).click();
  await expect(page.locator("[data-conversation-step]").first()).toBeVisible();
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
  await expect(page.locator("[data-conversation-step]").nth(3)).toContainText("I could not list the files.");
  // The nested call is new markup in a flex column, so the widest thing on the
  // page is checked rather than assumed.
  const overflow = await page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth);
  expect(overflow).toBeLessThanOrEqual(1);
});

// The raw tab draws the parsed request as well as the parsed response. The API
// used to return one `tree`, which was the response tree, so this recording -
// four request messages and one response - read as though the parser had seen
// only the last turn.
test("real monitor server shows the parsed request and response", async ({ page }) => {
  const fixture = await page.request.get("/__fixture/state").then((response) => response.json());
  await page.goto(`/traces/${fixture.tools_trace_id}?tab=protocol`);

  const request = protocolSection(page, "Parsed request");
  const response = protocolSection(page, "Parsed response");
  await expect(request.getByRole("heading", { name: "Parsed request" })).toBeVisible();
  // Both halves are trees that stay collapsed until a node is opened, so the
  // response is one section below the request rather than below the end of a
  // forty-message payload.
  await expect(response.getByRole("heading", { name: "Parsed response" })).toBeVisible();
  await expect(request.locator(":scope > ul > li")).toHaveCount(1);
  await expect(response.locator(":scope > ul > li")).toHaveCount(1);

  // The request half holds the whole conversation, not just the tool call that
  // ended it: each message carries the name the parser gave it and the sentence
  // it held, so the recorded text is readable without opening every level.
  await request.getByRole("button", { name: "Expand messages" }).click();
  const messages = request.locator(":scope > ul > li > ul > li");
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
  await expect(request.getByRole("button", { name: /^0 exec_command/ })).toContainText("tool_call");

  // The response half is its own tree with the assistant's answer on the message
  // that gave it.
  await response.getByRole("button", { name: "Expand choices" }).click();
  await response.getByRole("button", { name: "Expand 0" }).click();
  const answered = response.getByRole("button", { name: /^message\s/ });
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

  const request = protocolSection(page, "Parsed request");
  await request.getByRole("button", { name: "Expand input" }).click();
  const inputs = request.locator(":scope > ul > li > ul > li");
  await expect(inputs).toHaveCount(2);
  await expect(inputs.nth(0)).toContainText("message");
  await expect(inputs.nth(0)).toContainText("system");
  await expect(inputs.nth(1)).toContainText("user");
  await expect(request).not.toContainText("unknown");

  // The sentence arrives with the message, as the text child the array form
  // produces, rather than being dropped with the type.
  await expect(inputs.nth(0)).toContainText("You are a careful agent.");
  await expect(inputs.nth(1)).toContainText("list the files");

  const response = protocolSection(page, "Parsed response");
  await response.getByRole("button", { name: "Expand output" }).click();
  await expect(response.getByRole("button", { name: /^0 / })).toContainText("I would list the files.");
});

// The 工具调用 tab with a real cassette. This recording calls a tool without
// declaring one, which is the case the tab used to answer with "no declared
// tools": the call is still a tool this request involved, so it gets a row, and
// its input and the output that answered it are read out of the recorded
// messages rather than out of a declaration that is not there.
test("real monitor server lists a called tool that was never declared", async ({ page }) => {
  const fixture = await page.request.get("/__fixture/state").then((response) => response.json());
  await page.goto(`/traces/${fixture.tools_trace_id}?tab=tools`);

  // The tools surface owns the row; the inspector beside it also names the tab,
  // so the list is scoped to the section that owns the table.
  const tools = page.locator("section").filter({ has: page.getByRole("heading", { name: "Request tools" }) }).last();
  const row = tools.getByRole("listitem").filter({ hasText: "exec_command" });
  await expect(row).toHaveCount(1);
  await expect(row).toContainText("undeclared");
  await expect(row).toContainText("1 call");

  await row.getByRole("button", { name: "View 1 calls" }).click();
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
