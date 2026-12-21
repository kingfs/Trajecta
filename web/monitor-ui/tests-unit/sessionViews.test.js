import assert from "node:assert/strict";
import { describe, it } from "node:test";

import {
  DEFAULT_VIEWS,
  PRIMARY_TABS,
  TIMELINE_VIEWS,
  TRACES_VIEWS,
  USAGE_VIEWS,
  resolveSessionLocation,
} from "../src/features/sessions/sessionViews.ts";

/*
 * The session detail page keeps its three primary tabs and their sub-views in
 * the query string. Old tab names are still shared by readers and bookmarks,
 * so the resolver has to land each one on the pair that now carries the same
 * data, and an unknown or mismatched view has to fall back to its tab's
 * landing view instead of rendering nothing.
 */

function resolve(query) {
  return resolveSessionLocation(new URLSearchParams(query));
}

describe("session location resolver", () => {
  it("lands on Timeline / Requests with no query string", () => {
    assert.deepEqual(resolve(""), { tab: "timeline", view: "requests" });
  });

  it("reads canonical primary tabs and sub-views", () => {
    assert.deepEqual(resolve("tab=timeline"), { tab: "timeline", view: "requests" });
    assert.deepEqual(resolve("tab=usage"), { tab: "usage", view: "summary" });
    assert.deepEqual(resolve("tab=traces"), { tab: "traces", view: "exchanges" });
    assert.deepEqual(resolve("tab=timeline&view=stats"), { tab: "timeline", view: "stats" });
    assert.deepEqual(resolve("tab=usage&view=performance"), { tab: "usage", view: "performance" });
    assert.deepEqual(resolve("tab=traces&view=audit"), { tab: "traces", view: "audit" });
    assert.deepEqual(resolve("view=trajectory"), { tab: "timeline", view: "trajectory" });
  });

  it("maps every legacy ?tab= name to the new tab and sub-view", () => {
    const legacy = {
      timeline: { tab: "timeline", view: "requests" },
      trajectory: { tab: "timeline", view: "trajectory" },
      stats: { tab: "timeline", view: "stats" },
      traces: { tab: "traces", view: "exchanges" },
      audit: { tab: "traces", view: "audit" },
      performance: { tab: "usage", view: "performance" },
      analysis: { tab: "usage", view: "analysis" },
      usage: { tab: "usage", view: "summary" },
    };
    for (const [name, expected] of Object.entries(legacy)) {
      assert.deepEqual(resolve(`tab=${name}`), expected, `legacy tab=${name}`);
    }
  });

  it("falls back to the primary tab's default when the view belongs elsewhere", () => {
    assert.deepEqual(resolve("tab=usage&view=audit"), { tab: "usage", view: "summary" });
    assert.deepEqual(resolve("tab=traces&view=performance"), { tab: "traces", view: "exchanges" });
    assert.deepEqual(resolve("tab=timeline&view=exchanges"), { tab: "timeline", view: "requests" });
    assert.deepEqual(resolve("tab=bogus&view=performance"), { tab: "timeline", view: "requests" });
  });

  it("keeps a valid view when the tab is unknown and falls back to Timeline", () => {
    assert.deepEqual(resolve("tab=bogus&view=stats"), { tab: "timeline", view: "stats" });
  });

  it("keeps every declared default and sub-view on its own tab", () => {
    const views = { timeline: TIMELINE_VIEWS, usage: USAGE_VIEWS, traces: TRACES_VIEWS };
    assert.deepEqual(
      PRIMARY_TABS.map((tab) => tab.value),
      ["timeline", "usage", "traces"],
    );
    for (const tab of PRIMARY_TABS) {
      const values = views[tab.value].map((view) => view.value);
      assert.ok(values.includes(DEFAULT_VIEWS[tab.value]), `${tab.value} default must be a declared sub-view`);
    }
  });
});
