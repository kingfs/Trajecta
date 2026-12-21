/*
 * The session detail page's view vocabulary.
 *
 * The page shell is the three-tab layout the redesigned console uses for a
 * session: Timeline, Usage and Traces. The seven readings the page had before
 * that rewrite are not gone - each one is a sub-view of the tab it belongs to,
 * so a bookmarked `?tab=stats` or a reader looking for the audit entry points
 * still lands on the same data.
 *
 * The primary tabs are Radix tabs (`?tab=`). The sub-views are plain toggle
 * buttons (`?view=`) rendered by `SubTabs`; the page normalizes both from the
 * URL and keeps the old `?tab=` names working through the alias table below.
 */

export type SessionTabValue = "timeline" | "usage" | "traces";
export type TimelineView = "requests" | "trajectory" | "stats";
export type UsageView = "summary" | "performance" | "analysis";
export type TracesView = "exchanges" | "audit";
export type SessionTraceFilter = "all" | "failed";

export type TabViewDefinition<TView extends string> = {
  value: TView;
  labelKey: string;
};

export const PRIMARY_TABS: readonly { value: SessionTabValue; labelKey: string }[] = [
  { value: "timeline", labelKey: "requests.timeline" },
  { value: "usage", labelKey: "traceDetail.inspectorUsage" },
  { value: "traces", labelKey: "nav.traces" },
];

export const TIMELINE_VIEWS: readonly TabViewDefinition<TimelineView>[] = [
  { value: "requests", labelKey: "common.requests" },
  { value: "trajectory", labelKey: "traceDetail.tabTrajectory" },
  { value: "stats", labelKey: "traceDetail.tabStats" },
];

export const USAGE_VIEWS: readonly TabViewDefinition<UsageView>[] = [
  { value: "summary", labelKey: "nav.overview" },
  { value: "performance", labelKey: "sessionDetail.tabPerformance" },
  { value: "analysis", labelKey: "nav.analysis" },
];

export const TRACES_VIEWS: readonly TabViewDefinition<TracesView>[] = [
  { value: "exchanges", labelKey: "sessionDetail.httpExchanges" },
  { value: "audit", labelKey: "nav.audit" },
];

export const DEFAULT_VIEWS: Record<SessionTabValue, string> = {
  timeline: "requests",
  usage: "summary",
  traces: "exchanges",
};

const ALLOWED_VIEWS: Record<SessionTabValue, readonly string[]> = {
  timeline: TIMELINE_VIEWS.map((view) => view.value),
  usage: USAGE_VIEWS.map((view) => view.value),
  traces: TRACES_VIEWS.map((view) => view.value),
};

/*
 * Old links keep working.
 *
 * The legacy page had seven tabs as component state; a bookmarked or shared
 * `?tab=stats`, `?tab=trajectory`, `?tab=performance`, `?tab=analysis` or
 * `?tab=audit` maps onto the primary tab and sub-view that now carry it.
 */
const LEGACY_TAB_LOCATIONS: Record<string, { tab: SessionTabValue; view: string }> = {
  timeline: { tab: "timeline", view: "requests" },
  trajectory: { tab: "timeline", view: "trajectory" },
  stats: { tab: "timeline", view: "stats" },
  traces: { tab: "traces", view: "exchanges" },
  audit: { tab: "traces", view: "audit" },
  performance: { tab: "usage", view: "performance" },
  analysis: { tab: "usage", view: "analysis" },
  usage: { tab: "usage", view: "summary" },
};

export type SessionLocation = { tab: SessionTabValue; view: string };

/** Read the active primary tab and sub-view from the query string. */
export function resolveSessionLocation(searchParams: URLSearchParams): SessionLocation {
  const rawTab = searchParams.get("tab") || "";
  const mapped = LEGACY_TAB_LOCATIONS[rawTab];
  const tab: SessionTabValue = mapped?.tab ?? "timeline";
  const requested = searchParams.get("view") || mapped?.view || DEFAULT_VIEWS[tab];
  const view = ALLOWED_VIEWS[tab].includes(requested) ? requested : DEFAULT_VIEWS[tab];
  return { tab, view };
}
