import { useMemo, useState } from "react";
import { InlineTag } from "@/components/patterns/badges";
import { MessageContent } from "@/components/patterns/display";
import { EmptyState } from "@/components/patterns/empty-state";
import { useI18n } from "../../lib/i18n";
import { Card } from "../ui/card";

function valueText(value: unknown): string {
  if (value === null || value === undefined) return "";
  if (typeof value === "string") return value;
  return JSON.stringify(value, null, 2);
}

/*
 * The panel and its steps, written against the primitives instead of the legacy
 * sheet. A step is a card of its own inside the panel because the reader scans
 * turns, and the source of the turn is what colours its left edge: the user's
 * opening message and the agent's answer must not look the same. The two tones
 * are the same tokens the rest of the console uses for those two kinds of text.
 */
const PANEL =
  "session-trajectory-panel mb-0 block overflow-hidden rounded-xl border border-border-subtle bg-card p-0 shadow-[0_1px_2px_rgba(0,0,0,0.04)]";
const PANEL_HEAD = "panel-head mb-0 flex flex-wrap items-start justify-between gap-3 border-b border-border-subtle px-5 py-4";
const LIST = "session-trajectory-list flex flex-col gap-4 p-5";
const STEP =
  "session-trajectory-step grid grid-cols-[32px_minmax(0,1fr)] gap-3 rounded-lg border border-border-subtle bg-secondary bg-none p-4";
const STEP_USER = "border-l-2 border-l-brand";
const STEP_AGENT = "border-l-2 border-l-success";
const MARKER = "session-trajectory-marker grid size-7 place-items-center rounded-full bg-accent font-mono text-xs text-muted-foreground";
const BODY = "session-trajectory-body grid min-w-0 content-start gap-3";
const STEP_HEAD = "session-trajectory-head mb-0 flex flex-wrap items-start justify-between gap-3";
const MODEL = "session-trajectory-model mt-1 block font-mono text-[11px] text-faint";
const MESSAGE = "session-trajectory-message text-sm leading-relaxed text-foreground";
const INSET = "rounded-md bg-input p-3";
const PRE = "m-0 mt-2 font-mono text-[11px] whitespace-pre-wrap wrap-anywhere text-muted-foreground";
const MORE = "conversation-more mt-0 cursor-pointer justify-self-start border-0 bg-transparent p-0 text-xs text-brand hover:underline";
const TAG_ROW = "trace-tag-group flex flex-wrap items-center gap-1.5";

/*
 * The ATIF-v1.8 payload (`internal/trajectory`), narrowed to the members this
 * panel draws. `lib/api/schemas.ts` has no schema for the endpoint, so the read
 * arrives as `unknown` and the assertion in the component is the one place the
 * shape is committed to.
 */
type TrajectoryToolCall = {
  tool_call_id?: string;
  function_name?: string;
  arguments?: Record<string, unknown>;
};

type TrajectoryResult = {
  source_call_id?: string;
  content?: string;
};

type TrajectoryStep = {
  step_id: number;
  source?: string;
  message?: string;
  model_name?: string;
  reasoning_content?: string;
  reasoning_effort?: string;
  tool_calls?: TrajectoryToolCall[];
  observation?: { results?: TrajectoryResult[] };
  metrics?: { prompt_tokens?: number; completion_tokens?: number };
};

type AtifTrajectory = {
  steps?: TrajectoryStep[];
  agent?: { name?: string; version?: string };
};

type SessionStepProps = {
  step: TrajectoryStep;
  index: number;
};

