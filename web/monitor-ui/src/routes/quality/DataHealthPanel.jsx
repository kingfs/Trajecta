import React from "react";
import { Link } from "react-router-dom";
import { RotateCw } from "lucide-react";
import { Button } from "../../components/ui/button";
import { MetricTile } from "../../components/ui/metric-tile";
import { Skeleton } from "../../components/ui/skeleton";
import { ErrorRegion } from "../../components/ui/states";
import { useJSON } from "../../hooks/useJSON";
import { useRefresh } from "../../hooks/useRefresh";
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
  const refresh = useRefresh();
  const { loading, data, error } = useJSON(apiURL(apiPaths.overview, { window: "all", sections: "health" }));
  const { data: eventSummary } = useJSON(apiURL(apiPaths.eventsSummary, { window: "all" }));

  const observation = data?.observation || {};
  const analysis = data?.analysis || {};
  const queued = (observation.queued ?? 0) + (observation.running ?? 0);
  const unread = eventSummary?.unread ?? 0;

  return (
    <div className="flex flex-col gap-4">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div className="min-w-0">
          <h2 className="text-label font-semibold tracking-[0.08em] text-faint uppercase">{t("health.heading")}</h2>
          <p className="mt-1 text-sm text-muted-foreground">{t("health.subtitle")}</p>
        </div>
        <div className="flex items-center gap-2">
          {loading && data ? <RotateCw size={13} aria-hidden="true" className="animate-spin text-faint" /> : null}
          <Button asChild variant="ghost" size="sm">
            <Link to="/events">{t("health.openEvents")}</Link>
          </Button>
          <Button asChild variant="subtle" size="sm">
            <Link to="/traces?observation=unparsed">{t("health.viewUnparsed")}</Link>
          </Button>
        </div>
      </div>

      {error ? (
        <ErrorRegion
          title={t("health.loadError")}
          detail={error}
          onRetry={() => refresh()}
          retryLabel={t("quality.retry")}
        />
      ) : null}
      {loading && !data ? (
        <div className="grid gap-3 sm:grid-cols-2 xl:grid-cols-5" role="status" aria-busy="true" aria-label={t("health.loading")}>
          {Array.from({ length: 5 }, (_, index) => (
            <Skeleton key={index} className="h-[86px]" />
          ))}
        </div>
      ) : null}

      {data ? (
        <div className="grid gap-3 sm:grid-cols-2 xl:grid-cols-5">
          <MetricTile
            label={t("health.unreadEvents")}
            value={unread}
            tone={unread ? "danger" : "success"}
            detail={
              eventSummary?.last_seen_at
                ? t("health.latest", { time: formatDateTime(eventSummary.last_seen_at) })
                : t("health.noRuntimeExceptions")
            }
          />
          <MetricTile
            label={t("health.parsed")}
            value={observation.parsed ?? 0}
            tone="success"
            detail={t("health.parsedDetail", { count: observation.total_observations ?? 0 })}
          />
          <MetricTile
            label={t("health.unparsed")}
            value={observation.unparsed ?? 0}
            tone={observation.unparsed ? "warning" : "default"}
            detail={t("health.unparsedDetail")}
          />
          <MetricTile
            label={t("health.parseQueue")}
            value={queued}
            tone={queued ? "warning" : "default"}
            detail={t("health.queueDetail", { queued: observation.queued ?? 0, running: observation.running ?? 0 })}
          />
          <MetricTile
            label={t("nav.analysis")}
            value={analysis.total ?? 0}
            tone={analysis.failed ? "danger" : "default"}
            detail={t("health.analysisFailed", { count: analysis.failed ?? 0 })}
          />
        </div>
      ) : null}
    </div>
  );
}
