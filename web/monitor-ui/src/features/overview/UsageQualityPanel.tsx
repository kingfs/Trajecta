import { ArrowUpRight, X } from "lucide-react";
import { type ReactNode, useState } from "react";
import { Link } from "react-router-dom";
import { MultiLineChart } from "@/components/patterns/charts";
import { DataPagination as Pager } from "@/components/patterns/data-pagination";
import { EmptyState } from "@/components/patterns/empty-state";
import { ErrorState } from "@/components/patterns/error-state";
import { Panel } from "@/components/patterns/panel";
import { Stat, StatStrip } from "@/components/patterns/stat-strip";
import { Button } from "@/components/ui/button";
import { SegmentedControl, SegmentedControlItem } from "@/components/ui/segmented-control";
import { useJSON } from "@/hooks/useJSON";
import { useRefresh } from "@/hooks/useRefresh";
import { apiPaths, apiURL } from "@/lib/api";
import {
  type UsageDimension,
  type UsageFilters,
  type UsageHotspots,
  type UsageQuality,
  type UsageQualityItem,
  type UsageQualitySummary,
  type UsageQualityTimelineItem,
  usageQualitySchema,
} from "@/lib/api/schemas";
import { useI18n } from "@/lib/i18n";
import { formatCount, formatDuration, formatProviderTag, formatRawNumber, formatTokenCount } from "@/lib/monitor";
import { cn } from "@/lib/utils";
import {
  activeUsageFilters,
  buildUsageTrafficLink,
  buildUsageTrafficLinkForLabel,
  clearUsageFilters,
  formatUsagePercent,
  removeUsageFilter,
  setUsageFilter,
  USAGE_DIMENSIONS,
  USAGE_PAGE_SIZE,
  USAGE_SORTS,
  type UsageHotspotMetric,
  type UsageSort,
  usageFiltersActive,
  usageHotspotRows,
} from "./usageQuality";

/*
 * The API usage quality panel on the Overview (#121).
 *
 * It reads the read-only usage aggregation (`/api/usage/endpoints|models|providers`)
 * over the page's window and answers "which endpoints, models and providers are
 * healthy, fast and cheap" without a new nav page. The Overview is flat by
 * design: summary strip, labelled hotspot chips, a compact trend and one row
 * list, all inside one Panel. Row and chip clicks set a drill-down filter (the
 * same query parameters the API filters by), so the summary, hotspots and
 * timeline narrow to that slice; the chip row clears it, and each row links to
 * the traffic list filtered the same way.
 */

type Translate = (key: string, values?: Record<string, unknown>) => string;

type TrendMetric = "requests" | "latency" | "success";

const LABEL = "m-0 text-label font-semibold tracking-[0.08em] uppercase text-faint";

const USAGE_PATHS: Record<UsageDimension, string> = {
  endpoint: apiPaths.usageEndpoints,
  model: apiPaths.usageModels,
  provider: apiPaths.usageProviders,
};

const DIMENSION_LABEL_KEYS: Record<UsageDimension, string> = {
  endpoint: "overview.usageDimensionEndpoint",
  model: "overview.usageDimensionModel",
  provider: "overview.usageDimensionProvider",
};

const SORT_LABEL_KEYS: Record<UsageSort, string> = {
  requests: "overview.usageSortRequests",
  tokens: "overview.usageSortTokens",
  failures: "overview.usageSortFailures",
  latency: "overview.usageSortLatency",
};

const HOTSPOT_SPECS: readonly { metric: UsageHotspotMetric; labelKey: string }[] = [
  { metric: "requests", labelKey: "overview.usageHotspotRequests" },
  { metric: "tokens", labelKey: "overview.usageHotspotTokens" },
  { metric: "failures", labelKey: "overview.usageHotspotFailures" },
  { metric: "latency", labelKey: "overview.usageHotspotLatency" },
];

const TREND_OPTIONS: readonly { id: TrendMetric; labelKey: string }[] = [
  { id: "requests", labelKey: "overview.requestsFailures" },
  { id: "latency", labelKey: "overview.ttftLatency" },
  { id: "success", labelKey: "overview.usageSuccessRate" },
];

