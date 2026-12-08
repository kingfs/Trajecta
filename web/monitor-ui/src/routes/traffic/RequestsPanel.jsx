import React, { useEffect, useMemo, useState } from "react";
import { useNavigate, useSearchParams } from "react-router-dom";
import { toast } from "sonner";
import { AlertTriangle, Columns3, Download, Filter, Search } from "lucide-react";
import { Button } from "../../components/ui/button";
import { Input } from "../../components/ui/input";
import { Badge } from "../../components/ui/badge";
import { DataTable } from "../../components/ui/data-table";
import { MetricTile } from "../../components/ui/metric-tile";
import { Popover, PopoverContent, PopoverTrigger } from "../../components/ui/popover";
import { SegmentedControl, SegmentedControlItem } from "../../components/ui/segmented-control";
import { Sheet, SheetContent, SheetSection, SheetSectionTitle } from "../../components/ui/sheet";
import { Panel } from "../../components/ui/surface";
import { LoadingRegion, ErrorRegion } from "../../components/ui/states";
import { Sparkline } from "../../components/ui/sparkline";
import { EmptyState } from "../../components/common/EmptyState";
import { Pager } from "../../components/common/Pager";
import { useJSON } from "../../hooks/useJSON";
import { useRefresh } from "../../hooks/useRefresh";
import { useI18n } from "../../lib/i18n";
import { apiPaths, apiURL } from "../../lib/api";
import { copyText } from "../../lib/clipboard";
import {
  buildTraceLink,
  formatCount,
  formatDateTime,
  formatDuration,
  formatEndpointTag,
  formatProviderTag,
  formatTokenCount,
  normalizeListWindow,
  setOrDeleteParam,
} from "../../lib/monitor";
import { KNOWN_HARNESS_IDS } from "../../lib/harness";
import { cn } from "../../lib/utils";
import {
  DENSITY_COMPACT,
  DENSITY_COMFORTABLE,
  FACET_PARAMS,
  TRAFFIC_COLUMNS_KEY,
  TRAFFIC_FACETS,
  applyFacet,
  facetOfSearchParams,
  formatDensityParam,
  formatSortParam,
  parseDensityParam,
  parsePageParam,
  parseSortParam,
  readColumnVisibility,
  sanitizeSort,
  downloadCSV,
  toggleColumnAndPersist,
} from "./table-state";

/*
 * 流量 → 请求.
 *
 * Three things are missing from a plain result list and all three are what a
 * reader does with a trace list: narrow by the facets that are already on screen
 * (the chip row), keep the list while reading one row (the 480px inspector), and
 * move without the mouse (j/k/Enter/Esc, owned by the table primitive itself).
 *
 * The URL is the state for everything that changes what is listed: page, filters,
 * sort, row density and the active facet. The set of visible columns is a view
 * preference rather than a fact about the traffic, so it is persisted per browser
 * instead of being bookmarked.
 */
const PAGE_SIZE = 50;
const OBSERVATION_OPTIONS = ["", "unparsed", "parsed", "failed", "queued", "running"];
const OBSERVATION_LABEL = {
  unparsed: "requests.unparsed",
  parsed: "requests.parsed",
  failed: "requests.parseFailed",
  queued: "requests.parseQueued",
  running: "requests.parseRunning",
};

/*
 * One declaration of the columns: the table, the column popover and the CSV
 * export all read it, so a column cannot exist in one of the three and be missing
 * from another.
 */
const COLUMN_DEFS = [
  { id: "time", labelKey: "live.time", sortable: true, width: "128px", csv: (item) => item.recorded_at },
  { id: "endpoint", labelKey: "live.endpoint", sortable: true, width: "140px", csv: (item) => item.endpoint || item.operation || "" },
  { id: "model", labelKey: "requests.model", sortable: true, width: "minmax(0,1.5fr)", csv: (item) => item.model || "" },
  { id: "status", labelKey: "common.status", sortable: true, width: "88px", csv: (item) => item.status_code ?? "" },
  { id: "duration", labelKey: "live.duration", sortable: true, width: "112px", csv: (item) => item.duration_ms ?? "" },
  { id: "tokens", labelKey: "common.tokens", sortable: true, width: "104px", csv: (item) => item.total_tokens ?? "" },
  { id: "session", labelKey: "traffic.tabSessions", sortable: true, width: "minmax(0,1fr)", csv: (item) => item.session_id || "" },
];

