import { Fragment, useMemo, useState } from "react";
import { useI18n } from "../../lib/i18n";
import { formatDateTime } from "../../lib/monitor";
import {
  barWidthPercent,
  formatMillis,
  formatRatioPercent,
  formatThroughput,
  formatTokens,
  stepScale,
  timeBarSegments,
  toolSummary,
  turnAggregate,
  turnKey,
  turnRange,
  turnScale,
  windowAggregate,
} from "../../lib/sessionSteps";
import { InlineTag } from "../patterns/badges";
import { SegmentedControl, SegmentedControlItem } from "../ui/segmented-control";
import type {
  SessionStep,
  SessionStepsTurn,
  SessionStepsView,
  SessionStepTiming,
  SessionStepTool,
  SessionTurnTrigger,
} from "./SessionStepsPanel";

/*
 * The 统计 tab: one row per turn, expandable into its steps.
 *
 * The layout follows what a reader asks of a long agent session - "which turn
 * burned the context, where did the time go" - so a turn row carries the
 * aggregate and a step row carries the same columns for one exchange. The
 * numbers are the server's; the only decisions here are the context mode (a
 * turn can show the latest prompt size or the cumulative one) and the bar
 * scale, which compares steps within a turn and turns within the window.
 */

/**
 * One turn's totals, as `lib/sessionSteps.turnAggregate` returns them.
 *
 * `latestContext`, `ttftMs` and `tps` are null when there is nothing to
 * measure: no step reported a prompt size, no streamed first byte was
 * recorded, or the decode span is too short to divide by. The table renders
 * that null as an em dash, never as 0.
 */
type TurnAggregate = {
  input: number;
  cacheRead: number;
  cacheWrite: number;
  context: number;
  latestContext: number | null;
  output: number;
  cacheHit: number | null;
  ttftMs: number | null;
  ttftSteps: number;
  modelMs: number;
  decodeMs: number | null;
  tps: number | null;
  toolWaitMs: number | null;
  wallMs: number;
  calls: number;
  failures: number;
  answerChars: number;
  steps: number;
};

/** One segment of the total-time bar; `key` is also its CSS modifier suffix. */
type TimeSegment = {
  key: string;
  ms: number;
};

/**
 * The step model as this table reads it: the panel's type plus the two server
 * fields it does not name - the step ordinal and the step's own throughput.
 * The lib computes `tps` per step (`lib/sessionSteps.turnAggregate`), and the
 * server sends `timing.tps`; the panel type is the shared subset, so the table
 * widens it here instead of editing the panel while it is another agent's
 * file.
 */
type TableStep = Omit<SessionStep, "timing"> & {
  index?: number;
  timing?: SessionStepTiming & { tps?: number | null };
};

/** The bar `lib/sessionSteps.timeBarSegments` lays out for one row. */
type TimeBar = {
  wall: number;
  widthPercent: number;
  segments: TimeSegment[];
};

/** The window row's totals, as `lib/sessionSteps.windowAggregate` returns them. */
type WindowTotals = {
  steps: number;
  context: number;
  latestContext: number | null;
  output: number;
  cacheRead: number;
  input: number;
  cacheWrite: number;
  ttftMs: number | null;
  modelMs: number;
  toolWaitMs: number | null;
  wallMs: number;
  calls: number;
  failures: number;
  cacheHit: number | null;
  tps: number | null;
};

export type StepsStatsTableProps = {
  /** The window the panel fetched; the table renders its turns. */
  view: SessionStepsView | null;
  /** Open the trace a step row points at. */
  onOpenTrace?: (traceID: string) => void;
  /** The trace the page is showing, highlighted in the table. */
  activeTraceID?: string;
};

type TriggerCellProps = {
  trigger: SessionTurnTrigger | undefined;
};

type DidCellProps = {
  aggregate: TurnAggregate;
  tools: SessionStepTool[];
};

type StepGapProps = {
  step: SessionStep;
  /** The previous step of the same turn, absent on the turn's first row. */
  previous: SessionStep | null | undefined;
};

type TimeCellProps = {
  segments: TimeBar;
  totalMs: number | null | undefined;
  scale: number;
  wide?: boolean;
};