function dimensionLabel(dimension: UsageDimension, t: Translate): string {
  return t(DIMENSION_LABEL_KEYS[dimension]);
}

/**
 * How a group label renders: endpoints and models stay verbatim so two paths
 * that share an endpoint tag remain distinguishable, providers get the same
 * humanised tag the rest of the console shows, and a blank group is named so it
 * is not an unexplained empty button. The raw value is still what the filter
 * sends.
 */
function displayUsageLabel(dimension: UsageDimension, label: unknown, fallback: string): string {
  const value = String(label ?? "").trim();
  if (!value) {
    return fallback;
  }
  return dimension === "provider" ? formatProviderTag(value) : value;
}

function formatHotspotValue(metric: UsageHotspotMetric, value: number): string {
  switch (metric) {
    case "tokens":
      return formatTokenCount(value);
    case "latency":
      return formatDuration(value);
    default:
      return formatCount(value);
  }
}

function UsageSummaryStrip({ summary }: { summary: UsageQualitySummary }) {
  const { t } = useI18n();
  return (
    <StatStrip className="usage-quality-summary mb-0" columns={5} aria-label={t("overview.usageQuality")}>
      <Stat
        label={t("overview.requests")}
        value={formatCount(summary.request_count)}
        detail={t("overview.usageSuccessDetail", {
          success: formatCount(summary.success_request),
          failed: formatCount(summary.failed_request),
        })}
      />
      <Stat
        label={t("overview.usageSuccessRate")}
        value={formatUsagePercent(summary.success_rate)}
        detail={t("overview.usageFailedCount", { count: formatCount(summary.failed_request) })}
      />
      <Stat
        label={t("common.duration")}
        value={formatDuration(summary.avg_duration_ms)}
        detail={t("overview.usageP95", { value: formatDuration(summary.p95_duration_ms) })}
      />
      <Stat
        label={t("common.avgTtft")}
        value={formatDuration(summary.avg_ttft_ms)}
        detail={t("overview.usageP95", { value: formatDuration(summary.p95_ttft_ms) })}
      />
      <Stat label={t("overview.tokens")} value={formatTokenCount(summary.total_tokens)} title={formatRawNumber(summary.total_tokens)} />
    </StatStrip>
  );
}

function UsageHotspotGrid({
  dimension,
  hotspots,
  filters,
  onDrill,
}: {
  dimension: UsageDimension;
  hotspots: UsageHotspots;
  filters: UsageFilters;
  onDrill: (dimension: UsageDimension, label: string) => void;
}) {
  const { t } = useI18n();
  const unlabeled = t("overview.usageUnlabeled");
  return (
    <section className="usage-quality-hotspots grid min-w-0 gap-4 sm:grid-cols-2 xl:grid-cols-4" aria-label={t("overview.usageHotspots")}>
      {HOTSPOT_SPECS.map(({ metric, labelKey }) => {
        const rows = usageHotspotRows(metric, hotspots);
        return (
          <div key={metric} className="flex min-w-0 flex-col gap-2">
            <h3 className={LABEL}>{t(labelKey)}</h3>
            <div className="flex min-w-0 flex-wrap gap-1.5">
              {rows.length === 0 ? (
                <span className="text-xs text-muted-foreground">{t("overview.usageNoHotspot")}</span>
              ) : (
                rows.map((row) => {
                  const rawLabel = String(row.label ?? "").trim();
                  const text = displayUsageLabel(dimension, rawLabel, unlabeled);
                  const active = rawLabel !== "" && filters[dimension].trim() === rawLabel;
                  const chipClass = cn(
                    "usage-quality-chip inline-flex min-w-0 max-w-full items-center gap-1.5 rounded-pill border px-2.5 py-1 text-xs transition-colors",
                    active
                      ? "border-brand-border bg-brand-soft text-brand-strong"
                      : "border-border-subtle bg-secondary text-muted-foreground",
                  );
                  const content = (
                    <>
                      <span className="min-w-0 truncate">{text}</span>
                      <strong className="shrink-0 tabular-nums text-foreground">{formatHotspotValue(metric, row.value)}</strong>
                    </>
                  );
                  if (rawLabel === "") {
                    return (
                      <span key={`${metric}-blank`} className={chipClass} title={text}>
                        {content}
                      </span>
                    );
                  }
                  return (
                    <button
                      key={`${metric}-${rawLabel}`}
                      type="button"
                      className={cn(chipClass, "cursor-pointer text-left hover:border-border-strong hover:text-foreground")}
                      aria-pressed={active}
                      title={t("overview.usageFilterBy", { label: text })}
                      onClick={() => onDrill(dimension, rawLabel)}
                    >
                      {content}
                    </button>
                  );
                })
              )}
            </div>
          </div>
        );
      })}
    </section>
  );
}

