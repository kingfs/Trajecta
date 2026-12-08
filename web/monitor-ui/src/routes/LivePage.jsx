import React, { useMemo, useState } from "react";
import { Link, useNavigate, useSearchParams } from "react-router-dom";
import { AlertTriangle, Pause, Play, Trash2 } from "lucide-react";
import { Badge } from "../components/ui/badge";
import { Button } from "../components/ui/button";
import { DataBars } from "../components/ui/data-bars";
import { DataTable } from "../components/ui/data-table";
import { MetricTile } from "../components/ui/metric-tile";
import { SegmentedControl, SegmentedControlItem } from "../components/ui/segmented-control";
import { Sparkline } from "../components/ui/sparkline";
import { Panel } from "../components/ui/surface";
import { ErrorRegion, LoadingRegion } from "../components/ui/states";
import { BreakdownList } from "../components/monitor/BreakdownList";
import { MultiLineChart } from "../components/common/Charts";
import { EmptyState } from "../components/common/EmptyState";
import { PageHeader } from "../components/common/PageHeader";
import { WindowToggle } from "../components/common/Tabs";
import { useJSON } from "../hooks/useJSON";
import { useRealtimeStatus } from "../hooks/useRealtimeStatus";
import { useRefresh } from "../hooks/useRefresh";
import { RealtimeStatus } from "../lib/realtime";
import { apiPaths, apiURL } from "../lib/api";
import { useI18n } from "../lib/i18n";
import {
  buildModelLink,
  buildTraceLink,
  formatCount,
  formatDateTime,
  formatDuration,
  formatEndpointTag,
  formatHealthLabel,
  formatProviderTag,
  formatTokenCount,
  normalizeAnalyticsWindow,
  setOrDeleteParam,
} from "../lib/monitor";
import {
  durationStats,
  eventCategoryTone,
  histogram,
  isFailedRow,
  requestShape,
  rowsSince,
  sumInflight,
} from "./live-metrics";

/*
 * 实时 — the live wire.
 *
 * The overview answered "how much traffic, and how did it go" over a window.
 * That is a report. The proxy is a live system, and the first question a reader
 * has when they open the console is "what is happening right now": which requests
 * are landing, which are failing, and is anything backed up.
 *
 * The page is one screen: the stream on the left, the numbers, the queue and the
 * two readings of the last hundred requests on the right, the window's trends and
 * distributions underneath. `暂停` freezes only the stream - the socket keeps
 * filling the query cache and every number beside it keeps moving, which is what
 * makes it possible to actually read a row.
 *
 * The overview's still-useful sections did not disappear with it: its KPI tiles,
 * its two rates, its event feed and its six top-breakdown dimensions are all here,
 * the last one as the 窗口分布 panel, because /live is where a window reading
 * belongs now.
 */
const STREAM_SIZE = 100;
// Channel health (state and in-flight count) lives in the router's published
// snapshots, which is /api/upstreams; /api/channels is the configuration record
// and carries neither. The path is spelled here because lib/api.js is frozen for
// this wave; the entry belongs there when that file next opens.
const CHANNEL_HEALTH_URL = "/api/upstreams";
const LATENCY_EDGES = [200, 500, 1000, 2000, 5000];

const BREAKDOWN_DIMENSIONS = [
  { id: "models", labelKey: "nav.models", key: "models", formatter: (item) => item.label || "unknown-model" },
  { id: "providers", labelKey: "nav.providers", key: "providers", formatter: (item) => formatProviderTag(item.label) },
  { id: "endpoints", labelKey: "overview.endpoints", key: "endpoints", formatter: (item) => formatEndpointTag(item.label) },
  { id: "upstreams", labelKey: "overview.upstreams", key: "upstreams", formatter: (item) => item.label || "unknown-upstream" },
  { id: "routingFailures", labelKey: "overview.routingFailures", key: "routing_failure_reasons", formatter: (item) => String(item.label || "").replaceAll("_", " ") },
  { id: "findingCategories", labelKey: "overview.findingCategories", key: "finding_categories", formatter: (item) => String(item.label || "").replaceAll("_", " ") },
];

