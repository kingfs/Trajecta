import { DetailMetaPill } from "@/components/patterns/badges";
import { EmptyState } from "@/components/patterns/empty-state";
import { Stat, StatStrip } from "@/components/patterns/stat-strip";
import type { Performance } from "@/lib/api/schemas";
import { useI18n } from "@/lib/i18n";
import { formatDuration, formatTokenCount } from "@/lib/monitor";

/*
 * The session's aggregate latency and token readings, the legacy Perf tab.
 *
 * On the redesigned page this is the "Performance" sub-view of Usage, so the
 * headings and stat strips line up with the usage summary: the strip is the
 * page-level frame (not a card in a card), followed by the token breakdown as
 * metadata pills.
 */
export function SessionPerformancePanel({ performance }: { performance?: Performance }) {
  const { t } = useI18n();
  if (!performance) {
    return <EmptyState title={t("sessionDetail.noPerformanceData")} detail={t("sessionDetail.noPerformanceDataDetail")} />;
  }
  return (
    <section className="performance-panel flex flex-col gap-3">
      <h2 className="m-0 text-base font-semibold text-foreground">{t("sessionDetail.latencyAndTokens")}</h2>
      <StatStrip columns={6} className="mb-0">
        <Stat label={t("common.requests")} value={performance.request_count || 0} />
        <Stat label={t("common.success")} value={`${Number(performance.success_rate || 0).toFixed(1)}%`} tone="success" />
        <Stat label={t("sessionDetail.duration")} value={formatDuration(performance.duration_ms || 0, { precise: true })} />
        <Stat label="TTFT" value={formatDuration(performance.ttft_ms || 0, { precise: true })} />
        <Stat label={t("sessionDetail.tokensPerSec")} value={Number(performance.tokens_per_sec || 0).toFixed(2)} tone="warning" />
        <Stat label={t("sessionDetail.cache")} value={`${Number(performance.cache_ratio || 0).toFixed(1)}%`} />
      </StatStrip>
      <div className="flex flex-wrap items-center gap-2 detail-meta-strip">
        <DetailMetaPill label={t("sessionDetail.totalTokens")} value={formatTokenCount(performance.total_tokens || 0)} />
        <DetailMetaPill label={t("sessionDetail.input")} value={formatTokenCount(performance.prompt_tokens || 0)} />
        <DetailMetaPill label={t("sessionDetail.output")} value={formatTokenCount(performance.completion_tokens || 0)} />
        <DetailMetaPill label={t("sessionDetail.cached")} value={formatTokenCount(performance.cached_tokens || 0)} />
      </div>
    </section>
  );
}
