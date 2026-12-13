import { Stat, StatStrip } from "@/components/patterns/stat-strip";
import type { SessionDetail } from "@/lib/api/schemas";
import { useI18n } from "@/lib/i18n";
import { formatDuration, formatTokenCount } from "@/lib/monitor";

const DASH = "—";

export default function UsageTab({ detail }: { detail: SessionDetail | null }) {
  const { t } = useI18n();
  const summary = detail?.summary;
  return (
    <StatStrip columns={4}>
      <Stat label={t("metric.totalTokens")} value={summary ? formatTokenCount(summary.total_tokens) : DASH} />
      <Stat label={t("sessions.duration")} value={summary ? formatDuration(summary.total_duration_ms, { precise: true }) : DASH} />
      <Stat label={t("metric.ttft")} value={summary ? formatDuration(summary.avg_ttft, { precise: true }) : DASH} />
      <Stat label={t("sessionDetail.streams")} value={summary ? summary.stream_count : DASH} />
    </StatStrip>
  );
}
