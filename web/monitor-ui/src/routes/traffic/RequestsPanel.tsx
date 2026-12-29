import { type FormEvent, useEffect, useState } from "react";
import { useSearchParams } from "react-router-dom";
import { DataPagination as Pager } from "@/components/patterns/data-pagination";
import { EmptyState } from "@/components/patterns/empty-state";
import { ErrorState } from "@/components/patterns/error-state";
import { FilterField } from "@/components/patterns/filter-bar";
import { MultiSelect } from "@/components/patterns/multi-select";
import { Panel } from "@/components/patterns/panel";
import { Stat, StatStrip } from "@/components/patterns/stat-strip";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { buildAllSelectOptions, filterOptionsByDimension, selectedValueLabel } from "@/features/traffic/filterOptions";
import { type ActiveFilter, RequestsFilters } from "@/features/traffic/RequestsFilters";
import { RequestsTable } from "@/features/traffic/RequestsTable";
import { useTrafficFilterOptions } from "@/features/traffic/useTrafficFilterOptions";
import { useJSON } from "@/hooks/useJSON";
import { useRefresh } from "@/hooks/useRefresh";
import { apiPaths, apiURL } from "@/lib/api";
import { type TraceList, traceListSchema } from "@/lib/api/schemas";
import {
  appendTrafficFilters,
  multiParamKey,
  readTrafficFilters,
  TRAFFIC_FILTER_KEYS,
  withMultiParam,
  withoutMultiValue,
  withoutParams,
} from "@/lib/filterParams";
import { useI18n } from "@/lib/i18n";
import { formatDuration, formatTokenCount, normalizeListWindow, setOrDeleteParam } from "@/lib/monitor";

const PAGE_SIZE = 50;

/*
 * Requests as the new table: the filter bar and pager keep their URL contract
 * (`q`/`channel`/`model`/`provider`/`harness`/`observation`, `page`, `window`),
 * the summary strip still publishes the window totals, and the active filters
 * surface as removable chips so a deep link (for example a harness tag click)
 * says what it filtered on.
 *
 * The five category filters are API-driven multi-selects: their options come
 * from `/api/traces/filter-options` for the current window, a selection is
 * written to the URL immediately as repeated parameters, and the search box
 * still applies through its own form submit. The frame does not clip: the
 * request table inside keeps its own rounded border, and an `overflow-hidden`
 * ancestor would turn its sticky header into a scroll container of its own.
 */
const FILTER_BAR = "filter-bar mb-0 flex flex-wrap items-end gap-3";
const FILTER_SELECT = "min-w-[180px]";

