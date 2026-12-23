import { expect, test } from "@playwright/test";

/*
 * The 轨迹 and 统计 tabs.
 *
 * Both read one derived window from `/api/traces/<id>/session-steps`, so the
 * spec mocks that endpoint with two pages in each direction and asserts the
 * behaviour a reader depends on: the window grows without losing the rows
 * already on screen, the turns stay contiguous, and a turn that was open stays
 * open when older history is prepended and the ordinals shift.
 */

const streamStep = (globalIndex, overrides = {}) => ({
  index: 1,
  global_index: globalIndex,
  trace_id: `trace-${globalIndex}`,
  model: "gpt-test",
  provider: "openai_compatible",
  status: 200,
  is_stream: true,
  started_at: "2026-05-01T09:00:00Z",
  ended_at: "2026-05-01T09:00:01Z",
  usage: { input: 10, cache_read: 90, cache_write: 0, context: 100, output: 20, cache_hit: 0.9 },
  timing: { ttft_ms: 200, model_ms: 1000, decode_ms: 800, tps: 25, tool_wait_ms: null, wall_ms: 1000 },
  did: { tools: [{ name: "bash", calls: 1 }], calls: 1, answer_chars: 4 },
  content: {
    tool_calls: [{ id: `call-${globalIndex}`, name: "bash", args: '{"command":"ls"}' }],
    tool_results: [],
    answer: "done",
  },
  ...overrides,
});

const turn = (index, steps, trigger = "hello") => ({
  index,
  started_at: "2026-05-01T09:00:00Z",
  ended_at: "2026-05-01T09:00:01Z",
  wall_ms: 1000,
  trigger: { kind: "user", text: trigger, chars: trigger.length },
  steps,
});

const totals = {
  turns: null,
  steps: 5,
  input: 50,
  cache_read: 450,
  cache_write: 0,
  context: 500,
  output: 100,
  cache_hit: 0.9,
  ttft_ms: 1000,
  model_ms: 5000,
  wall_ms: 9000,
};

const firstPage = {
  session_id: "sess-1",
  builder_version: 3,
  focus_trace_id: "trace-4",
  window: { returned: 2, first_step: 3, last_step: 4, has_before: true, has_after: true, content_pending: 0, budget_ms: 4000 },
  totals,
  turns: [turn(1, [streamStep(3)]), turn(2, [streamStep(4)])],
};

const earlierPage = {
  ...firstPage,
  window: { returned: 2, first_step: 1, last_step: 2, has_before: false, has_after: true, content_pending: 0, budget_ms: 4000 },
  turns: [turn(1, [streamStep(1), streamStep(2)])],
};

const laterPage = {
  ...firstPage,
  window: { returned: 1, first_step: 5, last_step: 5, has_before: true, has_after: false, content_pending: 0, budget_ms: 4000 },
  turns: [turn(1, [streamStep(5)])],
};

const numbersPage = {
  ...firstPage,
  window: { ...firstPage.window, content_pending: 2, content_deferred: true },
  turns: null,
  warnings: [{ code: "content_pending", message: "content was deferred", count: 2 }],
};

// Three turns, four measured steps, ten seconds apart so the real-time modes
// have gaps to compress. Each step has a tool gap, so the tools lane exists.
const curveStep = (globalIndex, context) => {
  const startedAt = new Date(Date.parse("2026-05-01T09:00:00Z") + (globalIndex - 1) * 10_000).toISOString();
  return streamStep(globalIndex, {
    started_at: startedAt,
    ended_at: new Date(Date.parse(startedAt) + 1000).toISOString(),
    usage: { input: 10, cache_read: 90, cache_write: 0, context, output: 20, cache_hit: 0.9 },
    timing: { ttft_ms: 200, model_ms: 1000, decode_ms: 800, tps: 25, tool_wait_ms: 500, wall_ms: 1500 },
  });
};

