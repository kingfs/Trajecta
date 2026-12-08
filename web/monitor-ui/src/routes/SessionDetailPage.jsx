import React, { useMemo, useState } from "react";
import { Link, useNavigate, useParams, useSearchParams } from "react-router-dom";
import { toast } from "sonner";
import { AlertTriangle, ArrowLeft, Columns3, Copy, Download, FileJson, RotateCw } from "lucide-react";
import { Badge } from "../components/ui/badge";
import { Button } from "../components/ui/button";
import { DataTable } from "../components/ui/data-table";
import { MetricTile } from "../components/ui/metric-tile";
import { Popover, PopoverContent, PopoverTrigger } from "../components/ui/popover";
import { SegmentedControl, SegmentedControlItem } from "../components/ui/segmented-control";
import { Sheet, SheetContent, SheetSection, SheetSectionTitle } from "../components/ui/sheet";
import { Skeleton } from "../components/ui/skeleton";
import { ErrorRegion, LoadingRegion } from "../components/ui/states";
import { Panel } from "../components/ui/surface";
import { BreakdownList } from "../components/monitor/BreakdownList";
import { SessionStepsPanel } from "../components/monitor/SessionStepsPanel";
import { EmptyState } from "../components/common/EmptyState";
import { PageHeader } from "../components/common/PageHeader";
import { TabStrip, Tabs, TabsContent } from "../components/common/Tabs";
import { useJSON } from "../hooks/useJSON";
import { useRefresh } from "../hooks/useRefresh";
import { apiPaths, downloadBlob, postJSON } from "../lib/api";
import { copyText } from "../lib/clipboard";
import { useI18n } from "../lib/i18n";
import { useWriteMutation } from "../lib/mutations";
import { cn } from "../lib/utils";
import {
  buildTraceLink,
  formatDateTime,
  formatDuration,
  formatEndpointTag,
  formatFailureReason,
  formatProviderTag,
  formatTokenCount,
  formatTokenRate,
  projectName,
  setOrDeleteParam,
} from "../lib/monitor";
import {
  REQUEST_FILTER_ALL,
  REQUEST_FILTER_FAILED,
  REQUEST_FILTERS,
  filterRequestRows,
  isFailedRequest,
  latestRequestPreview,
  normalizeSessionTab,
  requestFilterFromParam,
  requestFilterParam,
  requestTraceID,
  sessionTabParam,
} from "../lib/sessionDetail";
import {
  DENSITY_COMPACT,
  DENSITY_COMFORTABLE,
  downloadCSV,
  formatDensityParam,
  formatSortParam,
  parseDensityParam,
  parseSortParam,
  readColumnVisibility,
  sanitizeSort,
  toggleColumnAndPersist,
} from "./traffic/table-state.js";

/*
 * 会话详情.
 *
 * A session is a story, not a row: the page opens on the trajectory - turn
 * boundaries, tool time, time to first token - because that is what answers
 * "what happened in this session". The request table is the same list the
 * traffic page shows, narrowed to one session, and the row inspector keeps the
 * reader on the page instead of sending them to the trace and back.
 *
 * The URL is the state for everything that changes what is read: the tab, the
 * request sort, the row density, the 全部/仅失败 facet and the selected
 * request. The set of visible columns is a view preference, so it is persisted
 * per browser instead.
 */

const PAGE_TITLE_FALLBACK = "sessionDetail.sessionFallback";

const REQUEST_COLUMN_DEFS = [
  { id: "time", labelKey: "live.time", width: "128px" },
  { id: "model", labelKey: "requests.model", width: "minmax(0,1.5fr)" },
  { id: "endpoint", labelKey: "live.endpoint", width: "112px" },
  { id: "status", labelKey: "common.status", width: "88px" },
  { id: "duration", labelKey: "live.duration", width: "104px" },
  { id: "ttft", labelKey: "metric.ttft", width: "96px" },
  { id: "tokens", labelKey: "common.tokens", width: "96px" },
  { id: "rate", labelKey: "metric.generationSpeed", width: "104px" },
];

const REQUEST_COLUMN_IDS = REQUEST_COLUMN_DEFS.map((column) => column.id);
const REQUEST_COLUMNS_KEY = ["trajecta", "monitor", "session-requests", "columns"].join(".");