function UsageTrend({
  timeline,
  metric,
  onMetricChange,
}: {
  timeline: readonly UsageQualityTimelineItem[];
  metric: TrendMetric;
  onMetricChange: (metric: TrendMetric) => void;
}) {
  const { t } = useI18n();
  const requestsItems = timeline.map((bucket) => ({
    time: bucket.time,
    series: {
      requests: { value: bucket.request_count },
      failures: { value: bucket.failed_request },
    },
  }));
  const latencyItems = timeline.map((bucket) => ({
    time: bucket.time,
    series: {
      ttft: { value: bucket.avg_ttft_ms },
      latency: { value: bucket.avg_duration_ms },
    },
  }));
  const successItems = timeline.map((bucket) => ({
    time: bucket.time,
    series: {
      successRate: { value: bucket.success_rate },
    },
  }));
  return (
    <section className="usage-quality-trend min-w-0" aria-label={t("overview.usageTrend")}>
      <div className="mb-2 flex flex-wrap items-center justify-between gap-2">
        <h3 className={LABEL}>{t("overview.usageTrend")}</h3>
        <SegmentedControl
          value={metric}
          onValueChange={(next) => onMetricChange(next as TrendMetric)}
          aria-label={t("overview.usageTrendMetric")}
          className="flex flex-wrap items-center gap-1"
        >
          {TREND_OPTIONS.map((option) => (
            <SegmentedControlItem key={option.id} value={option.id} active={metric === option.id}>
              {t(option.labelKey)}
            </SegmentedControlItem>
          ))}
        </SegmentedControl>
      </div>
      {metric === "requests" ? (
        <MultiLineChart
          items={requestsItems}
          series={[
            { key: "requests", name: t("overview.requests") },
            { key: "failures", name: t("overview.failed") },
          ]}
          metric="value"
          height={200}
        />
      ) : metric === "latency" ? (
        <MultiLineChart
          items={latencyItems}
          series={[
            { key: "ttft", name: t("common.avgTtft") },
            { key: "latency", name: t("overview.latency") },
          ]}
          metric="value"
          height={200}
          valueFormatter={formatDuration}
        />
      ) : (
        <MultiLineChart
          items={successItems}
          series={[{ key: "successRate", name: t("overview.usageSuccessRate") }]}
          metric="value"
          height={200}
          valueFormatter={(value) => `${Number(value || 0).toFixed(1)}%`}
        />
      )}
    </section>
  );
}

function UsageMetric({ label, value, detail }: { label: ReactNode; value: ReactNode; detail?: ReactNode }) {
  return (
    <div className="flex min-w-0 flex-col gap-0.5">
      <dt className="truncate font-sans text-label font-medium tracking-[0.06em] uppercase text-faint">{label}</dt>
      <dd className="m-0 text-sm font-semibold break-words tabular-nums text-foreground">{value}</dd>
      {detail ? <dd className="m-0 text-xs leading-relaxed break-words text-muted-foreground">{detail}</dd> : null}
    </div>
  );
}

