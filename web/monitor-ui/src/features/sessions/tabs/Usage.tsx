import { BreakdownList } from "@/components/monitor/BreakdownList";
import { InlineTag } from "@/components/patterns/badges";
import { Panel } from "@/components/patterns/panel";
import { Stat, StatStrip } from "@/components/patterns/stat-strip";
import type { SessionDetail } from "@/lib/api/schemas";
import { useI18n } from "@/lib/i18n";
import { formatCount, formatDuration, formatEndpointTag, formatTokenCount } from "@/lib/monitor";
import { SessionAnalysisPanel } from "../SessionAnalysisPanel";
import { SessionPerformancePanel } from "../SessionPerformancePanel";
import { SubTabs } from "../SubTabs";
import { USAGE_VIEWS, type UsageView } from "../sessionViews";

export type UsageTabProps = {
  detail: SessionDetail;
  view: UsageView;
  onViewChange: (view: UsageView) => void;
};

/*
 * The Usage tab: the summary strips the redesigned page puts under the health
 * line, plus the two panels that used to be tabs of their own.
 *
 * The old session-health and models/endpoints cards are folded in rather than
 * dropped: the strips carry the same readings as the health card (plus the
 * cache rate the performance panel owns), and Models and endpoints keeps both
 * BreakdownLists, with the failed-trace tally in its header. Performance and
 * Analysis are sub-views, so both old tabs stay one click away.
 */
export default function UsageTab({ detail, view, onViewChange }: UsageTabProps) {
  const { t } = useI18n();
  const summary = detail.summary;
  const breakdown = detail.breakdown;
  const successRate =
    summary.request_count > 0
      ? Math.round((summary.success_request / summary.request_count) * 1000) / 10
      : Number(summary.success_rate || 0);
  const failedTraces = breakdown?.failed_traces ?? 0;
  const cacheRate = Number(detail.performance?.cache_ratio || 0).toFixed(1);
  const subTabs = USAGE_VIEWS.map((item) => ({ value: item.value, label: t(item.labelKey) }));

  return (
    <div className="flex flex-col gap-4">
      <SubTabs label={t("sessionDetail.sessionViews")} value={view} tabs={subTabs} onChange={onViewChange} />

      {view === "summary" ? (
        <div className="flex flex-col gap-4">
          <StatStrip columns={4}>
            <Stat label={t("metric.totalTokens")} value={formatTokenCount(summary.total_tokens)} />
            <Stat label={t("sessions.duration")} value={formatDuration(summary.total_duration_ms, { precise: true })} />
            <Stat label={t("metric.ttft")} value={formatDuration(summary.avg_ttft, { precise: true })} />
            <Stat label={t("sessionDetail.streams")} value={summary.stream_count} />
          </StatStrip>
          <StatStrip columns={4}>
            <Stat
              label={t("common.success")}
              value={`${successRate}%`}
              detail={t("overview.successful", { count: formatCount(summary.success_request) })}
            />
            <Stat label={t("common.failed")} value={summary.failed_request} tone={summary.failed_request > 0 ? "danger" : "default"} />
            <Stat label={t("common.requests")} value={summary.request_count} />
            <Stat label={t("metric.cacheRate")} value={`${cacheRate}%`} />
          </StatStrip>
          <Panel
            className="models-endpoints-panel"
            title={<h2 className="m-0 text-base font-semibold text-foreground">{t("sessionDetail.modelsAndEndpoints")}</h2>}
            actions={
              failedTraces ? <InlineTag tone="danger">{t("sessionDetail.failedCount", { count: failedTraces })}</InlineTag> : undefined
            }
            flush
            bodyClassName="session-breakdown-grid grid grid-cols-1 gap-4 p-[var(--panel-pad)] sm:grid-cols-2"
          >
            <BreakdownList title={t("sessionDetail.models")} items={breakdown?.models ?? []} formatter={(item) => item.label} />
            <BreakdownList
              title={t("sessionDetail.endpoints")}
              items={breakdown?.endpoints ?? []}
              formatter={(item) => formatEndpointTag(item.label)}
            />
          </Panel>
        </div>
      ) : null}

      {view === "performance" ? <SessionPerformancePanel performance={detail.performance} /> : null}
      {view === "analysis" ? <SessionAnalysisPanel analysis={detail.analysis ?? []} /> : null}
    </div>
  );
}