const COLUMN_IDS = COLUMN_DEFS.map((column) => column.id);
const FILTER_KEYS = ["q", "provider", "model", "endpoint", "harness", "observation"];

const FACET_LABEL = {
  all: "requests.facetAll",
  failed: "requests.facetFailed",
  429: "requests.facetStatus429",
  slow: "requests.facetSlow",
  stream: "requests.facetStream",
};

function isFailed(item) {
  return item?.error ? true : Number(item?.status_code) < 200 || Number(item?.status_code) >= 300;
}

export function RequestsPanel() {
  const { t } = useI18n();
  const navigate = useNavigate();
  const refresh = useRefresh();
  const [searchParams, setSearchParams] = useSearchParams();
  const page = parsePageParam(searchParams.get("page"));
  const query = searchParams.get("q") || "";
  const provider = searchParams.get("provider") || "";
  const model = searchParams.get("model") || "";
  const endpoint = searchParams.get("endpoint") || "";
  const harness = searchParams.get("harness") || "";
  const observation = searchParams.get("observation") || "";
  const windowValue = normalizeListWindow(searchParams.get("window"));
  const sort = sanitizeSort(parseSortParam(searchParams.get("sort")), COLUMN_IDS);
  const density = parseDensityParam(searchParams.get("density"));
  const facet = facetOfSearchParams(searchParams);

  const [filters, setFilters] = useState({ query, provider, model, endpoint, harness, observation });
  const [selected, setSelected] = useState(null);
  const [activeId, setActiveId] = useState("");
  const [columnVisibility, setColumnVisibility] = useState(() =>
    readColumnVisibility(window.localStorage, TRAFFIC_COLUMNS_KEY, COLUMN_IDS),
  );

  const requestParams = new URLSearchParams({ page: String(page), page_size: String(PAGE_SIZE), window: windowValue });
  if (query) requestParams.set("q", query);
  if (provider) requestParams.set("provider", provider);
  if (model) requestParams.set("model", model);
  if (endpoint) requestParams.set("endpoint", endpoint);
  if (harness) requestParams.set("harness", harness);
  if (observation) requestParams.set("observation", observation);
  for (const key of FACET_PARAMS) {
    const value = searchParams.get(key);
    if (value) requestParams.set(key, value);
  }
  // The list endpoint orders before it windows, so a header sort is a global
  // sort of the window rather than a re-shuffle of the page already loaded.
  const sortParam = searchParams.get("sort") || "";
  if (sortParam) requestParams.set("sort", sortParam);

  const { loading, data, error } = useJSON(apiURL(apiPaths.traces, requestParams), [
    page,
    query,
    provider,
    model,
    endpoint,
    harness,
    observation,
    windowValue,
    facet,
    sortParam,
  ]);

  useEffect(() => {
    setFilters({ query, provider, model, endpoint, harness, observation });
  }, [query, provider, model, endpoint, harness, observation]);

  const items = data?.items ?? [];
  const stats = data?.stats ?? {};

  const writeParams = (mutate) => {
    const next = new URLSearchParams(searchParams);
    mutate(next);
    setSearchParams(next);
  };

  const applyFilters = (event) => {
    event.preventDefault();
    writeParams((next) => {
      next.delete("page");
      setOrDeleteParam(next, "q", filters.query);
      setOrDeleteParam(next, "provider", filters.provider);
      setOrDeleteParam(next, "model", filters.model);
      setOrDeleteParam(next, "endpoint", filters.endpoint);
      setOrDeleteParam(next, "harness", filters.harness);
      setOrDeleteParam(next, "observation", filters.observation);
    });
  };

  const resetFilters = () => {
    setFilters({ query: "", provider: "", model: "", endpoint: "", harness: "", observation: "" });
    writeParams((next) => {
      next.delete("page");
      for (const key of FILTER_KEYS) next.delete(key);
      for (const key of FACET_PARAMS) next.delete(key);
    });
  };

  const setFacet = (nextFacet) => {
    const next = applyFacet(searchParams, nextFacet);
    setSearchParams(next);
  };

  const onSortChange = (next) => {
    writeParams((params) => {
      params.delete("page");
      setOrDeleteParam(params, "sort", formatSortParam(next));
    });
  };

  const setDensity = (next) => {
    writeParams((params) => setOrDeleteParam(params, "density", formatDensityParam(next)));
  };

  const toggleColumn = (columnId) => {
    setColumnVisibility((current) =>
      toggleColumnAndPersist(window.localStorage, TRAFFIC_COLUMNS_KEY, current, COLUMN_IDS, columnId),
    );
  };

  const goToPage = (nextPage) => {
    writeParams((next) => next.set("page", String(nextPage)));
  };

  const openRow = (item) => {
    const id = String(item.id || item.trace_id);
    setActiveId(id);
    setSelected(item);
  };

  const exportCSV = () => {
    const visible = COLUMN_DEFS.filter((column) => columnVisibility[column.id] !== false);
    downloadCSV(
      `trajecta-traces-${page}.csv`,
      visible.map((column) => t(column.labelKey)),
      items.map((item) => visible.map((column) => column.csv(item))),
    );
  };

  /*
   * `?sort=-duration` goes to the API, which orders the whole window before it
   * takes the page, so the arrow means "newest/oldest/fastest/slowest of
   * everything matching", not "of the fifty rows already loaded". The table
   * still receives the same sort so a refetch cannot flicker the order.
   */
  const columns = useMemo(() => {
    const def = (id) => COLUMN_DEFS.find((column) => column.id === id);
    const defs = [
      {
        // The failure marker is a 2px bar plus an icon: the status badge alone
        // would carry the verdict in colour only. It is a real column rather
        // than a row decoration because the table primitive has no per-row hook
        // and this keeps the marker inside the cell that owns it.
        id: "_flag",
        width: "24px",
        header: <span className="sr-only">{t("common.status")}</span>,
        cell: (item) =>
          isFailed(item) ? (
            <span className="flex items-center gap-1" aria-hidden="true">
              <span className="h-4 w-0.5 shrink-0 rounded-pill bg-danger-solid" />
              <AlertTriangle size={11} className="shrink-0 text-danger" />
            </span>
          ) : null,
      },
      {
        id: "time",
        width: def("time").width,
        header: t("live.time"),
        sortable: true,
        sortValue: (item) => item.recorded_at,
        cell: (item) => <span className="text-xs text-muted-foreground tabular-nums">{formatDateTime(item.recorded_at)}</span>,
      },
      {
        id: "endpoint",
        width: def("endpoint").width,
        header: t("live.endpoint"),
        sortable: true,
        sortValue: (item) => item.endpoint || item.operation || "",
        cell: (item) => <Badge>{formatEndpointTag(item.endpoint)}</Badge>,
      },
      {
        id: "model",
        width: def("model").width,
        header: t("requests.model"),
        sortable: true,
        sortValue: (item) => item.model || "",
        cell: (item) => (
          <span className="flex min-w-0 items-center gap-2">
            <strong className="truncate font-medium text-foreground">{item.model || "unknown-model"}</strong>
            <span className="truncate text-xs text-faint">{formatProviderTag(item.provider)}</span>
          </span>
        ),
      },
      {
        id: "status",
        width: def("status").width,
        header: t("common.status"),
        sortable: true,
        sortValue: (item) => Number(item.status_code) || 0,
        cell: (item) => {
          const failed = isFailed(item);
          return <Badge tone={failed ? "danger" : "success"}>{item.status_code ?? "—"}</Badge>;
        },
      },
      {
        id: "duration",
        width: def("duration").width,
        align: "right",
        header: t("live.duration"),
        sortable: true,
        sortValue: (item) => Number(item.duration_ms) || 0,
        cell: (item) => (
          <span className="flex items-center justify-end gap-2">
            <span className={cn("tabular-nums", Number(item.duration_ms) > 5000 && "text-warning")}>{formatDuration(item.duration_ms ?? 0)}</span>
            {item.duration_ms > 0 ? (
              <span
                className="hidden text-data-1 lg:inline-flex"
                title={`${t("metric.ttft")} ${formatDuration(item.ttft_ms ?? 0)} · ${t("live.duration")} ${formatDuration(item.duration_ms ?? 0)}`}
              >
                <Sparkline
                  values={[Number(item.ttft_ms || 0), Math.max(Number(item.duration_ms || 0) - Number(item.ttft_ms || 0), 0)]}
                  width={44}
                  height={14}
                  tone="data"
                  area
                />
              </span>
            ) : null}
          </span>
        ),
      },
      {
        id: "tokens",
        width: def("tokens").width,
        align: "right",
        header: t("common.tokens"),
        sortable: true,
        sortValue: (item) => Number(item.total_tokens) || 0,
        cell: (item) => <span className="tabular-nums">{formatTokenCount(item.total_tokens ?? 0)}</span>,
      },
      {
        id: "session",
        width: def("session").width,
        header: t("traffic.tabSessions"),
        sortable: true,
        sortValue: (item) => item.session_id || "",
        cell: (item) => <span className="truncate font-mono text-xs text-muted-foreground">{item.session_id || "—"}</span>,
      },
    ];
    return defs;
  }, [t]);

  const activeFilterCount =
    FILTER_KEYS.filter((key) => Boolean(searchParams.get(key))).length + (facet === "all" ? 0 : 1);

  return (
    <>
      {error ? (
        <ErrorRegion title={t("requests.loadError")} detail={error} onRetry={refresh} retryLabel={t("common.refresh")} />
      ) : loading && !data ? (
        <LoadingRegion label={t("requests.loading")} rows={1} columns={4} />
      ) : (
      <section className="grid grid-cols-2 gap-3 md:grid-cols-4" aria-label={t("requests.summary")}>
        <MetricTile
          label={t("common.total")}
          value={data ? formatCount(stats.total_request ?? 0) : "—"}
          detail={data ? t("requests.failures", { count: formatCount(stats.failed_request ?? 0) }) : ""}
        />
        <MetricTile
          label={t("common.avgTtft")}
          value={data ? formatDuration(stats.avg_ttft ?? 0) : "—"}
          detail={data ? `${formatCount(stats.avg_ttft ?? 0)} ms` : ""}
        />
        <MetricTile
          label={t("common.tokens")}
          value={data ? formatTokenCount(stats.total_tokens ?? 0) : "—"}
          tone="accent"
          detail={t("common.windowLabel")}
        />
        <MetricTile
          label={t("common.successRate")}
          value={data ? `${Number(stats.success_rate ?? 0).toFixed(1)}%` : "—"}
          tone={(stats.success_rate ?? 0) >= 99 ? "success" : "warning"}
          detail={data ? `${formatCount(stats.success_request ?? 0)} ${t("common.success")}` : ""}
        />
      </section>
      )}

      <Panel
        flush
        className="flex min-h-[420px] flex-col"
        header={
          <span className="flex min-w-0 items-center gap-2">
            <h2 className="truncate text-sm font-semibold text-foreground">{t("requests.recentTitle")}</h2>
            <Badge>{data ? formatCount(data.total ?? 0) : "—"}</Badge>
            <span className="hidden text-xs text-faint lg:inline">{t("requests.keyboardHint")}</span>
          </span>
        }
        actions={
          <>
            <Popover>
              <PopoverTrigger asChild>
                <Button variant="ghost" size="sm" aria-label={t("requests.filter")}>
                  <Filter size={13} aria-hidden="true" />
                  {t("requests.filter")}
                  {activeFilterCount ? <Badge tone="accent">{activeFilterCount}</Badge> : null}
                </Button>
              </PopoverTrigger>
              <PopoverContent align="end" className="w-80">
                <form className="flex flex-col gap-2" onSubmit={applyFilters}>
                  <div className="relative">
                    <Search size={13} aria-hidden="true" className="pointer-events-none absolute top-1/2 left-2.5 -translate-y-1/2 text-faint" />
                    <Input
                      className="pl-7"
                      type="search"
                      placeholder={t("requests.search")}
                      aria-label={t("requests.search")}
                      value={filters.query}
                      onChange={(event) => setFilters((current) => ({ ...current, query: event.target.value }))}
                    />
                  </div>
                  <Input
                    type="text"
                    placeholder={t("sessions.provider")}
                    aria-label={t("sessions.provider")}
                    value={filters.provider}
                    onChange={(event) => setFilters((current) => ({ ...current, provider: event.target.value }))}
                  />
                  <Input
                    type="text"
                    placeholder={t("sessions.model")}
                    aria-label={t("sessions.model")}
                    value={filters.model}
                    onChange={(event) => setFilters((current) => ({ ...current, model: event.target.value }))}
                  />
                  <Input
                    type="text"
                    placeholder={t("requests.endpointPlaceholder")}
                    aria-label={t("common.endpoint")}
                    value={filters.endpoint}
                    onChange={(event) => setFilters((current) => ({ ...current, endpoint: event.target.value }))}
                  />
                  <Input
                    type="text"
                    placeholder={t("requests.harnessPlaceholder")}
                    aria-label={t("requests.harness")}
                    list="harness-suggestions"
                    value={filters.harness}
                    onChange={(event) => setFilters((current) => ({ ...current, harness: event.target.value }))}
                  />
                  <datalist id="harness-suggestions">
                    {KNOWN_HARNESS_IDS.map((id) => (
                      <option key={id} value={id} />
                    ))}
                  </datalist>
                  <select
                    className="h-8 rounded-md border border-border bg-input px-2 text-sm text-foreground outline-none focus-visible:ring-2 focus-visible:ring-ring"
                    value={filters.observation}
                    onChange={(event) => setFilters((current) => ({ ...current, observation: event.target.value }))}
                    aria-label={t("requests.observationStatus")}
                  >
                    {OBSERVATION_OPTIONS.map((value) => (
                      <option key={value || "all"} value={value}>
                        {value ? t(OBSERVATION_LABEL[value]) : t("requests.allObservations")}
                      </option>
                    ))}
                  </select>
                  <div className="flex items-center justify-end gap-2 pt-1">
                    <Button variant="ghost" size="sm" type="button" onClick={resetFilters}>
                      {t("common.reset")}
                    </Button>
                    <Button variant="primary" size="sm" type="submit">
                      {t("common.apply")}
                    </Button>
                  </div>
                </form>
              </PopoverContent>
            </Popover>

            <Popover>
              <PopoverTrigger asChild>
                <Button variant="ghost" size="sm">
                  <Columns3 size={13} aria-hidden="true" />
                  {t("requests.columns")}
                </Button>
              </PopoverTrigger>
              <PopoverContent align="end" className="w-56 p-2">
                <p className="px-2 py-1 text-label font-semibold tracking-[0.08em] text-faint uppercase">{t("requests.columns")}</p>
                <ul className="space-y-0.5">
                  {COLUMN_DEFS.map((column) => (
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

            <Button variant="ghost" size="sm" onClick={exportCSV} disabled={items.length === 0}>
              <Download size={13} aria-hidden="true" />
              {t("requests.export")}
            </Button>

          </>
        }
      >
        <div className="flex flex-wrap items-center gap-2 border-b border-border-subtle px-3 py-2" role="group" aria-label={t("requests.facets")}>
          <span className="inline-flex items-center gap-1 text-label text-faint uppercase">
            <Filter size={12} aria-hidden="true" />
            {t("requests.facets")}
          </span>
          {TRAFFIC_FACETS.map((id) => {
            const active = facet === id;
            return (
              <button
                key={id}
                type="button"
                aria-pressed={active}
                onClick={() => setFacet(active ? "all" : id)}
                className={cn(
                  "cursor-pointer rounded-pill border px-2 py-0.5 text-xs transition-colors outline-none focus-visible:ring-2 focus-visible:ring-ring",
                  active
                    ? "border-brand-border bg-brand-soft text-brand-strong"
                    : "border-border-subtle text-muted-foreground hover:border-border-strong hover:text-foreground",
                )}
              >
                {t(FACET_LABEL[id])}
              </button>
            );
          })}
          {activeFilterCount ? (
            <Button variant="subtle" size="sm" onClick={resetFilters}>
              {t("requests.clearFilters")}
            </Button>
          ) : null}
        </div>

        {error ? (
          <div className="p-4">
            <ErrorRegion
              title={t("requests.loadError")}
              detail={error}
              onRetry={refresh}
              retryLabel={t("common.refresh")}
            />
          </div>
        ) : loading && !data ? (
          <LoadingRegion label={t("requests.loading")} rows={8} columns={7} />
        ) : (
          <div className="min-h-0 flex-1 p-3">
            <DataTable
              className="h-[calc(100dvh-420px)] min-h-[280px]"
              ariaLabel={t("requests.recentTitle")}
              columns={columns}
              rows={items}
              density={density}
              sort={sort}
              onSortChange={onSortChange}
              columnVisibility={columnVisibility}
              selectedId={activeId}
              getRowId={(item) => String(item.id || item.trace_id)}
              onRowClick={openRow}
              empty={<EmptyState title={t("requests.noFound")} detail={t("requests.noFoundDetail")} compact />}
            />
          </div>
        )}

        <div className="flex shrink-0 flex-wrap items-center justify-between gap-2 border-t border-border-subtle px-3 py-2">
          <span className="text-xs text-faint tabular-nums">
            {data ? t("common.pageXOfY", { page: data.page ?? page, pages: Math.max(data.total_pages ?? 1, 1) }) : ""}
          </span>
          <Pager page={data?.page ?? page} totalPages={Math.max(data?.total_pages ?? 1, 1)} onChange={goToPage} />
        </div>
      </Panel>

      <Sheet
        open={Boolean(selected)}
        onOpenChange={(open) => {
          if (!open) setSelected(null);
        }}
      >
        <SheetContent title={selected ? selected.model || "trace" : ""} closeLabel={t("common.close")}>
        {selected ? (
          <>
            <SheetSection>
              <SheetSectionTitle>{t("requests.inspector")}</SheetSectionTitle>
              <dl className="grid grid-cols-2 gap-x-4 gap-y-2 text-sm">
                <dt className="text-faint">{t("common.status")}</dt>
                <dd>
                  <Badge tone={isFailed(selected) ? "danger" : "success"}>{selected.status_code ?? "—"}</Badge>
                </dd>
                <dt className="text-faint">{t("live.duration")}</dt>
                <dd className="tabular-nums">{formatDuration(selected.duration_ms ?? 0)}</dd>
                <dt className="text-faint">{t("common.avgTtft")}</dt>
                <dd className="tabular-nums">{formatDuration(selected.ttft_ms ?? 0)}</dd>
                <dt className="text-faint">{t("common.tokens")}</dt>
                <dd className="tabular-nums">{formatTokenCount(selected.total_tokens ?? 0)}</dd>
                <dt className="text-faint">{t("live.endpoint")}</dt>
                <dd>{formatEndpointTag(selected.endpoint)}</dd>
                <dt className="text-faint">{t("nav.providers")}</dt>
                <dd>{formatProviderTag(selected.provider)}</dd>
                <dt className="text-faint">{t("traffic.tabSessions")}</dt>
                <dd className="truncate font-mono text-xs">{selected.session_id || "—"}</dd>
                {selected.client_harness_name ? (
                  <>
                    <dt className="text-faint">{t("requests.harness")}</dt>
                    <dd className="truncate">{selected.client_harness_name}</dd>
                  </>
                ) : null}
                <dt className="text-faint">{t("live.time")}</dt>
                <dd className="tabular-nums">{formatDateTime(selected.recorded_at)}</dd>
                {selected.error ? (
                  <>
                    <dt className="text-faint">{t("requests.failureReason")}</dt>
                    <dd className="break-words text-danger">{selected.error}</dd>
                  </>
                ) : null}
              </dl>
            </SheetSection>
            <SheetSection>
              <SheetSectionTitle>{t("common.trace")}</SheetSectionTitle>
              <p className="font-mono text-xs break-all text-muted-foreground">{selected.trace_id || selected.id}</p>
              <div className="mt-3 flex flex-wrap gap-2">
                <Button
                  variant="primary"
                  size="sm"
                  onClick={() => navigate(buildTraceLink(selected.trace_id || selected.id, "requests"))}
                >
                  {t("requests.openTrace")}
                </Button>
                <Button
                  variant="ghost"
                  size="sm"
                  onClick={async () => {
                    const ok = await copyText(String(selected.trace_id || selected.id || ""));
                    if (ok) toast.success(t("common.copied"));
                    else toast.error(t("common.copyFailed"));
                  }}
                >
                  {t("common.copy")}
                </Button>
                {selected.session_id ? (
                  <Button variant="ghost" size="sm" onClick={() => navigate(`/sessions/${encodeURIComponent(selected.session_id)}`)}>
                    {t("requests.viewSession")}
                  </Button>
                ) : null}
              </div>
            </SheetSection>
          </>
        ) : null}
        </SheetContent>
      </Sheet>
    </>
  );
}