const curvePage = {
  ...firstPage,
  window: { returned: 4, first_step: 1, last_step: 4, has_before: false, has_after: false, content_pending: 0, budget_ms: 4000 },
  totals: { ...totals, steps: 4, context: 7600, output: 80 },
  turns: [
    turn(1, [curveStep(1, 1000)], "one"),
    turn(2, [curveStep(2, 1500), curveStep(3, 2500)], "two"),
    turn(3, [curveStep(4, 2600)], "three"),
  ],
};

const traceDetail = {
  id: "trace-1",
  header: {
    version: "LLM_PROXY_V3",
    meta: { model: "gpt-test", endpoint: "/v1/chat/completions", duration_ms: 1000, status_code: 200 },
    layout: { is_stream: true },
  },
  session: { session_id: "sess-1", session_source: "header.session_id" },
  audit: { total: 0, sensitive: 0, pii: 0, credential: 0, other: 0, masked: 0, findings: 0 },
  events: [],
  tools: [],
  tool_calls: [],
  messages: [],
  ai_content: "",
  ai_reasoning: "",
  ai_blocks: [],
  resources: 0,
  performance: {
    request_count: 1,
    success_request: 1,
    failed_request: 0,
    success_rate: 100,
    duration_ms: 1000,
    ttft_ms: 200,
    tokens_per_sec: 20,
    total_tokens: 20,
    prompt_tokens: 10,
    completion_tokens: 10,
    cached_tokens: 0,
    cache_ratio: 0,
  },
  project: { root: "/data/src/github.com/kingfs/Trajecta", root_key: "/data/src/github.com/kingfs/Trajecta", source: "dsh_runtime_context" },
};

const observation = {
  id: "trace-1",
  summary: {
    trace_id: "trace-1",
    parser: "openai",
    parser_version: "0.1.0",
    status: "parsed",
    provider: "openai_compatible",
    operation: "chat.completions",
    model: "gpt-test",
    warnings: [],
  },
  nodes: [],
  request_tree: [],
  response_tree: [],
  usage: { input_tokens: 1200, output_tokens: 20, total_tokens: 1220, cache_read_tokens: 900 },
  timings: { duration_ms: 1000, ttft_ms: 200 },
};

test.beforeEach(async ({ page }) => {
  await page.addInitScript(() => {
    localStorage.setItem("trajecta.monitor.language", "en");
    localStorage.setItem("trajecta.monitor.token", "test-monitor-jwt");
  });
  await page.route("**/api/**", async (route) => {
    const url = new URL(route.request().url());
    if (url.pathname === "/api/auth/status") return route.fulfill({ json: { auth_required: false } });
    if (url.pathname === "/api/traces/trace-1") return route.fulfill({ json: traceDetail });
    if (url.pathname === "/api/traces/trace-1/observation") return route.fulfill({ json: observation });
    if (url.pathname === "/api/traces/trace-1/session-steps") {
      if (url.searchParams.get("section") === "numbers") return route.fulfill({ json: numbersPage });
      if (url.searchParams.get("before")) return route.fulfill({ json: earlierPage });
      if (url.searchParams.get("after")) return route.fulfill({ json: laterPage });
      return route.fulfill({ json: firstPage });
    }
    return route.fulfill({ json: {} });
  });
});

async function loadStepContent(page) {
  await page.getByRole("button", { name: "Load content" }).click();
}


function sessionDetailPayload() {
  return {
    summary: {
      session_id: "sess-1",
      session_source: "header.session_id",
      request_count: 5,
      success_request: 5,
      failed_request: 0,
      success_rate: 100,
      providers: [],
      first_seen: "2026-06-22T08:00:00Z",
      last_seen: "2026-06-22T08:05:00Z",
      last_model: "gpt-5",
      total_tokens: 100,
      avg_ttft: 120,
      total_duration_ms: 2400,
      stream_count: 0,
    },
    project: { root: "/data/src/github.com/kingfs/Trajecta", root_key: "/data/src/github.com/kingfs/Trajecta", source: "dsh_runtime_context" },
    breakdown: { models: [], endpoints: [], failed_traces: 0 },
    timeline: [],
    performance: {
      request_count: 5,
      success_request: 5,
      failed_request: 0,
      success_rate: 100,
      duration_ms: 2400,
      ttft_ms: 120,
      tokens_per_sec: 41.7,
      total_tokens: 100,
      prompt_tokens: 60,
      completion_tokens: 40,
      cached_tokens: 0,
      cache_ratio: 0,
    },
    traces: [],
    analysis: [],
  };
}

