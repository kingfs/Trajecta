import type { ReactNode } from "react";
import { Stat, StatStrip } from "@/components/patterns/stat-strip";
import type { Overview } from "@/lib/api/schemas";
import { useI18n } from "@/lib/i18n";
import { formatCount, formatDuration, formatRateAvg, formatTokenCount } from "@/lib/monitor";

/*
 * The four summary cells shared by Overview and Live: requests, total request
 * time, RPM and TPM.
 *
 * The strip is the first-glance read, so it keeps only the values that answer
 * "how much traffic, how slow, how fast" and leaves the rest of the story to
 * the charts and the review queue. The separate failure/recent-failure cell is
 * gone because the requests cell already carries the denominator and success
 * rate, and the peak values moved onto the trend curves instead of sharing a
 * cell with the current rate.
 *
 * Live passes the RPM/TPM sparklines so the same summary keeps its live shape;
 * Overview leaves them empty because its trend panels already carry the shape.
 */
export type KpiSparklines = {
  rpm?: ReactNode;
  tpm?: ReactNode;
};

export type KpiRowProps = {
  summary?: Overview["summary"];
  ariaLabel?: string;
  sparklines?: KpiSparklines;
};

export function KpiRow({ summary, ariaLabel, sparklines }: KpiRowProps) {
  const { t } = useI18n();
  return (
    <StatStrip aria-label={ariaLabel ?? t("overview.title")} columns={4} className="overview-kpi-grid mb-0">
      <Stat
        label={t("overview.requests")}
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
        label={t("overview.totalRequestTime")}
        value={formatDuration(summary?.avg_duration_ms ?? 0)}
        detail={
          <span className="flex flex-col gap-0.5">
            <span>
              {t("common.avgTtft")} {formatDuration(summary?.avg_ttft_ms ?? 0)}
            </span>
            <span>{t("overview.p95Total", { value: formatDuration(summary?.p95_duration_ms ?? 0) })}</span>
          </span>
        }
      />
      <Stat
        label={t("overview.rpm")}
        value={formatCount(summary?.current_rpm ?? 0)}
        detail={t("overview.rateAvgDetail", { avg: formatRateAvg(summary?.avg_rpm ?? 0) })}
        spark={sparklines?.rpm}
      />
      <Stat
        label={t("overview.tpm")}
        value={formatTokenCount(summary?.current_tpm ?? 0)}
        title={`${t("overview.tokens")} ${summary?.total_tokens ?? 0}`}
        detail={
          <span className="flex flex-col gap-0.5">
            <span>
              {t("overview.tokens")} {formatTokenCount(summary?.total_tokens ?? 0)}
            </span>
            <span>{t("overview.rateAvgDetail", { avg: formatRateAvg(summary?.avg_tpm ?? 0) })}</span>
          </span>
        }
        spark={sparklines?.tpm}
      />
    </StatStrip>
  );
}
