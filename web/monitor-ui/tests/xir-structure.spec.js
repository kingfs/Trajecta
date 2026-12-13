import { spawn } from "node:child_process";
import path from "node:path";
import { fileURLToPath } from "node:url";
import { expect, test } from "@playwright/test";

/*
 * The XIR structure is an API-only document (Task 3.32/3.35): the 质量 → XIR
 * 结构 tab was removed, the page no longer renders the map, and the logical
 * shape behind it is served by `GET /api/xir/structure` (pkg/xir/schema) so
 * scripts and docs can still read it. The detection-plugin overlay - which
 * points a plugin observes - is the existing `GET /api/detector-plugins`
 * catalog: the two endpoints are joined by the `point` vocabulary, which is
 * what this file asserts.
 *
 * This is a contract test, not a UI test, so it talks to the real handler: the
 * checked-in Monitor fixture server (`test-fixtures/monitor_real_server.go`)
 * answers with the shipped `pkg/xir/schema.Build()` document and the shipped
 * detector catalog. Mocking that JSON would only prove the fixture against
 * itself - the fields, the reserved points and the always-on refusal below are
 * exactly the things a hand-written stub cannot keep honest.
 *
 * The server is started once per worker on an ephemeral port; the file only
 * needs `request`, so no browser is launched for it.
 */
const here = path.dirname(fileURLToPath(import.meta.url));
const repoRoot = path.resolve(here, "../../..");
const fixtureServer = "./web/monitor-ui/test-fixtures/monitor_real_server.go";

let server = null;
let apiBase = "";

/** Wait until the fixture server reports its address, or fail with its output. */
function startServer() {
  return new Promise((resolve, reject) => {
    const child = spawn("go", ["run", fixtureServer], {
      cwd: repoRoot,
      env: { ...process.env, MONITOR_REAL_ADDR: "127.0.0.1:0" },
      stdio: ["ignore", "pipe", "pipe"],
      // Its own process group, so go and the binary it execs are both stopped.
      detached: true,
    });
    let stdout = "";
    let stderr = "";
    const timer = setTimeout(() => {
      reject(new Error(`monitor fixture server did not start in 120s\nstdout:\n${stdout}\nstderr:\n${stderr}`));
    }, 120_000);
    child.stdout.on("data", (chunk) => {
      stdout += chunk;
      const match = stdout.match(/MONITOR_REAL_SERVER_URL=http:\/\/([\d.]+:\d+)/);
      if (!match) {
        return;
      }
      clearTimeout(timer);
      apiBase = `http://${match[1]}`;
      resolve(child);
    });
    child.stderr.on("data", (chunk) => {
      stderr += chunk;
    });
    child.on("error", (error) => {
      clearTimeout(timer);
      reject(new Error(`could not start the monitor fixture server: ${error.message}\nstderr:\n${stderr}`));
    });
    child.on("exit", (code) => {
      clearTimeout(timer);
      reject(new Error(`monitor fixture server exited with ${code}\nstdout:\n${stdout}\nstderr:\n${stderr}`));
    });
  });
}

function stopServer(child) {
  if (!child || child.exitCode !== null) {
    return;
  }
  try {
    // Negative pid signals the whole group, which is where `go run` put the
    // compiled binary.
    process.kill(-child.pid, "SIGTERM");
  } catch {
    child.kill("SIGTERM");
  }
}

test.beforeAll(async () => {
  // A cold `go run` compiles the fixture; the file runner's 30 s default is not
  // enough for that, and this timeout only covers the hook.
  test.setTimeout(180_000);
  server = await startServer();
});

test.afterAll(async () => {
  stopServer(server);
});

/** `GET /api/xir/structure`, parsed, with the response kept for header checks. */
async function fetchStructure(request) {
  const response = await request.get(`${apiBase}/api/xir/structure`);
  expect(response.status(), `GET /api/xir/structure -> ${response.status()}`).toBe(200);
  return { response, body: await response.json() };
}

/** `GET /api/detector-plugins`. */
async function fetchPlugins(request) {
  const response = await request.get(`${apiBase}/api/detector-plugins`);
  expect(response.status()).toBe(200);
  return response.json();
}

