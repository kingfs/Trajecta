import { lazy, Suspense } from "react";
import { useNavigate } from "react-router-dom";
import { EmptyState } from "@/components/patterns/empty-state";
import { SkeletonText } from "@/components/patterns/skeleton";
import type { SessionDetail } from "@/lib/api/schemas";
import { useI18n } from "@/lib/i18n";
import { buildFailureContexts, buildTraceLink } from "@/lib/monitor";
import { type FailureContext, SessionFailureContexts } from "../SessionFailureContexts";
import { SessionRequestSequence } from "../SessionRequestSequence";
import { SubTabs } from "../SubTabs";
import { TIMELINE_VIEWS, type TimelineView } from "../sessionViews";

/*
 * The Timeline tab.
 *
 * The landing view is the request sequence (with the requests around each
 * failure under it). Trajectory and Statistics are the same session read as
 * turns and steps: both reuse the shared `SessionStepsPanel`, and Trajectory
 * keeps the collapsed ATIF preview underneath it. Those panels stay lazy
 * chunks and the ATIF preview is only read after it is opened, because the
 * preview re-parses every cassette of the session.
 */
const SessionStepsPanel = lazy(() =>
  import("@/components/monitor/SessionStepsPanel").then((module) => ({ default: module.SessionStepsPanel })),
);
const SessionTrajectory = lazy(() =>
  import("@/components/monitor/SessionTrajectory").then((module) => ({ default: module.SessionTrajectory })),
);

export type TimelineTabProps = {
  detail: SessionDetail;
  sessionID: string;
  view: TimelineView;
  onViewChange: (view: TimelineView) => void;
  /** The ATIF preview read (parked until the collapsed block is opened). */
  trajectory: { data: unknown; loading: boolean; error: string };
  atfOpen: boolean;
  onAtfOpenChange: (open: boolean) => void;
};

export default function TimelineTab({ detail, sessionID, view, onViewChange, trajectory, atfOpen, onAtfOpenChange }: TimelineTabProps) {
  const { t } = useI18n();
  const navigate = useNavigate();
  const timeline = detail.timeline ?? [];
  const failureContexts = buildFailureContexts(timeline) as FailureContext[];
  const subTabs = TIMELINE_VIEWS.map((item) => ({ value: item.value, label: t(item.labelKey) }));

  return (
    <div className="flex flex-col gap-4">
      <SubTabs label={t("sessionDetail.sessionViews")} value={view} tabs={subTabs} onChange={onViewChange} />

      {view === "requests" ? (
        <>
          {timeline.length ? (
            <SessionRequestSequence timeline={timeline} sessionID={sessionID} />
          ) : (
            <EmptyState title={t("sessionDetail.noTimeline")} detail={t("sessionDetail.noTimelineDetail")} />
          )}
          {failureContexts.length ? (
            <SessionFailureContexts contexts={failureContexts} sessionID={sessionID} />
          ) : (
            <EmptyState title={t("sessionDetail.noFailureContext")} detail={t("sessionDetail.noFailureContextDetail")} />
          )}
        </>
      ) : null}

      {view === "trajectory" ? (
        <>
          <Suspense fallback={<SkeletonText lines={3} />}>
            <SessionStepsPanel
              mode="trajectory"
              traceID=""
              activeTraceID=""
              sessionID={sessionID}
              onOpenTrace={(traceID: string) => navigate(buildTraceLink(traceID, "", sessionID, "trajectory"))}
            />
          </Suspense>
          {/* An error is why the preview exists: if the export read failed, the
              block opens itself instead of hiding the reason behind a summary. */}
          <details
            className="session-atf-block overflow-hidden rounded-lg border border-border-subtle bg-card"
            open={atfOpen || Boolean(trajectory.error)}
            onToggle={(event) => onAtfOpenChange(event.currentTarget.open)}
          >
            <summary className="cursor-pointer px-4 py-3 text-sm font-semibold text-foreground hover:bg-accent/40">
              {t("sessionDetail.atfPreview")}
            </summary>
            <div className="border-t border-border-subtle p-4">
              <Suspense fallback={<SkeletonText lines={3} />}>
                <SessionTrajectory trajectory={trajectory.data} loading={trajectory.loading} error={trajectory.error} />
              </Suspense>
            </div>
          </details>
        </>
      ) : null}

      {view === "stats" ? (
        <Suspense fallback={<SkeletonText lines={3} />}>
          <SessionStepsPanel
            mode="stats"
            traceID=""
            activeTraceID=""
            sessionID={sessionID}
            onOpenTrace={(traceID: string) => navigate(buildTraceLink(traceID, "", sessionID, "stats"))}
          />
        </Suspense>
      ) : null}
    </div>
  );
}
