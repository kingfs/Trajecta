import { Stat, StatStrip } from "@/components/patterns/stat-strip";
import type { Overview } from "@/lib/api/schemas";
import { useI18n } from "@/lib/i18n";
import { formatCount, formatDuration, formatRateAvg, formatTokenCount } from "@/lib/monitor";

/*
 * The overview KPI row from the new dashboard (PR #147): four composite cells
 * on one strip rather than eight equal cards. The four cells keep every reading
 * the old eight cards showed - requests, success rate, successful count and
 * active sessions; failures and recent failures; total latency with its p95,
 * plus average/p95 TTFT; tokens, streaming traces, and RPM/TPM current, average
 * and peak - so the layout got denser without dropping a field.
 */
export function KpiRow({ summary, recentFailures }: { summary?: Overview["summary"]; recentFailures: number }) {
  const { t } = useI18n();
  const failed = Number(summary?.failed_request ?? 0);
  return (
    <StatStrip aria-label={t("overview.title")} columns={4} className="overview-kpi-grid mb-0">
      <Stat
        label={`${t("overview.requests")} · ${t("common.success")}`}
        value={formatCount(summary?.request_count ?? 0)}
        detail={
          <span className="flex flex-col gap-0.5">
            <span>
              {Number(summary?.success_rate ?? 0).toFixed(1)}% ·{" "}
              {t("overview.successful", { count: formatCount(summary?.success_request ?? 0) })}
            </span>
            <span>{t("overview.activeSessions", { count: formatCount(summary?.session_count ?? 0) })}</span>
          </span>
        }
      />
      <Stat
        label={t("overview.failed")}
        value={formatCount(summary?.failed_request ?? 0)}
        detail={t("overview.recentFailures", { count: recentFailures })}
        tone={failed > 0 ? "danger" : "default"}
      />
      <Stat
        label={t("overview.latency")}
        value={formatDuration(summary?.avg_duration_ms ?? 0)}
        detail={
          <span className="flex flex-col gap-0.5">
            <span>p95 {formatDuration(summary?.p95_duration_ms ?? 0)}</span>
            <span>
              {t("common.avgTtft")} {formatDuration(summary?.avg_ttft_ms ?? 0)} · p95 {formatDuration(summary?.p95_ttft_ms ?? 0)}
            </span>
          </span>
        }
      />
      <Stat
        label={t("overview.tokens")}
        value={formatTokenCount(summary?.total_tokens ?? 0)}
        title={String(summary?.total_tokens ?? 0)}
        detail={
          <span className="flex flex-col gap-0.5">
            <span>{t("overview.streamingTraces", { count: formatCount(summary?.stream_count ?? 0) })}</span>
            <span>
              {t("overview.rpm")} {formatCount(summary?.current_rpm ?? 0)} ·{" "}
              {t("overview.rateDetail", {
                avg: formatRateAvg(summary?.avg_rpm ?? 0),
                peak: formatCount(summary?.peak_rpm ?? 0),
              })}
            </span>
            <span>
              {t("overview.tpm")} {formatTokenCount(summary?.current_tpm ?? 0)} ·{" "}
              {t("overview.rateDetail", {
                avg: formatRateAvg(summary?.avg_tpm ?? 0),
                peak: formatTokenCount(summary?.peak_tpm ?? 0),
              })}
            </span>
          </span>
        }
      />
    </StatStrip>
  );
}
