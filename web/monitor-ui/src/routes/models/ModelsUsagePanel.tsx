import { useMemo } from "react";
import { useSearchParams } from "react-router-dom";
import { hasUsageData, UsageTrendCharts, type UsageTrendEntity } from "@/components/monitor/UsageTrendCharts";
import { EmptyState } from "@/components/patterns/empty-state";
import { Stat, StatStrip } from "@/components/patterns/stat-strip";
import { useJSON } from "@/hooks/useJSON";
import { apiPaths, apiURL } from "@/lib/api";
import { type ModelList, type ModelListItem, modelListSchema } from "@/lib/api/schemas";
import { useI18n } from "@/lib/i18n";
import { formatCount, normalizeAnalyticsWindow } from "@/lib/monitor";

type Translate = (key: string, values?: Record<string, unknown>) => string;

/*
 * The traffic-facing half of the model page: it answers "what is being used"
 * over the selected window. The chart panel and the summary strip are the
 * whole panel now; the old model-card grid, search and pager are gone, and the
 * Inventory tab owns the configured models. Only models with traffic in the
 * window appear here - the backend already filters, and the panel filters
 * defensively too.
 *
 * The panel owns its window read but not the window picker: the window is the
 * page header's control and is rendered by the tab strip's actions slot.
 */
export function ModelsUsagePanel() {
  const { t } = useI18n();
  const [searchParams] = useSearchParams();
  const windowValue = normalizeAnalyticsWindow(searchParams.get("window") ?? undefined);
  const params = new URLSearchParams();
  params.set("window", windowValue);
  const models = useJSON<ModelList>(apiURL(apiPaths.models, params), [windowValue], { schema: modelListSchema });
  const items = useMemo(() => (models.data?.items ?? []).filter(hasUsageData), [models.data]);
  const totals = useMemo(() => summarizeModels(items), [items]);
  const chartEntities = useMemo<UsageTrendEntity[]>(
    () => items.map((item) => ({ id: item.model, name: item.display_name || item.model, summary: item.summary, trends: item.trends })),
    [items],
  );

  return (
    <>
      {models.error ? <EmptyState title={t("models.loadError")} detail={models.error} tone="danger" /> : null}
      {models.loading && !models.data ? <EmptyState title={t("models.loading")} detail={t("models.loadingDetail")} /> : null}
      {models.data ? (
        <>
          <UsageTrendCharts entities={chartEntities} />
          <StatStrip className="mb-0" aria-label={t("models.catalogTitle")}>
            <Stat label={t("models.title")} value={formatCount(items.length)} />
            <Stat label={t("common.requests")} value={formatCount(totals.requests)} />
            <Stat label={t("common.failed")} value={formatCount(totals.failed)} tone={totals.failed ? "danger" : "default"} />
            <Stat label={t("common.tokens")} value={formatCount(totals.tokens)} detail={usageCoverageDetail(totals.missing, t)} />
          </StatStrip>
          {items.length === 0 ? <EmptyState title={t("models.noModels")} detail={t("models.noModelsDetail")} /> : null}
        </>
      ) : null}
    </>
  );
}

function summarizeModels(items: readonly ModelListItem[]) {
  return items.reduce(
    (state, item) => {
      const summary = item.summary;
      state.requests += Number(summary.request_count || 0);
      state.failed += Number(summary.failed_request || 0);
      state.missing += Number(summary.missing_usage_request || 0);
      state.tokens += Number(summary.total_tokens || 0);
      return state;
    },
    { requests: 0, failed: 0, tokens: 0, missing: 0 },
  );
}

function usageCoverageDetail(missing: number | undefined, t: Translate): string {
  const count = Number(missing || 0);
  return count > 0 ? t("providers.missingUsage", { count: formatCount(count) }) : "";
}
