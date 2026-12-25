import { AlertTriangle, Pause, Play, Trash2 } from "lucide-react";
import { type ReactNode, useEffect, useMemo, useRef, useState } from "react";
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
  healthLabelKey,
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
 * day's trends and distributions close the page. The page is always today's
 * wire: historical windows belong to the report pages (/overview, /traces, the
 * channel/model/upstream detail pages). `暂停` freezes the whole page - its
 * reads unsubscribe from the realtime topics, the 5-second sampler stops, and
 * the snapshot taken at the click stays on screen until 继续 loads the latest.
 *
 * The overview's still-useful sections did not disappear with it: its KPI tiles
 * became the strip's four cells, its two rates, its event feed and its six
 * top-breakdown dimensions are all here, the last one as the 窗口分布 panel.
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

type LiveReadSnapshot = {
  overview: Overview | null;
  stream: TraceList | null;
  events: EventSummary | null;
  channelHealth: ChannelHealth | null;
  queue: QueueView | null;
};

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

/** Translate a routing health state; unknown states keep the readable fallback. */
function channelHealthLabel(value: string | undefined, t: (key: string) => string): string {
  const key = healthLabelKey(value);
  return key ? t(key) : formatHealthLabel(value || "unknown");
}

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

function breakdownLink(dimensionId: string, label: string) {
  const value = String(label || "").trim();
  if (!value) {
    return "";
  }
  switch (dimensionId) {
    case "models":
      return buildModelLink(value, "today", "usage");
    case "providers":
      return `/traces?provider=${encodeURIComponent(value)}`;
    case "endpoints":
      return `/traces?endpoint=${encodeURIComponent(value)}`;
    case "upstreams":
      return `/traces?upstream=${encodeURIComponent(value)}`;
    case "routingFailures":
      return `/events?category=routing_failure`;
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
  const [snapshot, setSnapshot] = useState<LiveReadSnapshot | null>(null);
  const [clearedAt, setClearedAt] = useState("");
  const [breakdownId, setBreakdownId] = useState("models");
  const [searchParams, setSearchParams] = useSearchParams();
  const wasPaused = useRef(false);

  // The live page is the current day's wire. The other time windows remain on
  // /overview, /traces and the other report pages, so a legacy `window=` on
  // this route is stripped instead of silently driving a historical read.
  useEffect(() => {
    if (searchParams.has("window")) {
      const next = new URLSearchParams(searchParams);
      next.delete("window");
      setSearchParams(next, { replace: true });
    }
  }, [searchParams, setSearchParams]);

  // Every read is independent: the stream must be able to load (or fail) without
  // holding up the KPIs, and the channel health must not wait for the overview.
  // Pausing disables the reads and unregisters them from the realtime topics,
  // so neither socket pushes nor the 5-second sampler change the frozen page.
  const overview = useJSON<Overview>(apiURL(apiPaths.overview, { window: "today", sections: "traffic" }), [], {
    schema: overviewSchema,
    enabled: !paused,
    realtime: !paused,
  });
  // The traffic list's "today" starts at local midnight (its three report tabs
  // ask for that); the live wire is explicitly the trailing 24 hours.
  const stream = useJSON<TraceList>(apiURL(apiPaths.traces, { page: "1", page_size: String(STREAM_SIZE), window: "24h" }), [], {
    schema: traceListSchema,
    enabled: !paused,
    realtime: !paused,
  });
  // The event mix is the installation-wide inbox summary shared with the
  // sidebar and /overview (not a traffic time window); it stays `all`.
  const events = useJSON<EventSummary>(apiURL(apiPaths.eventsSummary, { window: "all" }), [], {
    schema: eventSummarySchema,
    enabled: !paused,
    realtime: !paused,
  });
  const channelHealth = useJSON<ChannelHealth>(apiURL(CHANNEL_HEALTH_URL, { window: "today" }), [], {
    schema: channelHealthSchema,
    refetchInterval: paused ? false : LIVE_SAMPLE_MS,
    enabled: !paused,
    realtime: !paused,
  });
  const queue = useJSON<QueueView>(apiPaths.settingsAnalysisQueue, [], {
    schema: queueSchema,
    refetchInterval: paused ? false : LIVE_SAMPLE_MS,
    enabled: !paused,
    realtime: !paused,
  });

  // While paused the page shows the snapshot taken at the pause click; the
  // underlying reads are disabled and unregistered above.
  const overviewView = paused && snapshot ? { loading: false, error: "", data: snapshot.overview } : overview;
  const streamView = paused && snapshot ? { loading: false, error: "", data: snapshot.stream } : stream;
  const eventsView = paused && snapshot ? { loading: false, error: "", data: snapshot.events } : events;
  const channelHealthView = paused && snapshot ? { loading: false, error: "", data: snapshot.channelHealth } : channelHealth;
  const queueView = paused && snapshot ? { loading: false, error: "", data: snapshot.queue } : queue;

  const summary = overviewView.data?.summary;
  const timeline = overviewView.data?.timeline ?? [];
  const breakdown = overviewView.data?.breakdown;
  const liveRows = streamView.data?.items ?? [];
  const rows = clearedAt ? rowsSince(paused ? frozen : liveRows, clearedAt) : paused ? frozen : liveRows;

  const togglePause = () => {
    if (paused) {
      setSnapshot(null);
      setPaused(false);
      return;
    }
    setSnapshot({
      overview: overview.data,
      stream: stream.data,
      events: events.data,
      channelHealth: channelHealth.data,
      queue: queue.data,
    });
    setFrozen(rows);
    setPaused(true);
  };

  // Resuming re-enables the reads and loads the latest data after the pause.
  useEffect(() => {
    if (paused) {
      wasPaused.current = true;
      return;
    }
    if (wasPaused.current) {
      wasPaused.current = false;
      refresh();
    }
  }, [paused, refresh]);

  // 清空列表 hides the rows already on screen and keeps receiving: only
  // requests recorded after the click appear. It does not delete any trace or
  // pause the feed, and counters are unaffected. Recording the instant rather
  // than the ids keeps the filter correct as the list refetches.
  const clearStream = () => {
    const instant = new Date().toISOString();
    setClearedAt(instant);
    if (paused) {
      setFrozen(rowsSince(frozen, instant));
    }
  };

  const channelItems: ChannelItem[] = channelHealthView.data?.items ?? [];
  const degraded = channelItems.filter((item) => item.enabled && item.health_state && item.health_state !== "healthy");
  const inflight = sumInflight(channelItems);
  // The queue endpoint's depth lives under `queue` (the live counters), not in
  // the policy fields beside it. A missing counter stays zero rather than being
  // guessed from a different number.
  const queueDepth = Number(queueView.data?.queue?.fresh_queued ?? 0);
  const backfillDepth = Number(queueView.data?.queue?.backfill_queued ?? 0);
  const unreadEvents = Number(eventsView.data?.unread ?? 0);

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
  const eventCategories = (eventsView.data?.by_category ?? []).slice(0, 4);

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
            <Button variant="ghost" size="sm" onClick={clearStream} title={t("live.clearHint")}>
              <Trash2 size={13} aria-hidden="true" />
              {t("live.clear")}
            </Button>
            <Button
              variant={paused ? "primary" : "default"}
              size="sm"
              onClick={togglePause}
              title={paused ? t("live.resumeHint") : t("live.pauseHint")}
            >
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
        loading={overviewView.loading}
        error={overviewView.error}
        data={overviewView.data}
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
      <div className="grid min-h-0 min-w-0 items-start gap-4 xl:grid-cols-[minmax(0,1fr)_380px]">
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
            loading={streamView.loading}
            error={streamView.error}
            data={streamView.data}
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
                    navigate(link);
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
              loading={channelHealthView.loading}
              error={channelHealthView.error}
              data={channelHealthView.data}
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
                          {item.enabled ? channelHealthLabel(item.health_state, t) : t("common.disabled")}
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
              loading={queueView.loading}
              error={queueView.error}
              data={queueView.data}
              errorTitle={t("live.queueError")}
              skeleton={<SkeletonList rows={1} />}
              onRetry={refresh}
            >
              {() => (
                <div className="grid grid-cols-2 divide-x divide-border-subtle text-sm">
                  <div className="flex min-w-0 flex-col gap-0.5 px-4 py-3">
                    <span className="truncate font-sans text-label font-medium tracking-[0.06em] text-faint uppercase">
                      {t("system.queueFreshQueued")}
                    </span>
                    <strong className="font-sans text-xl leading-[1.15] font-semibold tabular-nums text-foreground">
                      {formatCount(queueDepth)}
                    </strong>
                  </div>
                  <div className="flex min-w-0 flex-col gap-0.5 px-4 py-3">
                    <span className="truncate font-sans text-label font-medium tracking-[0.06em] text-faint uppercase">
                      {t("system.queueBackfillQueued")}
                    </span>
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
              loading={eventsView.loading}
              error={eventsView.error}
              data={eventsView.data}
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
            {streamView.loading && !streamView.data ? (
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
            loading={overviewView.loading}
            error={overviewView.error}
            data={overviewView.data}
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
            loading={overviewView.loading}
            error={overviewView.error}
            data={overviewView.data}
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
          loading={overviewView.loading}
          error={overviewView.error}
          data={overviewView.data}
          errorTitle={t("overview.loadError")}
          skeleton={<SkeletonList rows={4} className="p-0" />}
          onRetry={refresh}
        >
          {() => (
            <BreakdownList
              title={t(activeBreakdown?.labelKey ?? "overview.distribution")}
              items={breakdown?.[activeBreakdown?.key ?? "models"] ?? []}
              formatter={activeBreakdown?.formatter ?? ((item: BreakdownItem) => item.label)}
              linkFor={(item: BreakdownItem) => breakdownLink(activeBreakdown?.id ?? "models", item.label)}
            />
          )}
        </AsyncBoundary>
      </Panel>
    </div>
  );
}
