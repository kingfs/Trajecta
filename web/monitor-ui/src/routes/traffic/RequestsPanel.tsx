import { SlidersHorizontal } from "lucide-react";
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
import { Popover, PopoverContent, PopoverTrigger } from "@/components/ui/popover";
import { RequestsFilters } from "@/features/traffic/RequestsFilters";
import { RequestsTable } from "@/features/traffic/RequestsTable";
import { useJSON } from "@/hooks/useJSON";
import { useRefresh } from "@/hooks/useRefresh";
import { apiPaths, apiURL } from "@/lib/api";
import { type TraceList, traceListSchema } from "@/lib/api/schemas";
import { KNOWN_HARNESS_IDS } from "@/lib/harness";
import { useI18n } from "@/lib/i18n";
import { formatDuration, formatTokenCount, normalizeListWindow, setOrDeleteParam } from "@/lib/monitor";
import { cn } from "@/lib/utils";

const PAGE_SIZE = 50;

/*
 * Requests as the new table: the filter bar and pager keep their old URL
 * contract (`q`/`provider`/`model`/`harness`/`observation`, `page`, `window`),
 * the summary strip still publishes the window totals, and the active filters
 * now surface as removable chips so a deep link (for example a harness tag
 * click) says what it filtered on.
 *
 * The frame does not clip: the request table inside keeps its own rounded
 * border, and a `overflow-hidden` ancestor would turn its sticky header into a
 * scroll container of its own.
 *
 * The filter bar is one compact row on desktop so the first request row fits
 * the first viewport; the harness field moves into a popover to make that room,
 * and pagination sits below the table because the stat strip already reports
 * the total and the card header should carry only the title.
 */
const FILTER_BAR = "filter-bar mb-0 flex flex-wrap items-center gap-2";
const FILTER_INPUT =
  "filter-input h-8 rounded-md border border-control-border bg-secondary px-3 font-sans text-sm leading-[1.4] text-foreground outline-none transition-colors hover:border-border-strong focus:border-[color:var(--accent-solid)] focus:shadow-[0_0_0_3px_var(--accent-soft)]";

type FilterState = {
  query: string;
  provider: string;
  model: string;
  harness: string;
  observation: string;
};