const CHANNEL_TONE = {
  healthy: "success",
  degraded: "warning",
  probation: "warning",
  open: "danger",
};

const REALTIME_TITLE = {
  [RealtimeStatus.CONNECTED]: "realtime.connected",
  [RealtimeStatus.CONNECTING]: "realtime.connecting",
  [RealtimeStatus.RETRYING]: "realtime.retrying",
};

function breakdownLink(dimensionId, label, windowValue) {
  const value = String(label || "").trim();
  if (!value) {
    return "";
  }
  const windowParam = windowValue && windowValue !== "today" ? `&window=${encodeURIComponent(windowValue)}` : "";
  switch (dimensionId) {
    case "models":
      return buildModelLink(value, windowValue, "usage");
    case "providers":
      return `/traces?provider=${encodeURIComponent(value)}${windowParam}`;
    case "endpoints":
      return `/traces?endpoint=${encodeURIComponent(value)}${windowParam}`;
    case "upstreams":
      return `/traces?upstream=${encodeURIComponent(value)}${windowParam}`;
    case "routingFailures":
      return `/events?category=routing_failure${windowParam}`;
    case "findingCategories":
      return `/audit?category=${encodeURIComponent(value)}`;
    default:
      return "";
  }
}

export function LivePage() {
  const { t } = useI18n();
  const navigate = useNavigate();
  const realtime = useRealtimeStatus();
  const refresh = useRefresh();
  const [paused, setPaused] = useState(false);
  const [frozen, setFrozen] = useState([]);
  const [clearedAt, setClearedAt] = useState("");
  const [breakdownId, setBreakdownId] = useState("models");
  // The window is URL state like every other control on the page: a link to a
  // live view of the last week is the same information as the clicks that got
  // there.
  const [searchParams, setSearchParams] = useSearchParams();
  const windowValue = normalizeAnalyticsWindow(searchParams.get("window"));

  // Every read is independent: the stream must be able to load (or fail) without
  // holding up the KPIs, and the channel health must not wait for the window read.
  const overview = useJSON(apiURL(apiPaths.overview, { window: windowValue, sections: "traffic" }), [windowValue]);
  const stream = useJSON(
    apiURL(apiPaths.traces, { page: "1", page_size: String(STREAM_SIZE), window: windowValue }),
    [windowValue],
  );
  const events = useJSON(apiURL(apiPaths.eventsSummary, { window: "all" }), []);
  const channelHealth = useJSON(apiURL(CHANNEL_HEALTH_URL, { window: windowValue }), [windowValue]);
  const queue = useJSON(apiPaths.settingsAnalysisQueue, []);

  const summary = overview.data?.summary || {};
  const timeline = overview.data?.timeline || [];
  const breakdown = overview.data?.breakdown || {};
  const liveRows = stream.data?.items || [];
  const rows = clearedAt ? rowsSince(paused ? frozen : liveRows, clearedAt) : paused ? frozen : liveRows;

  const setWindow = (nextWindow) => {
    const next = new URLSearchParams(searchParams);
    // The default window is written as an absent parameter, so a plain link to
    // the page does not carry `window=today`.
    setOrDeleteParam(next, "window", nextWindow === "today" ? "" : nextWindow);
    setSearchParams(next);
  };

  const togglePause = () => {
    if (paused) {
      setPaused(false);
      return;
    }
    setFrozen(rows);
    setPaused(true);
  };

  // 清空 keeps the live feed running and drops what is already read. Recording the
  // instant rather than the ids keeps the filter correct as the list refetches.
  const clearStream = () => {
    const instant = new Date().toISOString();
    setClearedAt(instant);
    if (paused) {
      setFrozen(rowsSince(frozen, instant));
    }
  };

  const channelItems = channelHealth.data?.items || [];
  const degraded = channelItems.filter((item) => item.enabled && item.health_state && item.health_state !== "healthy");
  const inflight = sumInflight(channelItems);
  const queueDepth = Number(queue.data?.fresh?.depth ?? queue.data?.fresh_depth ?? 0);
  const backfillDepth = Number(queue.data?.backfill?.depth ?? queue.data?.backfill_depth ?? 0);
  const unreadEvents = Number(events.data?.unread ?? 0);

  // The latency reading is over the hundred rows the stream is already showing,
  // not over the window: a live page reports fresh shape, and the window's own
  // p95 is printed beside the tile that owns the window.
  const latency = useMemo(() => durationStats(liveRows), [liveRows]);
  const latencyBuckets = useMemo(() => {
    const counts = histogram(
      liveRows.map((item) => item.duration_ms),
      LATENCY_EDGES,
    );
    const labels = [
      ...LATENCY_EDGES.map((edge) => t("live.latencyUnder", { value: formatDuration(edge) })),
      t("live.latencyAtLeast", { value: formatDuration(LATENCY_EDGES[LATENCY_EDGES.length - 1]) }),
    ];
    return counts.map((count, index) => ({ id: String(index), label: labels[index], value: count }));
  }, [liveRows, t]);

  const activeBreakdown = BREAKDOWN_DIMENSIONS.find((dimension) => dimension.id === breakdownId) || BREAKDOWN_DIMENSIONS[0];
  const eventCategories = (events.data?.by_category || []).slice(0, 4);

  const columns = useMemo(
    () => [
      {
        id: "_flag",
        width: "24px",
        header: <span className="sr-only">{t("common.status")}</span>,
        cell: (item) =>
          isFailedRow(item) ? (
            <span className="flex items-center gap-1" aria-hidden="true">
              <span className="h-4 w-0.5 shrink-0 rounded-pill bg-danger-solid" />
              <AlertTriangle size={11} className="shrink-0 text-danger" />
            </span>
          ) : null,
      },
      {
        id: "time",
        width: "112px",
        header: t("live.time"),
        cell: (item) => <span className="text-xs text-muted-foreground tabular-nums">{formatDateTime(item.recorded_at)}</span>,
      },
      {
        id: "endpoint",
        width: "96px",
        header: t("live.endpoint"),
        cell: (item) => <Badge>{formatEndpointTag(item.endpoint)}</Badge>,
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
        width: "80px",
        header: t("common.status"),
        cell: (item) => {
          const failed = isFailedRow(item);
          return <Badge tone={failed ? "danger" : "success"}>{item.status_code ?? "—"}</Badge>;
        },
      },
      {
        id: "duration",
        width: "132px",
        align: "right",
        header: t("live.duration"),
        cell: (item) => {
          const shape = requestShape(item);
          return (
            <span className="flex items-center justify-end gap-2">
              <span className="tabular-nums">{formatDuration(item.duration_ms ?? 0)}</span>
              {shape.length > 1 ? (
                <span
                  className="inline-flex text-data-1"
                  title={`${t("metric.ttft")} ${formatDuration(item.ttft_ms ?? 0)} · ${t("live.duration")} ${formatDuration(item.duration_ms ?? 0)}`}
                >
                  <Sparkline values={shape} width={36} height={14} tone="data" area />
                </span>
              ) : null}
            </span>
          );
        },
      },
      {
        id: "tokens",
        width: "88px",
        align: "right",
        header: t("common.tokens"),
        cell: (item) => <span className="tabular-nums">{formatTokenCount(item.total_tokens ?? 0)}</span>,
      },
    ],
    [t],
  );

  const connectionTitle = t(REALTIME_TITLE[realtime] || "realtime.connecting");
  const liveTone = realtime === RealtimeStatus.CONNECTED ? "success" : realtime === RealtimeStatus.RETRYING ? "warning" : "default";

  return (
    <div className="w-full px-[var(--page-pad-x)] pb-10">
      <PageHeader
        title={t("live.title")}
        actions={
          <>
            <WindowToggle value={windowValue} onChange={setWindow} label={t("live.window")} />
            <Button variant="ghost" size="sm" onClick={clearStream}>
              <Trash2 size={13} aria-hidden="true" />
              {t("live.clear")}
            </Button>
            <Button variant={paused ? "primary" : "default"} size="sm" onClick={togglePause}>
              {paused ? <Play size={13} aria-hidden="true" /> : <Pause size={13} aria-hidden="true" />}
              {paused ? t("live.resume") : t("live.pause")}
            </Button>
          </>
        }
      />

      {paused ? (
        <p className="text-xs text-warning" role="status">
          {t("live.paused")}
        </p>
      ) : null}

      {/* `min-w-0` on both children: a grid item defaults to `min-width:auto`,
          so the table inside the stream would otherwise hold the column at its
          content width and push the page 20px past the viewport at 720px. */}
      <div className="grid min-h-0 min-w-0 gap-4 xl:grid-cols-[minmax(0,1fr)_380px]">
        <Panel
          flush
          className="h-[620px] min-w-0"
          header={
            <span className="flex items-center gap-2">
              {t("live.stream")}
              <Badge tone={paused ? "warning" : liveTone} dot title={connectionTitle}>
                {paused ? t("live.pausedBadge") : t("live.liveBadge")}
              </Badge>
            </span>
          }
          actions={<span className="text-xs text-faint tabular-nums">{formatCount(rows.length)}</span>}
        >
          {stream.error ? (
            <div className="p-4">
              <ErrorRegion title={t("live.streamError")} detail={stream.error} onRetry={refresh} retryLabel={t("common.refresh")} compact />
            </div>
          ) : stream.loading && !stream.data ? (
            <LoadingRegion label={t("live.streamLoading")} rows={10} columns={6} />
          ) : (
            <div className="min-h-0 flex-1 p-3">
              <DataTable
                className="h-[548px]"
                ariaLabel={t("live.stream")}
                columns={columns}
                rows={rows}
                density="compact"
                getRowId={(item) => String(item.id || item.trace_id)}
                onRowClick={(item) => navigate(buildTraceLink(item.trace_id || item.id, "live"))}
                empty={<EmptyState title={t("live.noTraffic")} detail={t("live.noTrafficDetail")} compact />}
              />
            </div>
          )}
        </Panel>

        <div className="flex min-w-0 flex-col gap-4">
          {overview.error ? (
            <ErrorRegion title={t("overview.loadError")} detail={overview.error} onRetry={refresh} retryLabel={t("common.refresh")} compact />
          ) : overview.loading && !overview.data ? (
            <LoadingRegion label={t("overview.loading")} rows={2} columns={2} />
          ) : (
          <section className="grid grid-cols-2 gap-3" aria-label={t("live.kpis")}>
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
              title={`${t("overview.tokens")} ${formatTokenCount(summary.total_tokens ?? 0)}`}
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
              detail={`${t("overview.requests")} ${formatCount(summary.request_count ?? 0)}`}
              tone={(summary.failed_request ?? 0) > 0 ? "danger" : "default"}
            />
          </section>
          )}

          <Panel
            header={t("live.channels")}
            actions={
              <span className="flex items-center gap-2">
                <Badge title={t("live.inflightHint")}>{t("live.inflight")} {formatCount(inflight)}</Badge>
                {degraded.length > 0 ? (
                  <Badge tone="warning" dot>
                    {degraded.length} {t("live.degraded")}
                  </Badge>
                ) : null}
              </span>
            }
            flush
          >
            {channelHealth.error ? (
              <div className="p-3">
                <ErrorRegion title={t("live.channelsError")} detail={channelHealth.error} onRetry={refresh} retryLabel={t("common.refresh")} compact />
              </div>
            ) : channelHealth.loading && !channelHealth.data ? (
              <LoadingRegion label={t("live.channels")} rows={3} columns={2} />
            ) : (
            <ul className="divide-y divide-border-subtle">
              {channelItems.length === 0 ? (
                <li className="px-4 py-3 text-sm text-faint">{t("live.noChannels")}</li>
              ) : (
                channelItems.slice(0, 5).map((item) => (
                  <li key={item.id} className="flex items-center justify-between gap-3 px-4 py-2 text-sm">
                    <span className="min-w-0 truncate">{item.name || item.id}</span>
                    <Badge tone={!item.enabled ? "default" : CHANNEL_TONE[item.health_state] || "default"} dot>
                      {item.enabled ? formatHealthLabel(item.health_state || "unknown") : t("common.disabled")}
                    </Badge>
                  </li>
                ))
              )}
            </ul>
            )}
          </Panel>

          <Panel header={t("live.queue")} flush>
            {queue.error ? (
              <div className="p-3">
                <ErrorRegion title={t("live.queueError")} detail={queue.error} onRetry={refresh} retryLabel={t("common.refresh")} compact />
              </div>
            ) : queue.loading && !queue.data ? (
              <LoadingRegion label={t("live.queue")} rows={1} columns={2} />
            ) : (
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
            )}
          </Panel>

          <Panel
            header={t("live.events")}
            actions={
              <Link to="/events" className="text-xs text-brand hover:underline">
                {t("overview.systemEvents")} {unreadEvents > 0 ? `· ${formatCount(unreadEvents)}` : ""}
              </Link>
            }
            flush
          >
            {events.error ? (
              <div className="p-3">
                <ErrorRegion title={t("live.eventsError")} detail={events.error} onRetry={refresh} retryLabel={t("common.refresh")} compact />
              </div>
            ) : events.loading && !events.data ? (
              <LoadingRegion label={t("live.events")} rows={2} columns={2} />
            ) : (
            <ul className="divide-y divide-border-subtle">
              {eventCategories.length === 0 ? (
                <li className="px-4 py-3 text-sm text-faint">{t("live.noEvents")}</li>
              ) : (
                eventCategories.map((item) => (
                  <li key={item.label} className="flex items-center justify-between gap-3 px-4 py-2 text-sm">
                    <span className="min-w-0 truncate">{String(item.label || "").replaceAll("_", " ")}</span>
                    <Badge tone={eventCategoryTone(item.label)}>{formatCount(item.count)}</Badge>
                  </li>
                ))
              )}
            </ul>
            )}
          </Panel>

          <Panel
            header={t("live.latency")}
            actions={
              <span className="flex items-center gap-1.5 text-xs tabular-nums">
                <Badge>p50 {formatDuration(latency.p50)}</Badge>
                <Badge>p95 {formatDuration(latency.p95)}</Badge>
              </span>
            }
          >
            {stream.loading && !stream.data ? (
              <LoadingRegion label={t("live.latency")} rows={3} columns={3} />
            ) : latency.count === 0 ? (
              <p className="text-xs text-faint">{t("live.latencyEmpty")}</p>
            ) : (
              <DataBars
                ariaLabel={t("live.latency")}
                items={latencyBuckets}
                formatValue={(value) => formatCount(value)}
              />
            )}
          </Panel>
        </div>
      </div>

      <div className="grid gap-4 lg:grid-cols-2">
        <Panel
          header={t("overview.requestsFailures")}
          actions={
            <span className="text-xs text-faint tabular-nums">
              {t("overview.requests")} {formatCount(summary.request_count ?? 0)} · {t("overview.failed")} {formatCount(summary.failed_request ?? 0)}
            </span>
          }
        >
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
        <Panel
          header={t("overview.ttftLatency")}
          actions={
            <span className="text-xs text-faint tabular-nums">
              {t("common.avgTtft")} {formatDuration(summary.avg_ttft_ms ?? 0)} · p95 {formatDuration(summary.p95_ttft_ms ?? 0)}
            </span>
          }
        >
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

      <Panel
        header={t("overview.topBreakdowns")}
        actions={
          <SegmentedControl value={activeBreakdown.id} onValueChange={setBreakdownId} aria-label={t("overview.distribution")}>
            {BREAKDOWN_DIMENSIONS.map((dimension) => (
              <SegmentedControlItem key={dimension.id} value={dimension.id} active={activeBreakdown.id === dimension.id}>
                {t(dimension.labelKey)}
              </SegmentedControlItem>
            ))}
          </SegmentedControl>
        }
      >
        {overview.error ? (
          <ErrorRegion title={t("overview.loadError")} detail={overview.error} compact />
        ) : overview.loading && !overview.data ? (
          <LoadingRegion label={t("overview.loading")} rows={4} columns={3} />
        ) : (
          <BreakdownList
            title={t(activeBreakdown.labelKey)}
            items={breakdown[activeBreakdown.key] || []}
            formatter={activeBreakdown.formatter}
            linkFor={(item) => breakdownLink(activeBreakdown.id, item.label, windowValue)}
          />
        )}
      </Panel>
    </div>
  );
}