const FILTER_LABEL = {
  [REQUEST_FILTER_ALL]: "sessionDetail.all",
  [REQUEST_FILTER_FAILED]: "sessionDetail.failedOnly",
};

/** The session list filtered to one project; the project tag links here. */
function projectHref(rootKey) {
  return `/traces?tab=sessions&project=${encodeURIComponent(rootKey || "")}`;
}

/** The full root, plus the switch a session made after it started. */
function projectTitle(project, t) {
  const parts = [project.root];
  if (project.latest_root && project.latest_root !== project.root) {
    parts.push(t("projects.switchedTo", { root: project.latest_root }));
  }
  if (project.source) parts.push(project.source);
  return parts.join(" · ");
}

function MetaItem({ label, value, mono = false }) {
  return (
    <div className="flex min-w-0 items-baseline gap-1.5">
      <dt className="shrink-0 text-label text-faint">{label}</dt>
      <dd className={cn("min-w-0 truncate text-label text-muted-foreground", mono && "font-mono")}>{value}</dd>
    </div>
  );
}

export function SessionDetailPage() {
  const { sessionID = "" } = useParams();
  const { t } = useI18n();
  const navigate = useNavigate();
  const refresh = useRefresh();
  const [searchParams, setSearchParams] = useSearchParams();

  const tab = normalizeSessionTab(searchParams.get("tab"));
  const filter = requestFilterFromParam(searchParams.get("status"));
  const sort = sanitizeSort(parseSortParam(searchParams.get("sort")), REQUEST_COLUMN_IDS);
  const density = parseDensityParam(searchParams.get("density"));
  const selectedTraceID = searchParams.get("request") || "";
  const [columnVisibility, setColumnVisibility] = useState(() =>
    readColumnVisibility(window.localStorage, REQUEST_COLUMNS_KEY, REQUEST_COLUMN_IDS),
  );

  const detail = useJSON(apiPaths.session(sessionID), [sessionID]);
  const summary = detail.data?.summary;
  const breakdown = detail.data?.breakdown;
  const traces = detail.data?.traces ?? [];
  const performance = detail.data?.performance;
  const analysis = detail.data?.analysis ?? [];
  const project = detail.data?.project;

  // The server returns the session's exchanges newest first, and the 仅失败
  // facet is applied on top: both are readings of the same recorded list, so
  // the table never re-fetches to change its shape.
  const visibleRequests = useMemo(() => filterRequestRows(traces, filter), [traces, filter]);
  const preview = useMemo(() => latestRequestPreview(traces), [traces]);
  const selected = useMemo(
    () => traces.find((item) => requestTraceID(item) === selectedTraceID) || null,
    [traces, selectedTraceID],
  );

  const writeParams = (mutate, options) => {
    const next = new URLSearchParams(searchParams);
    mutate(next);
    setSearchParams(next, options);
  };

  const setTab = (nextTab) => writeParams((next) => setOrDeleteParam(next, "tab", sessionTabParam(nextTab)));
  const setFilter = (nextFilter) => writeParams((next) => setOrDeleteParam(next, "status", requestFilterParam(nextFilter)));
  const setSort = (nextSort) => writeParams((next) => setOrDeleteParam(next, "sort", formatSortParam(nextSort)));
  const setDensity = (nextDensity) => writeParams((next) => setOrDeleteParam(next, "density", formatDensityParam(nextDensity)));
  const setSelectedTraceID = (traceID) =>
    writeParams((next) => setOrDeleteParam(next, "request", traceID), { replace: true });

  const toggleColumn = (columnID) => {
    setColumnVisibility((current) =>
      toggleColumnAndPersist(window.localStorage, REQUEST_COLUMNS_KEY, current, REQUEST_COLUMN_IDS, columnID),
    );
  };

  const downloadSessionExport = async (path, extension) => {
    const blob = await downloadBlob(path);
    const url = URL.createObjectURL(blob);
    const link = document.createElement("a");
    link.href = url;
    link.download = `session-${sessionID.replace(/[^a-zA-Z0-9_-]/g, "_")}${extension}`;
    document.body.appendChild(link);
    link.click();
    link.remove();
    window.setTimeout(() => URL.revokeObjectURL(url), 1000);
    return blob;
  };

  // An export has three outcomes rather than two - the file can arrive complete,
  // with warnings, or truncated - so it picks its own toast from the result.
  const exportTrajectory = useWriteMutation({
    mutationFn: async () => {
      const blob = await downloadSessionExport(apiPaths.sessionTrajectory(sessionID), ".atif.jsonl");
      return JSON.parse(await blob.text());
    },
    error: "sessionDetail.exportError",
    onSuccess: (trajectory) => {
      const warnings = trajectory.extra?.warnings?.length || 0;
      if (trajectory.extra?.truncated) {
        toast.warning(
          t("sessionDetail.exportTruncated", {
            included: trajectory.extra?.included_traces ?? 0,
            total: trajectory.extra?.trace_count ?? 0,
          }),
        );
        return;
      }
      if (warnings) {
        toast.error(t("sessionDetail.exportWarnings", { count: warnings }));
        return;
      }
      toast.success(t("sessionDetail.exportDone"));
    },
  });

  const exportFullTrajectory = useWriteMutation({
    mutationFn: () => downloadSessionExport(apiPaths.sessionTrajectory(sessionID, { full: true, stream: true }), ".atif.ndjson"),
    success: "sessionDetail.exportFullDone",
    error: "sessionDetail.exportError",
  });

  const reanalyzeSession = useWriteMutation({
    mutationFn: () => postJSON(apiPaths.sessionReanalyze(sessionID), { mode: "async", reparse: true, scan: true }),
    success: (response) =>
      t("sessionDetail.refreshJobNotice", { id: response?.job?.id || "-", status: response?.job?.status || "queued" }),
    error: "sessionDetail.requestFailed",
    onSuccess: () => setTab("analysis"),
  });

  const exportCSV = () => {
    const visible = REQUEST_COLUMN_DEFS.filter((column) => columnVisibility[column.id] !== false);
    downloadCSV(
      `trajecta-session-${sessionID}.csv`,
      visible.map((column) => t(column.labelKey)),
      visibleRequests.map((item) => visible.map((column) => requestCSVCell(column.id, item))),
    );
  };

  const columns = useMemo(() => {
    const width = (id) => REQUEST_COLUMN_DEFS.find((column) => column.id === id)?.width;
    return [
      {
        // The failure marker is a 2px bar plus an icon: the status badge alone
        // would carry the verdict in colour only. It is a real column rather
        // than a row decoration because the table primitive has no per-row hook
        // and this keeps the marker inside the cell that owns it.
        id: "_flag",
        width: "24px",
        header: <span className="sr-only">{t("common.status")}</span>,
        cell: (item) =>
          isFailedRequest(item) ? (
            <span className="flex items-center gap-1" aria-hidden="true">
              <span className="h-4 w-0.5 shrink-0 rounded-pill bg-danger-solid" />
              <AlertTriangle size={11} className="shrink-0 text-danger" />
            </span>
          ) : null,
      },
      {
        id: "time",
        width: width("time"),
        header: t("live.time"),
        sortable: true,
        sortValue: (item) => item.recorded_at || "",
        cell: (item) => <span className="text-xs text-muted-foreground tabular-nums">{formatDateTime(item.recorded_at)}</span>,
      },
      {
        id: "model",
        width: width("model"),
        header: t("requests.model"),
        sortable: true,
        sortValue: (item) => item.model || "",
        cell: (item) => (
          <span className="flex min-w-0 items-center gap-2">
            <strong className="truncate font-medium text-foreground">{item.model || t("sessionDetail.unknownModel")}</strong>
            <span className="truncate text-xs text-faint">{formatProviderTag(item.provider)}</span>
          </span>
        ),
      },
      {
        id: "endpoint",
        width: width("endpoint"),
        header: t("live.endpoint"),
        sortable: true,
        sortValue: (item) => item.endpoint || item.operation || "",
        cell: (item) => <Badge tone="accent">{formatEndpointTag(item.endpoint || item.operation)}</Badge>,
      },
      {
        id: "status",
        width: width("status"),
        header: t("common.status"),
        sortable: true,
        sortValue: (item) => Number(item.status_code) || 0,
        cell: (item) => (
          <Badge tone={isFailedRequest(item) ? "danger" : "success"}>{item.status_code ?? "—"}</Badge>
        ),
      },
      {
        id: "duration",
        width: width("duration"),
        align: "right",
        header: t("live.duration"),
        sortable: true,
        sortValue: (item) => Number(item.duration_ms) || 0,
        cell: (item) => (
          <span className={cn("tabular-nums", Number(item.duration_ms) > 5000 && "text-warning")}>
            {formatDuration(item.duration_ms ?? 0)}
          </span>
        ),
      },
      {
        id: "ttft",
        width: width("ttft"),
        align: "right",
        header: t("metric.ttft"),
        sortable: true,
        sortValue: (item) => Number(item.ttft_ms) || 0,
        cell: (item) => <span className="tabular-nums">{formatDuration(item.ttft_ms ?? 0)}</span>,
      },
      {
        id: "tokens",
        width: width("tokens"),
        align: "right",
        header: t("common.tokens"),
        sortable: true,
        sortValue: (item) => Number(item.total_tokens) || 0,
        cell: (item) => <span className="tabular-nums">{formatTokenCount(item.total_tokens ?? 0)}</span>,
      },
      {
        id: "rate",
        width: width("rate"),
        align: "right",
        header: t("metric.generationSpeed"),
        sortable: true,
        sortValue: (item) => Number(item.total_tokens) || 0,
        cell: (item) => <span className="tabular-nums">{formatTokenRate(item.total_tokens ?? 0, item.duration_ms ?? 0)}</span>,
      },
    ];
  }, [t]);

  const failedCount = Number(summary?.failed_request ?? breakdown?.failed_traces ?? 0);
  const tabs = [
    { id: "trajectory", label: t("traceDetail.tabTrajectory") },
    { id: "stats", label: t("traceDetail.tabStats") },
    { id: "requests", label: t("sessionDetail.requestSequence"), count: traces.length },
    { id: "performance", label: t("sessionDetail.tabPerformance") },
    { id: "analysis", label: t("nav.analysis"), count: analysis.length },
  ];

  return (
    <div className="w-full px-[var(--page-pad-x)] pb-10">
      <PageHeader
        title={summary?.last_model || t(PAGE_TITLE_FALLBACK)}
        actions={
          <>
            <Button asChild variant="ghost" size="sm">
              <Link to="/traces?tab=sessions">
                <ArrowLeft size={14} aria-hidden="true" />
                {t("sessionDetail.backToSessions")}
              </Link>
            </Button>
            <Button
              variant="ghost"
              size="sm"
              disabled={exportTrajectory.isPending || exportFullTrajectory.isPending || !detail.data}
              onClick={() => exportTrajectory.mutate()}
            >
              <Download size={14} aria-hidden="true" />
              {exportTrajectory.isPending ? t("sessionDetail.exporting") : t("sessionDetail.exportTrajectory")}
            </Button>
            <Button
              variant="ghost"
              size="sm"
              disabled={exportTrajectory.isPending || exportFullTrajectory.isPending || !detail.data}
              onClick={() => exportFullTrajectory.mutate()}
            >
              <FileJson size={14} aria-hidden="true" />
              {exportFullTrajectory.isPending ? t("sessionDetail.exporting") : t("sessionDetail.exportTrajectoryFull")}
            </Button>
            <Button variant="primary" size="sm" disabled={reanalyzeSession.isPending} onClick={() => reanalyzeSession.mutate()}>
              <RotateCw size={14} aria-hidden="true" />
              {reanalyzeSession.isPending ? t("analysis.queueing") : t("sessionDetail.refreshAnalysis")}
            </Button>
          </>
        }
      />

      {detail.error ? (
        <ErrorRegion
          title={t("sessionDetail.loadError")}
          detail={detail.error}
          onRetry={refresh}
          retryLabel={t("common.refresh")}
        />
      ) : detail.loading && !detail.data ? (
        <SessionSkeleton />
      ) : detail.data ? (
        <>
          <div className="mb-4 flex flex-wrap items-center gap-2">
            <Badge tone="accent">{summary?.session_source || "session"}</Badge>
            {failedCount > 0 ? (
              <Badge tone="danger" dot>
                {t("sessionDetail.failedCount", { count: failedCount })}
              </Badge>
            ) : null}
            {(summary?.providers || []).map((provider) => (
              <Badge key={provider}>{formatProviderTag(provider)}</Badge>
            ))}
            {project?.root ? (
              <Link
                to={projectHref(project.root_key)}
                title={projectTitle(project, t)}
                className="rounded-pill outline-none focus-visible:ring-2 focus-visible:ring-ring"
              >
                <Badge tone="success">{projectName(project.root)}</Badge>
              </Link>
            ) : null}
          </div>

          <dl className="mb-4 flex flex-wrap gap-x-6 gap-y-1.5">
            <MetaItem label={t("sessionDetail.metaSession")} value={summary?.session_id || sessionID} mono />
            <MetaItem label={t("sessionDetail.firstSeen")} value={formatDateTime(summary?.first_seen)} />
            <MetaItem label={t("sessionDetail.lastSeen")} value={formatDateTime(summary?.last_seen)} />
            <MetaItem label={t("sessionDetail.streams")} value={summary?.stream_count ?? 0} />
          </dl>

          <section className="mb-4 grid grid-cols-2 gap-3 md:grid-cols-3 xl:grid-cols-6" aria-label={t("sessionDetail.sessionHealth")}>
            <MetricTile label={t("common.requests")} value={formatTokenCount(summary?.request_count ?? 0)} />
            <MetricTile
              label={t("common.failed")}
              value={formatTokenCount(failedCount)}
              tone={failedCount > 0 ? "danger" : "default"}
            />
            <MetricTile
              label={t("common.successRate")}
              value={`${Number(summary?.success_rate ?? 0).toFixed(1)}%`}
              tone={Number(summary?.success_rate ?? 0) >= 99 ? "success" : "warning"}
            />
            <MetricTile label={t("sessionDetail.duration")} value={formatDuration(summary?.total_duration_ms ?? 0)} />
            <MetricTile label={t("metric.ttft")} value={formatDuration(summary?.avg_ttft ?? 0)} />
            <MetricTile label={t("common.tokens")} value={formatTokenCount(summary?.total_tokens ?? 0)} tone="accent" />
          </section>

          {preview ? (
            <p className="mb-4 line-clamp-2 text-sm leading-relaxed text-muted-foreground" title={preview}>
              <span className="mr-2 text-label font-semibold tracking-[0.08em] text-faint uppercase">
                {t("sessionDetail.lastMessage")}
              </span>
              {preview}
            </p>
          ) : null}

          <Tabs value={tab} onValueChange={setTab}>
            <TabStrip tabs={tabs} activeId={tab} onSelect={setTab} label={t("sessionDetail.sessionViews")} />

            <TabsContent value="trajectory" className="flex flex-col gap-4">
              <SessionStepsPanel
                mode="trajectory"
                sessionID={summary?.session_id || sessionID}
                activeTraceID={selectedTraceID}
                onOpenTrace={(traceID) =>
                  navigate(buildTraceLink(traceID, "", summary?.session_id || sessionID, "trajectory"))
                }
              />
            </TabsContent>

            <TabsContent value="stats" className="flex flex-col gap-4">
              <SessionStepsPanel
                mode="stats"
                sessionID={summary?.session_id || sessionID}
                activeTraceID={selectedTraceID}
                onOpenTrace={(traceID) => navigate(buildTraceLink(traceID, "", summary?.session_id || sessionID, "stats"))}
              />
            </TabsContent>

            <TabsContent value="requests" className="flex flex-col gap-4">
              <Panel
                flush
                className="flex min-h-[420px] flex-col"
                header={
                  <span className="flex min-w-0 items-center gap-2">
                    <h2 className="truncate text-sm font-semibold text-foreground">
                      {filter === REQUEST_FILTER_FAILED
                        ? t("sessionDetail.failedRequestList")
                        : t("sessionDetail.requestSequence")}
                    </h2>
                    <Badge>
                      {t("sessionDetail.traceCount", { visible: visibleRequests.length, total: traces.length })}
                    </Badge>
                  </span>
                }
                actions={
                  <>
                    <SegmentedControl
                      value={filter}
                      onValueChange={setFilter}
                      aria-label={t("sessionDetail.traceFilterLabel")}
                    >
                      {REQUEST_FILTERS.map((id) => (
                        <SegmentedControlItem key={id} value={id} active={filter === id}>
                          {t(FILTER_LABEL[id])}
                        </SegmentedControlItem>
                      ))}
                    </SegmentedControl>

                    <Popover>
                      <PopoverTrigger asChild>
                        <Button variant="ghost" size="sm">
                          <Columns3 size={13} aria-hidden="true" />
                          {t("requests.columns")}
                        </Button>
                      </PopoverTrigger>
                      <PopoverContent align="end" className="w-56 p-2">
                        <p className="px-2 py-1 text-label font-semibold tracking-[0.08em] text-faint uppercase">
                          {t("requests.columns")}
                        </p>
                        <ul className="space-y-0.5">
                          {REQUEST_COLUMN_DEFS.map((column) => (
                            <li key={column.id}>
                              <label className="flex cursor-pointer items-center gap-2 rounded-md px-2 py-1 text-sm hover:bg-accent">
                                <input
                                  type="checkbox"
                                  className="size-3.5 accent-[var(--accent-solid)]"
                                  checked={columnVisibility[column.id] !== false}
                                  onChange={() => toggleColumn(column.id)}
                                />
                                <span className="truncate">{t(column.labelKey)}</span>
                              </label>
                            </li>
                          ))}
                        </ul>
                      </PopoverContent>
                    </Popover>

                    <SegmentedControl value={density} onValueChange={setDensity} aria-label={t("requests.density")}>
                      <SegmentedControlItem value={DENSITY_COMPACT} active={density === DENSITY_COMPACT}>
                        {t("requests.densityCompact")}
                      </SegmentedControlItem>
                      <SegmentedControlItem value={DENSITY_COMFORTABLE} active={density === DENSITY_COMFORTABLE}>
                        {t("requests.densityComfortable")}
                      </SegmentedControlItem>
                    </SegmentedControl>

                    <Button variant="ghost" size="sm" onClick={exportCSV} disabled={visibleRequests.length === 0}>
                      <Download size={13} aria-hidden="true" />
                      {t("requests.export")}
                    </Button>
                  </>
                }
              >
                <div className="min-h-0 flex-1 p-3">
                  <DataTable
                    className="h-[calc(100dvh-520px)] min-h-[280px]"
                    ariaLabel={t("sessionDetail.requestSequence")}
                    columns={columns}
                    rows={visibleRequests}
                    density={density}
                    sort={sort}
                    onSortChange={setSort}
                    columnVisibility={columnVisibility}
                    selectedId={selectedTraceID}
                    getRowId={(item) => requestTraceID(item)}
                    onRowClick={(item) => setSelectedTraceID(requestTraceID(item))}
                    empty={
                      <EmptyState
                        title={
                          filter === REQUEST_FILTER_FAILED
                            ? t("sessionDetail.noFailedTraces")
                            : t("sessionDetail.noTimeline")
                        }
                        detail={
                          filter === REQUEST_FILTER_FAILED
                            ? t("sessionDetail.noFailedTracesDetail")
                            : t("sessionDetail.noTimelineDetail")
                        }
                        compact
                      />
                    }
                  />
                </div>
              </Panel>
            </TabsContent>

            <TabsContent value="performance" className="flex flex-col gap-4">
              <SessionPerformancePanel performance={performance} breakdown={breakdown} />
            </TabsContent>

            <TabsContent value="analysis" className="flex flex-col gap-4">
              <SessionAnalysisPanel analysis={analysis} />
            </TabsContent>
          </Tabs>
        </>
      ) : null}

      <Sheet
        open={Boolean(selected)}
        onOpenChange={(open) => {
          if (!open) setSelectedTraceID("");
        }}
      >
        <SheetContent
          title={selected ? selected.model || t("sessionDetail.unknownModel") : ""}
          closeLabel={t("common.close")}
        >
          {selected ? (
            <SessionRequestInspector
              item={selected}
              sessionID={summary?.session_id || sessionID}
              onOpenTrace={(traceID) => {
                setSelectedTraceID("");
                navigate(buildTraceLink(traceID, "requests", summary?.session_id || sessionID));
              }}
            />
          ) : null}
        </SheetContent>
      </Sheet>
    </div>
  );
}

