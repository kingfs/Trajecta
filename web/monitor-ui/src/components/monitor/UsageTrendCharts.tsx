import { useMemo, useState } from "react";
import { MultiLineChart } from "@/components/patterns/charts";
import { EmptyState } from "@/components/patterns/empty-state";
import { Panel } from "@/components/patterns/panel";
import { SegmentedControl, SegmentedControlItem } from "@/components/ui/segmented-control";
import type { UsageTrend } from "@/lib/api/schemas";
import { useI18n } from "@/lib/i18n";
import { formatDuration, formatRateAvg } from "@/lib/monitor";
import { cn } from "@/lib/utils";

/*
 * The shared usage-trend panel at the top of the Models and Channels usage
 * tabs. Every entity (model or channel) contributes one series named after
 * itself, and every chart reads the same shared time grid so switching
 * dimensions never shifts the x-axis.
 *
 * Metrics are split into one chart each (tokens) or a pair of charts
 * (requests/failures, RPM/TPM, TTFT/latency), and the dimensions mirror the
 * Overview's workspace-activity panel. The panel only draws charts when at
 * least one active entity carries trend buckets; otherwise it stays a compact
 * "No trend data" box instead of a stack of empty plots.
 */
export type UsageDataEntity = {
  summary?: { request_count?: number; total_tokens?: number } | null;
  trends?: readonly UsageTrend[] | null;
};

export type UsageTrendEntity = UsageDataEntity & {
  id: string;
  name?: string;
};

type TrendMetric = "request_count" | "failed_request" | "total_tokens" | "rpm" | "tpm" | "avg_ttft_ms" | "avg_duration_ms";
type UsageChartDimension = "requests" | "tokens" | "rate" | "latency";

type UsageChartSpec = {
  metric: TrendMetric;
  labelKey: string;
  valueFormatter?: (value: number) => string;
};

type UsageChartOption = {
  id: UsageChartDimension;
  labelKey: string;
};

const UPPER_LABEL = "m-0 text-label font-semibold uppercase tracking-[0.08em] text-faint";

const DIMENSION_OPTIONS: readonly UsageChartOption[] = [
  { id: "requests", labelKey: "overview.requestsFailures" },
  { id: "tokens", labelKey: "overview.tokens" },
  { id: "rate", labelKey: "overview.rate" },
  { id: "latency", labelKey: "overview.ttftLatency" },
];

const DIMENSION_SPECS: Record<UsageChartDimension, readonly UsageChartSpec[]> = {
  requests: [
    { metric: "request_count", labelKey: "overview.requests" },
    { metric: "failed_request", labelKey: "overview.failed" },
  ],
  tokens: [{ metric: "total_tokens", labelKey: "overview.tokens" }],
  rate: [
    { metric: "rpm", labelKey: "overview.rpm", valueFormatter: formatRateAvg },
    { metric: "tpm", labelKey: "overview.tpm", valueFormatter: formatRateAvg },
  ],
  latency: [
    { metric: "avg_ttft_ms", labelKey: "common.avgTtft", valueFormatter: formatDuration },
    { metric: "avg_duration_ms", labelKey: "overview.latency", valueFormatter: formatDuration },
  ],
};

function trendValue(trend: UsageTrend, metric: TrendMetric): number {
  return Number(trend[metric] || 0);
}

function trendHasActivity(trend: UsageTrend): boolean {
  return (
    trendValue(trend, "request_count") > 0 ||
    trendValue(trend, "failed_request") > 0 ||
    trendValue(trend, "total_tokens") > 0 ||
    trendValue(trend, "rpm") > 0 ||
    trendValue(trend, "tpm") > 0 ||
    trendValue(trend, "avg_ttft_ms") > 0 ||
    trendValue(trend, "avg_duration_ms") > 0
  );
}

/**
 * Whether an entity has anything to show for the selected window. A configured
 * channel with no requests stays out of the charts, totals and cards even when
 * the backend returns a shared grid of zero buckets for it.
 */
export function hasUsageData(entity: UsageDataEntity): boolean {
  if (Number(entity.summary?.request_count || 0) > 0 || Number(entity.summary?.total_tokens || 0) > 0) {
    return true;
  }
  return (entity.trends || []).some(trendHasActivity);
}

