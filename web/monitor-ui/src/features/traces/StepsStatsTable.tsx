import { Fragment, useMemo, useState } from "react";
import type {
  SessionStep,
  SessionStepsTurn,
  SessionStepsView,
  SessionStepTiming,
  SessionStepTool,
  SessionTurnTrigger,
} from "@/components/monitor/SessionStepsPanel";
import { InlineTag } from "@/components/patterns/badges";
import { SegmentedControl, SegmentedControlItem } from "@/components/ui/segmented-control";
import { useI18n } from "@/lib/i18n";
import { formatDateTime } from "@/lib/monitor";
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
} from "@/lib/sessionSteps";
import { cn } from "@/lib/utils";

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

/*
 * The new visual system, written as utilities so the table keeps its shape once
 * the legacy sheet is gone. Every legacy class token stays on its element: the
 * Playwright suite queries `steps-scope-toggle`, `steps-num`, the row modifiers
 * and the time-bar segments, and the ledger beside it shares these strings.
 */
const TOOLBAR = "flex flex-wrap items-center gap-2 steps-toolbar";
const TOOLBAR_LABEL = "text-xs text-faint steps-toolbar-label";
const CHECKBOX = "inline-flex cursor-pointer items-center gap-1 text-xs text-muted-foreground steps-checkbox";
const TABLE_SCROLL = "overflow-x-auto steps-table-scroll";
const TABLE = "w-full border-collapse text-sm whitespace-nowrap steps-table";
const TH = "border-b border-border-subtle px-2 py-2 text-left text-xs font-medium text-faint";
const TH_NUM = `${TH} text-right tabular-nums steps-num`;
const TD = "border-b border-border-subtle p-2 align-top";
const TD_NUM = `${TD} text-right tabular-nums steps-num`;
const ROW_TURN = "cursor-pointer bg-secondary hover:bg-accent/40 steps-row-turn";
const ROW_STEP = "cursor-pointer hover:bg-accent/40 steps-row-step";
const ROW_STEP_ACTIVE = "bg-brand-soft shadow-[inset_2px_0_0_var(--accent)] steps-row-step-active";
const ROW_TOTAL = "bg-secondary font-medium steps-row-total";
const SCOPE = "flex items-baseline gap-1 steps-scope";
const SCOPE_TOGGLE =
  "inline-flex cursor-pointer items-baseline gap-1 border-0 bg-transparent p-0 text-foreground steps-scope-toggle focus-visible:rounded-xs focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-brand";
const CARET = "inline-block text-faint transition-transform steps-caret";
const CARET_OPEN = "rotate-90 steps-caret-open";
const SCOPE_META = "inline-flex items-center gap-1 text-xs text-faint steps-scope-meta";
const SCOPE_RANGE = "text-xs text-faint tabular-nums steps-scope-range";
const GLOBAL_INDEX = "tabular-nums steps-global";
const SCOPE_LINK =
  "cursor-pointer border-0 bg-transparent p-0 text-brand underline underline-offset-2 steps-scope-link focus-visible:rounded-xs focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-brand";