test("the structure document keeps its stable skeleton and tree integrity", async ({ request }) => {
  const { response, body } = await fetchStructure(request);

  expect(response.headers()["content-type"]).toContain("application/json");
  // The endpoint is retired in favour of docs/XIR_STRUCTURE.md, but it still
  // serves the document and advertises the retirement window while it does.
  expect(response.headers().deprecation).toBe("true");
  expect(response.headers().sunset).toBeTruthy();
  expect(response.headers().link).toContain("XIR_STRUCTURE.md");

  expect(body.version).toBe(1);
  expect(body.root).toBe("exchange");

  // Both views of the IR are described: the lossless wire tree and the typed
  // semantic tree. The old map needed them to label the toggle.
  const representationIDs = body.representations.map((item) => item.id);
  expect(representationIDs).toEqual(expect.arrayContaining(["wire", "semantic"]));
  for (const item of body.representations) {
    expect(item.name).toBeTruthy();
    expect(item.name_zh).toBeTruthy();
    expect(item.description).toBeTruthy();
  }

  const nodes = body.nodes;
  expect(Array.isArray(nodes)).toBe(true);
  expect(nodes.length).toBeGreaterThan(0);

  const ids = nodes.map((node) => node.id);
  expect(new Set(ids).size).toBe(ids.length);
  expect(ids).toContain(body.root);

  const kinds = new Set(["root", "section", "group", "part", "field", "sealed"]);
  for (const node of nodes) {
    expect(kinds.has(node.kind), `node ${node.id} has kind ${node.kind}`).toBe(true);
    expect(node.type).toBeTruthy();
    expect(node.name).toBeTruthy();
    expect(node.name_zh).toBeTruthy();
    // Every child reference resolves to a served node, so a renderer walking
    // the tree never hits a dangling id.
    for (const child of node.children ?? []) {
      expect(ids, `node ${node.id} references unserved child ${child}`).toContain(child);
    }
  }

  const roots = nodes.filter((node) => node.kind === "root").map((node) => node.id);
  expect(roots).toEqual([body.root]);
  expect(nodes.find((node) => node.id === body.root).children.length).toBeGreaterThan(0);
});

test("the point vocabulary is complete and every point is materialised in the tree", async ({ request }) => {
  const { body } = await fetchStructure(request);

  const points = body.points;
  expect(Array.isArray(points)).toBe(true);
  expect(points.length).toBeGreaterThan(0);

  const pointIDs = points.map((point) => point.point);
  expect(new Set(pointIDs).size).toBe(pointIDs.length);

  const sections = new Set(["exchange", "request", "response", "stream"]);
  for (const point of points) {
    expect(sections.has(point.section), `point ${point.point} has section ${point.section}`).toBe(true);
    expect(point.name).toBeTruthy();
    expect(point.name_zh).toBeTruthy();
    // A reader renders the description in the node detail, so an empty one is
    // a missing label, not an optional nicety.
    expect(point.description).toBeTruthy();
  }

  // The tree and the vocabulary are one thing seen twice: every point a
  // detector can declare names at least one node, and no node names a point
  // outside the vocabulary.
  const vocabulary = new Set(pointIDs);
  const mapped = new Set();
  for (const node of body.nodes) {
    if (!node.point) {
      continue;
    }
    expect(vocabulary, `node ${node.id} names unknown point ${node.point}`).toContain(node.point);
    mapped.add(node.point);
  }
  expect([...mapped].sort()).toEqual([...vocabulary].sort());
});

