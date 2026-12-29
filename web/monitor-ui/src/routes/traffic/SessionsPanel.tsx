import { type FormEvent, useEffect, useRef, useState } from "react";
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
import { SessionsTable } from "@/features/traffic/SessionsTable";
import { useTrafficFilterOptions } from "@/features/traffic/useTrafficFilterOptions";
import { useJSON } from "@/hooks/useJSON";
import { useRefresh } from "@/hooks/useRefresh";
import { apiPaths, apiURL } from "@/lib/api";
import { type SessionList as SessionListData, sessionListSchema } from "@/lib/api/schemas";
import {
  appendTrafficFilters,
  emptyTrafficFilters,
  multiParamKey,
  readTrafficFilters,
  sameFilterSelections,
  TRAFFIC_FILTER_KEYS,
  type TrafficFilterKey,
  withMultiParam,
  withoutMultiValue,
  withoutParams,
} from "@/lib/filterParams";
import { useI18n } from "@/lib/i18n";
import { formatRawNumber, formatTokenCount, normalizeListWindow, setOrDeleteParam, summarizeSessionItems } from "@/lib/monitor";

const PAGE_SIZE = 50;

/*
 * Sessions as the new table: the summary strip still covers the current page
 * (and says so), the project chip is still set by the project list and
 * survives a tab switch, and the filters apply through the same URL parameters
 * (`q`/`channel`/`model`/`provider`/`harness`/`observation`) as the requests
 * tab. The five category filters are the same API-driven multi-selects; the
 * project filter keeps its own chip because it is set from the projects list.
 */
const MUTED = "text-xs leading-relaxed text-muted-foreground";
const FILTER_BAR = "filter-bar mb-0 flex flex-wrap items-end gap-3";
const FILTER_SELECT = "min-w-[180px] max-w-[260px]";

export function SessionsPanel() {
  const { t } = useI18n();
  const refresh = useRefresh();
  const [searchParams, setSearchParams] = useSearchParams();
  const page = Math.max(1, Number.parseInt(searchParams.get("page") || "1", 10) || 1);
  const query = searchParams.get("q") || "";
  // The project filter is set by the project list (and survives a tab switch
  // like every other query parameter); it is not one of the text filters, so it
  // has its own chip and its own clear action.
  const project = searchParams.get("project") || "";
  const windowValue = normalizeListWindow(searchParams.get("window") ?? undefined);
  const [selected, setSelected] = useState(() => readTrafficFilters(searchParams));
  const pendingUrls = useRef(new Set<string>());
  const searchKey = searchParams.toString();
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
  if (project) {
    requestParams.set("project", project);
  }
  requestParams.set("window", windowValue);
  const { loading, data, error } = useJSON<SessionListData>(
    apiURL(apiPaths.sessions, requestParams),
    [
      page,
      query,
      multiParamKey(selected.channel),
      multiParamKey(selected.model),
      multiParamKey(selected.provider),
      multiParamKey(selected.harness),
      multiParamKey(selected.observation),
      project,
      windowValue,
    ],
    { schema: sessionListSchema },
  );

  useEffect(() => {
    setQueryDraft(query);
  }, [query]);

  useEffect(() => {
    if (pendingUrls.current.has(searchKey)) {
      pendingUrls.current.clear();
      return;
    }
    const fromUrl = readTrafficFilters(searchParams);
    setSelected((current) => (sameFilterSelections(current, fromUrl) ? current : fromUrl));
  }, [searchKey, searchParams]);

  const items = data?.items ?? [];
  const sessionStats = summarizeSessionItems(items);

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

  const scheduleUrlUpdate = (build: (current: URLSearchParams) => URLSearchParams) => {
    setSearchParams((current) => {
      const next = build(current);
      pendingUrls.current.add(next.toString());
      return next;
    });
  };
  const setMultiFilter = (key: TrafficFilterKey, values: readonly string[]) => {
    setSelected((current) => ({ ...current, [key]: [...values] }));
    // Functional update: React Router applies it to the latest query string,
    // so a rapid follow-up toggle cannot overwrite another in-flight change.
    scheduleUrlUpdate((current) => withMultiParam(current, key, values));
  };
  const goToPage = (nextPage: number) => {
    scheduleUrlUpdate((current) => {
      const next = new URLSearchParams(current);
      next.set("page", String(nextPage));
      return next;
    });
  };
  const removeFilter = (key: string, value: string) => {
    if (key === "q") {
      setQueryDraft("");
      scheduleUrlUpdate((current) => withoutParams(current, ["q"]));
      return;
    }
    const filterKey = key as TrafficFilterKey;
    setSelected((current) => ({ ...current, [filterKey]: current[filterKey].filter((entry) => entry !== value) }));
    scheduleUrlUpdate((current) => withoutMultiValue(current, filterKey, value));
  };
  const clearFilters = () => {
    setQueryDraft("");
    setSelected(emptyTrafficFilters());
    scheduleUrlUpdate((current) => withoutParams(current, ["q", ...TRAFFIC_FILTER_KEYS]));
  };
  const clearAllFilters = () => {
    setQueryDraft("");
    setSelected(emptyTrafficFilters());
    scheduleUrlUpdate((current) => withoutParams(current, ["q", ...TRAFFIC_FILTER_KEYS, "project"]));
  };
  const applyFilters = (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    scheduleUrlUpdate((current) => {
      const next = new URLSearchParams(current);
      setOrDeleteParam(next, "q", queryDraft);
      next.set("page", "1");
      return next;
    });
  };
  const clearProject = () => {
    scheduleUrlUpdate((current) => {
      const next = new URLSearchParams(current);
      next.delete("project");
      next.set("page", "1");
      return next;
    });
  };
  const resetFilters = () => {
    setQueryDraft("");
    setSelected(emptyTrafficFilters());
    scheduleUrlUpdate((current) => withoutParams(current, ["q", ...TRAFFIC_FILTER_KEYS]));
  };
  const hasActiveFilters = activeFilters.length > 0 || Boolean(project);

  const selectProps = {
    loading: optionsLoading,
    error: optionsError || undefined,
    className: FILTER_SELECT,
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
