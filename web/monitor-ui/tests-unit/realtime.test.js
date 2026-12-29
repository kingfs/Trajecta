import assert from "node:assert/strict";
import { test } from "node:test";

import { apiPaths } from "../src/lib/api.ts";
import {
  REALTIME_TOPIC_PREFIXES,
  realtimeSocketURL,
  realtimeTopicForURL,
  registerRealtimeQuery,
  registeredRealtimeQueries,
  registeredRealtimeTopics,
} from "../src/lib/realtime.ts";

/*
 * The console's freshness is one WebSocket plus a rule: a read belongs to the
 * topic whose prefix its URL starts with. Both halves of that rule are silent
 * when they are wrong - a read that maps to no topic simply stops updating, and
 * a read that maps to the wrong topic refetches in a loop - so the mapping and
 * the registry are pinned here rather than left to the browser suite.
 */

test("a collection URL maps to the topic that covers it", () => {
  assert.equal(realtimeTopicForURL("/api/traces?window=7d&page=2"), "traffic");
  // A live collection sub-resource: it is not one trace's snapshot, so a new
  // recording must refresh the filter-options payload like the list itself.
  assert.equal(realtimeTopicForURL(`${apiPaths.traceFilterOptions}?window=7d`), "traffic");
  assert.equal(realtimeTopicForURL("/api/sessions?window=7d"), "traffic");
  assert.equal(realtimeTopicForURL("/api/overview?window=all"), "traffic");
  // API usage quality aggregates the same request index and refetches on the
  // traffic topic, like the overview and the trace/session lists.
  assert.equal(realtimeTopicForURL(apiPaths.usageEndpoints + "?window=7d&page=1"), "traffic");
  assert.equal(realtimeTopicForURL(apiPaths.usageModels + "?window=today&sort=tokens"), "traffic");
  assert.equal(realtimeTopicForURL(apiPaths.usageProviders + "?page=2"), "traffic");
  assert.equal(realtimeTopicForURL(apiPaths.onboarding), "traffic");
  assert.equal(realtimeTopicForURL("/api/findings?window=all"), "traffic");
  assert.equal(realtimeTopicForURL("/api/analysis/jobs"), "traffic");
  assert.equal(realtimeTopicForURL(apiPaths.settingsAnalysisQueue), "traffic");
  assert.equal(realtimeTopicForURL("/api/routing/exchanges?limit=50"), "traffic");
  assert.equal(realtimeTopicForURL("/api/upstreams?window=7d"), "traffic");
  assert.equal(realtimeTopicForURL("/api/models?window=today"), "traffic");
  assert.equal(realtimeTopicForURL("/api/channels?window=7d"), "traffic");
  assert.equal(realtimeTopicForURL("/api/events/summary?window=all"), "events");
  assert.equal(realtimeTopicForURL("/api/events/abc"), "events");
  assert.equal(realtimeTopicForURL("/api/system/host"), "system");
  assert.equal(realtimeTopicForURL("/api/system/db"), "system");
});

test("a single-record URL is a snapshot and maps to no topic", () => {
  // The detail page reads a finished recording; the cassette is already the
  // source of truth. A traffic push for some other request must not make it
  // reparse and redraw itself, which is what subscribed prefixes used to do.
  for (const url of [
    "/api/traces/abc",
    "/api/traces/abc/",
    "/api/traces/abc/observation",
    "/api/traces/abc/raw?view=request",
    "/api/sessions/abc",
    "/api/sessions/abc/trajectory?max_traces=500",
    "/api/models/gpt-5?window=today",
    "/api/models/gpt-5/spec-lookup",
    "/api/channels/openai-primary",
    "/api/upstreams/gpt-5",
  ]) {
    assert.equal(realtimeTopicForURL(url), "", `${url} should map to no topic`);
  }
});

test("a read nothing pushes for belongs to no topic", () => {
  // These are session-scoped or write-shaped: they are refetched by the action
  // that changed them, and a push for them would be a request per recorded
  // request with nothing on screen to update.
  for (const url of [
    "/api/auth/me",
    "/api/provider-presets",
    "/api/settings/channels",
    "/api/responses/function-executors",
    "/api/secrets/local-key",
    "",
    null,
    undefined,
    "https://example.test/api/traces",
  ]) {
    assert.equal(realtimeTopicForURL(url), "", `${url} should map to no topic`);
  }
});

test("the topic registry tracks what is on screen", () => {
  const before = registeredRealtimeTopics();
  const offPage = registerRealtimeQuery("", ["GET", "/api/auth/me"]);
  assert.equal(realtimeTopicForURL("/api/auth/me"), "");
  offPage();

  const stopTraces = registerRealtimeQuery("traffic", ["GET", "/api/traces", "7d"]);
  const stopEvents = registerRealtimeQuery("events", ["GET", "/api/events/summary"]);
  assert.deepEqual(registeredRealtimeTopics(), ["events", "traffic"]);
  assert.deepEqual(registeredRealtimeQueries("traffic"), [["GET", "/api/traces", "7d"]]);

  // The same topic from two components keeps both keys, and leaving one page
  // does not unsubscribe the other.
  const stopMoreTraces = registerRealtimeQuery("traffic", ["GET", "/api/sessions"]);
  assert.equal(registeredRealtimeQueries("traffic").length, 2);
  stopTraces();
  assert.deepEqual(registeredRealtimeQueries("traffic"), [["GET", "/api/sessions"]]);
  assert.deepEqual(registeredRealtimeTopics(), ["events", "traffic"]);

  stopMoreTraces();
  stopEvents();
  assert.deepEqual(registeredRealtimeTopics(), before);
  assert.deepEqual(registeredRealtimeQueries("traffic"), []);
});

test("the socket URL never carries a token in the query string", () => {
  const location = { href: "https://monitor.example.test/overview?window=7d", protocol: "https:" };
  const url = new URL(realtimeSocketURL(location));
  assert.equal(url.protocol, "wss:");
  assert.equal(url.pathname, apiPaths.eventsSocket);
  assert.equal(url.search, "");

  // The HttpOnly session cookie authenticates the upgrade; an anonymous console
  // sends no credentials and the server rejects it.
  const anonymous = new URL(realtimeSocketURL({ href: "http://localhost:8080/", protocol: "http:" }));
  assert.equal(anonymous.protocol, "ws:");
  assert.equal(anonymous.search, "");
});

test("every topic the server publishes has at least one read mapped to it", () => {
  // The reverse direction of the mapping: a topic nothing subscribes to is
  // either a wiring mistake or dead code on the server.
  for (const topic of ["traffic", "events", "system"]) {
    assert.ok(REALTIME_TOPIC_PREFIXES[topic]?.length > 0, `${topic} has no prefixes`);
  }
});