export function StepsStatsTable({ view, onOpenTrace, activeTraceID }: StepsStatsTableProps) {
  const { t } = useI18n();
  const turns = useMemo<SessionStepsTurn[]>(() => view?.turns || [], [view]);
  const [expanded, setExpanded] = useState<Set<string> | null>(null);
  const [contextMode, setContextMode] = useState("latest");
  const [showTotals, setShowTotals] = useState(false);

  // The newest turn is open by default: it is the one a reader just produced.
  const autoOpen = useMemo(() => new Set<string>(turns.length ? [turnKey(turns[turns.length - 1])] : []), [turns]);
  const openTurns: Set<string> = expanded ?? autoOpen;
  const turnsScale = useMemo(() => turnScale(turns), [turns]);
  const totals = useMemo(() => windowAggregate(turns) as WindowTotals, [turns]);

  if (!turns.length) return null;

  const toggleTurn = (key: string) => {
    const next = new Set(openTurns);
    if (next.has(key)) next.delete(key);
    else next.add(key);
    setExpanded(next);
  };

  const contextValue = (aggregate: TurnAggregate) => (contextMode === "latest" ? aggregate.latestContext : aggregate.context);

  return (
    <>
      <div className="steps-toolbar">
        <span className="steps-toolbar-label">{t("steps.contextMode")}</span>
        <SegmentedControl value={contextMode} onValueChange={setContextMode} aria-label={t("steps.contextMode")}>
          <SegmentedControlItem value="latest" active={contextMode === "latest"}>
            {t("steps.contextLatest")}
          </SegmentedControlItem>
          <SegmentedControlItem value="cumulative" active={contextMode === "cumulative"}>
            {t("steps.contextCumulative")}
          </SegmentedControlItem>
        </SegmentedControl>
        <label className="steps-checkbox">
          <input type="checkbox" checked={showTotals} onChange={(event) => setShowTotals(event.target.checked)} />
          <span>{t("steps.showTotals")}</span>
        </label>
      </div>
      <div className="steps-table-scroll">
        <table className="steps-table">
          <thead>
            <tr>
              <th scope="col" title={t("steps.scopeHint")}>
                {t("steps.columnScope")}
              </th>
              <th scope="col" title={t("steps.triggerHint")}>
                {t("steps.columnTrigger")}
              </th>
              <th scope="col" title={t("steps.didHint")}>
                {t("steps.columnDid")}
              </th>
              <th scope="col" title={t("steps.contextHint")} className="steps-num">
                {t("steps.columnContext")}
              </th>
              <th scope="col" title={t("steps.outputHint")} className="steps-num">
                {t("steps.columnOutput")}
              </th>
              <th scope="col" title={t("steps.cacheHint")} className="steps-num">
                {t("steps.columnCache")}
              </th>
              <th scope="col" title={t("steps.ttftHint")} className="steps-num">
                {t("steps.columnTTFT")}
              </th>
              <th scope="col" title={t("steps.modelHint")} className="steps-num">
                {t("steps.columnModel")}
              </th>
              <th scope="col" title={t("steps.tpsHint")} className="steps-num">
                {t("steps.columnTPS")}
              </th>
              <th scope="col" title={t("steps.toolHint")} className="steps-num">
                {t("steps.columnTool")}
              </th>
              <th scope="col" title={t("steps.timeHint")} className="steps-num">
                {t("steps.columnTime")}
              </th>
            </tr>
          </thead>
          <tbody>
            {turns.map((turn) => {
              const aggregate = turnAggregate(turn) as TurnAggregate;
              const open = openTurns.has(turnKey(turn));
              const range = turnRange(turn) as { first: number; last: number } | null;
              const scale = stepScale(turn);
              const steps = (turn.steps || []) as TableStep[];
              const segments = timeBarSegments({
                wallMs: turn.wall_ms,
                modelMs: aggregate.modelMs,
                ttftMs: aggregate.ttftMs,
                toolWaitMs: aggregate.toolWaitMs,
                toolTotalMs: undefined,
              }) as TimeBar;
              return (
                <Fragment key={turnKey(turn)}>
                  <tr className="steps-row-turn" data-turn-key={turnKey(turn)}>
                    <td className="steps-scope">
                      {/* A real button, not a click handler on the row: the
                          table needs a keyboard-reachable control with
                          aria-expanded, and a <tr role="button"> would break
                          the table semantics a screen reader relies on. */}
                      <button type="button" className="steps-scope-toggle" aria-expanded={open} onClick={() => toggleTurn(turnKey(turn))}>
                        <span className={open ? "steps-caret steps-caret-open" : "steps-caret"} aria-hidden="true">
                          ▸
                        </span>
                        <strong>{t("steps.turnLabel", { turn: turn.index })}</strong>
                      </button>
                      <span className="steps-scope-meta">
                        {t("steps.stepsCount", { count: aggregate.steps })}
                        {range ? (
                          <span className="steps-scope-range">
                            #{range.first}–#{range.last}
                          </span>
                        ) : null}
                        {aggregate.failures ? (
                          <InlineTag tone="danger" title={undefined}>
                            {t("steps.failedCount", { count: aggregate.failures })}
                          </InlineTag>
                        ) : null}
                      </span>
                    </td>
                    <td className="steps-trigger">
                      <TriggerCell trigger={turn.trigger} />
                    </td>
                    <td className="steps-did">
                      <DidCell aggregate={aggregate} tools={steps.flatMap((step) => step.did?.tools || [])} />
                    </td>
                    <td className="steps-num">{formatTokens(contextValue(aggregate))}</td>
                    <td className="steps-num">{formatTokens(aggregate.output)}</td>
                    <td className="steps-num">{formatRatioPercent(aggregate.cacheHit)}</td>
                    <td className="steps-num">{formatMillis(aggregate.ttftMs)}</td>
                    <td className="steps-num">{formatMillis(aggregate.modelMs)}</td>
                    <td className="steps-num">{formatThroughput(aggregate.tps)}</td>
                    <td className="steps-num">{formatMillis(aggregate.toolWaitMs)}</td>
                    <td className="steps-num">
                      <TimeCell segments={segments} totalMs={turn.wall_ms} scale={turnsScale} wide />
                    </td>
                  </tr>
                  {open
                    ? steps.map((step, stepIndex) => {
                        const previous = stepIndex > 0 ? steps[stepIndex - 1] : null;
                        const stepSegments = timeBarSegments({
                          wallMs: step.timing?.wall_ms ?? step.timing?.model_ms,
                          modelMs: step.timing?.model_ms,
                          ttftMs: step.timing?.ttft_ms,
                          toolWaitMs: step.timing?.tool_wait_ms,
                          toolTotalMs: undefined,
                        }) as TimeBar;
                        return (
                          <tr
                            key={step.trace_id}
                            className={step.trace_id === activeTraceID ? "steps-row-step steps-row-step-active" : "steps-row-step"}
                            data-trace-id={step.trace_id}
                          >
                            <td className="steps-scope">
                              <span className="steps-scope-meta steps-global">#{step.global_index}</span>
                              <button
                                type="button"
                                className="steps-scope-link"
                                title={t("steps.openTrace")}
                                onClick={() => onOpenTrace?.(step.trace_id)}
                              >
                                {t("steps.stepLabel", { step: step.index })}
                              </button>
                              {(step.status ?? 0) >= 400 ? (
                                <InlineTag tone="danger" title={undefined}>
                                  {step.status}
                                </InlineTag>
                              ) : null}
                              {step.estimated?.includes("duplicate_request") ? (
                                <InlineTag tone="gold" title={undefined}>
                                  {t("steps.retryTag")}
                                </InlineTag>
                              ) : null}
                              {step.estimated?.includes("content_pending") ? (
                                <InlineTag tone="gold" title={undefined}>
                                  {t("steps.partialTag")}
                                </InlineTag>
                              ) : null}
                            </td>
                            <td className="steps-trigger">
                              <span className="steps-step-time">{formatDateTime(step.started_at)}</span>
                              <StepGap step={step} previous={previous} />
                            </td>
                            <td className="steps-did">
                              <div className="steps-did-text">{toolSummary(step) || t("steps.noTools")}</div>
                              {step.did?.answer_chars ? (
                                <span className="steps-did-meta">{t("steps.answerChars", { count: step.did.answer_chars })}</span>
                              ) : null}
                            </td>
                            <td className="steps-num">{formatTokens(step.usage?.context)}</td>
                            <td className="steps-num">{formatTokens(step.usage?.output)}</td>
                            <td className="steps-num">{formatRatioPercent(step.usage?.cache_hit)}</td>
                            <td className="steps-num">{formatMillis(step.timing?.ttft_ms)}</td>
                            <td className="steps-num">{formatMillis(step.timing?.model_ms)}</td>
                            <td className="steps-num">{formatThroughput(step.timing?.tps)}</td>
                            <td className="steps-num">{formatMillis(step.timing?.tool_wait_ms)}</td>
                            <td className="steps-num">
                              <TimeCell segments={stepSegments} totalMs={step.timing?.wall_ms ?? step.timing?.model_ms} scale={scale} />
                            </td>
                          </tr>
                        );
                      })
                    : null}
                </Fragment>
              );
            })}
            {showTotals ? (
              <tr className="steps-row-total">
                <td className="steps-scope">
                  <strong>{t("steps.totalsWindow")}</strong>
                </td>
                <td className="steps-trigger">{t("steps.totalsWindowHint", { turns: turns.length, steps: totals.steps })}</td>
                <td className="steps-did">{formatTokens(totals.calls)}</td>
                <td className="steps-num">{formatTokens(totals.context)}</td>
                <td className="steps-num">{formatTokens(totals.output)}</td>
                <td className="steps-num">{formatRatioPercent(totals.cacheHit)}</td>
                <td className="steps-num">{formatMillis(totals.ttftMs)}</td>
                <td className="steps-num">{formatMillis(totals.modelMs)}</td>
                <td className="steps-num">{formatThroughput(totals.tps)}</td>
                <td className="steps-num">{formatMillis(totals.toolWaitMs)}</td>
                <td className="steps-num">{formatMillis(totals.wallMs)}</td>
              </tr>
            ) : null}
          </tbody>
        </table>
      </div>
    </>
  );
}

