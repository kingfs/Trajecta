import assert from "node:assert/strict";
import { describe, it } from "node:test";

import { parseConversationAnchor } from "../src/lib/conversation.js";
import {
  DEFAULT_TRACE_TAB,
  TRACE_TAB_IDS,
  TRACE_TABS,
  normalizeTraceTab,
  readTraceURLState,
  resolveTraceHighlight,
  resolveTraceLocator,
  resolveTraceTab,
  writeTraceURLState,
} from "../src/routes/trace/tabs.js";

/*
 * The trace page's URL vocabulary.
 *
 * These are the invariants the re-layout must not lose, and they are asserted
 * here rather than through the DOM because they are the page's contract with
 * every other screen: a link written before the tab set changed still has to
 * open a populated view, a finding's locator still has to land on a step, and
 * the value a detector matched still must not reach the address bar.
 */

describe("the seven tabs", () => {
  it("is exactly the seven the design names, in order", () => {
    assert.deepEqual(TRACE_TAB_IDS, [
      "conversation",
      "trajectory",
      "stats",
      "tools",
      "audit",
      "resources",
      "raw",
    ]);
  });

  it("gives every tab its own label key", () => {
    const keys = TRACE_TABS.map((tab) => tab.labelKey);
    assert.equal(new Set(keys).size, keys.length, "two tabs share a label key");
    for (const key of keys) {
      assert.ok(key.includes("."), `${key} is not a dotted locale key`);
    }
  });

  it("defaults to the conversation", () => {
    assert.equal(DEFAULT_TRACE_TAB, "conversation");
    assert.equal(normalizeTraceTab(""), "conversation");
    assert.equal(normalizeTraceTab(undefined), "conversation");
    assert.equal(normalizeTraceTab("   "), "conversation");
  });

  it("accepts every current name unchanged", () => {
    for (const id of TRACE_TAB_IDS) {
      assert.equal(normalizeTraceTab(id), id);
    }
  });

  it("maps every retired tab name onto a tab that exists", () => {
    // The mapping table from the lane contract: a shared link must still open a
    // populated view, not the default one.
    assert.equal(normalizeTraceTab("timeline"), "conversation");
    assert.equal(normalizeTraceTab("performance"), "stats");
    assert.equal(normalizeTraceTab("protocol"), "raw");
    assert.equal(normalizeTraceTab("request"), "stats");
  });

  it("falls back to the conversation for an unknown name", () => {
    assert.equal(normalizeTraceTab("nope"), "conversation");
    assert.equal(normalizeTraceTab("../raw"), "conversation");
  });
});

describe("focus sentinels", () => {
  it("moves to the pane that can show the focused thing", () => {
    // A parse notification links with `focus=observation`; the parsed exchange
    // lives in the raw tab now.
    assert.equal(resolveTraceTab("", "observation"), "raw");
    // The event list moved into 统计.
    assert.equal(resolveTraceTab("", "timeline"), "stats");
    assert.equal(resolveTraceTab("", "timeline_error"), "stats");
    // The raw request/response columns.
    assert.equal(resolveTraceTab("", "request"), "raw");
    assert.equal(resolveTraceTab("", "response"), "raw");
    // A locator names the conversation.
    assert.equal(resolveTraceTab("", "conversation"), "conversation");
  });

  it("lets the sentinel win over a tab written against the old set", () => {
    // The traffic list's row action: `?tab=request&focus=timeline_error`.
    assert.equal(resolveTraceTab("request", "timeline_error"), "stats");
    assert.equal(resolveTraceTab("protocol", "observation"), "raw");
  });

  it("leaves the tab alone for the failure summary", () => {
    // The failure summary is page chrome above the panes, so it is reachable
    // from every tab and must not move the reader off it.
    assert.equal(resolveTraceTab("tools", "failure"), "tools");
    assert.equal(resolveTraceTab("", "failure"), "conversation");
  });

  it("keeps the tab for an unknown sentinel", () => {
    assert.equal(resolveTraceTab("audit", "something-else"), "audit");
  });
});

