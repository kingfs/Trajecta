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
    <article className={`session-trajectory-step session-trajectory-${step.source || "unknown"}`}>
      <div className="session-trajectory-marker">{index + 1}</div>
      <div className="session-trajectory-body">
        <header className="session-trajectory-head">
          <div>
            <strong>{step.source || t("sessionDetail.unknownModel")}</strong>
            {step.model_name ? <span className="session-trajectory-model">{step.model_name}</span> : null}
          </div>
          <div className="trace-tag-group">
            {step.reasoning_effort ? <InlineTag tone="accent">{step.reasoning_effort}</InlineTag> : null}
            {step.metrics ? (
              <InlineTag tone="green">
                {t("sessionDetail.trajectoryTokens", { count: (step.metrics.prompt_tokens || 0) + (step.metrics.completion_tokens || 0) })}
              </InlineTag>
            ) : null}
          </div>
        </header>
        {message ? (
          <MessageContent value={message} format="markdown" renderMarkdown={!long || expanded} className="session-trajectory-message" />
        ) : null}
        {reasoning ? (
          <details className="session-trajectory-reasoning">
            <summary>{t("sessionDetail.reasoning")}</summary>
            <pre>{reasoning}</pre>
          </details>
        ) : null}
        {tools.map((tool, toolIndex) => (
          <div
            className="session-trajectory-tool"
            // biome-ignore lint/suspicious/noArrayIndexKey: two tool calls can repeat the call id or the function name
            key={`${tool.tool_call_id || tool.function_name}-${toolIndex}`}
          >
            <InlineTag tone="gold">{tool.function_name || t("conversation.toolCall")}</InlineTag>
            <pre>{JSON.stringify(tool.arguments || {}, null, 2)}</pre>
          </div>
        ))}
        {results.map((result, resultIndex) => (
          <div
            className="session-trajectory-result"
            // biome-ignore lint/suspicious/noArrayIndexKey: two results can repeat the source call id
            key={`${result.source_call_id || "result"}-${resultIndex}`}
          >
            <InlineTag tone="green">{t("conversation.result")}</InlineTag>
            <pre>{result.content || ""}</pre>
          </div>
        ))}
        {long ? (
          <button type="button" className="conversation-more" onClick={() => setExpanded((value) => !value)}>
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
    <Card as="section" className="session-trajectory-panel">
      <div className="panel-head">
        <div>
          <h2>{t("sessionDetail.trajectory")}</h2>
          <p className="panel-subtitle">{t("sessionDetail.trajectoryDetail", { count: steps.length })}</p>
        </div>
        <InlineTag tone="accent">{data?.agent?.name || "agent"}</InlineTag>
      </div>
      <div className="session-trajectory-list">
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
