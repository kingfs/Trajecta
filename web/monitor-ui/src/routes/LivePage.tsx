import { AlertTriangle, Pause, Play, Trash2 } from "lucide-react";
import { type ReactNode, useMemo, useState } from "react";
import { Link, useNavigate, useSearchParams } from "react-router-dom";
import { type BreakdownItem, BreakdownList } from "@/components/monitor/BreakdownList";
import { AsyncBoundary } from "@/components/patterns/async-boundary";
import { InlineTag, type InlineTagTone } from "@/components/patterns/badges";
import { MultiLineChart } from "@/components/patterns/charts";
import { DataTable, type DataTableColumn } from "@/components/patterns/data-table";
import { EmptyState } from "@/components/patterns/empty-state";
import { PageHeader } from "@/components/patterns/page-header";
import { Panel } from "@/components/patterns/panel";
import { SkeletonCard, SkeletonList, SkeletonStatStrip, SkeletonTable } from "@/components/patterns/skeleton";
import { Stat, StatStrip } from "@/components/patterns/stat-strip";
import { WindowToggle } from "@/components/patterns/window-toggle";
import { Button } from "@/components/ui/button";
import { DataBars } from "@/components/ui/data-bars";
import { SegmentedControl, SegmentedControlItem } from "@/components/ui/segmented-control";
import { Sparkline } from "@/components/ui/sparkline";
import { useJSON } from "@/hooks/useJSON";
import { useRealtimeStatus } from "@/hooks/useRealtimeStatus";
import { useRefresh } from "@/hooks/useRefresh";
import { apiPaths, apiURL } from "@/lib/api";
import {
  type CountItem,
  type EventSummary,
  eventSummarySchema,
  type Overview,
  overviewSchema,
  type TraceList,
  type TraceListItem,
  traceListSchema,
} from "@/lib/api/schemas";
import { useI18n } from "@/lib/i18n";
import {
  buildModelLink,
  buildTraceLink,
  formatCount,
  formatDateTime,
  formatDuration,
  formatEndpointTag,
  formatFailureReason,
  formatHealthLabel,
  formatProviderTag,
  formatRateAvg,
  formatTokenCount,
  normalizeAnalyticsWindow,
  setOrDeleteParam,
} from "@/lib/monitor";
import { RealtimeStatus } from "@/lib/realtime";
import { z } from "../lib/api/zod.ts";
import {
  durationStats,
  type EventTone,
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
 * The page keeps the live-console shape the design system gives every page: the
 * readout strip answers the four headline questions across the top, the stream
 * and the two readings of the last hundred requests sit underneath, and the
 * window's trends and distributions close the page. `暂停` freezes only the
 * stream - the socket keeps filling the query cache and every number beside it
 * keeps moving, which is what makes it possible to actually read a row.
 *
 * The overview's still-useful sections did not disappear with it: its KPI tiles
 * became the strip's four cells, its two rates, its event feed and its six
 * top-breakdown dimensions are all here, the last one as the 窗口分布 panel,
 * because /live is where a window reading belongs now.
 */
const STREAM_SIZE = 100;
const LIVE_SAMPLE_MS = 5_000;
// Channel health (state and in-flight count) lives in the router's published
// snapshots, which is /api/upstreams; /api/channels is the configuration record
// and carries neither.
const CHANNEL_HEALTH_URL = "/api/upstreams";
const LATENCY_EDGES = [200, 500, 1000, 2000, 5000];

/*
 * The two reads without a contract in lib/api/schemas.ts: the router's upstream
 * snapshots and the two parse-lane depths. Both are narrow projections of the
 * Go response, so a field the backend stops sending is an honest parse error
 * next to the panel that wanted it, never a fabricated zero on a live page.
 */
const channelHealthSchema = z.object({
  items: z.array(
    z.object({
      id: z.string(),
      name: z.string().optional(),
      enabled: z.boolean(),
      health_state: z.string(),
      inflight: z.number(),
    }),
  ),
});
type ChannelHealth = z.infer<typeof channelHealthSchema>;
type ChannelItem = ChannelHealth["items"][number];

const queueSchema = z.object({
  queue: z
    .object({
      fresh_queued: z.number().optional(),
      backfill_queued: z.number().optional(),
    })
    .optional(),
});
type QueueView = z.infer<typeof queueSchema>;

const BREAKDOWN_DIMENSIONS: { id: string; labelKey: string; key: keyof Overview["breakdown"]; formatter: (item: CountItem) => string }[] = [
  { id: "models", labelKey: "nav.models", key: "models", formatter: (item) => item.label || "unknown-model" },
  { id: "providers", labelKey: "nav.providers", key: "providers", formatter: (item) => formatProviderTag(item.label) },
  { id: "endpoints", labelKey: "overview.endpoints", key: "endpoints", formatter: (item) => formatEndpointTag(item.label) },
  { id: "upstreams", labelKey: "overview.upstreams", key: "upstreams", formatter: (item) => item.label || "unknown-upstream" },
  {
    id: "routingFailures",
    labelKey: "overview.routingFailures",
    key: "routing_failure_reasons",
    formatter: (item) => formatFailureReason(item.label),
  },
  {
    id: "findingCategories",
    labelKey: "overview.findingCategories",
    key: "finding_categories",
    formatter: (item) => formatFailureReason(item.label),
  },
];

const CHANNEL_TONE: Record<string, InlineTagTone> = {
  healthy: "green",
  degraded: "gold",
  probation: "gold",
  open: "danger",
};

const EVENT_TONE: Record<EventTone, InlineTagTone> = {
  danger: "danger",
  warning: "gold",
  default: "default",
};

const REALTIME_TITLE: Record<string, string> = {
  [RealtimeStatus.CONNECTED]: "realtime.connected",
  [RealtimeStatus.CONNECTING]: "realtime.connecting",
  [RealtimeStatus.RETRYING]: "realtime.retrying",
};

function breakdownLink(dimensionId: string, label: string, windowValue: string) {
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

/** A live status chip with a solid dot: the label still says the state. */
function DotTag({ tone, children, title }: { tone: InlineTagTone; children: ReactNode; title?: string }) {
  return (
    <InlineTag tone={tone} title={title}>
      <span aria-hidden="true" className="size-1.5 rounded-full bg-current" />
      {children}
    </InlineTag>
  );
}

export function LivePage() {
  const { t } = useI18n();
  const navigate = useNavigate();
  const realtime = useRealtimeStatus();
  const refresh = useRefresh();
  const [paused, setPaused] = useState(false);
  const [frozen, setFrozen] = useState<TraceListItem[]>([]);
  const [clearedAt, setClearedAt] = useState("");
  const [breakdownId, setBreakdownId] = useState("models");
  // The window is URL state like every other control on the page: a link to a
  // live view of the last week is the same information as the clicks that got
  // there.
  const [searchParams, setSearchParams] = useSearchParams();
  const windowValue = normalizeAnalyticsWindow(searchParams.get("window") ?? undefined);

  // Every read is independent: the stream must be able to load (or fail) without
  // holding up the KPIs, and the channel health must not wait for the window read.
  const overview = useJSON<Overview>(apiURL(apiPaths.overview, { window: windowValue, sections: "traffic" }), [windowValue], {
    schema: overviewSchema,
  });
  const stream = useJSON<TraceList>(
    apiURL(apiPaths.traces, { page: "1", page_size: String(STREAM_SIZE), window: windowValue }),
    [windowValue],
    { schema: traceListSchema },
  );
  const events = useJSON<EventSummary>(apiURL(apiPaths.eventsSummary, { window: "all" }), [], { schema: eventSummarySchema });
  const channelHealth = useJSON<ChannelHealth>(apiURL(CHANNEL_HEALTH_URL, { window: windowValue }), [windowValue], {
    schema: channelHealthSchema,
    refetchInterval: LIVE_SAMPLE_MS,
  });
  const queue = useJSON<QueueView>(apiPaths.settingsAnalysisQueue, [], { schema: queueSchema, refetchInterval: LIVE_SAMPLE_MS });

  const summary = overview.data?.summary;
  const timeline = overview.data?.timeline ?? [];
  const breakdown = overview.data?.breakdown;
  const liveRows = stream.data?.items ?? [];
  const rows = clearedAt ? rowsSince(paused ? frozen : liveRows, clearedAt) : paused ? frozen : liveRows;

  const setWindow = (nextWindow: string) => {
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

  // 清空 keeps the live feed running and drops what is already read. Recording
  // the instant rather than the ids keeps the filter correct as the list refetches.
  const clearStream = () => {
    const instant = new Date().toISOString();
    setClearedAt(instant);
    if (paused) {
      setFrozen(rowsSince(frozen, instant));
    }
  };

  const channelItems: ChannelItem[] = channelHealth.data?.items ?? [];
  const degraded = channelItems.filter((item) => item.enabled && item.health_state && item.health_state !== "healthy");
  const inflight = sumInflight(channelItems);
  // The queue endpoint's depth lives under `queue` (the live counters), not in
  // the policy fields beside it. A missing counter stays zero rather than being
  // guessed from a different number.
  const queueDepth = Number(queue.data?.queue?.fresh_queued ?? 0);
  const backfillDepth = Number(queue.data?.queue?.backfill_queued ?? 0);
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
      t("live.latencyAtLeast", { value: formatDuration(LATENCY_EDGES[LATENCY_EDGES.length - 1] ?? 0) }),
    ];
    return counts.map((count, index) => ({ id: String(index), label: labels[index] ?? "", value: count }));
  }, [liveRows, t]);

  const rpmSpark = useMemo(() => timeline.map((item) => Number(item.rpm || 0)), [timeline]);
  const tpmSpark = useMemo(() => timeline.map((item) => Number(item.tpm || 0)), [timeline]);

  const activeBreakdown = BREAKDOWN_DIMENSIONS.find((dimension) => dimension.id === breakdownId) ?? BREAKDOWN_DIMENSIONS[0];
  const eventCategories = (events.data?.by_category ?? []).slice(0, 4);

  const columns = useMemo<DataTableColumn<TraceListItem>[]>(
    () => [
      {
        id: "_flag",
        className: "w-6",
        fixed: true,
        header: <span className="sr-only">{t("common.status")}</span>,
        cell: (item) =>
          isFailedRow(item) ? (
            <span className="flex items-center gap-1" aria-hidden="true">
              <span className="h-4 w-0.5 shrink-0 rounded-pill bg-danger-solid" />
              <AlertTriangle size={11} className="shrink-0 text-danger" aria-hidden="true" />
            </span>
          ) : null,
      },
      {
        id: "time",
        header: t("live.time"),
        cell: (item) => <span className="text-xs text-muted-foreground tabular-nums">{formatDateTime(item.recorded_at)}</span>,
      },
      {
        id: "endpoint",
        header: t("live.endpoint"),
        cell: (item) => <InlineTag>{formatEndpointTag(item.endpoint)}</InlineTag>,
      },
      {
        id: "model",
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
        header: t("common.status"),
        cell: (item) => {
          const failed = isFailedRow(item);
          return <InlineTag tone={failed ? "danger" : "green"}>{item.status_code ?? "—"}</InlineTag>;
        },
      },
      {
        id: "duration",
        align: "end",
        header: t("live.duration"),
        cell: (item) => {
          const shape = requestShape(item);
          return (
            <span className="flex items-center justify-end gap-2">
              <span className="tabular-nums">{formatDuration(item.duration_ms ?? 0)}</span>
              {shape.length > 1 ? (
                <span
                  className="inline-flex text-chart-1"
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
        align: "end",
        header: t("common.tokens"),
        cell: (item) => <span className="tabular-nums">{formatTokenCount(item.total_tokens ?? 0)}</span>,
      },
    ],
    [t],
  );

  const connectionTitle = t(REALTIME_TITLE[realtime] ?? "realtime.connecting");
  const liveTone: InlineTagTone =
    realtime === RealtimeStatus.CONNECTED ? "live" : realtime === RealtimeStatus.RETRYING ? "gold" : "default";

  return (
    <div className="flex w-full flex-col gap-4 px-6 pb-12 pt-2 shell shell-list">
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
        <p
          className="m-0 rounded-lg border border-warning-border bg-warning-soft/40 px-3 py-2 text-xs leading-relaxed text-warning-strong"
          role="status"
        >
          {t("live.paused")}
        </p>
      ) : null}

      <AsyncBoundary
        loading={overview.loading}
        error={overview.error}
        data={overview.data}
        errorTitle={t("overview.loadError")}
        skeleton={<SkeletonStatStrip count={4} />}
        onRetry={refresh}
      >
        {() => (
          <StatStrip columns={4} aria-label={t("live.kpis")} className="mb-0">
            <Stat
              label={t("overview.rpm")}
              value={formatCount(summary?.current_rpm ?? 0)}
              detail={t("overview.rateDetail", {
                avg: formatRateAvg(summary?.avg_rpm ?? 0),
                peak: formatCount(summary?.peak_rpm ?? 0),
              })}
              spark={<Sparkline values={rpmSpark} width={160} height={20} tone="data" area className="h-5 w-full" />}
            />
            <Stat
              label={t("overview.tpm")}
              value={formatTokenCount(summary?.current_tpm ?? 0)}
              detail={t("overview.rateDetail", {
                avg: formatRateAvg(summary?.avg_tpm ?? 0),
                peak: formatTokenCount(summary?.peak_tpm ?? 0),
              })}
              title={`${t("overview.tokens")} ${formatTokenCount(summary?.total_tokens ?? 0)}`}
              spark={<Sparkline values={tpmSpark} width={160} height={20} tone="data" area className="h-5 w-full" />}
            />
            <Stat
              label={t("common.successRate")}
              value={`${Number(summary?.success_rate ?? 0).toFixed(1)}%`}
              detail={t("overview.successful", { count: formatCount(summary?.success_request ?? 0) })}
              tone={(summary?.success_rate ?? 0) >= 99 ? "success" : "warning"}
            />
            <Stat
              label={t("overview.failed")}
              value={formatCount(summary?.failed_request ?? 0)}
              detail={`${t("overview.requests")} ${formatCount(summary?.request_count ?? 0)}`}
              tone={(summary?.failed_request ?? 0) > 0 ? "danger" : "default"}
            />
          </StatStrip>
        )}
      </AsyncBoundary>

      {/* `min-w-0` on both children: a grid item defaults to `min-width:auto`,
          so the table inside the stream would otherwise hold the column at its
          content width and push the page past the viewport. */}
      <div className="grid min-h-0 min-w-0 gap-4 xl:grid-cols-[minmax(0,1fr)_380px]">
        <Panel
          flush
          className="min-w-0"
          title={
            <span className="flex items-center gap-2">
              {t("live.stream")}
              <DotTag tone={paused ? "gold" : liveTone} title={connectionTitle}>
                {paused ? t("live.pausedBadge") : t("live.liveBadge")}
              </DotTag>
            </span>
          }
          actions={<span className="text-xs text-faint tabular-nums">{formatCount(rows.length)}</span>}
        >
          <AsyncBoundary
            loading={stream.loading}
            error={stream.error}
            data={stream.data}
            errorTitle={t("live.streamError")}
            skeleton={<SkeletonTable rows={10} columns={6} />}
            onRetry={refresh}
          >
            {() => (
              <div className="min-h-0 overflow-auto p-3">
                <DataTable
                  name="live-stream"
                  label={t("live.stream")}
                  columns={columns}
                  rows={rows}
                  getRowId={(item) => String(item.id)}
                  onRowClick={(item) => {
                    const link = buildTraceLink(item.id, "live");
                    navigate(windowValue === "today" ? link : `${link}&window=${encodeURIComponent(windowValue)}`);
                  }}
                  empty={<EmptyState title={t("live.noTraffic")} detail={t("live.noTrafficDetail")} compact />}
                />
              </div>
            )}
          </AsyncBoundary>
        </Panel>

        <div className="flex min-w-0 flex-col gap-4">
          <Panel
            title={t("live.channels")}
            actions={
              <span className="flex flex-wrap items-center gap-2">
                <InlineTag title={t("live.inflightHint")}>
                  {t("live.inflight")} {formatCount(inflight)}
                </InlineTag>
                {degraded.length > 0 ? (
                  <DotTag tone="gold">
                    {degraded.length} {t("live.degraded")}
                  </DotTag>
                ) : null}
              </span>
            }
            flush
          >
            <AsyncBoundary
              loading={channelHealth.loading}
              error={channelHealth.error}
              data={channelHealth.data}
              errorTitle={t("live.channelsError")}
              skeleton={<SkeletonList rows={4} />}
              onRetry={refresh}
            >
              {() =>
                channelItems.length === 0 ? (
                  <div className="p-4">
                    <EmptyState title={t("live.noChannels")} compact icon={null} />
                  </div>
                ) : (
                  <ul className="m-0 divide-y divide-border-subtle p-0">
                    {channelItems.slice(0, 5).map((item) => (
                      <li key={item.id} className="flex items-center justify-between gap-3 px-4 py-2.5 text-sm">
                        <span className="min-w-0 truncate">{item.name || item.id}</span>
                        <DotTag tone={!item.enabled ? "default" : (CHANNEL_TONE[item.health_state] ?? "default")}>
                          {item.enabled ? formatHealthLabel(item.health_state || "unknown") : t("common.disabled")}
                        </DotTag>
                      </li>
                    ))}
                  </ul>
                )
              }
            </AsyncBoundary>
          </Panel>

          <Panel title={t("live.queue")} flush>
            <AsyncBoundary
              loading={queue.loading}
              error={queue.error}
              data={queue.data}
              errorTitle={t("live.queueError")}
              skeleton={<SkeletonList rows={1} />}
              onRetry={refresh}
            >
              {() => (
                <div className="grid grid-cols-2 divide-x divide-border-subtle text-sm">
                  <div className="flex min-w-0 flex-col gap-0.5 px-4 py-3">
                    <span className="truncate font-sans text-label font-medium tracking-[0.06em] text-faint uppercase">fresh</span>
                    <strong className="font-sans text-xl leading-[1.15] font-semibold tabular-nums text-foreground">
                      {formatCount(queueDepth)}
                    </strong>
                  </div>
                  <div className="flex min-w-0 flex-col gap-0.5 px-4 py-3">
                    <span className="truncate font-sans text-label font-medium tracking-[0.06em] text-faint uppercase">backfill</span>
                    <strong className="font-sans text-xl leading-[1.15] font-semibold tabular-nums text-foreground">
                      {formatCount(backfillDepth)}
                    </strong>
                  </div>
                </div>
              )}
            </AsyncBoundary>
          </Panel>

          <Panel
            title={t("live.events")}
            actions={
              <Link to="/events" className="text-xs text-brand hover:underline">
                {t("overview.systemEvents")} {unreadEvents > 0 ? `· ${formatCount(unreadEvents)}` : ""}
              </Link>
            }
            flush
          >
            <AsyncBoundary
              loading={events.loading}
              error={events.error}
              data={events.data}
              errorTitle={t("live.eventsError")}
              skeleton={<SkeletonList rows={2} />}
              onRetry={refresh}
            >
              {() =>
                eventCategories.length === 0 ? (
                  <div className="p-4">
                    <EmptyState title={t("live.noEvents")} compact icon={null} />
                  </div>
                ) : (
                  <ul className="m-0 divide-y divide-border-subtle p-0">
                    {eventCategories.map((item) => (
                      <li key={item.label} className="flex items-center justify-between gap-3 px-4 py-2.5 text-sm">
                        <span className="min-w-0 truncate">{String(item.label || "").replaceAll("_", " ")}</span>
                        <InlineTag tone={EVENT_TONE[eventCategoryTone(item.label)]}>{formatCount(item.count)}</InlineTag>
                      </li>
                    ))}
                  </ul>
                )
              }
            </AsyncBoundary>
          </Panel>

          <Panel
            title={t("live.latency")}
            actions={
              <span className="flex items-center gap-1.5 text-xs tabular-nums">
                <InlineTag>p50 {formatDuration(latency.p50)}</InlineTag>
                <InlineTag>p95 {formatDuration(latency.p95)}</InlineTag>
              </span>
            }
          >
            {stream.loading && !stream.data ? (
              <SkeletonList rows={3} className="p-0" />
            ) : latency.count === 0 ? (
              <p className="m-0 text-xs text-faint" role="status">
                {t("live.latencyEmpty")}
              </p>
            ) : (
              <DataBars ariaLabel={t("live.latency")} items={latencyBuckets} formatValue={(value) => formatCount(value)} />
            )}
          </Panel>
        </div>
      </div>

      <div className="grid gap-4 lg:grid-cols-2">
        <Panel
          title={t("overview.requestsFailures")}
          actions={
            <span className="text-xs text-faint tabular-nums">
              {t("overview.requests")} {formatCount(summary?.request_count ?? 0)} · {t("overview.failed")}{" "}
              {formatCount(summary?.failed_request ?? 0)}
            </span>
          }
        >
          <AsyncBoundary
            loading={overview.loading}
            error={overview.error}
            data={overview.data}
            errorTitle={t("overview.loadError")}
            skeleton={<SkeletonCard lines={4} className="border-0 bg-transparent p-0 shadow-none" />}
            onRetry={refresh}
          >
            {() => (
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
            )}
          </AsyncBoundary>
        </Panel>
        <Panel
          title={t("overview.ttftLatency")}
          actions={
            <span className="text-xs text-faint tabular-nums">
              {t("common.avgTtft")} {formatDuration(summary?.avg_ttft_ms ?? 0)} · p95 {formatDuration(summary?.p95_ttft_ms ?? 0)}
            </span>
          }
        >
          <AsyncBoundary
            loading={overview.loading}
            error={overview.error}
            data={overview.data}
            errorTitle={t("overview.loadError")}
            skeleton={<SkeletonCard lines={4} className="border-0 bg-transparent p-0 shadow-none" />}
            onRetry={refresh}
          >
            {() => (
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
            )}
          </AsyncBoundary>
        </Panel>
      </div>

      <Panel
        title={t("overview.topBreakdowns")}
        actions={
          <span className="flex flex-wrap items-center gap-2">
            <SegmentedControl value={breakdownId} onValueChange={setBreakdownId} aria-label={t("overview.distribution")}>
              {BREAKDOWN_DIMENSIONS.map((dimension) => (
                <SegmentedControlItem key={dimension.id} value={dimension.id} active={breakdownId === dimension.id}>
                  {t(dimension.labelKey)}
                </SegmentedControlItem>
              ))}
            </SegmentedControl>
          </span>
        }
      >
        <AsyncBoundary
          loading={overview.loading}
          error={overview.error}
          data={overview.data}
          errorTitle={t("overview.loadError")}
          skeleton={<SkeletonList rows={4} className="p-0" />}
          onRetry={refresh}
        >
          {() => (
            <BreakdownList
              title={t(activeBreakdown?.labelKey ?? "overview.distribution")}
              items={breakdown?.[activeBreakdown?.key ?? "models"] ?? []}
              formatter={activeBreakdown?.formatter ?? ((item: BreakdownItem) => item.label)}
              linkFor={(item: BreakdownItem) => breakdownLink(activeBreakdown?.id ?? "models", item.label, windowValue)}
            />
          )}
        </AsyncBoundary>
      </Panel>
    </div>
  );
}
