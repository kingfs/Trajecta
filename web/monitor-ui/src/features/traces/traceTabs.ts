/*
 * The four primary readings of a trace, and the aliases that keep every old
 * bookmarked tab landing on the panel that now carries it.
 *
 * The legacy page had nine tabs. The rewritten shell groups them into four:
 * Conversation (which absorbs tools, resources and audit as folds), Timeline
 * (the session trajectory and statistics live here beside the recorded event
 * stream), Usage (the exchange's counters and the request/routing facts) and Raw
 * (the recorded bytes and the parsed protocol tree).
 *
 * The alias table below is the compatibility contract. The quality, events,
 * session and request-list pages already link to `?tab=audit`, `?tab=protocol`,
 * `?tab=stats`, `?tab=trajectory`, `?tab=request` and `?tab=raw`; all of them
 * must keep opening the reading they named, including the focus sentinels that
 * scroll to the panel they belong to.
 */

export type PrimaryTraceTab = "conversation" | "timeline" | "usage" | "raw";

export type TraceTimelineView = "events" | "trajectory" | "stats";

export type TraceRawView = "body" | "protocol";

export type TraceFoldName = "tools" | "resources" | "audit";

export type PrimaryTraceTabDefinition = {
  id: PrimaryTraceTab;
  labelKey: string;
};

/** The order of the page-level tab strip. */
export const TRACE_PRIMARY_TABS: readonly PrimaryTraceTabDefinition[] = [
  { id: "conversation", labelKey: "traceDetail.tabConversation" },
  { id: "timeline", labelKey: "requests.timeline" },
  { id: "usage", labelKey: "traceDetail.inspectorUsage" },
  { id: "raw", labelKey: "traceDetail.tabRaw" },
];

export type ResolvedTraceTab = {
  /** Which of the four page-level tabs is selected. */
  primary: PrimaryTraceTab;
  /** The raw `?tab=` token after normalization, used for sub-view aliases. */
  requested: string;
  timelineView: TraceTimelineView;
  rawView: TraceRawView;
  /** The conversation fold a legacy alias opens; empty for the default. */
  openFold: TraceFoldName | "";
};

/**
 * Resolve a `?tab=` token (and the focus sentinel, for the two links that used
 * `tab=request&focus=timeline_*`) onto the new shell.
 *
 * Unknown tokens fall back to Conversation rather than rendering a blank page:
 * a stale link should still show the trace.
 */
export function resolveTraceTab(value: string | null | undefined, focus = ""): ResolvedTraceTab {
  const tab = String(value || "").trim();
  const focusTarget = String(focus || "").trim();
  const conversation: ResolvedTraceTab = {
    primary: "conversation",
    requested: "conversation",
    timelineView: "events",
    rawView: "body",
    openFold: "",
  };
  const timeline = (view: TraceTimelineView): ResolvedTraceTab => ({
    primary: "timeline",
    requested: view === "events" ? "timeline" : view,
    timelineView: view,
    rawView: "body",
    openFold: "",
  });
  const raw = (view: TraceRawView): ResolvedTraceTab => ({
    primary: "raw",
    requested: view === "protocol" ? "protocol" : "raw",
    timelineView: "events",
    rawView: view,
    openFold: "",
  });
  const conversationFold = (fold: TraceFoldName): ResolvedTraceTab => ({
    ...conversation,
    requested: fold,
    openFold: fold,
  });

  // `request` was the old request-info tab, but the session and request-list
  // rows used it as a carrier for the recorded event stream when they wanted
  // to scroll to a timeline error. Those links still mean Timeline.
  if (tab === "request" && (focusTarget === "timeline" || focusTarget === "timeline_error")) {
    return timeline("events");
  }

  switch (tab) {
    case "tools":
      return conversationFold("tools");
    case "resources":
      return conversationFold("resources");
    case "audit":
      return conversationFold("audit");
    case "timeline":
      return timeline("events");
    case "trajectory":
      return timeline("trajectory");
    case "stats":
      return timeline("stats");
    case "usage":
    case "request":
    case "performance":
      return {
        primary: "usage",
        requested: "usage",
        timelineView: "events",
        rawView: "body",
        openFold: "",
      };
    case "protocol":
      return raw("protocol");
    case "raw":
      return raw("body");
    case "conversation":
      return conversation;
    default:
      return conversation;
  }
}

/** The URL token a primary tab writes; Conversation is the default and clears it. */
export function primaryTabParam(tab: PrimaryTraceTab): string {
  return tab === "conversation" ? "" : tab;
}

/** The URL token a Timeline sub-view writes. */
export function timelineParam(view: TraceTimelineView): string {
  return view === "events" ? "timeline" : view;
}

/** The URL token a Raw sub-view writes. */
export function rawParam(view: TraceRawView): string {
  return view === "protocol" ? "protocol" : "raw";
}