test("statistics tab pages through the session in both directions", async ({ page }) => {
  await page.goto("/traces/trace-1?tab=stats");
  await expect(page.getByText("Numbers only")).toBeVisible();
  await loadStepContent(page);
  await expect(page.getByText("Steps 3–4 · 5 in the session")).toBeVisible();
  await expect(page.getByRole("button", { name: /Turn 1/ })).toBeVisible();
  await expect(page.getByRole("button", { name: /Turn 2/ })).toBeVisible();

  // Older history: the list grows upwards and the ordinals stay contiguous,
  // while the step range identifies the turn the reader was looking at.
  await page.getByRole("button", { name: "Load earlier steps" }).click();
  await expect(page.getByRole("button", { name: /Turn 3/ })).toBeVisible();
  await expect(page.getByText("#1–#2")).toBeVisible();
  await expect(page.getByText("#3–#3")).toBeVisible();

  // The newer side is the other direction of the same cursor.
  await page.getByRole("button", { name: "Load later steps" }).click();
  await expect(page.getByRole("button", { name: /Turn 4/ })).toBeVisible();
  await expect(page.getByText("Steps 1–5 · 5 in the session")).toBeVisible();

  // With both ends closed the window is the whole session, so the totals row
  // may claim a turn count.
  await page.getByText("Show totals").click();
  await expect(page.getByText("Window total")).toBeVisible();
});

test("expanding a turn survives older history being prepended", async ({ page }) => {
  await page.goto("/traces/trace-1?tab=stats");
  await loadStepContent(page);
  // The newest turn is open by default; open the other one too.
  await page.locator('[data-turn-key="trace-3"] .steps-scope-toggle').click();
  await expect(page.locator('[data-trace-id="trace-3"]')).toBeVisible();
  await expect(page.locator('[data-trace-id="trace-4"]')).toBeVisible();

  await page.getByRole("button", { name: "Load earlier steps" }).click();
  await expect(page.getByText("#1–#2")).toBeVisible();
  // The ordinals shifted (trace-3 is "Turn 2" now), the identity did not: both
  // steps that were open are still open, and the newly loaded turn is closed.
  await expect(page.locator('[data-trace-id="trace-3"]')).toBeVisible();
  await expect(page.locator('[data-trace-id="trace-4"]')).toBeVisible();
  await expect(page.locator('[data-trace-id="trace-1"]')).toHaveCount(0);
  await expect(page.locator('[data-trace-id="trace-2"]')).toHaveCount(0);
});

test("the timeline draws three lanes and changes width with its mode", async ({ page }) => {
  await page.goto("/traces/trace-1?tab=trajectory");
  await loadStepContent(page);
  await expect(page.locator(".timeline-lane")).toHaveCount(3);
  await expect(page.locator(".timeline-lane .timeline-span-model")).toHaveCount(2);
  await expect(page.locator(".timeline-lane .timeline-span-input")).toHaveCount(2);

  const firstModel = page.locator(".timeline-lane .timeline-span-model").first();
  const sequenceWidth = (await firstModel.boundingBox()).width;
  await page.getByRole("button", { name: "Duration" }).click();
  await expect(page.getByRole("button", { name: "Duration" })).toHaveAttribute("aria-pressed", "true");
  const durationWidth = (await firstModel.boundingBox()).width;
  expect(durationWidth, "real durations widen the model span").toBeGreaterThan(sequenceWidth);
});

