import React, { useMemo, useState } from "react";
import { Link, useNavigate } from "react-router-dom";
import { Pause, Play } from "lucide-react";
import { Badge } from "../components/ui/badge";
import { Button } from "../components/ui/button";
import { DataTable } from "../components/ui/data-table";
import { MetricTile } from "../components/ui/metric-tile";
import { Panel } from "../components/ui/surface";
import { MultiLineChart } from "../components/common/Charts";
import { EmptyState } from "../components/common/EmptyState";
import { PageHeader } from "../components/common/PageHeader";
import { WindowToggle } from "../components/common/Tabs";
import { useJSON } from "../hooks/useJSON";
import { apiPaths, apiURL } from "../lib/api";
import { useI18n } from "../lib/i18n";
import {
  buildTraceLink,
  formatCount,
  formatDateTime,
  formatDuration,
  formatEndpointTag,
  formatProviderTag,
  formatTokenCount,
  normalizeAnalyticsWindow,
  setOrDeleteParam,
} from "../lib/monitor";

/*
 * 实时 — the live wire.
 *
 * The overview answered "how much traffic, and how did it go" over a window.
 * That is a report. The proxy is a live system, and the first question a reader
 * has when they open the console is "what is happening right now": which
 * requests are landing, which are failing, and is anything backed up.
 *
 * The page is one screen with no tabs: the stream on the left, the four numbers
 * and the three queues on the right, the two trends underneath. `暂停` freezes
 * the stream where it is - the socket keeps filling the query cache, but the
 * reader keeps their place - which is the one control a live view cannot ship
 * without.
 */
const PAGE_SIZE = 100;