function UsageItemRow({
  item,
  dimension,
  active,
  windowValue,
  onDrill,
}: {
  item: UsageQualityItem;
  dimension: UsageDimension;
  active: boolean;
  windowValue: string;
  onDrill: (dimension: UsageDimension, label: string) => void;
}) {
  const { t } = useI18n();
  const unlabeled = t("overview.usageUnlabeled");
  const rawLabel = String(item.label ?? "").trim();
  const drillable = rawLabel !== "";
  const text = displayUsageLabel(dimension, rawLabel, unlabeled);
  const body = (
    <>
      <span className="flex min-w-0 flex-wrap items-center gap-1.5">
        <strong className="min-w-0 text-sm font-semibold break-words text-foreground">{text}</strong>
      </span>
      <dl className="m-0 mt-2 grid min-w-0 grid-cols-2 gap-x-4 gap-y-2 sm:grid-cols-3 xl:grid-cols-5">
        <UsageMetric
          label={t("overview.requests")}
          value={formatCount(item.request_count)}
          detail={t("overview.usageShareValue", { value: formatUsagePercent(item.request_share) })}
        />
        <UsageMetric
          label={t("overview.usageSuccessRate")}
          value={formatUsagePercent(item.success_rate)}
          detail={
            <span className={item.failed_request > 0 ? "text-danger-strong" : undefined}>
              {t("overview.usageFailedCount", { count: formatCount(item.failed_request) })}
            </span>
          }
        />
        <UsageMetric
          label={t("common.duration")}
          value={formatDuration(item.avg_duration_ms)}
          detail={t("overview.usageP95", { value: formatDuration(item.p95_duration_ms) })}
        />
        <UsageMetric
          label={t("common.avgTtft")}
          value={formatDuration(item.avg_ttft_ms)}
          detail={t("overview.usageP95", { value: formatDuration(item.p95_ttft_ms) })}
        />
        <UsageMetric
          label={t("overview.tokens")}
          value={formatTokenCount(item.total_tokens)}
          detail={t("overview.usageShareValue", { value: formatUsagePercent(item.token_share) })}
        />
      </dl>
    </>
  );
  // This project loads no Tailwind preflight, so a <button> keeps its native grey background
  // and 2px outset border. Reset both explicitly (also harmless on the non-drillable <div>).
  const bodyClass =
    "min-w-0 flex-1 rounded-md border-0 bg-transparent text-left outline-none transition-colors focus-visible:ring-2 focus-visible:ring-ring";
  return (
    <li
      data-label={item.label}
      className={cn("usage-quality-row rounded-md px-2 py-3 transition-colors", active ? "bg-brand-soft/60" : "hover:bg-accent/40")}
    >
      <div className="grid min-w-0 grid-cols-[minmax(0,1fr)_auto] items-start gap-2">
        {drillable ? (
          <button
            type="button"
            className={cn(bodyClass, "cursor-pointer hover:bg-accent/40")}
            aria-pressed={active}
            title={t("overview.usageFilterBy", { label: text })}
            onClick={() => onDrill(dimension, rawLabel)}
          >
            {body}
          </button>
        ) : (
          <div className={bodyClass}>{body}</div>
        )}
        {drillable ? (
          <Link
            className="usage-quality-traffic-link inline-flex min-h-8 shrink-0 items-center gap-1 rounded-md px-1.5 text-xs text-muted-foreground no-underline outline-none hover:text-brand focus-visible:ring-2 focus-visible:ring-ring"
            to={buildUsageTrafficLinkForLabel(dimension, rawLabel, windowValue)}
            aria-label={t("overview.usageOpenTraffic", { label: text })}
            title={t("overview.usageOpenTraffic", { label: text })}
          >
            <ArrowUpRight className="size-3.5" aria-hidden="true" />
            <span className="hidden sm:inline">{t("overview.usageViewTraffic")}</span>
          </Link>
        ) : null}
      </div>
    </li>
  );
}

