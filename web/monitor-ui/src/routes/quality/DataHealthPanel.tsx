import { Link } from "react-router-dom";
import { AsyncBoundary } from "@/components/patterns/async-boundary";
import { Stat, StatStrip } from "@/components/patterns/stat-strip";
import { Button } from "@/components/ui/button";
import { Card } from "@/components/ui/card";
import { useJSON } from "@/hooks/useJSON";
import { apiPaths, apiURL } from "@/lib/api";
import { type EventSummary, eventSummarySchema, type Overview, overviewSchema } from "@/lib/api/schemas";
import { useI18n } from "@/lib/i18n";
import { formatDateTime } from "@/lib/monitor";

const PANEL = "rounded-xl border border-border-subtle bg-card p-0 shadow-[0_1px_2px_rgba(0,0,0,0.04)]";
const PANEL_HEAD = "mb-0 flex flex-wrap items-start justify-between gap-3 border-b border-border-subtle px-5 py-4";
const PANEL_BODY = "flex flex-col gap-4 p-5";
const SECTION_TITLE = "text-base font-semibold text-foreground";
const TAG_ROW = "flex flex-wrap items-center gap-1.5";
const MUTED = "text-xs leading-relaxed text-muted-foreground";
const STAT_CELL =
  "stat-card relative flex min-w-0 flex-col gap-0.5 border-0 border-r border-border-subtle bg-transparent px-4 py-3 shadow-none last:border-r-0 max-[900px]:border-b max-[900px]:border-border-subtle max-[900px]:even:border-r-0 max-[900px]:nth-last-[-n+2]:border-b-0 max-[720px]:px-3 max-[720px]:py-2.5 [[data-slot=card]_&]:py-2.5 [[data-slot=card]_&]:first:pl-0 [[data-slot=card]_&]:last:pr-0";
const STAT_LABEL = "font-sans text-label font-medium tracking-[0.06em] uppercase text-faint";
const STAT_VALUE = "font-sans text-xl leading-[1.15] font-semibold tracking-[-0.02em] break-words tabular-nums text-foreground";
const STAT_DETAIL = "stat-detail font-sans text-xs leading-[1.4] text-faint";

/**
 * Derived-data health: how much of the indexed traffic has been parsed into
 * observations, whether the parse and analysis queues are keeping up, and how
 * many runtime events nobody has looked at. This panel used to sit on the
 * overview page next to the traffic tiles, where a pipeline backlog read like a
 * property of the last hour of traffic.
 *
 * It is pipeline state, not a window of traffic: the counts cover every indexed
 * trace, so the page has no range control and this read asks for the health
 * section only. The event-summary URL is the rail's own, so the two share one
 * request.
 */
export function DataHealthPanel() {
  const { t } = useI18n();
  const { loading, data, error } = useJSON<Overview>(apiURL(apiPaths.overview, { window: "all", sections: "health" }), [], {
    schema: overviewSchema,
  });
  const { data: eventSummary } = useJSON<EventSummary>(apiURL(apiPaths.eventsSummary, { window: "all" }), [], {
    schema: eventSummarySchema,
  });

  return (
    <AsyncBoundary loading={loading} error={error} data={data} errorTitle={t("overview.loadError")}>
      {(overview) => {
        const observation = overview.observation;
        const analysis = overview.analysis;
        const queued = (observation?.queued ?? 0) + (observation?.running ?? 0);

        return (
          <Card as="section" className={PANEL}>
            <div className={`${PANEL_HEAD} panel-head`}>
              <div className="min-w-0">
                <h2 className={SECTION_TITLE}>{t("health.parsed")}</h2>
              </div>
              <div className={`${TAG_ROW} panel-head-actions`}>
                <Button asChild variant="ghost">
                  <Link to="/events">{t("health.openEvents")}</Link>
                </Button>
              </div>
            </div>
            <div className={PANEL_BODY}>
              <p className={`${MUTED} system-note`}>{t("health.subtitle")}</p>
              <StatStrip className="hero-grid-compact overview-health-grid mb-0">
                <Stat
                  label={t("health.unreadEvents")}
                  value={eventSummary?.unread ?? 0}
                  detail={
                    eventSummary?.last_seen_at
                      ? t("health.latest", { time: formatDateTime(eventSummary.last_seen_at) })
                      : t("health.noRuntimeExceptions")
                  }
                  tone={(eventSummary?.unread ?? 0) ? "danger" : "success"}
                />
                <Stat
                  label={t("health.parsed")}
                  value={observation?.parsed ?? 0}
                  detail={t("health.parsedDetail", { count: observation?.total_observations ?? 0 })}
                  tone="success"
                />
                <Link
                  className={`${STAT_CELL} stat-card-link transition-colors hover:border-brand-border`}
                  to="/traces?observation=unparsed"
                >
                  <span className={STAT_LABEL}>{t("health.unparsed")}</span>
                  <strong className={STAT_VALUE}>{observation?.unparsed ?? 0}</strong>
                  <small className={STAT_DETAIL}>{t("health.unparsedDetail")}</small>
                </Link>
                <Stat
                  label={t("health.parseQueue")}
                  value={queued}
                  detail={t("health.queueDetail", { queued: observation?.queued ?? 0, running: observation?.running ?? 0 })}
                  tone={queued ? "warning" : "default"}
                />
                <Stat
                  label={t("nav.analysis")}
                  value={analysis?.total ?? 0}
                  detail={t("health.analysisFailed", { count: analysis?.failed ?? 0 })}
                  tone={(analysis?.failed ?? 0) ? "danger" : "warning"}
                />
              </StatStrip>
              <div className={`${TAG_ROW} panel-foot-actions justify-end`}>
                <Button asChild variant="ghost">
                  <Link to="/traces?observation=unparsed">{t("health.viewUnparsed")}</Link>
                </Button>
              </div>
            </div>
          </Card>
        );
      }}
    </AsyncBoundary>
  );
}