test("dragging the timeline filters the ledger", async ({ page }) => {
  await page.goto("/traces/trace-1?tab=trajectory");
  await loadStepContent(page);
  const track = await page.locator(".timeline-track").boundingBox();
  const y = track.y + track.height / 2;
  await page.mouse.move(track.x + track.width * 0.1, y);
  await page.mouse.down();
  await page.mouse.move(track.x + track.width * 0.45, y, { steps: 6 });
  await page.mouse.up();

  await expect(page.getByText(/Time selection/)).toBeVisible();
  await expect(page.locator(".ledger-list [data-trace-id=\"trace-3\"]")).toHaveCount(1);
  await expect(page.locator(".ledger-list [data-trace-id=\"trace-4\"]")).toHaveCount(0);

  // Double-clicking the track clears the range and the ledger comes back.
  await page.locator(".timeline-track").dblclick({ position: { x: 20, y: 10 } });
  await expect(page.getByText(/Time selection/)).toHaveCount(0);
  await expect(page.locator(".ledger-list [data-trace-id=\"trace-4\"]")).toHaveCount(1);
});

test("the timeline tooltip names the span and its clock range", async ({ page }) => {
  await page.goto("/traces/trace-1?tab=trajectory");
  await loadStepContent(page);
  await page.locator(".timeline-lane .timeline-span-model").first().hover();
  const tooltip = page.getByRole("tooltip");
  await expect(tooltip).toBeVisible({ timeout: 3000 });
  await expect(tooltip).toContainText("Model");
  await expect(tooltip).toContainText("→");
});

test("trajectory tab renders the ledger and filters it", async ({ page }) => {
  await page.goto("/traces/trace-1?tab=trajectory");
  await loadStepContent(page);
  await expect(page.getByRole("button", { name: /Turn 1/ })).toBeVisible();
  await expect(page.locator(".ledger-row-tool").first()).toContainText("bash");

  await page.getByRole("searchbox").fill("nothing-matches-this");
  await expect(page.locator(".ledger-row")).toHaveCount(0);
  await page.getByRole("searchbox").fill("bash");
  await expect(page.locator(".ledger-row-tool").first()).toBeVisible();
  await expect(page.getByRole("button", { name: /Turn 1/ })).toBeVisible();
});

test("a ledger search marks the matching spans on the timeline", async ({ page }) => {
  await page.goto("/traces/trace-1?tab=trajectory");
  await loadStepContent(page);
  await expect(page.locator(".timeline-span-match")).toHaveCount(0);

  await page.getByRole("searchbox").fill("bash");
  // Both steps called bash in the fixture, so every span is a match; searching
  // something that only one step contains marks just that step.
  await expect(page.locator(".timeline-span-match")).not.toHaveCount(0);
  await expect(page.locator(".timeline-span-dimmed")).toHaveCount(0);

  await page.getByRole("searchbox").fill("nothing-matches-this");
  await expect(page.locator(".timeline-span-match")).toHaveCount(0);
  await expect(page.locator(".timeline-span-dimmed")).not.toHaveCount(0);
});