function UsageItemList({
  data,
  dimension,
  filters,
  windowValue,
  onDrill,
  onPage,
}: {
  data: UsageQuality;
  dimension: UsageDimension;
  filters: UsageFilters;
  windowValue: string;
  onDrill: (dimension: UsageDimension, label: string) => void;
  onPage: (page: number) => void;
}) {
  const { t } = useI18n();
  return (
    <section className="usage-quality-list min-w-0" aria-label={t("overview.usageQuality")}>
      <div className="mb-2 flex flex-wrap items-center justify-between gap-2">
        <h3 className={LABEL}>{t("overview.usageGroups", { count: formatCount(data.total) })}</h3>
        {data.total_pages > 1 ? <Pager page={data.page} totalPages={data.total_pages} total={data.total} onChange={onPage} /> : null}
      </div>
      <ul className="m-0 flex list-none flex-col p-0">
        {data.items.map((item) => {
          const rawLabel = String(item.label ?? "").trim();
          return (
            <UsageItemRow
              key={rawLabel}
              item={item}
              dimension={dimension}
              active={rawLabel !== "" && filters[dimension].trim() === rawLabel}
              windowValue={windowValue}
              onDrill={onDrill}
            />
          );
        })}
      </ul>
    </section>
  );
}

function UsageFilterChips({
  filters,
  windowValue,
  onRemove,
  onClear,
}: {
  filters: UsageFilters;
  windowValue: string;
  onRemove: (dimension: UsageDimension) => void;
  onClear: () => void;
}) {
  const { t } = useI18n();
  const active = activeUsageFilters(filters);
  if (active.length === 0) {
    return null;
  }
  const unlabeled = t("overview.usageUnlabeled");
  return (
    <div data-slot="usage-quality-filters" className="flex min-w-0 flex-wrap items-center gap-1.5">
      <span className="sr-only">{t("overview.usageActiveFilters")}</span>
      {active.map(({ dimension, value }) => (
        <button
          key={dimension}
          type="button"
          onClick={() => onRemove(dimension)}
          className="usage-quality-filter-chip filter-chip inline-flex min-h-8 min-w-0 max-w-full items-center gap-1 rounded-pill border border-brand-border bg-brand-soft px-2.5 text-xs text-brand-strong outline-none hover:border-brand focus-visible:ring-2 focus-visible:ring-ring"
        >
          <span className="min-w-0 truncate">
            {dimensionLabel(dimension, t)}: {displayUsageLabel(dimension, value, unlabeled)}
          </span>
          <X size={12} aria-hidden="true" />
        </button>
      ))}
      <Button variant="subtle" size="sm" className="min-h-8" onClick={onClear}>
        {t("common.clearFilters")}
      </Button>
      <Button asChild variant="ghost" size="sm" className="min-h-8">
        <Link to={buildUsageTrafficLink(filters, windowValue)}>
          {t("overview.usageViewFilteredTraffic")}
          <ArrowUpRight className="size-3.5" aria-hidden="true" />
        </Link>
      </Button>
    </div>
  );
}

