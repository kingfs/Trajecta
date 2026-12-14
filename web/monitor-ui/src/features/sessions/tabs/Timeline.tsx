import { EmptyState } from "@/components/patterns/empty-state";
import { StepsPanel } from "@/entities/session/StepsPanel";
import type { StepItem } from "@/entities/session/stepsModel";
import type { SessionDetail } from "@/lib/api/schemas";
import { useI18n } from "@/lib/i18n";
import { formatTokenCount } from "@/lib/monitor";

/*
 * The session timeline reads the numbers the session detail already carries
 * (Task 3.11): one row per request, rendered by the shared StepsPanel entity.
 * The content half is the trace page's job, so a row links there instead of
 * re-parsing cassettes in this tab.
 */
function timelineSteps(detail: SessionDetail | null): StepItem[] {
  return (detail?.timeline ?? []).map((item, index) => ({
    trace_id: item.trace_id,
    step: index + 1,
    role: item.model,
    model: item.endpoint,
    duration_ms: item.duration_ms,
    ttft_ms: item.ttft_ms,
    prompt_tokens: item.total_tokens,
    completion_tokens: 0,
  }));
}

export default function TimelineTab({ detail }: { detail: SessionDetail | null }) {
  const { t } = useI18n();
  const steps = timelineSteps(detail);
  if (steps.length === 0) {
    return (
      <EmptyState
        title={t("sessionDetail.noTimeline")}
        action={<span className="text-xs text-faint">{formatTokenCount(detail?.summary?.total_tokens ?? 0)} token</span>}
      />
    );
  }
  return <StepsPanel steps={steps} empty={null} />;
}
