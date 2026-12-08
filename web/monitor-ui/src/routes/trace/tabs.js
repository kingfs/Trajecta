/*
 * The trace page's seven tabs and the URL vocabulary that names them.
 *
 * The page used to have nine tabs, and three of them were the same idea told
 * twice: `protocol` (the parsed exchange) belonged with `raw`, and `request`
 * (routing, usage, identity) was not a view of the trace at all - it was the
 * evidence inspector, which now sits beside every tab. The seven that are left
 * are seven different questions about one exchange.
 *
 * The old names still resolve, because links to them are in browser history,
 * in findings, and in the traffic list's row actions. The mapping is one-way on
 * purpose: a new link is always written with a new name, and only a reader
 * arriving from an old one is translated.
 *
 * This module is plain JavaScript with no React in it so the mapping can be
 * asserted directly (tests-unit/traceTabs.test.js) instead of through the DOM.
 */

export const TRACE_TABS = [
  { id: "conversation", labelKey: "traceDetail.tabConversation" },
  { id: "trajectory", labelKey: "traceDetail.tabTrajectory" },
  { id: "stats", labelKey: "traceDetail.tabStats" },
  { id: "tools", labelKey: "traceDetail.tabTools" },
  { id: "audit", labelKey: "nav.audit" },
  { id: "resources", labelKey: "resources.tab" },
  { id: "raw", labelKey: "traceDetail.tabRaw" },
];

export const TRACE_TAB_IDS = TRACE_TABS.map((tab) => tab.id);

export const DEFAULT_TRACE_TAB = "conversation";

/*
 * The retired tab names.
 *
 * `timeline` was the event list's own tab before it became the conversation
 * tab; `performance` was the request-info tab when it held nothing but
 * timings; `protocol` is the parsed exchange, which is a reading of the raw
 * payload and therefore belongs beside it; `request` is the routing, usage and
 * identity facts, which are the inspector now and the statistics view for the
 * timing half.
 */
const LEGACY_TABS = {
  timeline: "conversation",
  performance: "stats",
  protocol: "raw",
  request: "stats",
};

/** The tab a raw `?tab=` value names, with every legacy spelling translated. */
export function normalizeTraceTab(value = "") {
  const raw = String(value || "").trim();
  if (!raw) {
    return DEFAULT_TRACE_TAB;
  }
  const mapped = LEGACY_TABS[raw] || raw;
  return TRACE_TAB_IDS.includes(mapped) ? mapped : DEFAULT_TRACE_TAB;
}

/*
 * `focus` is a pane sentinel, not a tab: it names the thing on the page the
 * link was about, and the pane that can show it. A link written against the old
 * tab set can carry a tab and a sentinel that disagree (`?tab=request&
 * focus=timeline_error`), so the sentinel wins - it is the more specific
 * address, and the tab it names is where the reader has to be for the scroll to
 * mean anything.
 *
 * `failure` is deliberately absent: the failure summary is page chrome above
 * the panes, so it is reachable from every tab and the tab is left alone.
 */
const FOCUS_TABS = {
  conversation: "conversation",
  observation: "raw",
  timeline: "stats",
  timeline_error: "stats",
  request: "raw",
  response: "raw",
};

/** The tab a `?tab=&focus=` pair opens, with the sentinel's pane taking priority. */
export function resolveTraceTab(tabValue = "", focusValue = "") {
  const tab = normalizeTraceTab(tabValue);
  const focus = String(focusValue || "").trim();
  if (!focus) {
    return tab;
  }
  return FOCUS_TABS[focus] || tab;
}

/*
 * The bytes a locate action marked.
 *
 * A finding's matched value and a replaced credential's original are personal
 * data, so they never travel in the URL: the locate action keeps them in
 * component state and only the step anchor is shareable. A resource's path or
 * URL is not secret in the same way and does use `hl`, which is why the two
 * sources are combined here rather than each pane reading its own.
 *
 * Precedence follows the sensitivity: a mask (a real credential) beats a
 * finding (a detector's match), which beats a resource (a path).
 */
export function resolveTraceHighlight({ mask = "", finding = "", resource = "" } = {}) {
  return String(mask || finding || resource || "");
}

/**
 * Which locator the page has to run.
 *
 * Two parameters can name a place, and they are not equally specific: a
 * `finding` names one detector result, which the server recomputes into an
 * anchor and a value, while `node` names an anchor directly. A link that
 * carries both (the quality inbox keeps the anchor it already had as a
 * fallback) must run the finding, because that is the read that produces the
 * highlight; `node` is only the fallback for a finding that no longer resolves.
 *
 * The finding id is opaque (`finding-b`-style), so it is safe in the URL. The
 * matched value is not: it is returned by the locate read and kept in component
 * state, and this function never sees it.
 */
export function resolveTraceLocator({ finding = "", anchor = "" } = {}) {
  const findingID = String(finding || "").trim();
  if (findingID) {
    return { kind: "finding", value: findingID };
  }
  const node = String(anchor || "").trim();
  if (node) {
    return { kind: "anchor", value: node };
  }
  return { kind: "none", value: "" };
}

/**
 * Read the whole page state out of the query string.
 *
 * `anchor` is the conversation address (`node`), which is a node id, a JSON
 * path, or a composed evidence path; it is never a value, so it is safe to
 * share. `step` is the session step the reader selected in the ledger and is
 * independent of the tab, because the ledger stays on screen while the tab
 * changes.
 */
export function readTraceURLState(searchParams) {
  const params =
    searchParams instanceof URLSearchParams
      ? searchParams
      : new URLSearchParams(searchParams || "");
  const focus = params.get("focus") || "";
  return {
    tab: resolveTraceTab(params.get("tab"), focus),
    focus,
    anchor: params.get("node") || "",
    finding: params.get("finding") || "",
    highlight: params.get("hl") || "",
    step: params.get("step") || "",
    fromSessionID: params.get("from_session") || "",
    // The list the reader came from. It is carried through unchanged so the
    // back link returns to that list rather than to the traffic table: the
    // quality inbox and the events feed both open a trace, and neither is a
    // request list.
    fromView: String(params.get("view") || "").trim() || "requests",
  };
}

/**
 * Write a patch back over the current query string.
 *
 * An empty value deletes its parameter, so the default view has no `tab=` in
 * the address and a reader who lands on a trace sees the same URL the list row
 * would have produced.
 */
export function writeTraceURLState(current, patch = {}) {
  const params =
    current instanceof URLSearchParams
      ? new URLSearchParams(current)
      : new URLSearchParams(current || "");
  const set = (key, value) => {
    const text = value === null || value === undefined ? "" : String(value).trim();
    if (text) {
      params.set(key, text);
      return;
    }
    params.delete(key);
  };
  if (Object.prototype.hasOwnProperty.call(patch, "tab")) {
    const tab = normalizeTraceTab(patch.tab);
    set("tab", tab === DEFAULT_TRACE_TAB ? "" : tab);
  }
  // The state object names the two locators the way the page reads them; the
  // query string keeps the short spellings every existing link already uses.
  const PARAMETERS = [
    ["focus", "focus"],
    ["anchor", "node"],
    ["finding", "finding"],
    ["highlight", "hl"],
    ["step", "step"],
    ["fromSessionID", "from_session"],
    ["fromView", "view"],
  ];
  for (const [field, parameter] of PARAMETERS) {
    if (!Object.prototype.hasOwnProperty.call(patch, field)) {
      continue;
    }
    set(parameter, patch[field]);
  }
  return params;
}