function SessionStep({ step, index }: SessionStepProps) {
  const { t } = useI18n();
  const [expanded, setExpanded] = useState(false);
  const message = valueText(step.message);
  const reasoning = valueText(step.reasoning_content);
  const tools: TrajectoryToolCall[] = Array.isArray(step.tool_calls) ? step.tool_calls : [];
  const observationResults = step.observation?.results;
  const results: TrajectoryResult[] = Array.isArray(observationResults) ? observationResults : [];
  const long = message.length > 900 || reasoning.length > 900;
  return (
    <article
      className={`${STEP} ${step.source === "user" ? STEP_USER : step.source === "agent" ? STEP_AGENT : ""} session-trajectory-${step.source || "unknown"}`.trim()}
    >
      <div className={MARKER}>{index + 1}</div>
      <div className={BODY}>
        <header className={STEP_HEAD}>
          <div>
            <strong className="block text-sm font-semibold capitalize text-foreground">
              {step.source || t("sessionDetail.unknownModel")}
            </strong>
            {step.model_name ? <span className={MODEL}>{step.model_name}</span> : null}
          </div>
          <div className={TAG_ROW}>
            {step.reasoning_effort ? <InlineTag tone="accent">{step.reasoning_effort}</InlineTag> : null}
            {step.metrics ? (
              <InlineTag tone="green">
                {t("sessionDetail.trajectoryTokens", { count: (step.metrics.prompt_tokens || 0) + (step.metrics.completion_tokens || 0) })}
              </InlineTag>
            ) : null}
          </div>
        </header>
        {message ? <MessageContent value={message} format="markdown" renderMarkdown={!long || expanded} className={MESSAGE} /> : null}
        {reasoning ? (
          <details className={`${INSET} session-trajectory-reasoning text-xs text-muted-foreground`}>
            <summary className="cursor-pointer text-xs font-medium text-muted-foreground">{t("sessionDetail.reasoning")}</summary>
            <pre className={PRE}>{reasoning}</pre>
          </details>
        ) : null}
        {tools.map((tool, toolIndex) => (
          <div
            className={`${INSET} session-trajectory-tool grid`}
            // biome-ignore lint/suspicious/noArrayIndexKey: two tool calls can repeat the call id or the function name
            key={`${tool.tool_call_id || tool.function_name}-${toolIndex}`}
          >
            <InlineTag tone="gold">{tool.function_name || t("conversation.toolCall")}</InlineTag>
            <pre className={PRE}>{JSON.stringify(tool.arguments || {}, null, 2)}</pre>
          </div>
        ))}
        {results.map((result, resultIndex) => (
          <div
            className={`${INSET} session-trajectory-result grid`}
            // biome-ignore lint/suspicious/noArrayIndexKey: two results can repeat the source call id
            key={`${result.source_call_id || "result"}-${resultIndex}`}
          >
            <InlineTag tone="green">{t("conversation.result")}</InlineTag>
            <pre className={PRE}>{result.content || ""}</pre>
          </div>
        ))}
        {long ? (
          <button type="button" className={MORE} onClick={() => setExpanded((value) => !value)}>
            {expanded ? t("common.hide") : t("common.show")}
          </button>
        ) : null}
      </div>
    </article>
  );
}

export type SessionTrajectoryProps = {
  /**
   * The ATIF-v1.8 export. The endpoint has no schema, so the caller's `useJSON`
   * hands it over as `unknown`; the assertion below is where this panel commits
   * to the subset of the payload it renders.
   */
  trajectory: unknown;
  loading?: boolean;
  /** The read's error message; `useJSON` reports "" when there is none. */
  error?: string;
};

export function SessionTrajectory({ trajectory, loading, error }: SessionTrajectoryProps) {
  const { t } = useI18n();
  const data = trajectory as AtifTrajectory | null;
  const steps = useMemo(() => data?.steps || [], [data]);
  if (loading) return <EmptyState title={t("sessionDetail.loadingTrajectory")} detail={t("sessionDetail.loadingTrajectoryDetail")} />;
  if (error) return <EmptyState title={t("sessionDetail.trajectoryError")} detail={error} tone="danger" />;
  if (!steps.length) return <EmptyState title={t("sessionDetail.noTrajectory")} detail={t("sessionDetail.noTrajectoryDetail")} />;
  return (
    <Card as="section" className={PANEL}>
      <div className={PANEL_HEAD}>
        <div className="min-w-0">
          <h2 className="m-0 text-base font-semibold text-foreground">{t("sessionDetail.trajectory")}</h2>
          <p className="panel-subtitle m-0 mt-0.5 text-xs leading-relaxed text-muted-foreground">
            {t("sessionDetail.trajectoryDetail", { count: steps.length })}
          </p>
        </div>
        <InlineTag tone="accent">{data?.agent?.name || "agent"}</InlineTag>
      </div>
      <div className={LIST}>
        {steps.map((step, index) => (
          <SessionStep
            // biome-ignore lint/suspicious/noArrayIndexKey: the id comes from the export; the index keeps a repeated id distinct
            key={`${step.step_id}-${index}`}
            step={step}
            index={index}
          />
        ))}
      </div>
    </Card>
  );
}