export function RequestsPanel() {
  const { t } = useI18n();
  const refresh = useRefresh();
  const [searchParams, setSearchParams] = useSearchParams();
  const page = Math.max(1, Number.parseInt(searchParams.get("page") || "1", 10) || 1);
  const query = searchParams.get("q") || "";
  const provider = searchParams.get("provider") || "";
  const model = searchParams.get("model") || "";
  const harness = searchParams.get("harness") || "";
  const observation = searchParams.get("observation") || "";
  const windowValue = normalizeListWindow(searchParams.get("window") ?? undefined);
  const [filters, setFilters] = useState<FilterState>({ query, provider, model, harness, observation });
  const [moreOpen, setMoreOpen] = useState(false);
  const moreFiltersLabel = t("traffic.moreFilters");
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
  const activeFilters = [
    { key: "q", label: t("common.search"), value: query },
    { key: "provider", label: t("sessions.provider"), value: provider },
    { key: "model", label: t("common.model"), value: model },
    { key: "harness", label: t("requests.harness"), value: harness },
    { key: "observation", label: t("requests.observationStatus"), value: observation },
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
    for (const key of ["q", "provider", "model", "harness", "observation"]) {
      next.delete(key);
    }
    next.delete("page");
    setSearchParams(next);
  };
  const commitFilters = () => {
    const next = new URLSearchParams(searchParams);
    next.set("page", "1");
    setOrDeleteParam(next, "q", filters.query);
    setOrDeleteParam(next, "provider", filters.provider);
    setOrDeleteParam(next, "model", filters.model);
    setOrDeleteParam(next, "harness", filters.harness);
    setOrDeleteParam(next, "observation", filters.observation);
    setSearchParams(next);
  };
  const applyFilters = (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    commitFilters();
  };
  const resetFilters = () => {
    setFilters({ query: "", provider: "", model: "", harness: "", observation: "" });
    clearFilters();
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
      >
        <form className={FILTER_BAR} onSubmit={applyFilters}>
          <FilterField label={t("requests.search")}>
            {({ id }) => (
              <Input
                id={id}
                className="filter-input min-w-[220px] flex-1 border-control-border"
                type="search"
                placeholder={t("requests.search")}
                value={filters.query}
                onChange={(event) => setFilters((current) => ({ ...current, query: event.target.value }))}
              />
            )}
          </FilterField>
          <FilterField label={t("sessions.provider")}>
            {({ id }) => (
              <Input
                id={id}
                className="filter-input w-[72px] px-2 min-[1280px]:w-[112px] border-control-border"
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
                className="filter-input w-[72px] px-2 min-[1280px]:w-[112px] border-control-border"
                type="text"
                placeholder={t("sessions.model")}
                value={filters.model}
                onChange={(event) => setFilters((current) => ({ ...current, model: event.target.value }))}
              />
            )}
          </FilterField>
          <FilterField label={t("requests.observationStatus")}>
            {({ id }) => (
              <select
                id={id}
                className={cn(
                  FILTER_INPUT,
                  "filter-select w-[128px] min-w-0 cursor-pointer px-2 text-xs min-[1280px]:w-[148px] min-[1280px]:text-sm",
                )}
                value={filters.observation}
                onChange={(event) => setFilters((current) => ({ ...current, observation: event.target.value }))}
              >
                <option value="">{t("requests.allObservations")}</option>
                <option value="unparsed">{t("requests.unparsed")}</option>
                <option value="parsed">{t("requests.parsed")}</option>
                <option value="failed">{t("requests.parseFailed")}</option>
                <option value="queued">{t("requests.parseQueued")}</option>
                <option value="running">{t("requests.parseRunning")}</option>
              </select>
            )}
          </FilterField>
          <div className="ml-auto flex flex-wrap items-center gap-1">
            <Popover open={moreOpen} onOpenChange={setMoreOpen}>
              <PopoverTrigger asChild>
                <Button
                  type="button"
                  variant="default"
                  size="icon"
                  aria-label={moreFiltersLabel}
                  title={moreFiltersLabel}
                  className="border-control-border gap-1 p-0 min-[1280px]:w-auto min-[1280px]:gap-2 min-[1280px]:px-3"
                >
                  <SlidersHorizontal size={14} aria-hidden="true" />
                  <span className="hidden text-xs min-[1280px]:inline">{moreFiltersLabel}</span>
                  {filters.harness ? <span className="size-2 rounded-full bg-brand" aria-hidden="true" /> : null}
                </Button>
              </PopoverTrigger>
              <PopoverContent align="start" className="w-[320px] p-3">
                <FilterField label={t("requests.harness")} visible>
                  {({ id }) => (
                    <Input
                      id={id}
                      className="w-full border-control-border"
                      type="text"
                      placeholder={t("requests.harnessPlaceholder")}
                      value={filters.harness}
                      list="harness-suggestions"
                      onChange={(event) => setFilters((current) => ({ ...current, harness: event.target.value }))}
                      onKeyDown={(event) => {
                        if (event.key === "Enter") {
                          event.preventDefault();
                          commitFilters();
                          setMoreOpen(false);
                        }
                      }}
                    />
                  )}
                </FilterField>
                <datalist id="harness-suggestions">
                  {KNOWN_HARNESS_IDS.map((id) => (
                    <option key={id} value={id} />
                  ))}
                </datalist>
              </PopoverContent>
            </Popover>
            <Button variant="primary" type="submit" className="h-8 px-2 text-xs">
              {t("common.apply")}
            </Button>
            <Button variant="ghost" type="button" onClick={resetFilters} className="h-8 border-control-border px-2 text-xs">
              {t("common.reset")}
            </Button>
          </div>
        </form>

        <RequestsFilters filters={activeFilters} onRemove={removeFilter} onClear={clearFilters} />

        {error ? <ErrorState title={t("requests.loadError")} message={error} onRetry={refresh} /> : null}
        {loading && !data ? <EmptyState title={t("requests.loading")} detail={t("requests.loadingDetail")} /> : null}
        {!error ? (
          <>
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
            {data ? (
              <div data-slot="requests-pagination" className="flex flex-wrap items-center justify-end gap-2">
                <Pager page={data.page} totalPages={Math.max(data.total_pages, 1)} onChange={goToPage} />
              </div>
            ) : null}
          </>
        ) : null}
      </Panel>
    </>
  );
}