export function LivePage() {
  const { t } = useI18n();
  const navigate = useNavigate();
  const [paused, setPaused] = useState(false);
  const [frozen, setFrozen] = useState([]);
  const [windowValue, setWindowValue] = useState(() => normalizeAnalyticsWindow(new URLSearchParams(window.location.search).get("window")));

  const overview = useJSON(apiURL(apiPaths.overview, { window: windowValue, sections: "traffic" }), [windowValue]);
  const stream = useJSON(apiURL(apiPaths.traces, { page: "1", page_size: String(PAGE_SIZE), window: windowValue }), [windowValue]);
  const events = useJSON(apiURL(apiPaths.eventsSummary, { window: "all" }), []);
  const channels = useJSON(apiPaths.providers, []);
  const queue = useJSON(apiPaths.settingsAnalysisQueue, []);

  const summary = overview.data?.summary || {};
  const timeline = overview.data?.timeline || [];
  const attention = overview.data?.attention || {};
  const liveRows = stream.data?.items || [];
  const rows = paused ? frozen : liveRows;

  const setWindow = (nextWindow) => {
    const next = new URLSearchParams(window.location.search);
    setOrDeleteParam(next, "window", nextWindow === "today" ? "" : nextWindow);
    window.history.replaceState(null, "", next.toString() ? `?${next}` : window.location.pathname);
    setWindowValue(nextWindow);
  };

  const togglePause = () => {
    if (paused) {
      setPaused(false);
      return;
    }
    setFrozen(liveRows);
    setPaused(true);
  };

  const channelItems = channels.data?.items || [];
  const degraded = channelItems.filter((item) => item.enabled && item.health && item.health !== "healthy");
  const queueDepth = Number(queue.data?.fresh?.depth ?? queue.data?.fresh_depth ?? 0);
  const backfillDepth = Number(queue.data?.backfill?.depth ?? queue.data?.backfill_depth ?? 0);

  const columns = useMemo(
    () => [
      {
        id: "time",
        width: "132px",
        header: t("live.time"),
        cell: (item) => <span className="text-xs text-muted-foreground tabular-nums">{formatDateTime(item.recorded_at)}</span>,
      },
      {
        id: "endpoint",
        width: "150px",
        header: t("live.endpoint"),
        cell: (item) => <Badge tone="default">{formatEndpointTag(item.endpoint)}</Badge>,
      },
      {
        id: "model",
        width: "minmax(0,1.4fr)",
        header: t("requests.model"),
        cell: (item) => (
          <span className="flex min-w-0 items-center gap-2">
            <strong className="truncate font-medium text-foreground">{item.model || "unknown-model"}</strong>
            <span className="truncate text-xs text-faint">{formatProviderTag(item.provider)}</span>
          </span>
        ),
      },
      {
        id: "status",
        width: "92px",
        header: t("common.status"),
        cell: (item) => {
          const failed = item.status_code < 200 || item.status_code >= 300;
          return <Badge tone={failed ? "danger" : "success"}>{item.status_code ?? "—"}</Badge>;
        },
      },
      {
        id: "duration",
        width: "110px",
        align: "right",
        header: t("live.duration"),
        cell: (item) => <span className="tabular-nums">{formatDuration(item.duration_ms ?? 0)}</span>,
      },
      {
        id: "tokens",
        width: "110px",
        align: "right",
        header: t("common.tokens"),
        cell: (item) => <span className="tabular-nums">{formatTokenCount(item.total_tokens ?? 0)}</span>,
      },
    ],
    [t],
  );

  return (
    <div className="shell shell-list">
      <PageHeader
        title={t("live.title")}
        actions={
          <>
            <WindowToggle value={windowValue} onChange={setWindow} label={t("overview.window")} />
            <Button variant={paused ? "primary" : "default"} size="sm" onClick={togglePause}>
              {paused ? <Play size={13} aria-hidden="true" /> : <Pause size={13} aria-hidden="true" />}
              {paused ? t("live.resume") : t("live.pause")}
            </Button>
          </>
        }
      />

      {paused ? (
        <p className="system-note" role="status">
          {t("live.paused")}
        </p>
      ) : null}

      <div className="grid min-h-0 gap-4 xl:grid-cols-[minmax(0,1fr)_360px]">
        <Panel
          flush
          className="h-[520px]"
          header={
            <span className="flex items-center gap-2">
              {t("live.stream")}
              <Badge tone={paused ? "warning" : "success"} dot>
                {paused ? t("live.pausedBadge") : t("live.liveBadge")}
              </Badge>
            </span>
          }
          actions={<span className="text-xs text-faint tabular-nums">{formatCount(rows.length)}</span>}
        >
          <DataTable
            ariaLabel={t("live.stream")}
            columns={columns}
            rows={rows}
            rowHeight={40}
            getRowId={(item) => String(item.id || item.trace_id)}
            onRowClick={(item) => navigate(buildTraceLink(item.trace_id || item.id, "live"))}
            empty={<EmptyState title={t("live.noTraffic")} detail={t("live.noTrafficDetail")} compact />}
          />
        </Panel>

        <div className="flex min-w-0 flex-col gap-4">
          <div className="grid grid-cols-2 gap-3">
            <MetricTile
              label={t("overview.rpm")}
              value={formatCount(summary.current_rpm ?? 0)}
              detail={t("overview.rateDetail", { avg: formatCount(summary.avg_rpm ?? 0), peak: formatCount(summary.peak_rpm ?? 0) })}
              spark={timeline.map((item) => Number(item.rpm || 0))}
              tone="accent"
            />
            <MetricTile
              label={t("overview.tpm")}
              value={formatTokenCount(summary.current_tpm ?? 0)}
              detail={t("overview.rateDetail", { avg: formatTokenCount(summary.avg_tpm ?? 0), peak: formatTokenCount(summary.peak_tpm ?? 0) })}
              spark={timeline.map((item) => Number(item.tpm || 0))}
              tone="accent"
            />
            <MetricTile
              label={t("common.successRate")}
              value={`${Number(summary.success_rate ?? 0).toFixed(1)}%`}
              detail={t("overview.successful", { count: formatCount(summary.success_request ?? 0) })}
              tone={(summary.success_rate ?? 0) >= 99 ? "success" : "warning"}
            />
            <MetricTile
              label={t("overview.failed")}
              value={formatCount(summary.failed_request ?? 0)}
              detail={t("overview.recentFailures", { count: attention.recent_failures?.length ?? 0 })}
              tone={(summary.failed_request ?? 0) > 0 ? "danger" : "default"}
            />
          </div>

          <Panel header={t("live.channels")} flush>
            <ul className="divide-y divide-border-subtle">
              {channelItems.length === 0 ? (
                <li className="px-4 py-3 text-sm text-faint">{t("live.noChannels")}</li>
              ) : (
                channelItems.slice(0, 5).map((item) => {
                  const tone = !item.enabled ? "default" : item.health === "healthy" ? "success" : "warning";
                  return (
                    <li key={item.id} className="flex items-center justify-between gap-3 px-4 py-2 text-sm">
                      <span className="min-w-0 truncate">{item.name || item.id}</span>
                      <Badge tone={tone} dot>
                        {item.enabled ? item.health || "unknown" : "disabled"}
                      </Badge>
                    </li>
                  );
                })
              )}
            </ul>
            {degraded.length > 0 ? (
              <div className="border-t border-border-subtle px-4 py-2 text-xs text-warning">
                {t("live.degraded", { count: degraded.length })}
              </div>
            ) : null}
          </Panel>

          <Panel header={t("live.queue")} flush>
            <div className="grid grid-cols-2 divide-x divide-border-subtle text-sm">
              <div className="px-4 py-3">
                <div className="text-label text-faint uppercase">fresh</div>
                <strong className="text-lg tabular-nums">{formatCount(queueDepth)}</strong>
              </div>
              <div className="px-4 py-3">
                <div className="text-label text-faint uppercase">backfill</div>
                <strong className="text-lg tabular-nums">{formatCount(backfillDepth)}</strong>
              </div>
            </div>
          </Panel>

          <Panel
            header={t("live.events")}
            actions={
              <Link to="/events" className="text-xs text-brand hover:underline">
                {t("overview.systemEvents")}
              </Link>
            }
            flush
          >
            <ul className="divide-y divide-border-subtle">
              {(events.data?.by_category || []).length === 0 ? (
                <li className="px-4 py-3 text-sm text-faint">{t("live.noEvents")}</li>
              ) : (
                (events.data?.by_category || []).slice(0, 4).map((item) => (
                  <li key={item.label} className="flex items-center justify-between gap-3 px-4 py-2 text-sm">
                    <span className="min-w-0 truncate">{item.label}</span>
                    <span className="tabular-nums text-muted-foreground">{formatCount(item.count)}</span>
                  </li>
                ))
              )}
            </ul>
          </Panel>
        </div>
      </div>

      <div className="grid gap-4 lg:grid-cols-2">
        <Panel header={t("overview.requestsFailures")}>
          <MultiLineChart
            items={timeline.map((item) => ({
              time: item.time,
              series: {
                requests: { value: item.request_count },
                failures: { value: item.failed_request },
              },
            }))}
            series={[
              { key: "requests", name: t("overview.requests") },
              { key: "failures", name: t("overview.failed") },
            ]}
            metric="value"
            height={200}
          />
        </Panel>
        <Panel header={t("overview.ttftLatency")}>
          <MultiLineChart
            items={timeline.map((item) => ({
              time: item.time,
              series: {
                ttft: { value: Number(item.avg_ttft_ms || 0) / 1000 },
                latency: { value: Number(item.avg_duration_ms || 0) / 1000 },
              },
            }))}
            series={[
              { key: "ttft", name: `${t("common.avgTtft")} s` },
              { key: "latency", name: `${t("overview.latency")} s` },
            ]}
            metric="value"
            height={200}
          />
        </Panel>
      </div>
    </div>
  );
}
