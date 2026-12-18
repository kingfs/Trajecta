import { Link } from "react-router-dom";
import { EmptyState } from "@/components/patterns/empty-state";
import { Stat, StatStrip } from "@/components/patterns/stat-strip";
import { Button } from "@/components/ui/button";
import type { SessionDetail } from "@/lib/api/schemas";
import { useI18n } from "@/lib/i18n";
import { formatDuration, formatTokenCount } from "@/lib/monitor";

const DASH = "—";

export default function UsageTab({ detail }: { detail: SessionDetail | null }) {
  const { t } = useI18n();
  const summary = detail?.summary;
  if (!summary) {
    return (
      <EmptyState
        title={t("sessionDetail.noUsage")}
        action={
          <Button asChild variant="primary" className="min-h-11">
            <Link to="/channels">{t("sessionDetail.goToChannels")}</Link>
          </Button>
        }
      />
    );
  }
  const success = summary.request_count > 0 ? Math.round((summary.success_request / summary.request_count) * 1000) / 10 : 0;
  return (
    <div className="flex flex-col gap-4">
      <StatStrip columns={4}>
        <Stat label={t("metric.totalTokens")} value={formatTokenCount(summary.total_tokens)} />
        <Stat label={t("sessions.duration")} value={formatDuration(summary.total_duration_ms, { precise: true })} />
        <Stat label={t("metric.ttft")} value={formatDuration(summary.avg_ttft, { precise: true })} />
        <Stat label={t("sessionDetail.streams")} value={summary.stream_count} />
      </StatStrip>
      <StatStrip columns={4}>
        <Stat label={t("common.success")} value={`${success}%`} />
        <Stat label={t("common.failed")} value={summary.failed_request} />
        <Stat label={t("common.requests")} value={summary.request_count} />
        <Stat label={t("metric.cacheRate")} value={DASH} />
      </StatStrip>
    </div>
  );
}
