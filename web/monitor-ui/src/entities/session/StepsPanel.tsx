import type { ReactNode } from "react";
import { formatDuration } from "../../lib/monitor";
import { formatTokens } from "../../lib/sessionSteps";
import { STEP_COLUMNS, type StepItem, stepMobileLines } from "./stepsModel";

/*
 * The numeric half of the session steps. Content (answers, previews) arrives in
 * the second request (Task 3.11); this component never parses a cassette.
 */
export function StepsPanel({ steps, empty }: { steps: readonly StepItem[]; empty?: ReactNode }) {
  if (steps.length === 0) {
    return <>{empty ?? null}</>;
  }
  return (
    <div data-slot="steps-panel" data-columns={STEP_COLUMNS.length} className="grid">
      {steps.map((step, index) => {
        const [first, second] = stepMobileLines(step);
        return (
          <article
            key={step.trace_id ?? index}
            data-slot="step-row"
            className="grid grid-cols-2 gap-2 border-b border-border-subtle px-3 py-2 last:border-b-0 md:grid-cols-[0.6fr_1.6fr_1fr_0.8fr] md:items-center"
          >
            <span className="text-xs tabular-nums text-muted-foreground">#{step.step ?? index + 1}</span>
            <span className="min-w-0 truncate text-sm text-foreground">
              {step.role ?? "—"} · {step.model ?? "—"}
            </span>
            <span className="hidden text-xs tabular-nums text-muted-foreground md:block">
              {formatDuration(step.duration_ms)} · TTFT {formatDuration(step.ttft_ms)}
            </span>
            <span className="hidden text-xs tabular-nums text-muted-foreground md:block">
              {formatTokens((step.prompt_tokens ?? 0) + (step.completion_tokens ?? 0))}
            </span>
            <span className="col-span-2 truncate text-xs text-muted-foreground md:hidden">{first}</span>
            <span className="col-span-2 text-xs tabular-nums text-muted-foreground md:hidden">{second}</span>
          </article>
        );
      })}
    </div>
  );
}