export function UsageQualityPanel({ windowValue }: { windowValue: string }) {
  const { t } = useI18n();
  const refresh = useRefresh();
  const [dimension, setDimension] = useState<UsageDimension>("endpoint");
  const [sort, setSort] = useState<UsageSort>("requests");
  // The pager is scoped to the window it was chosen under: switching the
  // Overview window derives page 1 immediately (no stale page-2 request), while
  // changing dimension, sort or a filter resets the pager explicitly.
  const [pager, setPager] = useState<{ window: string; page: number }>(() => ({ window: windowValue, page: 1 }));
  const page = pager.window === windowValue ? pager.page : 1;
  const [filters, setFilters] = useState<UsageFilters>(() => clearUsageFilters());
  const [trendMetric, setTrendMetric] = useState<TrendMetric>("requests");

  const params: Record<string, string | number> = {
    window: windowValue,
    page,
    page_size: USAGE_PAGE_SIZE,
    sort,
  };
  if (filters.endpoint) {
    params.endpoint = filters.endpoint;
  }
  if (filters.model) {
    params.model = filters.model;
  }
  if (filters.provider) {
    params.provider = filters.provider;
  }
  const requestURL = apiURL(USAGE_PATHS[dimension], params);
  const { loading, data, error } = useJSON<UsageQuality>(
    requestURL,
    [windowValue, dimension, sort, page, filters.endpoint, filters.model, filters.provider],
    { schema: usageQualitySchema },
  );

  const selectDimension = (next: UsageDimension) => {
    setDimension(next);
    setPager({ window: windowValue, page: 1 });
  };
  const selectSort = (next: UsageSort) => {
    setSort(next);
    setPager({ window: windowValue, page: 1 });
  };
  const selectPage = (next: number) => {
    setPager({ window: windowValue, page: Math.max(1, Math.floor(next)) });
  };
  const drill = (nextDimension: UsageDimension, label: string) => {
    setFilters((current) => setUsageFilter(current, nextDimension, label));
    setPager({ window: windowValue, page: 1 });
  };
  const removeFilter = (nextDimension: UsageDimension) => {
    setFilters((current) => removeUsageFilter(current, nextDimension));
    setPager({ window: windowValue, page: 1 });
  };
  const clearFilters = () => {
    setFilters(clearUsageFilters());
    setPager({ window: windowValue, page: 1 });
  };

  // `useJSON` keeps the previous page while the next one loads. A dimension or
  // filter change is a different reading, though, so stale rows from another
  // slice are hidden behind the loading state instead of wearing the new chips.
  const matchesQuery =
    data !== null &&
    data.dimension === dimension &&
    data.filters.endpoint === filters.endpoint &&
    data.filters.model === filters.model &&
    data.filters.provider === filters.provider;
  const readyData = matchesQuery ? data : null;
  const showLoading = !error && (loading || (data !== null && readyData === null));
  const filtered = usageFiltersActive(filters);
  const isEmpty = readyData !== null && readyData.total === 0;

  return (
    <Panel
      className="usage-quality-panel"
      title={
        <div className="min-w-0">
          <h2 className="m-0 text-base font-semibold text-foreground">{t("overview.usageQuality")}</h2>
          <p className="m-0 mt-1 text-xs leading-relaxed font-normal text-muted-foreground">{t("overview.usageQualityDetail")}</p>
        </div>
      }
      actions={
        <div className="flex min-w-0 flex-wrap items-center gap-2">
          <SegmentedControl
            value={dimension}
            onValueChange={(next) => selectDimension(next as UsageDimension)}
            aria-label={t("overview.usageDimension")}
            className="flex flex-wrap items-center gap-1"
          >
            {USAGE_DIMENSIONS.map((option) => (
              <SegmentedControlItem key={option} value={option} active={dimension === option}>
                {t(DIMENSION_LABEL_KEYS[option])}
              </SegmentedControlItem>
            ))}
          </SegmentedControl>
          <SegmentedControl
            value={sort}
            onValueChange={(next) => selectSort(next as UsageSort)}
            aria-label={t("overview.usageSort")}
            className="flex flex-wrap items-center gap-1"
          >
            {USAGE_SORTS.map((option) => (
              <SegmentedControlItem key={option} value={option} active={sort === option}>
                {t(SORT_LABEL_KEYS[option])}
              </SegmentedControlItem>
            ))}
          </SegmentedControl>
        </div>
      }
      bodyClassName="gap-4"
    >
      {error ? <ErrorState title={t("overview.usageLoadError")} message={error} onRetry={refresh} /> : null}
      {showLoading && !error ? (
        <EmptyState className="usage-quality-loading" title={t("overview.usageLoading")} detail={t("overview.usageLoadingDetail")} />
      ) : null}
      {!error && !showLoading && readyData ? (
        <>
          <UsageFilterChips filters={filters} windowValue={windowValue} onRemove={removeFilter} onClear={clearFilters} />
          {isEmpty ? (
            <EmptyState
              className="usage-quality-empty"
              title={filtered ? t("overview.usageEmptyFiltered") : t("overview.usageEmpty")}
              detail={filtered ? t("overview.usageEmptyFilteredDetail") : t("overview.usageEmptyDetail")}
            />
          ) : (
            <>
              <UsageSummaryStrip summary={readyData.summary} />
              <UsageHotspotGrid dimension={dimension} hotspots={readyData.hotspots} filters={filters} onDrill={drill} />
              <UsageTrend timeline={readyData.timeline} metric={trendMetric} onMetricChange={setTrendMetric} />
              <UsageItemList
                data={readyData}
                dimension={dimension}
                filters={filters}
                windowValue={windowValue}
                onDrill={drill}
                onPage={selectPage}
              />
            </>
          )}
        </>
      ) : null}
    </Panel>
  );
}