describe("the URL state", () => {
  it("reads every parameter the locators write", () => {
    const state = readTraceURLState(
      "?tab=protocol&focus=observation&node=node_1bf9&finding=finding-b&hl=%2Fdata%2Fmain.go&step=trace-2&from_session=s-1&view=sessions",
    );
    assert.equal(state.tab, "raw");
    assert.equal(state.focus, "observation");
    assert.equal(state.anchor, "node_1bf9");
    assert.equal(state.finding, "finding-b");
    assert.equal(state.highlight, "/data/main.go");
    assert.equal(state.step, "trace-2");
    assert.equal(state.fromSessionID, "s-1");
    assert.equal(state.fromView, "sessions");
  });

  it("defaults the back link to the request list", () => {
    const state = readTraceURLState(new URLSearchParams());
    assert.equal(state.fromView, "requests");
    assert.equal(state.fromSessionID, "");
    assert.equal(state.tab, "conversation");
    assert.equal(state.anchor, "");
    assert.equal(state.finding, "");
    assert.equal(state.highlight, "");
  });

  it("carries the list the reader came from", () => {
    // The quality inbox and the events feed both open a trace; the back link
    // has to return there rather than to the traffic table.
    assert.equal(readTraceURLState("?view=quality").fromView, "quality");
    assert.equal(readTraceURLState("?view=events").fromView, "events");
    assert.equal(readTraceURLState("?view=sessions").fromView, "sessions");
    assert.equal(readTraceURLState("?view=  ").fromView, "requests");
  });

  it("round-trips a patch without losing the other parameters", () => {
    const current = new URLSearchParams("?view=sessions&from_session=s-1&tab=tools");
    const next = writeTraceURLState(current, { tab: "raw", anchor: "node_2", highlight: "/a/b" });
    assert.equal(next.get("tab"), "raw");
    assert.equal(next.get("node"), "node_2");
    assert.equal(next.get("hl"), "/a/b");
    assert.equal(next.get("view"), "sessions");
    assert.equal(next.get("from_session"), "s-1");
  });

  it("drops the tab parameter for the default tab", () => {
    const next = writeTraceURLState(new URLSearchParams("?tab=raw"), { tab: "conversation" });
    assert.equal(next.get("tab"), null);
    assert.equal(next.toString(), "");
  });

  it("normalises a legacy tab value it is asked to write", () => {
    const next = writeTraceURLState(new URLSearchParams(), { tab: "performance" });
    assert.equal(next.get("tab"), "stats");
  });

  it("deletes a parameter when its value is cleared", () => {
    const next = writeTraceURLState(new URLSearchParams("?node=node_1&hl=%2Fa"), {
      anchor: "",
      highlight: "",
    });
    assert.equal(next.get("node"), null);
    assert.equal(next.get("hl"), null);
  });

  it("does not touch a parameter the patch omits", () => {
    const next = writeTraceURLState(new URLSearchParams("?tab=raw&node=node_1"), { tab: "stats" });
    assert.equal(next.get("node"), "node_1");
  });

  it("round-trips the finding locator", () => {
    const next = writeTraceURLState(new URLSearchParams("?view=quality"), { finding: "finding-b" });
    assert.equal(next.get("finding"), "finding-b");
    assert.equal(next.get("view"), "quality");
    assert.equal(readTraceURLState(next).finding, "finding-b");
  });

  it("deletes the finding locator when it is cleared", () => {
    const next = writeTraceURLState(new URLSearchParams("?finding=finding-b&node=node_1"), { finding: "" });
    assert.equal(next.get("finding"), null);
    assert.equal(next.get("node"), "node_1");
  });
});

describe("locator precedence", () => {
  it("prefers the finding over the anchor", () => {
    // The quality inbox keeps the anchor it already had as a fallback, so a
    // link can carry both; the finding is the more specific locator and the
    // only one whose read produces the highlight.
    assert.deepEqual(resolveTraceLocator({ finding: "finding-b", anchor: "node_1bf9" }), {
      kind: "finding",
      value: "finding-b",
    });
  });

  it("falls back to the anchor without a finding", () => {
    assert.deepEqual(resolveTraceLocator({ anchor: "node_1bf9" }), { kind: "anchor", value: "node_1bf9" });
    assert.deepEqual(resolveTraceLocator({ finding: "", anchor: "$.input[159]" }), {
      kind: "anchor",
      value: "$.input[159]",
    });
  });

  it("names no locator when neither is present", () => {
    // The conversation then opens at its default position rather than failing.
    assert.deepEqual(resolveTraceLocator({}), { kind: "none", value: "" });
    assert.deepEqual(resolveTraceLocator(), { kind: "none", value: "" });
    assert.deepEqual(resolveTraceLocator({ finding: "   ", anchor: "  " }), { kind: "none", value: "" });
  });

  it("never derives a highlight from the finding id", () => {
    // The id is opaque and shareable; the matched bytes are not, and only the
    // locate read (component state) may produce them.
    const state = readTraceURLState("?finding=finding-b");
    assert.equal(state.highlight, "");
    assert.equal(resolveTraceHighlight({ resource: state.highlight }), "");
  });
});

describe("anchor resolution", () => {
  it("keeps a node id, a JSON path and a composed evidence path distinguishable", () => {
    assert.deepEqual(parseConversationAnchor("node_1bf9"), { nodeID: "node_1bf9", path: "" });
    assert.deepEqual(parseConversationAnchor("$.input[159]"), { nodeID: "", path: "$.input[159]" });
    assert.deepEqual(parseConversationAnchor("trace#ba27#node#node_1bf9#path#$.input[159]"), {
      nodeID: "node_1bf9",
      path: "$.input[159]",
    });
  });

  it("carries the anchor through the URL untouched", () => {
    const anchor = "trace#ba27#node#node_1bf9#path#$.input[159]";
    const params = writeTraceURLState(new URLSearchParams(), { anchor });
    assert.equal(readTraceURLState(params).anchor, anchor);
    assert.deepEqual(parseConversationAnchor(readTraceURLState(params).anchor), {
      nodeID: "node_1bf9",
      path: "$.input[159]",
    });
  });
});

describe("highlight precedence", () => {
  it("prefers a masked credential over a finding over a resource", () => {
    assert.equal(resolveTraceHighlight({ mask: "sk-real", finding: "4111", resource: "/a" }), "sk-real");
    assert.equal(resolveTraceHighlight({ finding: "4111", resource: "/a" }), "4111");
    assert.equal(resolveTraceHighlight({ resource: "/a" }), "/a");
    assert.equal(resolveTraceHighlight({}), "");
  });

  it("never derives a highlight from the anchor", () => {
    // `hl` is the only shareable highlight; a finding's matched value and a
    // replaced credential stay in component state. The reading side has no
    // parameter that could carry them, which is what this pins.
    const state = readTraceURLState("?node=node_1bf9");
    assert.equal(state.highlight, "");
    assert.equal(resolveTraceHighlight({ resource: state.highlight }), "");
  });
});
