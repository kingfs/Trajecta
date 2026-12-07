import { type FormEvent, useEffect, useState } from "react";
import { useSearchParams } from "react-router-dom";
import { SessionList } from "@/components/monitor/SessionList";
import { DataPagination as Pager } from "@/components/patterns/data-pagination";
import { StatCard } from "@/components/patterns/display";
import { EmptyState } from "@/components/patterns/empty-state";
import { Button } from "@/components/ui/button";
import { Card } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { useJSON } from "@/hooks/useJSON";
import { apiPaths, apiURL } from "@/lib/api";
import { type SessionList as SessionListData, sessionListSchema } from "@/lib/api/schemas";
import { useI18n } from "@/lib/i18n";
import { formatRawNumber, formatTokenCount, normalizeListWindow, setOrDeleteParam, summarizeSessionItems } from "@/lib/monitor";

const PAGE_SIZE = 50;

type FilterState = {
  query: string;
  provider: string;
  model: string;
};

export function SessionsPanel() {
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
    const next = new URLSearchParams(searchParams);
    next.set("page", "1");
    next.delete("q");
    next.delete("provider");
    next.delete("model");
    setSearchParams(next);
  };

  return (
    <>
      <section className="hero-grid">
        <StatCard label={t("sessions.title")} value={sessionStats.totalSessions} />
        <StatCard label={`${t("sessions.recentTitle")} · ${t("common.requests")}`} value={sessionStats.totalRequests} />
        <StatCard
          label={`${t("sessions.recentTitle")} · ${t("common.tokens")}`}
          value={formatTokenCount(sessionStats.totalTokens)}
          title={formatRawNumber(sessionStats.totalTokens)}
          accent="accent-gold"
        />
        <StatCard
          label={`${t("sessions.recentTitle")} · ${t("sessions.avgSuccess")}`}
          value={`${sessionStats.avgSuccessRate.toFixed(1)}%`}
          accent="accent-green"
        />
        <p className="system-note">{t("sessions.pageScope")}</p>
      </section>

      <Card as="section">
        <div className="panel-head">
          <div>
            <h2>{t("sessions.recentTitle")}</h2>
            {project ? (
              <div className="filter-chip-row">
                <span className="filter-chip" title={t("projects.filteredBy")}>
                  <span className="mono">{project}</span>
                  <button type="button" className="filter-chip-clear" onClick={clearProject} aria-label={t("projects.clearFilter")}>
                    ×
                  </button>
                </span>
              </div>
            ) : null}
          </div>
          <div className="panel-head-actions">
            <Pager page={data?.page ?? page} totalPages={Math.max(data?.total_pages ?? 1, 1)} onChange={goToPage} />
          </div>
        </div>
        <form className="filter-bar" onSubmit={applyFilters}>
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

        <SessionList items={items} />
      </Card>
    </>
  );
}
