import { type FormEvent, useEffect, useState } from "react";
import { useSearchParams } from "react-router-dom";
import { useUiVariant } from "@/app/featureFlags";
import { SessionList } from "@/components/monitor/SessionList";
import { DataPagination as Pager } from "@/components/patterns/data-pagination";
import { EmptyState } from "@/components/patterns/empty-state";
import { Panel } from "@/components/patterns/panel";
import { Stat, StatStrip } from "@/components/patterns/stat-strip";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { SessionsTable } from "@/features/traffic/SessionsTable";
import { useJSON } from "@/hooks/useJSON";
import { apiPaths, apiURL } from "@/lib/api";
import { type SessionList as SessionListData, sessionListSchema } from "@/lib/api/schemas";
import { useI18n } from "@/lib/i18n";
import { formatRawNumber, formatTokenCount, normalizeListWindow, summarizeSessionItems } from "@/lib/monitor";

import { setUrlParam } from "@/lib/url/param";

const PAGE_SIZE = 50;

/*
 * The frame does not clip: the session list inside keeps a sticky column head,
 * and an `overflow-hidden` ancestor would turn that into a scroll container the
 * head sticks to instead of the viewport. `filter-bar`/`filter-chip` stay on
 * their elements: they are the smoke suite's hooks.
 */
const MUTED = "text-xs leading-relaxed text-muted-foreground";
const FILTER_BAR = "filter-bar mb-0 flex flex-wrap items-end gap-3";

type FilterState = {
  query: string;
  provider: string;
  model: string;
};

export function SessionsPanel() {
  const uiVariant = useUiVariant();
  const { t } = useI18n();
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
  const goToPage = (nextPage: number) => {
    const next = new URLSearchParams(searchParams);
    next.set("page", String(nextPage));
    setSearchParams(next);
  };
  const applyFilters = (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    const next = new URLSearchParams(searchParams);
    next.set("page", "1");
    setUrlParam(next, "q", filters.query);
    setUrlParam(next, "provider", filters.provider);
    setUrlParam(next, "model", filters.model);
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
    const next = new URLSearchParams(searchParams);
    next.set("page", "1");
    next.delete("q");
    next.delete("provider");
    next.delete("model");
    setSearchParams(next);
  };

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
                  className="filter-chip inline-flex max-w-full min-w-0 items-center gap-2 rounded-md border border-border-subtle bg-secondary py-1 pr-1 pl-2.5 text-xs text-foreground"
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
        actions={<Pager page={data?.page ?? page} totalPages={Math.max(data?.total_pages ?? 1, 1)} onChange={goToPage} />}
      >
        <form className={FILTER_BAR} onSubmit={applyFilters}>
          <Input
            className="min-w-[260px]"
            type="search"
            placeholder={t("sessions.search")}
            value={filters.query}
            onChange={(event) => setFilters((current) => ({ ...current, query: event.target.value }))}
          />
          <Input
            className="min-w-[180px]"
            type="text"
            placeholder={t("sessions.provider")}
            value={filters.provider}
            onChange={(event) => setFilters((current) => ({ ...current, provider: event.target.value }))}
          />
          <Input
            className="min-w-[180px]"
            type="text"
            placeholder={t("sessions.model")}
            value={filters.model}
            onChange={(event) => setFilters((current) => ({ ...current, model: event.target.value }))}
          />
          <Button variant="ghost" type="submit">
            {t("common.apply")}
          </Button>
          <Button variant="ghost" type="button" onClick={resetFilters}>
            {t("common.reset")}
          </Button>
        </form>

        {error ? <EmptyState title={t("sessions.loadError")} detail={error} tone="danger" /> : null}
        {loading && !data ? <EmptyState title={t("sessions.loading")} detail={t("sessions.loadingDetail")} /> : null}

        {uiVariant === "next" ? (
          <SessionsTable
            items={items}
            page={data?.page ?? page}
            pageSize={data?.page_size ?? PAGE_SIZE}
            total={data?.total ?? 0}
            onPage={goToPage}
          />
        ) : (
          <SessionList items={items} />
        )}
      </Panel>
    </>
  );
}