function TriggerCell({ trigger }: TriggerCellProps) {
  const { t } = useI18n();
  if (!trigger?.kind) return <span className="steps-muted">—</span>;
  if (trigger.kind === "user" && trigger.text) {
    return <span className="steps-trigger-text">{trigger.text}</span>;
  }
  return (
    <InlineTag tone="accent" title={undefined}>
      {t(`steps.trigger.${trigger.kind}`)}
    </InlineTag>
  );
}

function DidCell({ aggregate, tools }: DidCellProps) {
  const { t } = useI18n();
  const summary = summarizeTools(tools);
  return (
    <>
      <div className="steps-did-text">{summary || t("steps.noTools")}</div>
      {aggregate.calls ? <span className="steps-did-meta">{t("steps.callsCount", { count: aggregate.calls })}</span> : null}
    </>
  );
}

/** A timestamp's epoch milliseconds, or NaN when it was not recorded. */
function parseTime(value: string | undefined): number {
  // A missing timestamp is NaN, which the caller already treats as "no
  // measurable gap" - the same outcome `new Date(undefined)` had.
  return value ? new Date(value).getTime() : Number.NaN;
}

function StepGap({ step, previous }: StepGapProps) {
  const { t } = useI18n();
  if (!previous) return null;
  const previousEnd = parseTime(previous.ended_at);
  const started = parseTime(step.started_at);
  if (!Number.isFinite(previousEnd) || !Number.isFinite(started)) return null;
  const gap = Math.max(0, started - previousEnd);
  if (gap < 1000) return null;
  return <span className="steps-gap">{t("steps.gapFromPrevious", { value: formatMillis(gap) })}</span>;
}