const TRIGGER = "max-w-[22rem] steps-trigger";
const TRIGGER_TEXT = "line-clamp-2 whitespace-normal steps-trigger-text";
const STEP_TIME = "block text-xs text-muted-foreground tabular-nums steps-step-time";
const GAP = "block text-xs text-faint steps-gap";
const DID = "max-w-[20rem] steps-did";
const DID_TEXT = "overflow-hidden text-ellipsis steps-did-text";
const DID_META = "text-xs text-faint steps-did-meta";
const MUTED = "text-faint steps-muted";
const TIME = "flex items-center justify-end gap-2 steps-time";
const TIME_TRACK = "min-w-16 flex-1 overflow-hidden rounded-pill bg-input steps-time-track";
const TIME_FILL = "flex h-full min-w-0.5 overflow-hidden rounded-pill steps-time-fill";
const TIME_VALUE = "min-w-14 text-right text-xs text-muted-foreground tabular-nums steps-time-value";
const SEGMENT_TONE: Record<string, string> = {
  ttft: "bg-brand-soft",
  decode: "bg-brand",
  tool: "bg-warning",
  rest: "bg-faint",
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
      <div className={TOOLBAR}>
        <span className={TOOLBAR_LABEL}>{t("steps.contextMode")}</span>
        <SegmentedControl value={contextMode} onValueChange={setContextMode} aria-label={t("steps.contextMode")}>
          <SegmentedControlItem value="latest" active={contextMode === "latest"}>
            {t("steps.contextLatest")}
          </SegmentedControlItem>
          <SegmentedControlItem value="cumulative" active={contextMode === "cumulative"}>
            {t("steps.contextCumulative")}
          </SegmentedControlItem>
        </SegmentedControl>
        <label className={CHECKBOX}>
          <input type="checkbox" checked={showTotals} onChange={(event) => setShowTotals(event.target.checked)} />
          <span>{t("steps.showTotals")}</span>
        </label>
      </div>
      <div className={TABLE_SCROLL}>
        <table className={TABLE}>
          <thead>
            <tr>
              <th scope="col" title={t("steps.scopeHint")} className={TH}>
                {t("steps.columnScope")}
              </th>
              <th scope="col" title={t("steps.triggerHint")} className={TH}>
                {t("steps.columnTrigger")}
              </th>
              <th scope="col" title={t("steps.didHint")} className={TH}>
                {t("steps.columnDid")}
              </th>
              <th scope="col" title={t("steps.contextHint")} className={TH_NUM}>
                {t("steps.columnContext")}
              </th>
              <th scope="col" title={t("steps.outputHint")} className={TH_NUM}>
                {t("steps.columnOutput")}
              </th>
              <th scope="col" title={t("steps.cacheHint")} className={TH_NUM}>
                {t("steps.columnCache")}
              </th>
              <th scope="col" title={t("steps.ttftHint")} className={TH_NUM}>
                {t("steps.columnTTFT")}
              </th>
              <th scope="col" title={t("steps.modelHint")} className={TH_NUM}>
                {t("steps.columnModel")}
              </th>
              <th scope="col" title={t("steps.tpsHint")} className={TH_NUM}>
                {t("steps.columnTPS")}
              </th>
              <th scope="col" title={t("steps.toolHint")} className={TH_NUM}>
                {t("steps.columnTool")}
              </th>
              <th scope="col" title={t("steps.timeHint")} className={TH_NUM}>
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
                  <tr className={ROW_TURN} data-turn-key={turnKey(turn)}>
                    <td className={SCOPE}>
                      {/* A real button, not a click handler on the row: the
                          table needs a keyboard-reachable control with
                          aria-expanded, and a <tr role="button"> would break
                          the table semantics a screen reader relies on. */}
                      <button type="button" className={SCOPE_TOGGLE} aria-expanded={open} onClick={() => toggleTurn(turnKey(turn))}>
                        <span className={open ? `${CARET} ${CARET_OPEN}` : CARET} aria-hidden="true">
                          ▸
                        </span>
                        <strong>{t("steps.turnLabel", { turn: turn.index })}</strong>
                      </button>
                      <span className={SCOPE_META}>
                        {t("steps.stepsCount", { count: aggregate.steps })}
                        {range ? (
                          <span className={SCOPE_RANGE}>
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
                    <td className={TRIGGER}>
                      <TriggerCell trigger={turn.trigger} />
                    </td>
                    <td className={DID}>
                      <DidCell aggregate={aggregate} tools={steps.flatMap((step) => step.did?.tools || [])} />
                    </td>
                    <td className={TD_NUM}>{formatTokens(contextValue(aggregate))}</td>
                    <td className={TD_NUM}>{formatTokens(aggregate.output)}</td>
                    <td className={TD_NUM}>{formatRatioPercent(aggregate.cacheHit)}</td>
                    <td className={TD_NUM}>{formatMillis(aggregate.ttftMs)}</td>
                    <td className={TD_NUM}>{formatMillis(aggregate.modelMs)}</td>
                    <td className={TD_NUM}>{formatThroughput(aggregate.tps)}</td>
                    <td className={TD_NUM}>{formatMillis(aggregate.toolWaitMs)}</td>
                    <td className={TD_NUM}>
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
                            className={cn(ROW_STEP, step.trace_id === activeTraceID && ROW_STEP_ACTIVE)}
                            data-trace-id={step.trace_id}
                          >
                            <td className={SCOPE}>
                              <span className={`${SCOPE_META} ${GLOBAL_INDEX}`}>#{step.global_index}</span>
                              <button
                                type="button"
                                className={SCOPE_LINK}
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
                            <td className={TRIGGER}>
                              <span className={STEP_TIME}>{formatDateTime(step.started_at)}</span>
                              <StepGap step={step} previous={previous} />
                            </td>
                            <td className={DID}>
                              <div className={DID_TEXT}>{toolSummary(step) || t("steps.noTools")}</div>
                              {step.did?.answer_chars ? (
                                <span className={DID_META}>{t("steps.answerChars", { count: step.did.answer_chars })}</span>
                              ) : null}
                            </td>
                            <td className={TD_NUM}>{formatTokens(step.usage?.context)}</td>
                            <td className={TD_NUM}>{formatTokens(step.usage?.output)}</td>
                            <td className={TD_NUM}>{formatRatioPercent(step.usage?.cache_hit)}</td>
                            <td className={TD_NUM}>{formatMillis(step.timing?.ttft_ms)}</td>
                            <td className={TD_NUM}>{formatMillis(step.timing?.model_ms)}</td>
                            <td className={TD_NUM}>{formatThroughput(step.timing?.tps)}</td>
                            <td className={TD_NUM}>{formatMillis(step.timing?.tool_wait_ms)}</td>
                            <td className={TD_NUM}>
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
              <tr className={ROW_TOTAL}>
                <td className={SCOPE}>
                  <strong>{t("steps.totalsWindow")}</strong>
                </td>
                <td className={TRIGGER}>{t("steps.totalsWindowHint", { turns: turns.length, steps: totals.steps })}</td>
                <td className={DID}>{formatTokens(totals.calls)}</td>
                <td className={TD_NUM}>{formatTokens(totals.context)}</td>
                <td className={TD_NUM}>{formatTokens(totals.output)}</td>
                <td className={TD_NUM}>{formatRatioPercent(totals.cacheHit)}</td>
                <td className={TD_NUM}>{formatMillis(totals.ttftMs)}</td>
                <td className={TD_NUM}>{formatMillis(totals.modelMs)}</td>
                <td className={TD_NUM}>{formatThroughput(totals.tps)}</td>
                <td className={TD_NUM}>{formatMillis(totals.toolWaitMs)}</td>
                <td className={TD_NUM}>{formatMillis(totals.wallMs)}</td>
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
  if (!trigger?.kind) return <span className={MUTED}>—</span>;
  if (trigger.kind === "user" && trigger.text) {
    return <span className={TRIGGER_TEXT}>{trigger.text}</span>;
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
      <div className={DID_TEXT}>{summary || t("steps.noTools")}</div>
      {aggregate.calls ? <span className={DID_META}>{t("steps.callsCount", { count: aggregate.calls })}</span> : null}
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
  return <span className={GAP}>{t("steps.gapFromPrevious", { value: formatMillis(gap) })}</span>;
}

function TimeCell({ segments, totalMs, scale, wide = false }: TimeCellProps) {
  const { t } = useI18n();
  const width = barWidthPercent(totalMs, scale);
  if (!Number.isFinite(Number(totalMs)) || Number(totalMs) <= 0) {
    return <span className={MUTED}>—</span>;
  }
  return (
    <div className={wide ? `${TIME} steps-time-wide` : TIME}>
      <div className={cn(TIME_TRACK, wide ? "h-2.5" : "h-1.5")} title={t("steps.timeHint")}>
        <div className={TIME_FILL} style={{ width: `${Math.max(width, 4)}%` }}>
          {(segments.segments || []).map((segment) => (
            <span
              key={segment.key}
              className={cn(SEGMENT_TONE[segment.key] ?? "bg-faint", "steps-time-seg", `steps-time-${segment.key}`)}
              style={{ flexGrow: segment.ms }}
            />
          ))}
        </div>
      </div>
      <span className={TIME_VALUE}>{formatMillis(totalMs)}</span>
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
