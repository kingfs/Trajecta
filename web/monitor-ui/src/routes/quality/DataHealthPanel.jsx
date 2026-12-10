import React from "react";
import { Card } from "../../components/ui/card";
import { Button } from "../../components/ui/button";
import { Link } from "react-router-dom";
import { StatCard } from "../../components/common/Display";
import { EmptyState } from "../../components/common/EmptyState";
import { useJSON } from "../../hooks/useJSON";
import { apiPaths, apiURL } from "../../lib/api";
import { useI18n } from "../../lib/i18n";
import { formatDateTime } from "../../lib/monitor";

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
  const { loading, data, error } = useJSON(apiURL(apiPaths.overview, { window: "all", sections: "health" }));
  const { data: eventSummary } = useJSON(apiURL(apiPaths.eventsSummary, { window: "all" }));

  const observation = data?.observation || {};
  const analysis = data?.analysis || {};
  const queued = (observation.queued ?? 0) + (observation.running ?? 0);

  return (
    <>
      {error ? <EmptyState title={t("overview.loadError")} detail={error} tone="danger" /> : null}
      {loading && !data ? <EmptyState title={t("overview.loading")} detail={t("overview.loadingDetail")} /> : null}

      <Card as="section" className="p-0">
        <div className="panel-head mb-0 flex h-12 items-center border-b border-border-subtle px-4">
          <div>
            <h2>{t("health.parsed")}</h2>
          </div>
          <div className="panel-head-actions">
            <Button asChild variant="ghost" className="h-8 font-mono text-xs" to="/events">
              <Link to="/events">
                {t("health.openEvents")}
              </Link>
            </Button>
          </div>
        </div>
        <p className="system-note px-4 pt-3">{t("health.subtitle")}</p>
        <div className="hero-grid hero-grid-compact overview-health-grid px-4 tabular-nums">
          <StatCard
            label={t("health.unreadEvents")}
            value={eventSummary?.unread ?? 0}
            detail={eventSummary?.last_seen_at ? t("health.latest", { time: formatDateTime(eventSummary.last_seen_at) }) : t("health.noRuntimeExceptions")}
            accent={(eventSummary?.unread ?? 0) ? "accent-red" : "accent-green"}
          />
          <StatCard label={t("health.parsed")} value={observation.parsed ?? 0} detail={t("health.parsedDetail", { count: observation.total_observations ?? 0 })} accent="accent-green" />
          <Link className="stat-card stat-card-link" to="/traces?observation=unparsed">
            <span>{t("health.unparsed")}</span>
            <strong>{observation.unparsed ?? 0}</strong>
            <small className="stat-detail">{t("health.unparsedDetail")}</small>
          </Link>
          <StatCard label={t("health.parseQueue")} value={queued} detail={t("health.queueDetail", { queued: observation.queued ?? 0, running: observation.running ?? 0 })} accent={queued ? "accent-gold" : ""} />
          <StatCard label={t("nav.analysis")} value={analysis.total ?? 0} detail={t("health.analysisFailed", { count: analysis.failed ?? 0 })} accent={(analysis.failed ?? 0) ? "accent-red" : "accent-gold"} />
        </div>
        <div className="panel-foot-actions px-4 pb-4">
          <Button asChild variant="ghost" className="h-8 font-mono text-xs" to="/traces?observation=unparsed">
            <Link to="/traces?observation=unparsed">
              {t("health.viewUnparsed")}
            </Link>
          </Button>
        </div>
      </Card>
    </>
  );
}
