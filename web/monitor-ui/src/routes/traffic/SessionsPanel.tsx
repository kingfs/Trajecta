import { type FormEvent, useEffect, useState } from "react";
import { useSearchParams } from "react-router-dom";
import { DataPagination as Pager } from "@/components/patterns/data-pagination";
import { EmptyState } from "@/components/patterns/empty-state";
import { ErrorState } from "@/components/patterns/error-state";
import { FilterField } from "@/components/patterns/filter-bar";
import { Panel } from "@/components/patterns/panel";
import { Stat, StatStrip } from "@/components/patterns/stat-strip";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { RequestsFilters } from "@/features/traffic/RequestsFilters";
import { SessionsTable } from "@/features/traffic/SessionsTable";
import { useJSON } from "@/hooks/useJSON";
import { useRefresh } from "@/hooks/useRefresh";
import { apiPaths, apiURL } from "@/lib/api";
import { type SessionList as SessionListData, sessionListSchema } from "@/lib/api/schemas";
import { useI18n } from "@/lib/i18n";
import { formatRawNumber, formatTokenCount, normalizeListWindow, setOrDeleteParam, summarizeSessionItems } from "@/lib/monitor";

const PAGE_SIZE = 50;

/*
 * Sessions as the new table: the summary strip still covers the current page
 * (and says so), the project chip is still set by the project list and
 * survives a tab switch, and the text filters keep applying through the same
 * URL parameters (`q`/`provider`/`model`).
 */
const MUTED = "text-xs leading-relaxed text-muted-foreground";
const FILTER_BAR = "filter-bar mb-0 flex flex-wrap items-end gap-3";

type FilterState = {
  query: string;
  provider: string;
  model: string;
};