function TimeCell({ segments, totalMs, scale, wide = false }: TimeCellProps) {
  const { t } = useI18n();
  const width = barWidthPercent(totalMs, scale);
  if (!Number.isFinite(Number(totalMs)) || Number(totalMs) <= 0) {
    return <span className="steps-muted">—</span>;
  }
  return (
    <div className={wide ? "steps-time steps-time-wide" : "steps-time"}>
      <div className="steps-time-track" title={t("steps.timeHint")}>
        <div className="steps-time-fill" style={{ width: `${Math.max(width, 4)}%` }}>
          {(segments.segments || []).map((segment) => (
            <span key={segment.key} className={`steps-time-seg steps-time-${segment.key}`} style={{ flexGrow: segment.ms }} />
          ))}
        </div>
      </div>
      <span className="steps-time-value">{formatMillis(totalMs)}</span>
    </div>
  );
}

function summarizeTools(tools: SessionStepTool[]): string {
  const counts = new Map<string, number>();
  for (const tool of tools) {
    const name = tool.name;
    if (!name) continue;
    counts.set(name, (counts.get(name) || 0) + Number(tool.calls || 1));
  }
  return [...counts.entries()].map(([name, calls]) => (calls > 1 ? `${name} ×${calls}` : name)).join(" · ");
}
