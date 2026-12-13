import { useQueryClient } from "@tanstack/react-query";
import { type FormEvent, useEffect, useState } from "react";
import { useSearchParams } from "react-router-dom";
import { useUiVariant } from "@/app/featureFlags";
import { RequestList } from "@/components/monitor/RequestList";
import { DataPagination as Pager } from "@/components/patterns/data-pagination";
import { EmptyState } from "@/components/patterns/empty-state";
import { ErrorState } from "@/components/patterns/error-state";
import { Panel } from "@/components/patterns/panel";
import { Stat, StatStrip } from "@/components/patterns/stat-strip";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { RequestsFilters } from "@/features/traffic/RequestsFilters";
import { RequestsPager } from "@/features/traffic/RequestsPager";
import { RequestsTable } from "@/features/traffic/RequestsTable";
import { useJSON } from "@/hooks/useJSON";
import { apiPaths, apiURL } from "@/lib/api";
import { type TraceList, traceListSchema } from "@/lib/api/schemas";
import { KNOWN_HARNESS_IDS } from "@/lib/harness";
import { useI18n } from "@/lib/i18n";
import { formatDuration, formatTokenCount, normalizeListWindow } from "@/lib/monitor";

import { setUrlParam } from "@/lib/url/param";

const PAGE_SIZE = 50;

/*
 * The new visual system, written as utilities so the panel keeps its shape once
 * the legacy sheet is gone. Every legacy class token stays on its element: the
 * smoke suite queries `panel-head` and `filter-bar`, and the sibling panels
 * share these same strings.
 *
 * The frame does not clip: the request list inside keeps a sticky column head,
 * and an `overflow-hidden` ancestor would turn that into a scroll container the
 * head sticks to instead of the viewport.
 */
const FILTER_BAR = "filter-bar mb-0 flex flex-wrap items-end gap-3";
const FILTER_INPUT =
  "filter-input h-8 min-w-[180px] rounded-md border border-border bg-secondary px-3 font-sans text-sm leading-[1.4] text-foreground outline-none transition-colors hover:border-border-strong focus:border-[color:var(--accent-solid)] focus:shadow-[0_0_0_3px_var(--accent-soft)]";

type FilterState = {
  query: string;
  provider: string;
  model: string;
  harness: string;
  observation: string;
};

export function RequestsPanel() {
  const uiVariant = useUiVariant();
  const queryClient = useQueryClient();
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
  const activeFilters = [
    { key: "q", label: t("requests.search"), value: query },
    { key: "provider", label: t("common.provider"), value: provider },
    { key: "model", label: t("common.model"), value: model },
    { key: "harness", label: t("traceDetail.harness"), value: harness },
    { key: "observation", label: t("traceDetail.observation"), value: observation },
  ].filter((filter) => filter.value !== "");
  const removeFilter = (key: string) => {
    const next = new URLSearchParams(searchParams);
    next.delete(key);
    next.delete("page");
    setSearchParams(next);
  };
  const clearFilters = () => setSearchParams(new URLSearchParams());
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
    setUrlParam(next, "q", filters.query);
    setUrlParam(next, "provider", filters.provider);
    setUrlParam(next, "model", filters.model);
    setUrlParam(next, "harness", filters.harness);
    setUrlParam(next, "observation", filters.observation);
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
      <StatStrip className="mb-0">
        <Stat label={t("common.total")} value={stats?.total_request ?? 0} />
        <Stat label={t("common.avgTtft")} value={formatDuration(stats?.avg_ttft ?? 0)} title={`${stats?.avg_ttft ?? 0} ms`} />
        <Stat
          label={t("common.tokens")}
          value={formatTokenCount(stats?.total_tokens ?? 0)}
          tone="warning"
          title={String(stats?.total_tokens ?? 0)}
        />
        <Stat label={t("common.success")} value={`${Number(stats?.success_rate ?? 0).toFixed(1)}%`} tone="success" />
      </StatStrip>

      <Panel
        className="mb-0"
        title={<h2 className="text-base font-semibold tracking-[-0.01em] text-foreground">{t("requests.recentTitle")}</h2>}
        actions={<Pager page={data?.page ?? page} totalPages={Math.max(data?.total_pages ?? 1, 1)} onChange={goToPage} />}
      >
        <form className={FILTER_BAR} onSubmit={applyFilters}>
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
            className={`${FILTER_INPUT} filter-select`}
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

        {uiVariant === "next" ? <RequestsFilters filters={activeFilters} onRemove={removeFilter} onClear={clearFilters} /> : null}
        {uiVariant === "next" ? (
          <>
            {error ? (
              <ErrorState
                title={t("traceDetail.loadError")}
                message={error}
                onRetry={() => {
                  void queryClient.invalidateQueries({ queryKey: ["GET", apiURL(apiPaths.traces, requestParams)] });
                }}
              />
            ) : (
              <RequestsTable
                items={items}
                loading={loading}
                emptyAction={
                  activeFilters.length > 0 ? (
                    <Button variant="primary" className="min-h-11" onClick={clearFilters}>
                      {t("common.clearAll")}
                    </Button>
                  ) : undefined
                }
              />
            )}
            <RequestsPager page={data?.page ?? page} pageSize={PAGE_SIZE} total={data?.total ?? 0} onPage={goToPage} />
          </>
        ) : (
          <RequestList items={items} fromView="requests" />
        )}
      </Panel>
    </>
  );
}