function SessionRequestInspector({ item, sessionID, onOpenTrace }) {
  const { t } = useI18n();
  const traceID = requestTraceID(item);
  const failed = isFailedRequest(item);
  return (
    <>
      <SheetSection>
        <SheetSectionTitle>{t("requests.inspector")}</SheetSectionTitle>
        <dl className="grid grid-cols-2 gap-x-4 gap-y-2 text-sm">
          <dt className="text-faint">{t("common.status")}</dt>
          <dd>
            <Badge tone={failed ? "danger" : "success"}>{item.status_code ?? "—"}</Badge>
          </dd>
          <dt className="text-faint">{t("live.duration")}</dt>
          <dd className="tabular-nums">{formatDuration(item.duration_ms ?? 0)}</dd>
          <dt className="text-faint">{t("metric.ttft")}</dt>
          <dd className="tabular-nums">{formatDuration(item.ttft_ms ?? 0)}</dd>
          <dt className="text-faint">{t("common.tokens")}</dt>
          <dd className="tabular-nums">{formatTokenCount(item.total_tokens ?? 0)}</dd>
          <dt className="text-faint">{t("metric.generationSpeed")}</dt>
          <dd className="tabular-nums">{formatTokenRate(item.total_tokens ?? 0, item.duration_ms ?? 0)}</dd>
          <dt className="text-faint">{t("live.endpoint")}</dt>
          <dd>{formatEndpointTag(item.endpoint || item.operation)}</dd>
          <dt className="text-faint">{t("nav.providers")}</dt>
          <dd>{formatProviderTag(item.provider)}</dd>
          <dt className="text-faint">{t("live.time")}</dt>
          <dd className="tabular-nums">{formatDateTime(item.recorded_at)}</dd>
          {item.error ? (
            <>
              <dt className="text-faint">{t("requests.failureReason")}</dt>
              <dd className="break-words text-danger">{item.error}</dd>
            </>
          ) : null}
        </dl>
      </SheetSection>
      <SheetSection>
        <SheetSectionTitle>{t("common.trace")}</SheetSectionTitle>
        <p className="font-mono text-xs break-all text-muted-foreground">{traceID}</p>
        <div className="mt-3 flex flex-wrap gap-2">
          <Button variant="primary" size="sm" onClick={() => onOpenTrace(traceID)}>
            {t("requests.openTrace")}
          </Button>
          <Button asChild variant="ghost" size="sm">
            <Link
              to={buildTraceLink(traceID, "requests", sessionID, "request", failed ? "timeline_error" : "timeline")}
            >
              {t("requests.timeline")}
            </Link>
          </Button>
          <Button asChild variant="ghost" size="sm">
            <Link to={buildTraceLink(traceID, "requests", sessionID, "raw", failed ? "response" : "")}>
              {t("requests.raw")}
            </Link>
          </Button>
          <Button
            variant="ghost"
            size="sm"
            onClick={async () => {
              const ok = await copyText(traceID);
              if (ok) toast.success(t("common.copied"));
              else toast.error(t("common.copyFailed"));
            }}
          >
            <Copy size={13} aria-hidden="true" />
            {t("common.copy")}
          </Button>
          <Button asChild variant="ghost" size="sm">
            <a href={apiPaths.traceDownload(traceID)}>
              <Download size={13} aria-hidden="true" />
              {t("requests.downloadTrace")}
            </a>
          </Button>
        </div>
      </SheetSection>
    </>
  );
}