test("the timeline overlays the context curve and switches latest/cumulative with the table's numbers", async ({ page }) => {
  await page.route("**/api/traces/trace-1/session-steps*", (route) => {
    const url = new URL(route.request().url());
    return route.fulfill({ json: url.searchParams.get("section") === "numbers" ? numbersPage : curvePage });
  });
  await page.goto("/traces/trace-1?tab=trajectory");
  await loadStepContent(page);

  const band = page.locator(".timeline-context");
  await expect(band).toBeVisible();
  await expect(band).toHaveAttribute("data-context-mode", "latest");
  await expect(page.locator(".timeline-context-dot")).toHaveCount(4);
  await expect(page.locator(".timeline-context-peak")).toHaveText("peak 2.6K");

  const values = () =>
    page.locator(".timeline-context-dot").evaluateAll((dots) =>
      Object.fromEntries(
        dots.map((dot) => [
          dot.getAttribute("data-trace-id"),
          {
            value: dot.getAttribute("data-context-value"),
            latest: dot.getAttribute("data-context-latest"),
            cumulative: dot.getAttribute("data-context-cumulative"),
          },
        ]),
      ),
    );
  expect(await values()).toEqual({
    "trace-1": { value: "1000", latest: "1000", cumulative: "1000" },
    "trace-2": { value: "1500", latest: "1500", cumulative: "1500" },
    "trace-3": { value: "2500", latest: "2500", cumulative: "4000" },
    "trace-4": { value: "2600", latest: "2600", cumulative: "2600" },
  });
  const latestPath = await page.locator(".timeline-context-series path").nth(1).getAttribute("d");

  await page.getByRole("radio", { name: "Cumulative" }).click();
  await expect(band).toHaveAttribute("data-context-mode", "cumulative");
  await expect(page.locator(".timeline-context-peak")).toHaveText("peak 4K");
  expect(await values()).toEqual({
    "trace-1": { value: "1000", latest: "1000", cumulative: "1000" },
    "trace-2": { value: "1500", latest: "1500", cumulative: "1500" },
    "trace-3": { value: "4000", latest: "2500", cumulative: "4000" },
    "trace-4": { value: "2600", latest: "2600", cumulative: "2600" },
  });
  await expect(page.locator(".timeline-context-series path").nth(1)).not.toHaveAttribute("d", latestPath);

  // The table's turn rows carry the same readings: latest is each turn's last
  // measured prompt size, cumulative is the turn's steps added up. Here every
  // measured step has a parseable start, so at each turn's last dot the curve
  // shows exactly those numbers.
  await page.goto("/traces/trace-1?tab=stats");
  await loadStepContent(page);
  const turnContexts = () =>
    page
      .locator("tr.steps-row-turn")
      .evaluateAll((rows) => rows.map((row) => row.querySelectorAll("td")[3]?.textContent?.trim()));
  // The content section is a second async request; the numbers-only placeholder
  // renders before `StepsStatsTable` (and its turn rows) mounts, so poll for
  // the rows instead of reading an empty table once.
  await expect.poll(turnContexts).toEqual(["1K", "2.5K", "2.6K"]);
  await page.getByRole("radio", { name: "Cumulative" }).click();
  await expect.poll(turnContexts).toEqual(["1K", "4K", "2.6K"]);
});

test("the context curve shares the timeline's axis through duration mode and zoom", async ({ page }) => {
  await page.route("**/api/traces/trace-1/session-steps*", (route) => {
    const url = new URL(route.request().url());
    return route.fulfill({ json: url.searchParams.get("section") === "numbers" ? numbersPage : curvePage });
  });
  await page.goto("/traces/trace-1?tab=trajectory");
  await loadStepContent(page);

  // The dot centre sits on the step's input marker, which marks its start.
  const gap = async (traceID) => {
    const dot = await page.locator(`.timeline-context-dot[data-trace-id="${traceID}"]`).boundingBox();
    const input = await page.locator(`.timeline-lane [data-trace-id="${traceID}"].timeline-span-input`).boundingBox();
    return Math.abs(dot.x + dot.width / 2 - input.x);
  };
  expect(await gap("trace-3")).toBeLessThan(1.5);

  const durationBefore = (await page.locator('.timeline-lane [data-trace-id="trace-3"].timeline-span-model').boundingBox()).x;
  await page.getByRole("button", { name: "Duration" }).click();
  const durationAfter = (await page.locator('.timeline-lane [data-trace-id="trace-3"].timeline-span-model').boundingBox()).x;
  expect(durationAfter, "real durations move the spans and the curve together").not.toBe(durationBefore);
  expect(await gap("trace-3")).toBeLessThan(1.5);

  const track = await page.locator(".timeline-track").boundingBox();
  await page.mouse.move(track.x + track.width * 0.5, track.y + track.height * 0.5);
  await page.mouse.wheel(0, -500);
  expect(await gap("trace-3")).toBeLessThan(1.5);
});

test("the timeline header wraps on narrow viewports without overflowing the card", async ({ page }) => {
  await page.route("**/api/traces/trace-1/session-steps*", (route) => {
    const url = new URL(route.request().url());
    return route.fulfill({ json: url.searchParams.get("section") === "numbers" ? numbersPage : curvePage });
  });
  for (const width of [320, 360, 390]) {
    await page.setViewportSize({ width, height: 900 });
    await page.goto("/traces/trace-1?tab=trajectory");
    await loadStepContent(page);
    await expect(page.locator(".timeline-context")).toBeVisible();
    const measured = await page.evaluate(() => {
      const head = document.querySelector(".timeline-head");
      const actions = document.querySelector(".timeline-actions");
      return {
        innerWidth: window.innerWidth,
        scrollWidth: document.documentElement.scrollWidth,
        headRight: head.getBoundingClientRect().right,
        actionsRight: actions.getBoundingClientRect().right,
      };
    });
    expect(measured.scrollWidth - measured.innerWidth, `${width}px: page overflows horizontally`).toBeLessThanOrEqual(1);
    expect(measured.actionsRight, `${width}px: actions stay inside the head`).toBeLessThanOrEqual(measured.headRight + 0.5);
  }
});

