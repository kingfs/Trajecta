import { Link } from "react-router-dom";
import { AsyncBoundary } from "@/components/patterns/async-boundary";
import { StatCard } from "@/components/patterns/display";
import { Button } from "@/components/ui/button";
import { Card } from "@/components/ui/card";
import { useJSON } from "@/hooks/useJSON";
import { apiPaths, apiURL } from "@/lib/api";
import { type EventSummary, eventSummarySchema, type Overview, overviewSchema } from "@/lib/api/schemas";
import { useI18n } from "@/lib/i18n";
import { formatDateTime } from "@/lib/monitor";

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
          <Card as="section">
            <div className="panel-head">
              <div>
                <h2>{t("health.parsed")}</h2>
              </div>
              <div className="panel-head-actions">
                <Button asChild variant="ghost">
                  <Link to="/events">{t("health.openEvents")}</Link>
                </Button>
              </div>
            </div>
            <p className="system-note">{t("health.subtitle")}</p>
            <div className="hero-grid hero-grid-compact overview-health-grid">
              <StatCard
                label={t("health.unreadEvents")}
                value={eventSummary?.unread ?? 0}
                detail={
                  eventSummary?.last_seen_at
                    ? t("health.latest", { time: formatDateTime(eventSummary.last_seen_at) })
                    : t("health.noRuntimeExceptions")
                }
                accent={(eventSummary?.unread ?? 0) ? "accent-red" : "accent-green"}
              />
              <StatCard
                label={t("health.parsed")}
                value={observation?.parsed ?? 0}
                detail={t("health.parsedDetail", { count: observation?.total_observations ?? 0 })}
                accent="accent-green"
              />
              <Link className="stat-card stat-card-link" to="/traces?observation=unparsed">
                <span>{t("health.unparsed")}</span>
                <strong>{observation?.unparsed ?? 0}</strong>
                <small className="stat-detail">{t("health.unparsedDetail")}</small>
              </Link>
              <StatCard
                label={t("health.parseQueue")}
                value={queued}
                detail={t("health.queueDetail", { queued: observation?.queued ?? 0, running: observation?.running ?? 0 })}
                accent={queued ? "accent-gold" : ""}
              />
              <StatCard
                label={t("nav.analysis")}
                value={analysis?.total ?? 0}
                detail={t("health.analysisFailed", { count: analysis?.failed ?? 0 })}
                accent={(analysis?.failed ?? 0) ? "accent-red" : "accent-gold"}
              />
            </div>
            <div className="panel-foot-actions">
              <Button asChild variant="ghost">
                <Link to="/traces?observation=unparsed">{t("health.viewUnparsed")}</Link>
              </Button>
            </div>
          </Card>
        );
      }}
    </AsyncBoundary>
  );
}
