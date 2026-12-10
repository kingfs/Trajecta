import React, { useEffect, useState } from "react";
import { Card } from "../../components/ui/card";
import { Input } from "../../components/ui/input";
import { Button } from "../../components/ui/button";
import { useSearchParams } from "react-router-dom";
import { StatCard } from "../../components/common/Display";
import { EmptyState } from "../../components/common/EmptyState";
import { Pager } from "../../components/common/Pager";
import { SessionList } from "../../components/monitor/SessionList";
import { useJSON } from "../../hooks/useJSON";
import { apiPaths, apiURL } from "../../lib/api";
import { useI18n } from "../../lib/i18n";
import { formatRawNumber, formatTokenCount, normalizeListWindow, setOrDeleteParam, summarizeSessionItems } from "../../lib/monitor";

const PAGE_SIZE = 50;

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
  const windowValue = normalizeListWindow(searchParams.get("window"));
  const [filters, setFilters] = useState({ query, provider, model });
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
  const { loading, data, error } = useJSON(apiURL(apiPaths.sessions, requestParams), [page, query, provider, model, project, windowValue]);

  useEffect(() => {
    setFilters({ query, provider, model });
  }, [query, provider, model]);

  const items = data?.items ?? [];
  const sessionStats = summarizeSessionItems(items);
  const goToPage = (nextPage) => {
    const next = new URLSearchParams(searchParams);
    next.set("page", String(nextPage));
    setSearchParams(next);
  };
  const applyFilters = (event) => {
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
      <section className="hero-grid mb-4 grid grid-cols-2 gap-3 md:grid-cols-4">
        <StatCard mono label={t("sessions.title")} value={sessionStats.totalSessions} />
        <StatCard label={`${t("sessions.recentTitle")} · ${t("common.requests")}`} value={sessionStats.totalRequests} />
        <StatCard mono
          label={`${t("sessions.recentTitle")} · ${t("common.tokens")}`}
          value={formatTokenCount(sessionStats.totalTokens)}
          title={formatRawNumber(sessionStats.totalTokens)}
          accent="accent-gold"
        />
        <StatCard mono label={`${t("sessions.recentTitle")} · ${t("sessions.avgSuccess")}`} value={`${sessionStats.avgSuccessRate.toFixed(1)}%`} accent="accent-green" />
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
        <form className="filter-bar mb-3 flex items-center gap-2 p-2" onSubmit={applyFilters}>
          <Input
            className="h-9 min-w-0 flex-1 basis-52 text-sm"
            type="search"
            placeholder={t("sessions.search")}
            value={filters.query}
            onChange={(event) => setFilters((current) => ({ ...current, query: event.target.value }))}
          />
          <Input
            className="h-9 min-w-0 basis-40 text-sm"
            type="text"
            placeholder={t("sessions.provider")}
            value={filters.provider}
            onChange={(event) => setFilters((current) => ({ ...current, provider: event.target.value }))}
          />
          <Input
            className="h-9 min-w-0 basis-40 text-sm"
            type="text"
            placeholder={t("sessions.model")}
            value={filters.model}
            onChange={(event) => setFilters((current) => ({ ...current, model: event.target.value }))}
          />
          <Button variant="ghost" size="sm" type="submit">
            {t("common.apply")}
          </Button>
          <Button variant="ghost" size="sm" type="button" onClick={resetFilters}>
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
