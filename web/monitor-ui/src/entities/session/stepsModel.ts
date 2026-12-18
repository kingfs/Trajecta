/* StepsPanel's model: numbers only; the content half belongs to Task 3.11. */

export type StepItem = {
  trace_id?: string;
  step?: number;
  turn?: number;
  role?: string;
  model?: string;
  duration_ms?: number | null;
  ttft_ms?: number | null;
  prompt_tokens?: number | null;
  completion_tokens?: number | null;
};

export const STEP_COLUMNS = ["step", "role_model", "latency", "tokens"] as const;

/** The step's token total, or undefined when neither half was measured. */
export function stepTokens(step: StepItem): number | undefined {
  if (step.prompt_tokens == null && step.completion_tokens == null) return undefined;
  return (step.prompt_tokens ?? 0) + (step.completion_tokens ?? 0);
}

/** Two mobile lines: step/turn identity, then the numbers. */
export function stepMobileLines(step: StepItem, index?: number): [string, string] {
  const stepNumber = step.step ?? (index === undefined ? undefined : index + 1);
  const identity = `#${stepNumber ?? "—"}${step.turn !== undefined ? ` · turn ${step.turn}` : ""}`;
  const numbers = [step.role ?? "", step.model ?? "", step.duration_ms != null ? `${Math.round(step.duration_ms)}ms` : ""]
    .filter(Boolean)
    .join(" · ");
  return [identity, numbers];
}
