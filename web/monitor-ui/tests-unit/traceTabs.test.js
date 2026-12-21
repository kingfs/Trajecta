/*
 * The four-tab trace page keeps every legacy `?tab=` address landing on the
 * reading it named. The resolution table is the compatibility contract, so it
 * is asserted here instead of only through one browser flow.
 */
import assert from "node:assert/strict";
import { describe, it } from "node:test";

import {
  primaryTabParam,
  rawParam,
  resolveTraceTab,
  timelineParam,
  TRACE_PRIMARY_TABS,
} from "../src/features/traces/traceTabs.ts";
import { normalizeTraceTab } from "../src/lib/monitor.ts";

describe("trace primary tabs", () => {
  it("lists the four readings in order", () => {
    assert.deepEqual(
      TRACE_PRIMARY_TABS.map((tab) => tab.id),
      ["conversation", "timeline", "usage", "raw"],
    );
  });

  it("writes canonical URL tokens", () => {
    assert.equal(primaryTabParam("conversation"), "");
    assert.equal(primaryTabParam("timeline"), "timeline");
    assert.equal(primaryTabParam("usage"), "usage");
    assert.equal(primaryTabParam("raw"), "raw");
    assert.equal(timelineParam("events"), "timeline");
    assert.equal(timelineParam("trajectory"), "trajectory");
    assert.equal(timelineParam("stats"), "stats");
    assert.equal(rawParam("body"), "raw");
    assert.equal(rawParam("protocol"), "protocol");
  });
});

describe("resolveTraceTab legacy aliases", () => {
  it("opens the folds of the old conversation tabs", () => {
    for (const fold of ["tools", "resources", "audit"]) {
      const resolved = resolveTraceTab(fold);
      assert.equal(resolved.primary, "conversation");
      assert.equal(resolved.openFold, fold);
      assert.equal(resolved.requested, fold);
    }
  });

  it("lands the old timeline readings on their sub-views", () => {
    assert.deepEqual(
      { primary: resolveTraceTab("timeline").primary, view: resolveTraceTab("timeline").timelineView },
      { primary: "timeline", view: "events" },
    );
    assert.equal(resolveTraceTab("trajectory").timelineView, "trajectory");
    assert.equal(resolveTraceTab("stats").timelineView, "stats");
    assert.equal(resolveTraceTab("stats").primary, "timeline");
  });

  it("lands request info and timings on Usage", () => {
    for (const token of ["usage", "request", "performance"]) {
      const resolved = resolveTraceTab(token);
      assert.equal(resolved.primary, "usage");
      assert.equal(resolved.rawView, "body");
      assert.equal(resolved.openFold, "");
    }
  });

  it("lands protocol on the Raw protocol view and raw on the body", () => {
    assert.equal(resolveTraceTab("protocol").primary, "raw");
    assert.equal(resolveTraceTab("protocol").rawView, "protocol");
    assert.equal(resolveTraceTab("raw").primary, "raw");
    assert.equal(resolveTraceTab("raw").rawView, "body");
  });

  it("keeps the recorded-event focus links on Timeline", () => {
    for (const focus of ["timeline", "timeline_error"]) {
      const resolved = resolveTraceTab("request", focus);
      assert.equal(resolved.primary, "timeline");
      assert.equal(resolved.timelineView, "events");
    }
    // Without a timeline focus, `request` is the old Request info tab.
    assert.equal(resolveTraceTab("request", "response").primary, "usage");
  });

  it("falls back to Conversation for an unknown token", () => {
    const resolved = resolveTraceTab("not-a-tab");
    assert.equal(resolved.primary, "conversation");
    assert.equal(resolved.openFold, "");
  });
});

describe("normalizeTraceTab matches the four-tab vocabulary", () => {
  it("keeps canonical and legacy tokens intact", () => {
    for (const token of ["conversation", "protocol", "trajectory", "stats", "tools", "audit", "resources", "request", "raw"]) {
      assert.equal(normalizeTraceTab(token), token);
    }
    assert.equal(normalizeTraceTab("timeline"), "timeline");
    assert.equal(normalizeTraceTab("usage"), "usage");
  });

  it("maps the retired performance token to Usage and unknown to Conversation", () => {
    assert.equal(normalizeTraceTab("performance"), "usage");
    assert.equal(normalizeTraceTab(""), "conversation");
    assert.equal(normalizeTraceTab("not-a-tab"), "conversation");
  });
});