test("the detection-plugin catalog joins the tree through its declared points", async ({ request }) => {
  const { body } = await fetchStructure(request);
  const catalog = await fetchPlugins(request);

  expect(Array.isArray(catalog.items)).toBe(true);
  expect(catalog.items.length).toBeGreaterThan(0);

  const vocabulary = new Set(body.points.map((point) => point.point));
  const byPoint = new Map();
  for (const node of body.nodes) {
    if (!node.point) {
      continue;
    }
    const list = byPoint.get(node.point) ?? [];
    list.push(node);
    byPoint.set(node.point, list);
  }

  for (const plugin of catalog.items) {
    expect(plugin.id).toBeTruthy();
    expect(plugin.contract).toMatch(/^(scanner|observation)$/);
    expect(Array.isArray(plugin.points)).toBe(true);
    expect(plugin.points.length).toBeGreaterThan(0);
    for (const point of plugin.points) {
      // This is the join the removed page drew: a point the schema does not
      // know would have been a plugin that highlights nothing.
      expect(vocabulary, `plugin ${plugin.id} declares unknown point ${point}`).toContain(point);
      expect(byPoint.get(point), `point ${point} has no node`).toBeTruthy();
    }
  }

  // The masking scanner is the always-on one; its hot/audit points include the
  // content parts the old map expanded, so the overlay has something to show.
  const secretmask = catalog.items.find((plugin) => plugin.id === "secretmask");
  expect(secretmask).toBeTruthy();
  expect(secretmask.points).toEqual(expect.arrayContaining(["request.message", "response.output"]));
  const maskedKinds = secretmask.points.flatMap((point) => byPoint.get(point).map((node) => node.kind));
  expect(maskedKinds).toEqual(expect.arrayContaining(["part"]));
});

test("an always-on plugin has no switch and the API refuses to disable it", async ({ request }) => {
  const catalog = await fetchPlugins(request);
  const secretmask = catalog.items.find((plugin) => plugin.id === "secretmask");
  const indicators = catalog.items.find((item) => item.id === "access.indicators");

  // The catalog says which plugins are switchable at all; the map used to hide
  // the toggle for `always_on` and show it for the rest.
  expect(secretmask.always_on).toBe(true);
  expect(secretmask.builtin).toBe(true);
  expect(secretmask.enabled).toBe(true);
  expect(indicators).toBeTruthy();
  expect(indicators.always_on).toBe(false);

  // The switch is refused by the API, not only hidden by the UI.
  const refused = await request.patch(`${apiBase}/api/detector-plugins/secretmask`, { data: { enabled: false } });
  expect(refused.status()).toBe(400);
  const refusal = await refused.json();
  expect(refusal.code).toBe("invalid_request");
  expect(refusal.error).toBe("plugin_builtin");

  // A toggleable plugin still has its switch: the same PATCH succeeds and the
  // catalog reflects it, then the fixture is restored for the rest of the run.
  const enabled = await request.patch(`${apiBase}/api/detector-plugins/access.indicators`, { data: { enabled: true } });
  expect(enabled.status()).toBe(200);
  expect((await enabled.json()).enabled).toBe(true);
  const restored = await request.patch(`${apiBase}/api/detector-plugins/access.indicators`, { data: { enabled: false } });
  expect(restored.status()).toBe(200);
  expect((await restored.json()).enabled).toBe(false);
});

test("a reserved point is part of the vocabulary but not a scanner hook", async ({ request }) => {
  const { body } = await fetchStructure(request);
  const catalog = await fetchPlugins(request);

  const reserved = body.points.filter((point) => point.reserved);
  expect(reserved.length).toBeGreaterThan(0);
  for (const point of reserved) {
    // The label a reader needs to understand why no producer exists yet.
    expect(point.description).toBeTruthy();
    expect(point.name).toBeTruthy();
  }

  // Reserved means "no audit projection produces this field yet", so a scanner
  // may not declare it - a scanner with no node would silently observe
  // nothing. Observation detectors read the logical field from the observation
  // IR instead, so they may still declare it.
  const reservedIDs = new Set(reserved.map((point) => point.point));
  const scanners = catalog.items.filter((plugin) => plugin.contract === "scanner");
  expect(scanners.length).toBeGreaterThan(0);
  for (const plugin of scanners) {
    for (const point of plugin.points) {
      expect(reservedIDs.has(point), `scanner ${plugin.id} declares reserved point ${point}`).toBe(false);
    }
  }
  const observations = catalog.items.filter((plugin) => plugin.contract === "observation");
  expect(observations.some((plugin) => plugin.points.some((point) => reservedIDs.has(point)))).toBe(true);
});
