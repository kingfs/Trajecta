import React, { useEffect, useMemo, useState } from "react";
import { useNavigate, useSearchParams } from "react-router-dom";
import { toast } from "sonner";
import { Columns3, Download, Filter, Search, X } from "lucide-react";
import { Button } from "../../components/ui/button";
import { Input } from "../../components/ui/input";
import { Badge } from "../../components/ui/badge";
import { DataTable } from "../../components/ui/data-table";
import { MetricTile } from "../../components/ui/metric-tile";
import { Popover, PopoverContent, PopoverTrigger } from "../../components/ui/popover";
import { SegmentedControl, SegmentedControlItem } from "../../components/ui/segmented-control";
import { Sheet, SheetContent, SheetSection, SheetSectionTitle } from "../../components/ui/sheet";
import { Panel } from "../../components/ui/surface";
import { ErrorRegion, LoadingRegion } from "../../components/ui/states";
import { EmptyState } from "../../components/common/EmptyState";
import { Pager } from "../../components/common/Pager";
import { useJSON } from "../../hooks/useJSON";
import { useRefresh } from "../../hooks/useRefresh";
import { useI18n } from "../../lib/i18n";
import { apiPaths, apiURL } from "../../lib/api";
import { copyText } from "../../lib/clipboard";
import {
  formatDateTime,
  formatDuration,
  formatProviderTag,
  formatTokenCount,
  normalizeListWindow,
  projectName,
  setOrDeleteParam,
  summarizeSessionItems,
} from "../../lib/monitor";
import { cn } from "../../lib/utils";
import {
  DENSITY_COMPACT,
  DENSITY_COMFORTABLE,
  SESSIONS_COLUMNS_KEY,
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
 * 流量 → 会话.
 *
 * A session is a group of requests, so this is the same table idiom as 请求 with
 * different columns and a different inspector: the row keeps the list in place
 * while the drawer answers "which project, which models, how did it go". The URL
 * carries page, filters, sort and row density, exactly like the requests tab, so
 * switching tabs keeps the reading position and a link is shareable.
 */
const PAGE_SIZE = 50;

const COLUMN_DEFS = [
  { id: "session", labelKey: "traffic.tabSessions", sortable: true, width: "minmax(0,1.5fr)", csv: (item) => item.session_id },
  { id: "project", labelKey: "projects.title", sortable: true, width: "minmax(0,1fr)", csv: (item) => item.project?.root || "" },
  { id: "model", labelKey: "requests.model", sortable: true, width: "minmax(0,1fr)", csv: (item) => item.last_model || "" },
  { id: "requests", labelKey: "common.requests", sortable: true, width: "96px", csv: (item) => item.request_count ?? 0 },
  { id: "success", labelKey: "common.successRate", sortable: true, width: "96px", csv: (item) => item.success_rate ?? 0 },
  { id: "duration", labelKey: "sessions.duration", sortable: true, width: "112px", csv: (item) => item.total_duration_ms ?? 0 },
  { id: "tokens", labelKey: "common.tokens", sortable: true, width: "104px", csv: (item) => item.total_tokens ?? 0 },
  { id: "lastSeen", labelKey: "sessions.last", sortable: true, width: "148px", csv: (item) => item.last_seen || "" },
];

const COLUMN_IDS = COLUMN_DEFS.map((column) => column.id);
const FILTER_KEYS = ["q", "provider", "model"];

export function SessionsPanel() {
  const { t } = useI18n();
  const navigate = useNavigate();
  const refresh = useRefresh();
  const [searchParams, setSearchParams] = useSearchParams();
  const page = parsePageParam(searchParams.get("page"));
  const query = searchParams.get("q") || "";
  const provider = searchParams.get("provider") || "";
  const model = searchParams.get("model") || "";
  // The project filter is set by the project list and survives a tab switch like
  // every other query parameter; it is not a text filter, so it gets its own chip.
  const project = searchParams.get("project") || "";
  const windowValue = normalizeListWindow(searchParams.get("window"));
  const sort = sanitizeSort(parseSortParam(searchParams.get("sort")), COLUMN_IDS);
  const density = parseDensityParam(searchParams.get("density"));

  const [filters, setFilters] = useState({ query, provider, model });
  const [selected, setSelected] = useState(null);
  const [activeId, setActiveId] = useState("");
  const [columnVisibility, setColumnVisibility] = useState(() =>
    readColumnVisibility(window.localStorage, SESSIONS_COLUMNS_KEY, COLUMN_IDS),
  );

  const requestParams = new URLSearchParams({ page: String(page), page_size: String(PAGE_SIZE), window: windowValue });
  if (query) requestParams.set("q", query);
  if (provider) requestParams.set("provider", provider);
  if (model) requestParams.set("model", model);
  if (project) requestParams.set("project", project);

  const { loading, data, error } = useJSON(apiURL(apiPaths.sessions, requestParams), [
    page,
    query,
    provider,
    model,
    project,
    windowValue,
  ]);

  useEffect(() => {
    setFilters({ query, provider, model });
  }, [query, provider, model]);

  const items = data?.items ?? [];
  const sessionStats = summarizeSessionItems(items);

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
    });
  };

  const resetFilters = () => {
    setFilters({ query: "", provider: "", model: "" });
    writeParams((next) => {
      next.delete("page");
      for (const key of FILTER_KEYS) next.delete(key);
    });
  };

  const clearProject = () => {
    writeParams((next) => {
      next.delete("project");
      next.delete("page");
    });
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
      toggleColumnAndPersist(window.localStorage, SESSIONS_COLUMNS_KEY, current, COLUMN_IDS, columnId),
    );
  };

  const goToPage = (nextPage) => writeParams((next) => next.set("page", String(nextPage)));

  const openRow = (item) => {
    setActiveId(item.session_id);
    setSelected(item);
  };

  const exportCSV = () => {
    const visible = COLUMN_DEFS.filter((column) => columnVisibility[column.id] !== false);
    downloadCSV(
      `trajecta-sessions-${page}.csv`,
      visible.map((column) => t(column.labelKey)),
      items.map((item) => visible.map((column) => column.csv(item))),
    );
  };

  const columns = useMemo(
    () => [
      {
        id: "session",
        width: COLUMN_DEFS[0].width,
        header: t("traffic.tabSessions"),
        sortable: true,
        sortValue: (item) => item.session_id || "",
        cell: (item) => (
          <span className="flex min-w-0 flex-col">
            <strong className="truncate font-mono text-xs font-medium text-foreground">{item.session_id}</strong>
            <span className="flex items-center gap-1">
              <Badge tone="accent">{item.session_source || "session"}</Badge>
            </span>
          </span>
        ),
      },
      {
        id: "project",
        width: COLUMN_DEFS[1].width,
        header: t("projects.title"),
        sortable: true,
        sortValue: (item) => item.project?.root || "",
        cell: (item) =>
          item.project ? (
            <span className="truncate font-mono text-xs text-muted-foreground" title={item.project.root}>
              {projectName(item.project.root)}
            </span>
          ) : (
            <span className="text-xs text-faint">{t("sessions.noProject")}</span>
          ),
      },
      {
        id: "model",
        width: COLUMN_DEFS[2].width,
        header: t("requests.model"),
        sortable: true,
        sortValue: (item) => item.last_model || "",
        cell: (item) => (
          <span className="flex min-w-0 items-center gap-2">
            <strong className="truncate font-medium text-foreground">{item.last_model || "unknown-model"}</strong>
            {(item.providers || []).slice(0, 1).map((entry) => (
              <span key={entry} className="truncate text-xs text-faint">
                {formatProviderTag(entry)}
              </span>
            ))}
          </span>
        ),
      },
      {
        id: "requests",
        width: COLUMN_DEFS[3].width,
        align: "right",
        header: t("common.requests"),
        sortable: true,
        sortValue: (item) => Number(item.request_count) || 0,
        cell: (item) => (
          <span className="flex flex-col items-end leading-tight">
            <strong className="tabular-nums">{item.request_count}</strong>
            <span className="text-xs text-faint">
              {t("sessions.streams")} {item.stream_count || 0}
            </span>
          </span>
        ),
      },
      {
        id: "success",
        width: COLUMN_DEFS[4].width,
        align: "right",
        header: t("common.successRate"),
        sortable: true,
        sortValue: (item) => Number(item.success_rate) || 0,
        cell: (item) => {
          const rate = Number(item.success_rate ?? 0);
          return <Badge tone={item.failed_request > 0 ? "danger" : "success"}>{rate.toFixed(1)}%</Badge>;
        },
      },
      {
        id: "duration",
        width: COLUMN_DEFS[5].width,
        align: "right",
        header: t("sessions.duration"),
        sortable: true,
        sortValue: (item) => Number(item.total_duration_ms) || 0,
        cell: (item) => <span className="tabular-nums">{formatDuration(item.total_duration_ms ?? 0)}</span>,
      },
      {
        id: "tokens",
        width: COLUMN_DEFS[6].width,
        align: "right",
        header: t("common.tokens"),
        sortable: true,
        sortValue: (item) => Number(item.total_tokens) || 0,
        cell: (item) => <span className="tabular-nums">{formatTokenCount(item.total_tokens ?? 0)}</span>,
      },
      {
        id: "lastSeen",
        width: COLUMN_DEFS[7].width,
        header: t("sessions.last"),
        sortable: true,
        sortValue: (item) => item.last_seen || "",
        cell: (item) => <span className="text-xs text-muted-foreground tabular-nums">{formatDateTime(item.last_seen)}</span>,
      },
    ],
    [t],
  );

  const activeFilterCount = FILTER_KEYS.filter((key) => Boolean(searchParams.get(key))).length + (project ? 1 : 0);

  return (
    <>
      {error ? (
        <ErrorRegion title={t("sessions.loadError")} detail={error} onRetry={refresh} retryLabel={t("common.refresh")} />
      ) : loading && !data ? (
        <LoadingRegion label={t("sessions.loading")} rows={1} columns={4} />
      ) : (
      <section className="grid grid-cols-2 gap-3 md:grid-cols-4" aria-label={t("sessions.title")}>
        <MetricTile label={t("sessions.title")} value={data ? formatTokenCount(sessionStats.totalSessions) : "—"} />
        <MetricTile label={`${t("sessions.recentTitle")} · ${t("common.requests")}`} value={data ? formatTokenCount(sessionStats.totalRequests) : "—"} />
        <MetricTile label={`${t("sessions.recentTitle")} · ${t("common.tokens")}`} value={data ? formatTokenCount(sessionStats.totalTokens) : "—"} tone="accent" />
        <MetricTile
          label={`${t("sessions.recentTitle")} · ${t("sessions.avgSuccess")}`}
          value={data ? `${sessionStats.avgSuccessRate.toFixed(1)}%` : "—"}
          tone={sessionStats.avgSuccessRate >= 99 ? "success" : "warning"}
        />
      </section>
      )}
      <p className="text-xs text-faint">{t("sessions.pageScope")}</p>

      <Panel
        flush
        className="flex min-h-[420px] flex-col"
        header={
          <span className="flex min-w-0 items-center gap-2">
            <h2 className="truncate text-sm font-semibold text-foreground">{t("sessions.recentTitle")}</h2>
            <Badge>{data ? formatTokenCount(data.total ?? 0) : "—"}</Badge>
            {project ? (
              <Badge tone="accent" title={project}>
                <span className="max-w-[16rem] truncate font-mono">{project}</span>
                <button
                  type="button"
                  className="cursor-pointer rounded-pill outline-none focus-visible:ring-2 focus-visible:ring-ring"
                  onClick={clearProject}
                  aria-label={t("projects.clearFilter")}
                >
                  <X size={11} aria-hidden="true" />
                </button>
              </Badge>
            ) : null}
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
                      placeholder={t("sessions.search")}
                      aria-label={t("sessions.search")}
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
        {error ? (
          <div className="p-4">
            <ErrorRegion title={t("sessions.loadError")} detail={error} onRetry={refresh} retryLabel={t("common.refresh")} />
          </div>
        ) : loading && !data ? (
          <LoadingRegion label={t("sessions.loading")} rows={8} columns={6} />
        ) : (
          <div className="min-h-0 flex-1 p-3">
            <DataTable
              className="h-[calc(100dvh-430px)] min-h-[280px]"
              ariaLabel={t("sessions.recentTitle")}
              columns={columns}
              rows={items}
              density={density}
              sort={sort}
              onSortChange={onSortChange}
              columnVisibility={columnVisibility}
              selectedId={activeId}
              getRowId={(item) => item.session_id}
              onRowClick={openRow}
              empty={<EmptyState title={t("sessions.noFound")} detail={t("sessions.noFoundDetail")} compact />}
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
        <SheetContent title={selected ? selected.session_id : ""} closeLabel={t("common.close")}>
        {selected ? (
          <>
            <SheetSection>
              <SheetSectionTitle>{t("sessions.title")}</SheetSectionTitle>
              <dl className="grid grid-cols-2 gap-x-4 gap-y-2 text-sm">
                <dt className="text-faint">{t("common.source")}</dt>
                <dd>{selected.session_source || "session"}</dd>
                <dt className="text-faint">{t("sessions.last")}</dt>
                <dd className="tabular-nums">{formatDateTime(selected.last_seen)}</dd>
                <dt className="text-faint">{t("common.requests")}</dt>
                <dd className="tabular-nums">{formatTokenCount(selected.request_count ?? 0)}</dd>
                <dt className="text-faint">{t("sessions.streams")}</dt>
                <dd className="tabular-nums">{formatTokenCount(selected.stream_count ?? 0)}</dd>
                <dt className="text-faint">{t("common.failed")}</dt>
                <dd className={cn("tabular-nums", selected.failed_request > 0 && "text-danger")}>{selected.failed_request ?? 0}</dd>
                <dt className="text-faint">{t("common.successRate")}</dt>
                <dd className="tabular-nums">{Number(selected.success_rate ?? 0).toFixed(1)}%</dd>
                <dt className="text-faint">{t("common.avgTtft")}</dt>
                <dd className="tabular-nums">{formatDuration(selected.avg_ttft ?? 0)}</dd>
                <dt className="text-faint">{t("sessions.duration")}</dt>
                <dd className="tabular-nums">{formatDuration(selected.total_duration_ms ?? 0)}</dd>
                <dt className="text-faint">{t("common.tokens")}</dt>
                <dd className="tabular-nums">{formatTokenCount(selected.total_tokens ?? 0)}</dd>
              </dl>
            </SheetSection>
            {selected.project ? (
              <SheetSection>
                <SheetSectionTitle>{t("projects.title")}</SheetSectionTitle>
                <p className="font-mono text-xs break-all text-muted-foreground">{selected.project.root}</p>
                <div className="mt-2 flex flex-wrap gap-1">
                  {(selected.providers || []).map((entry) => (
                    <Badge key={entry}>{formatProviderTag(entry)}</Badge>
                  ))}
                </div>
              </SheetSection>
            ) : null}
            <SheetSection>
              <SheetSectionTitle>{t("common.session")}</SheetSectionTitle>
              <p className="font-mono text-xs break-all text-muted-foreground">{selected.session_id}</p>
              <div className="mt-3 flex flex-wrap gap-2">
                <Button variant="primary" size="sm" onClick={() => navigate(`/sessions/${encodeURIComponent(selected.session_id)}`)}>
                  {t("requests.viewSession")}
                </Button>
                <Button
                  variant="ghost"
                  size="sm"
                  onClick={async () => {
                    const ok = await copyText(String(selected.session_id || ""));
                    if (ok) toast.success(t("common.copied"));
                    else toast.error(t("common.copyFailed"));
                  }}
                >
                  {t("common.copy")}
                </Button>
              </div>
            </SheetSection>
          </>
        ) : null}
        </SheetContent>
      </Sheet>
    </>
  );
}
