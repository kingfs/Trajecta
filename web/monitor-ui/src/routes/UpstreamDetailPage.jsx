import React, { useEffect, useMemo, useState } from "react";
import { Link, useNavigate, useParams, useSearchParams } from "react-router-dom";
import { AlertTriangle, ArrowLeft, Columns3, Copy, Download, RotateCw, Search } from "lucide-react";
import { toast } from "sonner";
import { Badge } from "../components/ui/badge";
import { Button } from "../components/ui/button";
import { DataTable } from "../components/ui/data-table";
import { Input } from "../components/ui/input";
import { MetricTile } from "../components/ui/metric-tile";
import { Popover, PopoverContent, PopoverTrigger } from "../components/ui/popover";
import { SegmentedControl, SegmentedControlItem } from "../components/ui/segmented-control";
import { Sheet, SheetContent, SheetSection, SheetSectionTitle } from "../components/ui/sheet";
import { Skeleton } from "../components/ui/skeleton";
import { ErrorRegion, LoadingRegion } from "../components/ui/states";
import { Panel } from "../components/ui/surface";
import { WindowToggle } from "../components/common/Tabs";
import { BreakdownList } from "../components/monitor/BreakdownList";
import { RoutingFailureTimeline } from "../components/monitor/RoutingFailureTimeline";
import { EmptyState } from "../components/common/EmptyState";
import { PageHeader } from "../components/common/PageHeader";
import { TabStrip, Tabs, TabsContent } from "../components/common/Tabs";
import { useJSON } from "../hooks/useJSON";
import { useRefresh } from "../hooks/useRefresh";
import { apiPaths, apiURL } from "../lib/api";
import { copyText } from "../lib/clipboard";
import { useI18n } from "../lib/i18n";
import { cn } from "../lib/utils";
import {
  buildRoutingLink,
  buildTraceLink,
  buildUpstreamHealthSummary,
  formatCapacity,
  formatDateTime,
  formatDuration,
  formatEndpointTag,
  formatFailureReason,
  formatHealthLabel,
  formatMultiplier,
  formatProviderTag,
  formatRatio,
  formatTokenCount,
  formatTokenRate,
  healthTone,
  metricThresholdTone,
  normalizeUpstreamWindow,
  setOrDeleteParam,
} from "../lib/monitor";
import {
  REQUEST_FILTER_ALL,
  REQUEST_FILTER_FAILED,
  REQUEST_FILTERS,
  filterModelNames,
  filterRequestRows,
  isFailedRequest,
  normalizeUpstreamTab,
  requestFilterFromParam,
  requestFilterParam,
  requestTraceID,
  upstreamTabParam,
  upstreamThresholdChecks,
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
 * 上游详情.
 *
 * The same idiom as the session page: the overview answers "is this target
 * healthy and what is it serving", the request table is the shared table
 * narrowed to one upstream, and the failure tab is the time-bucketed shape plus
 * the traces behind it. The URL carries the window, the model filter, the tab,
 * the sort, the density, the 全部/仅失败 facet and the selected request, so a
 * narrowed view is shareable and a row click never loses the reader's place.
 */

const REQUEST_COLUMN_DEFS = [
  { id: "time", labelKey: "live.time", width: "128px" },
  { id: "model", labelKey: "requests.model", width: "minmax(0,1.5fr)" },
  { id: "endpoint", labelKey: "live.endpoint", width: "112px" },
  { id: "status", labelKey: "common.status", width: "88px" },
  { id: "duration", labelKey: "live.duration", width: "104px" },
  { id: "tokens", labelKey: "common.tokens", width: "96px" },
  { id: "reason", labelKey: "requests.failureReason", width: "minmax(0,1fr)" },
];

const REQUEST_COLUMN_IDS = REQUEST_COLUMN_DEFS.map((column) => column.id);
const REQUEST_COLUMNS_KEY = ["trajecta", "monitor", "upstream-requests", "columns"].join(".");

const FILTER_LABEL = {
  [REQUEST_FILTER_ALL]: "sessionDetail.all",
  [REQUEST_FILTER_FAILED]: "sessionDetail.failedOnly",
};

const THRESHOLD_LABEL = {
  error_rate: "upstreamDetail.errorRate",
  timeout_rate: "upstreamDetail.timeoutRate",
  ttft_ratio: "upstreamDetail.ttftRatio",
};

function MetaItem({ label, value, mono = false }) {
  return (
    <div className="flex min-w-0 items-baseline gap-1.5">
      <dt className="shrink-0 text-label text-faint">{label}</dt>
      <dd className={cn("min-w-0 truncate text-label text-muted-foreground", mono && "font-mono")}>{value}</dd>
    </div>
  );
}

export function UpstreamDetailPage() {
  const { upstreamID = "" } = useParams();
  const { t } = useI18n();
  const navigate = useNavigate();
  const refresh = useRefresh();
  const [searchParams, setSearchParams] = useSearchParams();

  const windowValue = normalizeUpstreamWindow(searchParams.get("window"));
  const modelValue = searchParams.get("model") || "";
  const tab = normalizeUpstreamTab(searchParams.get("tab"));
  const filter = requestFilterFromParam(searchParams.get("status"));
  const sort = sanitizeSort(parseSortParam(searchParams.get("sort")), REQUEST_COLUMN_IDS);
  const density = parseDensityParam(searchParams.get("density"));
  const selectedTraceID = searchParams.get("request") || "";
  const [modelDraft, setModelDraft] = useState(modelValue);
  const [catalogQuery, setCatalogQuery] = useState("");
  const [columnVisibility, setColumnVisibility] = useState(() =>
    readColumnVisibility(window.localStorage, REQUEST_COLUMNS_KEY, REQUEST_COLUMN_IDS),
  );

  const requestParams = new URLSearchParams();
  requestParams.set("window", windowValue);
  if (modelValue) {
    requestParams.set("model", modelValue);
  }
  const detail = useJSON(apiURL(apiPaths.upstream(upstreamID), requestParams), [upstreamID, windowValue, modelValue]);

  const target = detail.data?.target;
  const breakdown = detail.data?.breakdown;
  const traces = detail.data?.traces ?? [];
  const timeline = detail.data?.timeline ?? [];
  const failureTimeline = detail.data?.failure_timeline ?? [];
  const thresholds = detail.data?.health_thresholds;
  const topFailureReason = breakdown?.failure_reasons?.[0]?.label || "";
  const catalogModels = target?.models || [];
  const recentModels = target?.recent_models || [];
  const visibleCatalogModels = useMemo(() => filterModelNames(catalogModels, catalogQuery), [catalogModels, catalogQuery]);
  const visibleRecentModels = useMemo(() => filterModelNames(recentModels, catalogQuery), [recentModels, catalogQuery]);

  const visibleRequests = useMemo(() => filterRequestRows(traces, filter), [traces, filter]);
  const selected = useMemo(
    () => traces.find((item) => requestTraceID(item) === selectedTraceID) || null,
    [traces, selectedTraceID],
  );
  const checks = useMemo(() => upstreamThresholdChecks(target, thresholds), [target, thresholds]);

  useEffect(() => {
    setModelDraft(modelValue);
  }, [modelValue]);

  const writeParams = (mutate, options) => {
    const next = new URLSearchParams(searchParams);
    mutate(next);
    setSearchParams(next, options);
  };

  const setWindow = (nextWindow) =>
    writeParams((next) => setOrDeleteParam(next, "window", nextWindow === "today" ? "" : nextWindow));
  const setTab = (nextTab) => writeParams((next) => setOrDeleteParam(next, "tab", upstreamTabParam(nextTab)));
  const setFilter = (nextFilter) => writeParams((next) => setOrDeleteParam(next, "status", requestFilterParam(nextFilter)));
  const setSort = (nextSort) => writeParams((next) => setOrDeleteParam(next, "sort", formatSortParam(nextSort)));
  const setDensity = (nextDensity) => writeParams((next) => setOrDeleteParam(next, "density", formatDensityParam(nextDensity)));
  const setSelectedTraceID = (traceID) =>
    writeParams((next) => setOrDeleteParam(next, "request", traceID), { replace: true });

  const applyModel = (event) => {
    event.preventDefault();
    writeParams((next) => setOrDeleteParam(next, "model", modelDraft));
  };
  const resetModel = () => {
    setModelDraft("");
    writeParams((next) => next.delete("model"));
  };

  const toggleColumn = (columnID) => {
    setColumnVisibility((current) =>
      toggleColumnAndPersist(window.localStorage, REQUEST_COLUMNS_KEY, current, REQUEST_COLUMN_IDS, columnID),
    );
  };

  const exportCSV = () => {
    const visible = REQUEST_COLUMN_DEFS.filter((column) => columnVisibility[column.id] !== false);
    downloadCSV(
      `trajecta-upstream-${upstreamID}.csv`,
      visible.map((column) => t(column.labelKey)),
      visibleRequests.map((item) => visible.map((column) => requestCSVCell(column.id, item))),
    );
  };

  const columns = useMemo(() => {
    const width = (id) => REQUEST_COLUMN_DEFS.find((column) => column.id === id)?.width;
    return [
      {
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
            <strong className="truncate font-medium text-foreground">{item.model || t("upstreamDetail.unknownModel")}</strong>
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
        cell: (item) => <Badge tone={isFailedRequest(item) ? "danger" : "success"}>{item.status_code ?? "—"}</Badge>,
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
        id: "tokens",
        width: width("tokens"),
        align: "right",
        header: t("common.tokens"),
        sortable: true,
        sortValue: (item) => Number(item.total_tokens) || 0,
        cell: (item) => <span className="tabular-nums">{formatTokenCount(item.total_tokens ?? 0)}</span>,
      },
      {
        id: "reason",
        width: width("reason"),
        header: t("requests.failureReason"),
        sortable: true,
        sortValue: (item) => item.error || "",
        cell: (item) =>
          item.error ? (
            <span className="truncate text-xs text-danger" title={item.error}>
              {item.error}
            </span>
          ) : (
            <span className="text-xs text-faint">—</span>
          ),
      },
    ];
  }, [t]);

  const tabs = [
    { id: "overview", label: t("upstreamDetail.tabOverview") },
    { id: "requests", label: t("upstreamDetail.tabRequests"), count: traces.length },
    { id: "failures", label: t("upstreamDetail.tabFailures"), count: timeline.length },
  ];

  return (
    <div className="w-full px-[var(--page-pad-x)] pb-10">
      <PageHeader
        title={target?.name || target?.id || upstreamID || t("upstreamDetail.upstreamFallback")}
        actions={
          <>
            <Button asChild variant="ghost" size="sm">
              <Link to={buildRoutingLink(windowValue, modelValue)}>
                <ArrowLeft size={14} aria-hidden="true" />
                {t("upstreamDetail.backToRouting")}
              </Link>
            </Button>
            <form className="flex items-center gap-1.5" onSubmit={applyModel}>
              <Input
                type="search"
                className="w-48"
                name="model"
                value={modelDraft}
                onChange={(event) => setModelDraft(event.target.value)}
                placeholder={t("upstreamDetail.filterByModel")}
                aria-label={t("upstreamDetail.filterByModel")}
              />
              <Button variant="ghost" size="sm" type="submit">
                {t("common.apply")}
              </Button>
              {modelValue ? (
                <Button variant="ghost" size="sm" type="button" onClick={resetModel}>
                  {t("common.reset")}
                </Button>
              ) : null}
            </form>
            <WindowToggle value={windowValue} onChange={setWindow} label={t("upstreamDetail.windowLabel")} />
            <Button variant="ghost" size="sm" onClick={refresh}>
              <RotateCw size={14} aria-hidden="true" />
              {t("common.refresh")}
            </Button>
          </>
        }
      />

      {detail.error ? (
        <ErrorRegion
          title={t("upstreamDetail.loadError")}
          detail={detail.error}
          onRetry={refresh}
          retryLabel={t("common.refresh")}
        />
      ) : detail.loading && !detail.data ? (
        <UpstreamSkeleton />
      ) : detail.data ? (
        <>
          <div className="mb-4 flex flex-wrap items-center gap-2">
            <Badge tone={healthTone(target?.health_state)} dot>
              {formatHealthLabel(target?.health_state)}
            </Badge>
            <Badge tone="accent">{target?.provider_preset || "custom"}</Badge>
            <Badge>{target?.routing_profile || target?.protocol_family || "route"}</Badge>
            {topFailureReason ? <Badge tone="warning">{formatFailureReason(topFailureReason)}</Badge> : null}
          </div>

          <dl className="mb-4 flex flex-wrap gap-x-6 gap-y-1.5">
            <MetaItem label={t("upstreamDetail.id")} value={target?.id || upstreamID} mono />
            <MetaItem label={t("upstreamDetail.baseUrl")} value={target?.base_url || "-"} mono />
            <MetaItem label={t("upstreamDetail.lastSeen")} value={formatDateTime(target?.last_seen)} />
            <MetaItem label={t("upstreamDetail.refresh")} value={target?.last_refresh_status || "unknown"} />
          </dl>

          <section className="mb-4 grid grid-cols-2 gap-3 md:grid-cols-3 xl:grid-cols-6" aria-label={t("upstreamDetail.routingHealth")}>
            <MetricTile label={t("common.requests")} value={formatTokenCount(target?.request_count ?? 0)} />
            <MetricTile
              label={t("common.failed")}
              value={formatTokenCount(breakdown?.failed_traces ?? 0)}
              tone={Number(breakdown?.failed_traces ?? 0) > 0 ? "danger" : "default"}
            />
            <MetricTile
              label={t("common.successRate")}
              value={`${Number(target?.success_rate ?? 0).toFixed(1)}%`}
              tone={Number(target?.success_rate ?? 0) >= 99 ? "success" : "warning"}
            />
            <MetricTile label={t("upstreamDetail.inflight")} value={formatTokenCount(target?.inflight ?? 0)} />
            <MetricTile label={t("providers.capacity")} value={formatCapacity(target?.weight, target?.capacity_hint)} />
            <MetricTile label={t("metric.ttft")} value={formatDuration(target?.avg_ttft ?? 0)} />
          </section>

          <Tabs value={tab} onValueChange={setTab}>
            <TabStrip tabs={tabs} activeId={tab} onSelect={setTab} label={t("upstreamDetail.tabs")} />

            <TabsContent value="overview" className="flex flex-col gap-4">
              <Panel
                header={t("upstreamDetail.decisionSignals")}
                actions={
                  <Badge tone={healthTone(target?.health_state)}>{formatHealthLabel(target?.health_state)}</Badge>
                }
              >
                <div className="grid grid-cols-1 gap-4 lg:grid-cols-3">
                  <section className="flex min-w-0 flex-col gap-2">
                    <h3 className="text-label font-semibold tracking-[0.08em] text-faint uppercase">
                      {t("upstreamDetail.liveMetrics")}
                    </h3>
                    <dl className="flex flex-col gap-1">
                      <MetaItem label={t("upstreamDetail.error")} value={formatRatio(target?.error_rate)} />
                      <MetaItem label={t("upstreamDetail.timeout")} value={formatRatio(target?.timeout_rate)} />
                      <MetaItem label="ttft" value={formatDuration(target?.ttft_fast_ms || target?.avg_ttft || 0)} />
                      <MetaItem label={t("upstreamDetail.latency")} value={formatDuration(target?.latency_fast_ms || 0)} />
                      <MetaItem label={t("overview.rpm")} value={formatTokenCount(target?.current_rpm ?? 0)} />
                      <MetaItem label={t("overview.tpm")} value={formatTokenCount(target?.current_tpm ?? 0)} />
                    </dl>
                  </section>
                  <section className="flex min-w-0 flex-col gap-2 lg:col-span-2">
                    <h3 className="text-label font-semibold tracking-[0.08em] text-faint uppercase">
                      {t("upstreamDetail.thresholdChecks")}
                    </h3>
                    <ul className="flex flex-col gap-1.5">
                      {checks.map((check) => (
                        <li key={check.id} className="flex flex-wrap items-center justify-between gap-2 text-sm">
                          <span className="text-muted-foreground">{t(THRESHOLD_LABEL[check.id])}</span>
                          <span className="flex items-center gap-2">
                            <Badge tone={metricThresholdTone(check.state)}>{check.state}</Badge>
                            <strong className="tabular-nums text-foreground">
                              {check.id === "ttft_ratio" ? formatMultiplier(check.value) : formatRatio(check.value)}
                              <span aria-hidden="true" className="text-faint"> / </span>
                              {check.id === "ttft_ratio" ? formatMultiplier(check.degraded) : formatRatio(check.degraded)}
                              {check.open === null ? null : (
                                <>
                                  <span aria-hidden="true" className="text-faint"> / </span>
                                  {formatRatio(check.open)}
                                </>
                              )}
                            </strong>
                          </span>
                        </li>
                      ))}
                      <li className="flex flex-wrap items-center justify-between gap-2 text-sm">
                        <span className="text-muted-foreground">{t("upstreamDetail.routerGates")}</span>
                        <strong className="tabular-nums text-foreground">
                          {t("upstreamDetail.routerGateValue", {
                            failures: thresholds?.failure_threshold ?? 0,
                            window: thresholds?.open_window || "-",
                          })}
                        </strong>
                      </li>
                    </ul>
                    <p className="text-label leading-relaxed text-faint">
                      {buildUpstreamHealthSummary(target, breakdown?.failure_reasons || [], thresholds)}
                    </p>
                  </section>
                </div>
              </Panel>

              <Panel header={t("upstreamDetail.modelsAndEndpoints")}>
                <div className="grid grid-cols-1 gap-4 md:grid-cols-2">
                  <BreakdownList
                    title={t("upstreamDetail.models")}
                    items={breakdown?.models || []}
                    formatter={(item) => item.label}
                  />
                  <BreakdownList
                    title={t("upstreamDetail.endpoints")}
                    items={breakdown?.endpoints || []}
                    formatter={(item) => formatEndpointTag(item.label)}
                  />
                </div>
              </Panel>

              <Panel
                header={t("upstreamDetail.fullRoutingSurface")}
                actions={
                  <>
                    <Badge>{t("upstreamDetail.recentCount", { visible: visibleRecentModels.length, total: recentModels.length })}</Badge>
                    <Badge>{t("upstreamDetail.indexedCount", { visible: visibleCatalogModels.length, total: catalogModels.length })}</Badge>
                  </>
                }
              >
                <div className="flex flex-col gap-4">
                  <div className="relative max-w-sm">
                    <Search size={13} aria-hidden="true" className="pointer-events-none absolute top-1/2 left-2.5 -translate-y-1/2 text-faint" />
                    <Input
                      className="pl-7"
                      type="search"
                      value={catalogQuery}
                      onChange={(event) => setCatalogQuery(event.target.value)}
                      placeholder={t("upstreamDetail.searchModels")}
                      aria-label={t("upstreamDetail.searchModels")}
                    />
                  </div>
                  <div className="grid grid-cols-1 gap-4 md:grid-cols-2">
                    <section className="flex min-w-0 flex-col gap-1.5">
                      <h3 className="text-label font-semibold tracking-[0.08em] text-faint uppercase">
                        {t("upstreamDetail.recentlyRoutedModels")}
                      </h3>
                      {visibleRecentModels.length ? (
                        <ul className="flex flex-wrap gap-1">
                          {visibleRecentModels.map((model) => (
                            <li key={`recent-${model}`} title={model}>
                              <Badge tone={target?.last_model === model ? "accent" : "default"} className="font-mono">
                                {model}
                              </Badge>
                            </li>
                          ))}
                        </ul>
                      ) : (
                        <EmptyState
                          title={t("upstreamDetail.noRecentModels")}
                          detail={t("upstreamDetail.noRecentModelsDetail")}
                          compact
                        />
                      )}
                    </section>
                    <section className="flex min-w-0 flex-col gap-1.5">
                      <h3 className="text-label font-semibold tracking-[0.08em] text-faint uppercase">
                        {t("upstreamDetail.indexedModels")}
                      </h3>
                      {visibleCatalogModels.length ? (
                        <ul className="flex flex-wrap gap-1">
                          {visibleCatalogModels.map((model) => (
                            <li key={`catalog-${model}`} title={model}>
                              <Badge className="font-mono">{model}</Badge>
                            </li>
                          ))}
                        </ul>
                      ) : (
                        <EmptyState
                          title={t("upstreamDetail.noIndexedModels")}
                          detail={t("upstreamDetail.noIndexedModelsDetail")}
                          compact
                        />
                      )}
                    </section>
                  </div>
                </div>
              </Panel>
            </TabsContent>

            <TabsContent value="requests" className="flex flex-col gap-4">
              <Panel
                flush
                className="flex min-h-[420px] flex-col"
                header={
                  <span className="flex min-w-0 items-center gap-2">
                    <h2 className="truncate text-sm font-semibold text-foreground">{t("upstreamDetail.latestRoutedTraces")}</h2>
                    <Badge>
                      {t("sessionDetail.traceCount", { visible: visibleRequests.length, total: traces.length })}
                    </Badge>
                  </span>
                }
                actions={
                  <>
                    <SegmentedControl value={filter} onValueChange={setFilter} aria-label={t("sessionDetail.traceFilterLabel")}>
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
                    ariaLabel={t("upstreamDetail.latestRoutedTraces")}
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
                        title={t("upstreamDetail.noRoutedTraces")}
                        detail={t("upstreamDetail.noRoutedTracesDetail")}
                        compact
                      />
                    }
                  />
                </div>
              </Panel>
            </TabsContent>

            <TabsContent value="failures" className="flex flex-col gap-4">
              <Panel header={t("upstreamDetail.timeBucketedFailures")}>
                {failureTimeline.length ? (
                  <RoutingFailureTimeline items={failureTimeline} />
                ) : (
                  <EmptyState
                    title={t("upstreamDetail.noFailureTimeline")}
                    detail={t("upstreamDetail.noFailureTimelineDetail")}
                  />
                )}
              </Panel>

              <Panel
                header={t("upstreamDetail.latestFailedTraces")}
                actions={<Badge tone={timeline.length ? "danger" : "default"}>{formatTokenCount(timeline.length)}</Badge>}
                flush
              >
                {timeline.length ? (
                  <ul className="divide-y divide-border-subtle">
                    {timeline.map((failure) => (
                      <li key={failure.trace_id} className="flex min-w-0 flex-col gap-1.5 px-4 py-3">
                        <div className="flex flex-wrap items-center gap-2">
                          <Badge tone="danger">{failure.status_code}</Badge>
                          <Badge tone="accent">{formatEndpointTag(failure.endpoint)}</Badge>
                          {failure.reason ? <Badge>{formatFailureReason(failure.reason)}</Badge> : null}
                          <strong className="truncate text-sm font-medium text-foreground">
                            {failure.model || t("upstreamDetail.unknownModel")}
                          </strong>
                          <span className="text-xs text-faint tabular-nums">{formatDateTime(failure.recorded_at)}</span>
                        </div>
                        {failure.error_text ? (
                          <p className="text-xs leading-relaxed break-words text-muted-foreground">{failure.error_text}</p>
                        ) : null}
                        <div className="flex flex-wrap gap-1.5">
                          <Button asChild variant="ghost" size="sm">
                            <Link to={buildTraceLink(failure.trace_id, "requests", "", "", "failure")}>
                              {t("requests.openTrace")}
                            </Link>
                          </Button>
                          <Button asChild variant="ghost" size="sm">
                            <Link to={buildTraceLink(failure.trace_id, "requests", "", "raw", "response")}>
                              {t("requests.raw")}
                            </Link>
                          </Button>
                        </div>
                      </li>
                    ))}
                  </ul>
                ) : (
                  <EmptyState
                    title={t("upstreamDetail.noRecentFailures")}
                    detail={t("upstreamDetail.noRecentFailuresDetail")}
                  />
                )}
              </Panel>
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
          title={selected ? selected.model || t("upstreamDetail.unknownModel") : ""}
          closeLabel={t("common.close")}
        >
          {selected ? (
            <UpstreamRequestInspector
              item={selected}
              onOpenTrace={(traceID) => {
                setSelectedTraceID("");
                navigate(buildTraceLink(traceID, "requests"));
              }}
            />
          ) : null}
        </SheetContent>
      </Sheet>
    </div>
  );
}

function UpstreamRequestInspector({ item, onOpenTrace }) {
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
          <dt className="text-faint">{t("requests.model")}</dt>
          <dd className="truncate font-mono text-xs">{item.model || "—"}</dd>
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
            <Link to={buildTraceLink(traceID, "requests", "", "request", failed ? "timeline_error" : "timeline")}>
              {t("requests.timeline")}
            </Link>
          </Button>
          <Button asChild variant="ghost" size="sm">
            <Link to={buildTraceLink(traceID, "requests", "", "raw", failed ? "response" : "")}>{t("requests.raw")}</Link>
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

function UpstreamSkeleton() {
  const { t } = useI18n();
  return (
    <div role="status" aria-busy="true" aria-label={t("upstreamDetail.loading")} className="flex flex-col gap-3">
      <Skeleton className="h-6 w-64" />
      <div className="grid grid-cols-2 gap-3 md:grid-cols-3 xl:grid-cols-6">
        {Array.from({ length: 6 }, (_, index) => (
          <Skeleton key={index} className="h-20" />
        ))}
      </div>
      <LoadingRegion label={t("upstreamDetail.loading")} rows={6} columns={5} />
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
    case "tokens":
      return item.total_tokens ?? "";
    case "reason":
      return item.error || "";
    default:
      return "";
  }
}
