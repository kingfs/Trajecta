/* StepsPanel's model: numbers only; the content half belongs to Task 3.11. */

export type StepItem = {
  trace_id?: string;
  step?: number;
  turn?: number;
  role?: string;
  model?: string;
  duration_ms?: number;
  ttft_ms?: number;
  prompt_tokens?: number;
  completion_tokens?: number;
};

export const STEP_COLUMNS = ["step", "role_model", "latency", "tokens"] as const;

/** Two mobile lines: step/turn identity, then the numbers. */
export function stepMobileLines(step: StepItem): [string, string] {
  const identity = `#${step.step ?? "—"}${step.turn !== undefined ? ` · turn ${step.turn}` : ""}`;
  const numbers = [step.role ?? "", step.model ?? "", step.duration_ms !== undefined ? `${Math.round(step.duration_ms)}ms` : ""]
    .filter(Boolean)
    .join(" · ");
  return [identity, numbers];
}
