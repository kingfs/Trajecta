import { Stat, StatStrip } from "@/components/patterns/stat-strip";
import type { Overview } from "@/lib/api/schemas";
import { useI18n } from "@/lib/i18n";
import { formatCount, formatDuration, formatRateAvg, formatTokenCount } from "@/lib/monitor";

/*
 * The overview KPI row from the new dashboard (PR #147): four cells on one strip
 * rather than eight equal cards. Design decision: each cell carries at most one
 * line of supporting copy (it truncates with a title on narrow widths), and each
 * main value matches its label - Requests is always the total request count,
 * never the success count.
 *
 * Fields removed from this row are read in context elsewhere: active sessions
 * and streaming traces on the Traffic page (sessions / session usage), p95 TTFT
 * on the TTFT trend panel and the Live page, and the instant RPM/TPM on the
 * trend charts (this row now uses window averages only).
 */
export function KpiRow({ summary, recentFailures }: { summary?: Overview["summary"]; recentFailures: number }) {
  const { t } = useI18n();
  const failed = Number(summary?.failed_request ?? 0);
  const successDetail = `${t("overview.kpiSuccessRate", { rate: (summary?.success_rate ?? 0).toFixed(1) })} · ${t("overview.successful", { count: formatCount(summary?.success_request ?? 0) })} · ${t("overview.kpiFailedCount", { count: formatCount(failed) })}`;
  const failuresDetail = t("overview.recentFailures", { count: recentFailures });
  const latencyDetail = t("overview.kpiLatencyDetail", {
    p95: formatDuration(summary?.p95_duration_ms ?? 0),
    ttft: formatDuration(summary?.avg_ttft_ms ?? 0),
  });
  const rateDetail = t("overview.kpiRateDetail", {
    rpm: formatRateAvg(summary?.avg_rpm ?? 0),
    tpm: formatRateAvg(summary?.avg_tpm ?? 0),
    peak: formatTokenCount(summary?.peak_tpm ?? 0),
  });
  return (
    <StatStrip aria-label={t("overview.title")} columns={4} className="overview-kpi-grid mb-0">
      <Stat
        label={t("overview.requests")}
        value={formatCount(summary?.request_count ?? 0)}
        detail={
          <span className="block truncate" title={successDetail}>
            {successDetail}
          </span>
        }
      />
      <Stat
        label={t("overview.failed")}
        value={formatCount(summary?.failed_request ?? 0)}
        detail={
          <span className="block truncate" title={failuresDetail}>
            {failuresDetail}
          </span>
        }
        tone={failed > 0 ? "danger" : "default"}
      />
      <Stat
        label={t("overview.latency")}
        value={formatDuration(summary?.avg_duration_ms ?? 0)}
        detail={
          <span className="block truncate" title={latencyDetail}>
            {latencyDetail}
          </span>
        }
      />
      <Stat
        label={t("overview.tokens")}
        value={formatTokenCount(summary?.total_tokens ?? 0)}
        title={String(summary?.total_tokens ?? 0)}
        detail={
          <span className="block truncate" title={rateDetail}>
            {rateDetail}
          </span>
        }
      />
    </StatStrip>
  );
}