test("clicking and dragging the timeline highlights and scrolls to the selected ledger rows", async ({ page }) => {
  await page.addInitScript(() => {
    window.__ledgerScrolls = [];
    const original = Element.prototype.scrollIntoView;
    Element.prototype.scrollIntoView = function (...args) {
      window.__ledgerScrolls.push(this.getAttribute("data-trace-id"));
      return original.apply(this, args);
    };
  });
  await page.route("**/api/traces/trace-1/session-steps*", (route) => {
    const url = new URL(route.request().url());
    return route.fulfill({ json: url.searchParams.get("section") === "numbers" ? numbersPage : curvePage });
  });
  await page.goto("/traces/trace-1?tab=trajectory");
  await loadStepContent(page);
  await expect(page.locator(".ledger-row-selected")).toHaveCount(0);

  // Clicking a span selects that step (pointer capture retargets pointerup, so
  // the press target is what makes this work). The ledger filters to it and
  // highlights its step, answer and tool rows; the step row scrolls into view.
  await page.evaluate(() => {
    window.__ledgerScrolls = [];
  });
  await page.locator('.timeline-lane [data-trace-id="trace-2"].timeline-span-model').click();
  await expect(page.locator(".ledger-focus")).toContainText("1 steps");
  await expect(page.locator(".ledger-row-step")).toHaveCount(1);
  await expect(page.locator(".ledger-row-step.ledger-row-selected")).toHaveAttribute("data-trace-id", "trace-2");
  await expect(page.locator(".ledger-row-answer.ledger-row-selected")).not.toHaveCount(0);
  await expect(page.locator(".ledger-row-tool.ledger-row-selected")).not.toHaveCount(0);
  await expect.poll(async () => page.evaluate(() => window.__ledgerScrolls)).toContain("trace-2");
  await expect(page.locator(".ledger-row-selected").first()).toBeVisible();

  // Dragging a range highlights every selected step and scrolls to the first;
  // the selection is the same state that filters the ledger.
  await page.evaluate(() => {
    window.__ledgerScrolls = [];
  });
  const firstModel = await page.locator('.timeline-lane [data-trace-id="trace-1"].timeline-span-model').boundingBox();
  const lastModel = await page.locator('.timeline-lane [data-trace-id="trace-4"].timeline-span-model').boundingBox();
  const y = firstModel.y + firstModel.height / 2;
  await page.mouse.move(firstModel.x + firstModel.width / 2, y);
  await page.mouse.down();
  await page.mouse.move(lastModel.x + lastModel.width / 2, y, { steps: 8 });
  await page.mouse.up();
  await expect(page.locator(".ledger-focus")).toContainText("4 steps");
  await expect(page.locator(".ledger-row-step.ledger-row-selected")).toHaveCount(4);
  await expect(page.locator(".ledger-row-step.ledger-row-selected").first()).toHaveAttribute("data-trace-id", "trace-1");
  await expect.poll(async () => page.evaluate(() => window.__ledgerScrolls)).toContain("trace-1");

  // A click without a drag on a context dot selects its step as well.
  await page.locator(".timeline-track").dblclick({ position: { x: 12, y: 8 } });
  await expect(page.locator(".ledger-row-selected")).toHaveCount(0);
  await page.evaluate(() => {
    window.__ledgerScrolls = [];
  });
  await page.locator('.timeline-context-dot[data-trace-id="trace-3"]').click({ force: true });
  await expect(page.locator(".ledger-focus")).toContainText("1 steps");
  await expect(page.locator(".ledger-row-step.ledger-row-selected")).toHaveAttribute("data-trace-id", "trace-3");
  await expect.poll(async () => page.evaluate(() => window.__ledgerScrolls)).toContain("trace-3");
});