export function RequestsPanel() {
  const { t } = useI18n();
  const refresh = useRefresh();
  const [searchParams, setSearchParams] = useSearchParams();
  const page = Math.max(1, Number.parseInt(searchParams.get("page") || "1", 10) || 1);
  const query = searchParams.get("q") || "";
  const windowValue = normalizeListWindow(searchParams.get("window") ?? undefined);
  const selected = readTrafficFilters(searchParams);
  const [queryDraft, setQueryDraft] = useState(query);
  const { loading: optionsLoading, data: filterOptions, error: optionsError } = useTrafficFilterOptions(windowValue);
  const optionViews = buildAllSelectOptions(filterOptions, t);
  const optionData = filterOptionsByDimension(filterOptions);

  const requestParams = new URLSearchParams({
    page: String(page),
    page_size: String(PAGE_SIZE),
  });
  if (query) {
    requestParams.set("q", query);
  }
  appendTrafficFilters(requestParams, searchParams);
  requestParams.set("window", windowValue);
  const { loading, data, error } = useJSON<TraceList>(
    apiURL(apiPaths.traces, requestParams),
    [
      page,
      query,
      multiParamKey(selected.channel),
      multiParamKey(selected.model),
      multiParamKey(selected.provider),
      multiParamKey(selected.harness),
      multiParamKey(selected.observation),
      windowValue,
    ],
    { schema: traceListSchema },
  );

  useEffect(() => {
    setQueryDraft(query);
  }, [query]);

  const items = data?.items ?? [];
  const stats = data?.stats;

  const filterLabels = {
    channel: t("requests.channel"),
    model: t("common.model"),
    provider: t("sessions.provider"),
    harness: t("requests.harness"),
    observation: t("requests.observationStatus"),
  };
  const activeFilters: ActiveFilter[] = [];
  if (query) {
    activeFilters.push({ key: "q", label: t("common.search"), value: query });
  }
  for (const key of TRAFFIC_FILTER_KEYS) {
    for (const value of selected[key]) {
      activeFilters.push({
        key,
        label: filterLabels[key],
        value,
        display: selectedValueLabel(key, value, optionData[key], t),
      });
    }
  }

  const setMultiFilter = (key: string, values: readonly string[]) => {
    setSearchParams(withMultiParam(searchParams, key, values));
  };
  const goToPage = (nextPage: number) => {
    const next = new URLSearchParams(searchParams);
    next.set("page", String(nextPage));
    setSearchParams(next);
  };
  const removeFilter = (key: string, value: string) => {
    if (key === "q") {
      setSearchParams(withoutParams(searchParams, ["q"]));
      return;
    }
    setSearchParams(withoutMultiValue(searchParams, key, value));
  };
  const clearFilters = () => {
    setQueryDraft("");
    setSearchParams(withoutParams(searchParams, ["q", ...TRAFFIC_FILTER_KEYS]));
  };
  const applyFilters = (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    const next = new URLSearchParams(searchParams);
    setOrDeleteParam(next, "q", queryDraft);
    next.set("page", "1");
    setSearchParams(next);
  };
  const resetFilters = () => {
    setQueryDraft("");
    setSearchParams(withoutParams(searchParams, ["q", ...TRAFFIC_FILTER_KEYS]));
  };

  const selectProps = {
    loading: optionsLoading,
    error: optionsError || undefined,
    className: FILTER_SELECT,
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
        actions={
          <Pager page={data?.page ?? page} totalPages={Math.max(data?.total_pages ?? 1, 1)} total={data?.total} onChange={goToPage} />
        }
      >
        <form className={FILTER_BAR} onSubmit={applyFilters}>
          <FilterField label={t("requests.search")}>
            {({ id }) => (
              <Input
                id={id}
                className="min-w-[260px]"
                type="search"
                placeholder={t("requests.search")}
                value={queryDraft}
                onChange={(event) => setQueryDraft(event.target.value)}
              />
            )}
          </FilterField>
          <MultiSelect
            label={t("requests.channel")}
            options={optionViews.channel}
            selected={selected.channel}
            onChange={(values) => setMultiFilter("channel", values)}
            {...selectProps}
          />
          <MultiSelect
            label={t("common.model")}
            options={optionViews.model}
            selected={selected.model}
            onChange={(values) => setMultiFilter("model", values)}
            {...selectProps}
          />
          <MultiSelect
            label={t("sessions.provider")}
            options={optionViews.provider}
            selected={selected.provider}
            onChange={(values) => setMultiFilter("provider", values)}
            {...selectProps}
          />
          <MultiSelect
            label={t("requests.harness")}
            options={optionViews.harness}
            selected={selected.harness}
            onChange={(values) => setMultiFilter("harness", values)}
            {...selectProps}
          />
          <MultiSelect
            label={t("requests.observationStatus")}
            options={optionViews.observation}
            selected={selected.observation}
            onChange={(values) => setMultiFilter("observation", values)}
            {...selectProps}
          />
          <Button variant="ghost" type="submit">
            {t("common.apply")}
          </Button>
          <Button variant="ghost" type="button" onClick={resetFilters}>
            {t("common.reset")}
          </Button>
        </form>

        <RequestsFilters filters={activeFilters} onRemove={removeFilter} onClear={clearFilters} />

        {error ? <ErrorState title={t("requests.loadError")} message={error} onRetry={refresh} /> : null}
        {loading && !data ? <EmptyState title={t("requests.loading")} detail={t("requests.loadingDetail")} /> : null}
        {!error ? (
          <RequestsTable
            items={items}
            fromView="requests"
            loading={loading}
            emptyAction={
              activeFilters.length > 0 ? (
                <Button variant="primary" className="min-h-11" onClick={clearFilters}>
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
