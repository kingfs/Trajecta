import { lazy, Suspense, useState } from "react";
import { useParams, useSearchParams } from "react-router-dom";
import { ErrorState } from "@/components/patterns/error-state";
import { PageHeader } from "@/components/patterns/page-header";
import { SkeletonText } from "@/components/patterns/skeleton";
import { TabStrip, Tabs, TabsContent } from "@/components/patterns/tabbed-page";
import { useJSON } from "@/hooks/useJSON";
import { apiPaths } from "@/lib/api";
import { type SessionDetail, sessionDetailSchema } from "@/lib/api/schemas";
import { useI18n } from "@/lib/i18n";
import { SessionActions } from "./SessionActions";
import { SessionHeader } from "./SessionHeader";
import {
  DEFAULT_VIEWS,
  PRIMARY_TABS,
  resolveSessionLocation,
  type SessionTabValue,
  type SessionTraceFilter,
  type TimelineView,
  type TracesView,
  type UsageView,
} from "./sessionViews";

// The three primary tabs are separate chunks, so a reader who came for the
// export buttons does not download the timeline. The step ledger and the ATIF
// preview stay behind their own lazy imports inside the Timeline tab.
const TimelineTab = lazy(() => import("./tabs/Timeline"));
const UsageTab = lazy(() => import("./tabs/Usage"));
const TracesTab = lazy(() => import("./tabs/Traces"));

/*
 * The session detail page, rewritten around the redesigned console's three-tab
 * shell.
 *
 * PageHeader carries the session ID as the H1 with the export/overflow actions
 * beside it; SessionHeader is the one-line health summary under the title. The
 * seven views the old page stacked as cards are all still here: Timeline holds
 * the request sequence (with the failure contexts), Trajectory and Statistics;
 * Usage holds the summary strips, Performance and Analysis; Traces holds the
 * HTTP exchanges and Audit. The URL is the source of truth for both levels
 * (`?tab=` and `?view=`), and the legacy tab names are resolved by
 * `sessionViews.ts`, so a shared or bookmarked address still lands on the same
 * data.
 */
export function SessionDetailPage() {
  const { sessionID = "" } = useParams();
  const { t } = useI18n();
  const [searchParams, setSearchParams] = useSearchParams();
  const [atfOpen, setAtfOpen] = useState(false);
  const [traceFilter, setTraceFilter] = useState<SessionTraceFilter>("all");
  const { tab, view } = resolveSessionLocation(searchParams);
  const detail = useJSON<SessionDetail>(apiPaths.session(sessionID), [sessionID], { schema: sessionDetailSchema });
  // The ATIF preview is the export artifact, not the page: it re-parses every
  // cassette of the session, so it is read only after the collapsed block is
  // opened.
  const trajectory = useJSON(atfOpen ? apiPaths.sessionTrajectory(sessionID) : null, [sessionID, atfOpen]);
  const summary = detail.data?.summary;
  const sessionId = summary?.session_id || sessionID;

  // One URL writer keeps `?tab=` and `?view=` in step. Switching the primary tab
  // moves to that tab's default sub-view; re-selecting the primary tab that is
  // already active keeps the current sub-view (and rewrites a legacy
  // `?tab=stats` address to the canonical pair) instead of throwing the reader
  // back to its landing view.
  const goTo = (nextTab: SessionTabValue, nextView?: string) => {
    // Functional update: two selections dispatched in the same task (rapid
    // clicks or programmatic .click() calls) must build on each other's URL
    // rather than both reading the render's stale `searchParams`. The old
    // closure caused a same-task Usage -> Traces pair to end on Usage, because
    // the second writer compared against the pre-first-click address and
    // early-returned.
    setSearchParams(
      (current) => {
        const located = resolveSessionLocation(current);
        const next = new URLSearchParams(current);
        if (nextTab === "timeline") {
          next.delete("tab");
        } else {
          next.set("tab", nextTab);
        }
        const targetView = nextView ?? (nextTab === located.tab ? located.view : DEFAULT_VIEWS[nextTab]);
        if (targetView === DEFAULT_VIEWS[nextTab]) {
          next.delete("view");
        } else {
          next.set("view", targetView);
        }
        return next.toString() === current.toString() ? current : next;
      },
      { replace: true },
    );
  };

  return (
    <div className="shell shell-detail flex w-full flex-col gap-4 px-6 pt-2 pb-12">
      <PageHeader
        title={summary?.session_id || sessionID || t("sessionDetail.sessionFallback")}
        actions={
          <SessionActions
            sessionID={sessionID}
            backLink="/traces?tab=sessions"
            disabled={!detail.data}
            onAnalysisRefresh={() => goTo("usage", "analysis")}
          />
        }
      />
      <SessionHeader summary={summary} project={detail.data?.project} backLink="/traces?tab=sessions" />
      {detail.error ? <ErrorState title={t("sessionDetail.loadError")} message={detail.error} /> : null}
      {detail.loading && !detail.data ? (
        <div className="rounded-lg border border-border-subtle bg-card p-4">
          <SkeletonText lines={3} />
        </div>
      ) : null}
      {detail.data ? (
        <Tabs value={tab} onValueChange={(next) => goTo(next as SessionTabValue)}>
          {/*
            The strip pins itself under the page's sticky header, the same row
            the trace detail page uses. On narrow screens the three tabs share
            one row instead of scrolling sideways.
          */}
          <div
            className="sticky top-[var(--sticky-offset,0px)] z-[15] -mx-6 border-b border-border-subtle bg-background px-6 pt-1 pb-2 supports-[backdrop-filter]:bg-background/80 supports-[backdrop-filter]:backdrop-blur-[14px] trace-tabs [&_[role=tablist]]:mb-0 max-md:[&_[role=tablist]]:grid max-md:[&_[role=tablist]]:grid-cols-3 max-md:[&_[role=tablist]]:overflow-visible [&_[role=tab]]:min-h-11"
            data-sticky-chrome
          >
            <TabStrip
              tabs={PRIMARY_TABS.map((item) => ({ id: item.value, label: t(item.labelKey) }))}
              activeId={tab}
              onSelect={(id) => goTo(id as SessionTabValue)}
              label={t("common.pageSections")}
            />
          </div>
          <TabsContent value={tab} className="pt-4">
            <Suspense fallback={<SkeletonText lines={3} />}>
              {tab === "timeline" ? (
                <TimelineTab
                  detail={detail.data}
                  sessionID={sessionId}
                  view={view as TimelineView}
                  onViewChange={(next) => goTo("timeline", next)}
                  trajectory={trajectory}
                  atfOpen={atfOpen}
                  onAtfOpenChange={setAtfOpen}
                />
              ) : null}
              {tab === "usage" ? (
                <UsageTab detail={detail.data} view={view as UsageView} onViewChange={(next) => goTo("usage", next)} />
              ) : null}
              {tab === "traces" ? (
                <TracesTab
                  detail={detail.data}
                  sessionID={sessionId}
                  view={view as TracesView}
                  filter={traceFilter}
                  onFilterChange={setTraceFilter}
                  onViewChange={(next) => goTo("traces", next)}
                />
              ) : null}
            </Suspense>
          </TabsContent>
        </Tabs>
      ) : null}
    </div>
  );
}