test("a collapsed turn still reveals the step selected on the timeline", async ({ page }) => {
  await page.addInitScript(() => {
    window.__ledgerScrolls = [];
    const original = Element.prototype.scrollIntoView;
    Element.prototype.scrollIntoView = function (...args) {
      window.__ledgerScrolls.push(this.getAttribute("data-trace-id"));
      return original.apply(this, args);
    };
  });
  await page.route("**/api/traces/trace-1/session-steps*", (route) => {
    const url = new URL(route.request().url());
    return route.fulfill({ json: url.searchParams.get("section") === "numbers" ? numbersPage : curvePage });
  });
  await page.goto("/traces/trace-1?tab=trajectory");
  await loadStepContent(page);

  await page.getByRole("button", { name: "Collapse all" }).click();
  await expect(page.locator(".ledger-row")).toHaveCount(0);
  await page.evaluate(() => {
    window.__ledgerScrolls = [];
  });
  // Turn 2 is collapsed, but selecting its step from the timeline must expose
  // its step/answer/tool rows, highlight them and scroll to the step row.
  await page.locator('.timeline-lane [data-trace-id="trace-2"].timeline-span-model').click();
  await expect(page.locator(".ledger-focus")).toContainText("1 steps");
  await expect(page.locator(".ledger-row-step.ledger-row-selected")).toHaveAttribute("data-trace-id", "trace-2");
  await expect(page.locator(".ledger-row-answer.ledger-row-selected")).toBeVisible();
  await expect(page.locator(".ledger-row-tool.ledger-row-selected")).toBeVisible();
  await expect.poll(async () => page.evaluate(() => window.__ledgerScrolls)).toContain("trace-2");
});

test("the timeline states the tools-lane gap and shows context readings on hover", async ({ page }) => {
  await page.route("**/api/traces/trace-1/session-steps*", (route) => {
    const url = new URL(route.request().url());
    return route.fulfill({ json: url.searchParams.get("section") === "numbers" ? numbersPage : curvePage });
  });
  await page.goto("/traces/trace-1?tab=trajectory");
  await loadStepContent(page);

  await expect(page.locator(".timeline-note").nth(0)).toContainText("Latest is each step's prompt size");
  await expect(page.locator(".timeline-note").nth(1)).toContainText("Tools lane is the client-side gap");
  await expect(page.locator(".timeline-note").nth(1)).toContainText("not the tool's own run time");

  await page.locator(".timeline-lane .timeline-span-tools").first().hover();
  const tooltip = page.getByRole("tooltip");
  await expect(tooltip).toBeVisible({ timeout: 3000 });
  await expect(tooltip).toContainText("Tools");
  await expect(tooltip).toContainText("Tools lane is the client-side gap");
  await expect(tooltip).toContainText("Latest context 1K");

  await page.getByRole("radio", { name: "Cumulative" }).click();
  await page.locator(".timeline-lane .timeline-span-tools").last().hover();
  await expect(tooltip).toBeVisible({ timeout: 3000 });
  await expect(tooltip).toContainText("Cumulative to this step 2.6K");
});

test("protocol tab shows the exchange's usage and timing", async ({ page }) => {
  await page.goto("/traces/trace-1?tab=protocol");
  await expect(page.locator("[data-exchange-facts]")).toBeVisible();
  // OpenAI's input counter already includes the cache read, so the context is
  // 1.2K rather than 2.1K and the hit rate is 900/1200.
  await expect(page.locator("[data-exchange-facts]")).toContainText("75.0%");
  await expect(page.locator("[data-exchange-facts]")).toContainText("1.2K");
  await expect(page.locator("[data-exchange-facts]")).toContainText("0.2s");
});