function SessionPerformancePanel({ performance, breakdown }) {
  const { t } = useI18n();
  if (!performance) {
    return <EmptyState title={t("sessionDetail.noPerformanceData")} detail={t("sessionDetail.noPerformanceDataDetail")} />;
  }
  return (
    <>
      <section className="grid grid-cols-2 gap-3 md:grid-cols-3 xl:grid-cols-6" aria-label={t("sessionDetail.latencyAndTokens")}>
        <MetricTile label={t("common.requests")} value={formatTokenCount(performance.request_count ?? 0)} />
        <MetricTile
          label={t("common.successRate")}
          value={`${Number(performance.success_rate ?? 0).toFixed(1)}%`}
          tone={Number(performance.success_rate ?? 0) >= 99 ? "success" : "warning"}
        />
        <MetricTile label={t("sessionDetail.duration")} value={formatDuration(performance.duration_ms ?? 0)} />
        <MetricTile label={t("metric.ttft")} value={formatDuration(performance.ttft_ms ?? 0)} />
        <MetricTile label={t("sessionDetail.tokensPerSec")} value={Number(performance.tokens_per_sec ?? 0).toFixed(2)} tone="accent" />
        <MetricTile label={t("sessionDetail.cache")} value={`${Number(performance.cache_ratio ?? 0).toFixed(1)}%`} />
      </section>
      <Panel header={t("sessionDetail.modelsAndEndpoints")}>
        <div className="grid grid-cols-1 gap-4 md:grid-cols-3">
          <BreakdownList
            title={t("sessionDetail.models")}
            items={breakdown?.models || []}
            formatter={(item) => item.label}
          />
          <BreakdownList
            title={t("sessionDetail.endpoints")}
            items={breakdown?.endpoints || []}
            formatter={(item) => formatEndpointTag(item.label)}
          />
          <BreakdownList
            title={t("sessionDetail.failureReasons")}
            items={breakdown?.failure_reasons || []}
            formatter={(item) => formatFailureReason(item.label)}
          />
        </div>
      </Panel>
    </>
  );
}

