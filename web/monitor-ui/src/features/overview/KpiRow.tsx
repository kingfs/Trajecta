import { Stat, StatStrip } from "@/components/patterns/stat-strip";
import type { Overview } from "@/lib/api/schemas";
import { useI18n } from "@/lib/i18n";
import { formatDuration, formatTokenCount } from "@/lib/monitor";

/*
 * Four KPIs (Task 3.19): requests+success, failures+pending, latency (TTFT and
 * total merged), tokens+RPM/TPM. The old eight cards repeated the same numbers.
 */
export function KpiRow({ summary }: { summary: Overview["summary"] | undefined }) {
  const { t } = useI18n();
  const total = Number(summary?.request_count ?? 0);
  const successRate = Number(summary?.success_rate ?? 0);
  return (
    <StatStrip columns={4}>
      <Stat label={`${t("common.requests")} · ${t("common.success")}`} value={total} detail={`${successRate.toFixed(1)}%`} />
      <Stat
        label={`${t("common.failed")} · ${t("overview.pending")}`}
        value={Number(summary?.failed_request ?? 0)}
        detail={`${t("common.failed")} · ${Number(summary?.failed_request ?? 0)}`}
      />
      <Stat
        label={t("metric.latency")}
        value={formatDuration(Number(summary?.avg_duration_ms ?? 0), { precise: true })}
        detail={`TTFT ${formatDuration(Number(summary?.avg_ttft_ms ?? 0), { precise: true })}`}
      />
      <Stat
        label={`${t("overview.tokens")} · ${t("overview.rpm")}/${t("overview.tpm")}`}
        value={formatTokenCount(Number(summary?.total_tokens ?? 0))}
        detail={`${Number(summary?.current_rpm ?? 0).toFixed(1)} / ${formatTokenCount(Number(summary?.current_tpm ?? 0))}`}
      />
    </StatStrip>
  );
}