test("the project a harness declared is shown on the trace and session pages", async ({ page }) => {
  await page.goto("/traces/trace-1?tab=stats");
  const traceProject = page.getByRole("link", { name: "Trajecta" });
  await expect(traceProject).toBeVisible();
  await expect(traceProject).toHaveAttribute("href", /tab=sessions&project=%2Fdata%2Fsrc%2Fgithub.com%2Fkingfs%2FTrajecta/);

  await page.route("**/api/sessions/sess-1/steps*", (route) => route.fulfill({ json: firstPage }));
  await page.route("**/api/sessions/sess-1/trajectory", (route) => route.fulfill({ json: { steps: [], extra: { warnings: [] } } }));
  await page.route("**/api/sessions/sess-1", (route) =>
    route.fulfill({
      json: sessionDetailPayload(),
    }),
  );
  await page.goto("/sessions/sess-1");
  await expect(page.getByRole("link", { name: "Trajecta" })).toBeVisible();
});

test("session page reuses the step model in its own tabs", async ({ page }) => {
  await page.route("**/api/sessions/sess-1/steps*", (route) => {
    const url = new URL(route.request().url());
    return route.fulfill({ json: url.searchParams.get("section") === "numbers" ? numbersPage : firstPage });
  });
  await page.route("**/api/sessions/sess-1/trajectory", (route) => route.fulfill({ json: { steps: [], extra: { warnings: [] } } }));
  await page.route("**/api/sessions/sess-1", (route) =>
    route.fulfill({
      json: sessionDetailPayload(),
    }),
  );

  await page.goto("/sessions/sess-1");
  await page.getByRole("button", { name: "Statistics" }).click();
  await loadStepContent(page);
  await expect(page.getByText("Steps 3–4 · 5 in the session")).toBeVisible();
  await expect(page.getByRole("button", { name: /Turn 1/ })).toBeVisible();
});

test("steps show numbers first and load content only after the reader asks", async ({ page }) => {
  const sections = [];
  await page.route("**/api/traces/trace-1/session-steps*", async (route) => {
    const url = new URL(route.request().url());
    const section = url.searchParams.get("section") || "";
    sections.push(section);
    if (section === "numbers") return route.fulfill({ json: numbersPage });
    if (url.searchParams.get("before")) return route.fulfill({ json: earlierPage });
    if (url.searchParams.get("after")) return route.fulfill({ json: laterPage });
    return route.fulfill({ json: firstPage });
  });

  await page.goto("/traces/trace-1?tab=stats");
  await expect(page.getByText("Numbers only")).toBeVisible();
  await expect(page.locator(".steps-numbers")).toContainText("Context");
  await expect(page.getByRole("button", { name: "Load content" })).toBeVisible();
  await expect(page.getByRole("button", { name: /Turn 1/ })).toHaveCount(0);
  expect(sections.every((section) => section === "numbers")).toBe(true);

  await loadStepContent(page);
  await expect(page.getByRole("button", { name: /Turn 1/ })).toBeVisible();
  expect(sections).toContain("content");
});

test("a failed content load keeps the numbers and can be retried", async ({ page }) => {
  // The content query retries a 5xx twice before surfacing, so the mock keeps
  // failing until the reader presses Retry; that pins both the error state and
  // the manual retry instead of letting the first automatic retry hide it.
  let failContent = true;
  await page.route("**/api/traces/trace-1/session-steps*", async (route) => {
    const url = new URL(route.request().url());
    if (url.searchParams.get("section") === "numbers") return route.fulfill({ json: numbersPage });
    if (failContent) {
      return route.fulfill({ status: 500, json: { error: "content unavailable" } });
    }
    if (url.searchParams.get("before")) return route.fulfill({ json: earlierPage });
    if (url.searchParams.get("after")) return route.fulfill({ json: laterPage });
    return route.fulfill({ json: firstPage });
  });

  await page.goto("/traces/trace-1?tab=stats");
  await loadStepContent(page);
  await expect(page.locator(".steps-content-error")).toContainText("Content failed to load", { timeout: 10_000 });
  await expect(page.locator(".steps-numbers")).toBeVisible();
  failContent = false;
  await page.getByRole("button", { name: "Retry" }).click();
  await expect(page.getByRole("button", { name: /Turn 1/ })).toBeVisible();
});