export function SessionsPanel() {
  const { t } = useI18n();
  const refresh = useRefresh();
  const [searchParams, setSearchParams] = useSearchParams();
  const page = Math.max(1, Number.parseInt(searchParams.get("page") || "1", 10) || 1);
  const query = searchParams.get("q") || "";
  const provider = searchParams.get("provider") || "";
  const model = searchParams.get("model") || "";
  // The project filter is set by the project list (and survives a tab switch
  // like every other query parameter); it is not one of the text filters, so it
  // has its own chip and its own clear action.
  const project = searchParams.get("project") || "";
  const windowValue = normalizeListWindow(searchParams.get("window") ?? undefined);
  const [filters, setFilters] = useState<FilterState>({ query, provider, model });
  const requestParams = new URLSearchParams({
    page: String(page),
    page_size: String(PAGE_SIZE),
  });
  if (query) {
    requestParams.set("q", query);
  }
  if (provider) {
    requestParams.set("provider", provider);
  }
  if (model) {
    requestParams.set("model", model);
  }
  if (project) {
    requestParams.set("project", project);
  }
  requestParams.set("window", windowValue);
  const { loading, data, error } = useJSON<SessionListData>(
    apiURL(apiPaths.sessions, requestParams),
    [page, query, provider, model, project, windowValue],
    { schema: sessionListSchema },
  );

  useEffect(() => {
    setFilters({ query, provider, model });
  }, [query, provider, model]);

  const items = data?.items ?? [];
  const sessionStats = summarizeSessionItems(items);
  const activeFilters = [
    { key: "q", label: t("common.search"), value: query },
    { key: "provider", label: t("sessions.provider"), value: provider },
    { key: "model", label: t("common.model"), value: model },
  ].filter((filter) => filter.value !== "");
  const goToPage = (nextPage: number) => {
    const next = new URLSearchParams(searchParams);
    next.set("page", String(nextPage));
    setSearchParams(next);
  };
  const removeFilter = (key: string) => {
    const next = new URLSearchParams(searchParams);
    next.delete(key);
    next.delete("page");
    setSearchParams(next);
  };
  const clearFilters = () => {
    const next = new URLSearchParams(searchParams);
    for (const key of ["q", "provider", "model"]) {
      next.delete(key);
    }
    next.delete("page");
    setSearchParams(next);
  };
  const clearAllFilters = () => {
    const next = new URLSearchParams(searchParams);
    for (const key of ["q", "provider", "model", "project"]) {
      next.delete(key);
    }
    next.delete("page");
    setSearchParams(next);
  };
  const applyFilters = (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    const next = new URLSearchParams(searchParams);
    next.set("page", "1");
    setOrDeleteParam(next, "q", filters.query);
    setOrDeleteParam(next, "provider", filters.provider);
    setOrDeleteParam(next, "model", filters.model);
    setSearchParams(next);
  };
  const clearProject = () => {
    const next = new URLSearchParams(searchParams);
    next.delete("project");
    next.set("page", "1");
    setSearchParams(next);
  };
  const resetFilters = () => {
    setFilters({ query: "", provider: "", model: "" });
    clearFilters();
  };
  const hasActiveFilters = activeFilters.length > 0 || Boolean(project);

  return (
    <>
      <StatStrip className="mb-0">
        <Stat label={t("sessions.title")} value={sessionStats.totalSessions} />
        <Stat label={`${t("sessions.recentTitle")} · ${t("common.requests")}`} value={sessionStats.totalRequests} />
        <Stat
          label={`${t("sessions.recentTitle")} · ${t("common.tokens")}`}
          value={formatTokenCount(sessionStats.totalTokens)}
          title={formatRawNumber(sessionStats.totalTokens)}
          tone="warning"
        />
        <Stat
          label={`${t("sessions.recentTitle")} · ${t("sessions.avgSuccess")}`}
          value={`${sessionStats.avgSuccessRate.toFixed(1)}%`}
          tone="success"
        />
      </StatStrip>
      <p className={`${MUTED} system-note m-0`}>{t("sessions.pageScope")}</p>

      <Panel
        className="mb-0"
        title={
          <>
            <h2 className="text-base font-semibold tracking-[-0.01em] text-foreground">{t("sessions.recentTitle")}</h2>
            {project ? (
              <div className="filter-chip-row mt-2 flex flex-wrap items-center gap-2">
                <span
                  className="filter-chip inline-flex max-w-full min-w-0 items-center gap-2 rounded-md border border-border-subtle bg-secondary py-1 pr-1 pl-2.5 text-xs font-normal text-foreground"
                  title={t("projects.filteredBy")}
                >
                  <span className="mono min-w-0 truncate font-mono text-xs">{project}</span>
                  <button
                    type="button"
                    className="filter-chip-clear grid size-4 shrink-0 cursor-pointer place-items-center rounded-sm border-0 bg-transparent p-0 text-sm leading-none text-faint outline-none hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring"
                    onClick={clearProject}
                    aria-label={t("projects.clearFilter")}
                  >
                    ×
                  </button>
                </span>
              </div>
            ) : null}
          </>
        }
        actions={
          <Pager page={data?.page ?? page} totalPages={Math.max(data?.total_pages ?? 1, 1)} total={data?.total} onChange={goToPage} />
        }
      >
        <form className={FILTER_BAR} onSubmit={applyFilters}>
          <FilterField label={t("sessions.search")}>
            {({ id }) => (
              <Input
                id={id}
                className="min-w-[260px]"
                type="search"
                placeholder={t("sessions.search")}
                value={filters.query}
                onChange={(event) => setFilters((current) => ({ ...current, query: event.target.value }))}
              />
            )}
          </FilterField>
          <FilterField label={t("sessions.provider")}>
            {({ id }) => (
              <Input
                id={id}
                className="min-w-[180px]"
                type="text"
                placeholder={t("sessions.provider")}
                value={filters.provider}
                onChange={(event) => setFilters((current) => ({ ...current, provider: event.target.value }))}
              />
            )}
          </FilterField>
          <FilterField label={t("sessions.model")}>
            {({ id }) => (
              <Input
                id={id}
                className="min-w-[180px]"
                type="text"
                placeholder={t("sessions.model")}
                value={filters.model}
                onChange={(event) => setFilters((current) => ({ ...current, model: event.target.value }))}
              />
            )}
          </FilterField>
          <Button variant="ghost" type="submit">
            {t("common.apply")}
          </Button>
          <Button variant="ghost" type="button" onClick={resetFilters}>
            {t("common.reset")}
          </Button>
        </form>

        <RequestsFilters filters={activeFilters} onRemove={removeFilter} onClear={clearFilters} />

        {error ? <ErrorState title={t("sessions.loadError")} message={error} onRetry={refresh} /> : null}
        {loading && !data ? <EmptyState title={t("sessions.loading")} detail={t("sessions.loadingDetail")} /> : null}
        {!error ? (
          <SessionsTable
            items={items}
            loading={loading}
            emptyAction={
              hasActiveFilters ? (
                <Button variant="primary" className="min-h-11" onClick={clearAllFilters}>
                  {t("common.clearFilters")}
                </Button>
              ) : undefined
            }
          />
        ) : null}
      </Panel>
    </>
  );
}
