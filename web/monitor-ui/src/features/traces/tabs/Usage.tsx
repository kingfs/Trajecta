import { Stat, StatStrip } from "@/components/patterns/stat-strip";
import { useI18n } from "@/lib/i18n";
import { formatCacheRate, formatDuration, formatTokenCount, formatTokenRate } from "@/lib/monitor";
import type { TraceTabProps } from "../TraceDetailPage";

/*
 * The usage tab (Task 3.1 skeleton; the full breakdown lands in Task 3.5).
 *
 * The numbers already travel in the trace detail payload, so this panel reads
 * nothing else: the token counters, the cache split and the timings are the
 * exchange's own facts. A counter that the cassette did not record renders as
 * "—", never as a zero, because "not measured" and "zero tokens" are different
 * answers.
 */

const DASH = "—";

function countValue(value: number | undefined): string {
  return value === undefined ? DASH : formatTokenCount(value);
}

export default function UsageTab({ detail }: TraceTabProps) {
  const { t } = useI18n();
  const usage = detail?.header.usage;
  const header = detail?.header.meta;
  const performance = detail?.performance;

  const promptTokens = usage?.prompt_tokens ?? performance?.prompt_tokens;
  const completionTokens = usage?.completion_tokens ?? performance?.completion_tokens;
  const cachedTokens = usage?.prompt_tokens_details?.cached_tokens ?? performance?.cached_tokens;
  const totalTokens = usage?.total_tokens ?? performance?.total_tokens;
  const durationMs = header?.duration_ms ?? performance?.duration_ms;
  const ttftMs = header?.ttft_ms ?? performance?.ttft_ms;

  return (
    <div className="flex flex-col gap-4">
      <StatStrip columns={4}>
        <Stat label={t("metric.inputTokens")} value={countValue(promptTokens)} />
        <Stat label={t("metric.outputTokens")} value={countValue(completionTokens)} />
        <Stat label={t("metric.cachedTokens")} value={countValue(cachedTokens)} />
        <Stat label={t("metric.totalTokens")} value={countValue(totalTokens)} />
      </StatStrip>
      <StatStrip columns={4}>
        <Stat label={t("sessions.duration")} value={durationMs === undefined ? DASH : formatDuration(durationMs, { precise: true })} />
        <Stat label="ttft" value={ttftMs === undefined ? DASH : formatDuration(ttftMs, { precise: true })} />
        <Stat
          label={t("traceDetail.metaRate")}
          value={totalTokens === undefined || !durationMs ? DASH : formatTokenRate(totalTokens, durationMs)}
        />
        <Stat
          label={t("metric.cacheRate")}
          value={cachedTokens === undefined || totalTokens === undefined ? DASH : formatCacheRate(cachedTokens, totalTokens)}
        />
      </StatStrip>
    </div>
  );
}
