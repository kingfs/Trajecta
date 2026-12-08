import React from "react";
import { Button } from "../../components/ui/button";
import { EmptyState } from "../../components/common/EmptyState";
import { MetricTile } from "../../components/ui/metric-tile";
import { SheetSection, SheetSectionTitle } from "../../components/ui/sheet";
import { useI18n } from "../../lib/i18n";
import { formatDateTime } from "../../lib/monitor";
import { SystemFact, formatBytes, formatCount, formatMs, formatPercentPoints, formatUptime } from "./format";

/**
 * 进程 detail: what this server process is doing.
 *
 * Process facts come from the host snapshot (the kernel's view of this PID);
 * the Go runtime and the connection pool come from the process itself and never
 * fail. They are in one sheet because they answer one question - is the process
 * healthy - while still failing independently: a platform that cannot report
 * /proc leaves the runtime half readable, which is exactly why the host half
 * degrades to a note instead of taking the sheet down.
 */
export function ServerPanel({ host, runtime }) {
  const { t } = useI18n();
  const live = host?.data;
  const facts = runtime?.data;
  const pool = facts?.db_pool;

  return (
    <>
      <SheetSection>
        <SheetSectionTitle>{t("system.process")}</SheetSectionTitle>
        {host?.error ? (
          <EmptyState
            tone="danger"
            title={t("system.runtimeUnavailable")}
            detail={host.error}
            compact
            action={
              host.retry ? (
                <Button variant="ghost" size="sm" onClick={host.retry}>
                  {t("system.retry")}
                </Button>
              ) : null
            }
          />
        ) : !live ? (
          <p className="text-xs text-muted-foreground">{t("system.loading")}</p>
        ) : live.unsupported ? (
          <EmptyState title={t("system.hostUnsupported")} detail={live.reason || ""} compact />
        ) : (
          <dl className="grid gap-x-6 sm:grid-cols-2">
            <SystemFact label={t("system.procPid")} value={formatCount(live.process?.pid)} mono />
            <SystemFact label={t("system.procRss")} value={formatBytes(live.process?.rss_bytes)} />
            <SystemFact label={t("system.procCpu")} value={formatPercentPoints(live.process?.cpu_percent)} />
            <SystemFact label={t("system.procStarted")} value={live.process?.started_at ? formatDateTime(live.process.started_at) : "—"} />
          </dl>
        )}
      </SheetSection>

      {facts ? (
        <>
          <SheetSection>
            <SheetSectionTitle>{t("system.goProcess")}</SheetSectionTitle>
            <div className="grid grid-cols-2 gap-3 xl:grid-cols-4">
              <MetricTile label={t("system.goroutines")} value={formatCount(facts.goroutines)} />
              <MetricTile
                label={t("system.uptime")}
                value={formatUptime(facts.uptime_seconds)}
                detail={`${formatCount(Math.round(facts.uptime_seconds || 0))}s`}
              />
              <MetricTile label={t("system.heapInUse")} value={formatBytes(facts.heap?.in_use_bytes)} detail={formatBytes(facts.heap?.total_sys_bytes)} />
              <MetricTile
                label={t("system.gcCycles")}
                value={formatCount(facts.gc?.cycles)}
                tone={Number(facts.gc?.pause_total_ms || 0) > 1000 ? "warning" : "default"}
              />
            </div>
            <dl className="mt-3 grid gap-x-6 sm:grid-cols-2">
              <SystemFact label={t("system.goVersion")} value={facts.go_version} mono />
              <SystemFact label={t("system.platform")} value={`${facts.goos}/${facts.goarch}`} mono />
              <SystemFact label={t("system.numCPU")} value={facts.num_cpu} />
              <SystemFact label={t("system.gomaxprocs")} value={facts.gomaxprocs} />
              <SystemFact label={t("system.heapAlloc")} value={formatBytes(facts.heap?.alloc_bytes)} />
              <SystemFact label={t("system.heapObjects")} value={formatCount(facts.heap?.objects)} />
              <SystemFact label={t("system.totalSys")} value={formatBytes(facts.heap?.total_sys_bytes)} />
              <SystemFact label={t("system.stackBytes")} value={formatBytes(facts.heap?.stack_bytes)} />
            </dl>
          </SheetSection>

          <SheetSection>
            <SheetSectionTitle>{t("system.gcPauses")}</SheetSectionTitle>
            <dl className="grid gap-x-6 sm:grid-cols-2">
              <SystemFact label={t("system.gcPauseTotal")} value={formatMs(facts.gc?.pause_total_ms)} />
              <SystemFact label={t("system.gcLast")} value={facts.gc?.last_gc ? formatDateTime(facts.gc.last_gc) : t("system.noGCYet")} />
              <SystemFact
                label={t("system.gcRecent")}
                value={
                  facts.gc?.recent_pause_count
                    ? [facts.gc?.recent_pause_min_ms, facts.gc?.recent_pause_p50_ms, facts.gc?.recent_pause_p75_ms, facts.gc?.recent_pause_max_ms]
                        .map((value) => formatMs(value))
                        .join(" / ")
                    : t("system.none")
                }
              />
            </dl>
          </SheetSection>

          <SheetSection>
            <SheetSectionTitle>{t("system.pool")}</SheetSectionTitle>
            <dl className="grid gap-x-6 sm:grid-cols-2">
              <SystemFact label={t("system.poolDriver")} value={pool?.driver || "—"} mono />
              <SystemFact label={t("system.poolMaxOpen")} value={formatCount(pool?.max_open)} />
              <SystemFact label={t("system.poolOpen")} value={formatCount(pool?.open)} />
              <SystemFact
                label={t("system.poolInUse")}
                value={formatCount(pool?.in_use)}
                tone={Number(pool?.in_use || 0) >= Number(pool?.max_open || 0) && Number(pool?.max_open || 0) > 0 ? "warning" : "default"}
              />
              <SystemFact label={t("system.poolIdle")} value={formatCount(pool?.idle)} />
              <SystemFact label={t("system.poolWaits")} value={formatCount(pool?.wait_count)} tone={Number(pool?.wait_count || 0) > 0 ? "warning" : "default"} />
              <SystemFact label={t("system.poolWaitTime")} value={formatMs(pool?.wait_duration_ms)} />
              <SystemFact label={t("system.poolMaxIdleClosed")} value={formatCount(pool?.max_idle_closed)} />
              <SystemFact label={t("system.poolMaxLifetimeClosed")} value={formatCount(pool?.max_lifetime_closed)} />
            </dl>
          </SheetSection>
        </>
      ) : (
        <SheetSection>
          <EmptyState tone="danger" title={t("system.runtimeUnavailable")} detail={runtime?.error || ""} compact />
        </SheetSection>
      )}
    </>
  );
}