function SessionAnalysisPanel({ analysis }) {
  const { t } = useI18n();
  return (
    <Panel
      header={t("sessionDetail.analysisRuns")}
      actions={<Badge>{formatTokenCount(analysis.length)}</Badge>}
      flush
    >
      {analysis.length ? (
        <ul className="divide-y divide-border-subtle">
          {analysis.map((run) => (
            <li key={run.id} className="flex min-w-0 flex-col gap-2 px-4 py-3">
              <div className="flex flex-wrap items-center gap-2">
                <strong className="text-sm font-medium text-foreground">{run.kind}</strong>
                <span className="text-xs text-faint">
                  {run.analyzer} {run.analyzer_version}
                </span>
                <Badge tone={run.status === "completed" ? "success" : "warning"}>{run.status}</Badge>
              </div>
              <dl className="flex flex-wrap gap-x-6 gap-y-1">
                <MetaItem label={t("sessionDetail.input")} value={run.input_ref || "-"} mono />
                <MetaItem label={t("common.created")} value={formatDateTime(run.created_at)} />
              </dl>
              <pre className="m-0 max-h-48 overflow-auto rounded-md border border-border-subtle bg-[var(--surface-inset)] p-2 font-mono text-xs whitespace-pre-wrap text-muted-foreground">
                {JSON.stringify(run.output || {}, null, 2)}
              </pre>
            </li>
          ))}
        </ul>
      ) : (
        <EmptyState title={t("analysis.noRuns")} detail={t("sessionDetail.noAnalysisRunsDetail")} compact />
      )}
    </Panel>
  );
}

function SessionSkeleton() {
  const { t } = useI18n();
  return (
    <div role="status" aria-busy="true" aria-label={t("sessionDetail.loading")} className="flex flex-col gap-3">
      <Skeleton className="h-6 w-64" />
      <div className="grid grid-cols-2 gap-3 md:grid-cols-3 xl:grid-cols-6">
        {Array.from({ length: 6 }, (_, index) => (
          <Skeleton key={index} className="h-20" />
        ))}
      </div>
      <LoadingRegion label={t("sessionDetail.loading")} rows={6} columns={5} />
    </div>
  );
}

/** The CSV cell for a request column; the table and the export read one definition. */
function requestCSVCell(columnID, item) {
  switch (columnID) {
    case "time":
      return item.recorded_at || "";
    case "model":
      return item.model || "";
    case "endpoint":
      return item.endpoint || item.operation || "";
    case "status":
      return item.status_code ?? "";
    case "duration":
      return item.duration_ms ?? "";
    case "ttft":
      return item.ttft_ms ?? "";
    case "tokens":
      return item.total_tokens ?? "";
    case "rate":
      return formatTokenRate(item.total_tokens ?? 0, item.duration_ms ?? 0);
    default:
      return "";
  }
}
