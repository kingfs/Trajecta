import { type FormEvent, useEffect, useState } from "react";
import { useSearchParams } from "react-router-dom";
import { RequestList } from "@/components/monitor/RequestList";
import { DataPagination as Pager } from "@/components/patterns/data-pagination";
import { StatCard } from "@/components/patterns/display";
import { EmptyState } from "@/components/patterns/empty-state";
import { Button } from "@/components/ui/button";
import { Card } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { useJSON } from "@/hooks/useJSON";
import { apiPaths, apiURL } from "@/lib/api";
import { type TraceList, traceListSchema } from "@/lib/api/schemas";
import { KNOWN_HARNESS_IDS } from "@/lib/harness";
import { useI18n } from "@/lib/i18n";
import { formatDuration, formatTokenCount, normalizeListWindow, setOrDeleteParam } from "@/lib/monitor";

const PAGE_SIZE = 50;

type FilterState = {
  query: string;
  provider: string;
  model: string;
  harness: string;
  observation: string;
};

export function RequestsPanel() {
  const { t } = useI18n();
  const [searchParams, setSearchParams] = useSearchParams();
  const page = Math.max(1, Number.parseInt(searchParams.get("page") || "1", 10) || 1);
  const query = searchParams.get("q") || "";
  const provider = searchParams.get("provider") || "";
  const model = searchParams.get("model") || "";
  const harness = searchParams.get("harness") || "";
  const observation = searchParams.get("observation") || "";
  const windowValue = normalizeListWindow(searchParams.get("window") ?? undefined);
  const [filters, setFilters] = useState<FilterState>({ query, provider, model, harness, observation });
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
  if (harness) {
    requestParams.set("harness", harness);
  }
  if (observation) {
    requestParams.set("observation", observation);
  }
  requestParams.set("window", windowValue);
  const { loading, data, error } = useJSON<TraceList>(
    apiURL(apiPaths.traces, requestParams),
    [page, query, provider, model, harness, observation, windowValue],
    { schema: traceListSchema },
  );

  useEffect(() => {
    setFilters({ query, provider, model, harness, observation });
  }, [query, provider, model, harness, observation]);

  const items = data?.items ?? [];
  const stats = data?.stats;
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
    setOrDeleteParam(next, "harness", filters.harness);
    setOrDeleteParam(next, "observation", filters.observation);
    setSearchParams(next);
  };
  const resetFilters = () => {
    setFilters({ query: "", provider: "", model: "", harness: "", observation: "" });
    const next = new URLSearchParams(searchParams);
    next.set("page", "1");
    next.delete("q");
    next.delete("provider");
    next.delete("model");
    next.delete("harness");
    next.delete("observation");
    setSearchParams(next);
  };

  return (
    <>
      <section className="hero-grid">
        <StatCard label={t("common.total")} value={stats?.total_request ?? 0} />
        <StatCard label={t("common.avgTtft")} value={formatDuration(stats?.avg_ttft ?? 0)} title={`${stats?.avg_ttft ?? 0} ms`} />
        <StatCard
          label={t("common.tokens")}
          value={formatTokenCount(stats?.total_tokens ?? 0)}
          accent="accent-gold"
          title={String(stats?.total_tokens ?? 0)}
        />
        <StatCard label={t("common.success")} value={`${Number(stats?.success_rate ?? 0).toFixed(1)}%`} accent="accent-green" />
      </section>

      <Card as="section">
        <div className="panel-head">
          <div>
            <h2>{t("requests.recentTitle")}</h2>
          </div>
          <div className="panel-head-actions">
            <Pager page={data?.page ?? page} totalPages={Math.max(data?.total_pages ?? 1, 1)} onChange={goToPage} />
          </div>
        </div>
        <form className="filter-bar" onSubmit={applyFilters}>
          <Input
            className="min-w-[260px]"
            type="search"
            placeholder={t("requests.search")}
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
          <Input
            className="min-w-[180px]"
            type="text"
            placeholder={t("requests.harnessPlaceholder")}
            aria-label={t("requests.harness")}
            value={filters.harness}
            list="harness-suggestions"
            onChange={(event) => setFilters((current) => ({ ...current, harness: event.target.value }))}
          />
          <datalist id="harness-suggestions">
            {KNOWN_HARNESS_IDS.map((id) => (
              <option key={id} value={id} />
            ))}
          </datalist>
          <select
            className="filter-input filter-select"
            value={filters.observation}
            onChange={(event) => setFilters((current) => ({ ...current, observation: event.target.value }))}
            aria-label={t("requests.observationStatus")}
          >
            <option value="">{t("requests.allObservations")}</option>
            <option value="unparsed">{t("requests.unparsed")}</option>
            <option value="parsed">{t("requests.parsed")}</option>
            <option value="failed">{t("requests.parseFailed")}</option>
            <option value="queued">{t("requests.parseQueued")}</option>
            <option value="running">{t("requests.parseRunning")}</option>
          </select>
          <Button variant="ghost" type="submit">
            {t("common.apply")}
          </Button>
          <Button variant="ghost" type="button" onClick={resetFilters}>
            {t("common.reset")}
          </Button>
        </form>

        {error ? <EmptyState title={t("requests.loadError")} detail={error} tone="danger" /> : null}
        {loading && !data ? <EmptyState title={t("requests.loading")} detail={t("requests.loadingDetail")} /> : null}

        <RequestList items={items} fromView="requests" />
      </Card>
    </>
  );
}