function sortValues(entity: UsageDataEntity): { tokens: number; requests: number } {
  const trends = entity.trends || [];
  const trendTokens = trends.reduce((sum, trend) => sum + Number(trend.total_tokens || 0), 0);
  const trendRequests = trends.reduce((sum, trend) => sum + Number(trend.request_count || 0), 0);
  return {
    tokens: trendTokens > 0 ? trendTokens : Number(entity.summary?.total_tokens || 0),
    requests: trendRequests > 0 ? trendRequests : Number(entity.summary?.request_count || 0),
  };
}

function sortEntities(entities: readonly UsageTrendEntity[]): UsageTrendEntity[] {
  return entities.slice().sort((left, right) => {
    const leftValues = sortValues(left);
    const rightValues = sortValues(right);
    if (leftValues.tokens !== rightValues.tokens) return rightValues.tokens - leftValues.tokens;
    if (leftValues.requests !== rightValues.requests) return rightValues.requests - leftValues.requests;
    return String(left.name || left.id).localeCompare(String(right.name || right.id));
  });
}

function buildChartItems(active: readonly UsageTrendEntity[], times: readonly string[], metric: TrendMetric) {
  const trendByEntity = new Map(active.map((entity) => [entity.id, new Map((entity.trends || []).map((trend) => [trend.time, trend]))]));
  return times.map((time) => {
    const series: Record<string, Record<string, number>> = {};
    for (const entity of active) {
      const trend = trendByEntity.get(entity.id)?.get(time);
      series[entity.id] = { [metric]: trend ? trendValue(trend, metric) : 0 };
    }
    return { time, series };
  });
}

export function UsageTrendCharts({ entities }: { entities: readonly UsageTrendEntity[] }) {
  const { t } = useI18n();
  const [dimension, setDimension] = useState<UsageChartDimension>("tokens");
  const { active, times } = useMemo(() => {
    const ordered = sortEntities(entities.filter(hasUsageData));
    const grid = Array.from(new Set(ordered.flatMap((entity) => (entity.trends || []).map((trend) => trend.time)))).sort();
    return { active: ordered, times: grid };
  }, [entities]);
  const series = useMemo(() => active.map((entity) => ({ key: entity.id, name: entity.name || entity.id })), [active]);

  if (!times.length) {
    return (
      <Panel title={<h2 className="m-0 text-base font-semibold text-foreground">{t("overview.trend")}</h2>} bodyClassName="gap-0 p-0">
        <div className="min-w-0 p-5">
          <EmptyState compact title={t("common.noTrend")} />
        </div>
      </Panel>
    );
  }

  const specs = DIMENSION_SPECS[dimension];
  const multi = specs.length > 1;
  return (
    <Panel
      title={<h2 className="m-0 text-base font-semibold text-foreground">{t("overview.trend")}</h2>}
      actions={
        <SegmentedControl
          value={dimension}
          onValueChange={(next) => setDimension(next as UsageChartDimension)}
          aria-label={t("overview.trend")}
        >
          {DIMENSION_OPTIONS.map((option) => (
            <SegmentedControlItem key={option.id} value={option.id} active={dimension === option.id}>
              {t(option.labelKey)}
            </SegmentedControlItem>
          ))}
        </SegmentedControl>
      }
      bodyClassName="gap-0 p-0"
    >
      <div className={cn("min-w-0 p-5", multi && "grid grid-cols-1 gap-4 sm:grid-cols-2")}>
        {specs.map((spec) => (
          <section
            key={`${dimension}-${spec.metric}`}
            className="flex min-w-0 flex-col gap-3 rounded-lg border border-border-subtle bg-secondary p-4 usage-chart-panel"
          >
            <div className={cn(UPPER_LABEL, "breakdown-title")}>{t(spec.labelKey)}</div>
            <MultiLineChart
              items={buildChartItems(active, times, spec.metric)}
              series={series}
              metric={spec.metric}
              height={multi ? 220 : 260}
              valueFormatter={spec.valueFormatter}
            />
          </section>
        ))}
      </div>
    </Panel>
  );
}
