import React, { useMemo, useState } from "react";
import { ChevronRight } from "lucide-react";
import { Badge } from "../ui/badge";
import { SegmentedControl, SegmentedControlItem } from "../ui/segmented-control";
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

/*
 * The 统计 tab: one row per turn, expandable into its steps.
 *
 * The layout follows what a reader asks of a long agent session - "which turn
 * burned the context, where did the time go" - so a turn row carries the
 * aggregate and a step row carries the same columns for one exchange. The
 * numbers are the server's; the only decisions here are the context mode (a
 * turn can show the latest prompt size or the cumulative one) and the bar
 * scale, which compares steps within a turn and turns within the window.
 *
 * It stays a real <table>: the rows are tabular data with a header a reader
 * scans across, and the expandable turn row is a disclosure inside it. The kit
 * DataTable cannot express a row that opens a second set of rows, and a grid of
 * divs would lose the row/column semantics a screen reader needs.
 */

const CELL = "px-2 py-1.5 text-xs align-top";
const NUM = `${CELL} text-right font-mono tabular-nums`;
const HEAD = "sticky top-0 z-10 bg-card px-2 py-1.5 text-left text-label font-semibold tracking-[0.08em] text-faint uppercase";

const SEGMENT_TONE = {
  ttft: "bg-brand-soft",
  decode: "bg-brand-solid",
  tool: "bg-warning-solid",
  rest: "bg-border",
};

export function StepsStatsTable({ view, onOpenTrace, activeTraceID }) {
  const { t } = useI18n();
  const turns = useMemo(() => view?.turns || [], [view]);
  const [expanded, setExpanded] = useState(null);
  const [contextMode, setContextMode] = useState("latest");
  const [showTotals, setShowTotals] = useState(false);

  // The newest turn is open by default: it is the one a reader just produced.
  const autoOpen = useMemo(() => new Set(turns.length ? [turnKey(turns[turns.length - 1])] : []), [turns]);
  const openTurns = expanded ?? autoOpen;
  const turnsScale = useMemo(() => turnScale(turns), [turns]);
  const totals = useMemo(() => windowAggregate(turns), [turns]);

  if (!turns.length) return null;

  const toggleTurn = (key) => {
    const next = new Set(openTurns);
    if (next.has(key)) next.delete(key);
    else next.add(key);
    setExpanded(next);
  };

  const contextValue = (aggregate) => (contextMode === "latest" ? aggregate.latestContext : aggregate.context);

  return (
    <div className="flex min-w-0 flex-col gap-2">
      <div className="flex min-w-0 flex-wrap items-center gap-2">
        <span className="text-label text-faint">{t("steps.contextMode")}</span>
        <SegmentedControl value={contextMode} onValueChange={setContextMode} aria-label={t("steps.contextMode")}>
          <SegmentedControlItem value="latest" active={contextMode === "latest"}>
            {t("steps.contextLatest")}
          </SegmentedControlItem>
          <SegmentedControlItem value="cumulative" active={contextMode === "cumulative"}>
            {t("steps.contextCumulative")}
          </SegmentedControlItem>
        </SegmentedControl>
        <label className="flex cursor-pointer items-center gap-1.5 text-xs text-muted-foreground">
          <input
            type="checkbox"
            className="accent-[var(--accent-solid)]"
            checked={showTotals}
            onChange={(event) => setShowTotals(event.target.checked)}
          />
          <span>{t("steps.showTotals")}</span>
        </label>
      </div>
      <div className="min-w-0 overflow-auto rounded-md border border-border-subtle">
        <table className="w-full border-collapse text-xs">
          <thead>
            <tr className="border-b border-border-subtle">
              <th scope="col" className={HEAD} title={t("steps.scopeHint")}>
                {t("steps.columnScope")}
              </th>
              <th scope="col" className={HEAD} title={t("steps.triggerHint")}>
                {t("steps.columnTrigger")}
              </th>
              <th scope="col" className={HEAD} title={t("steps.didHint")}>
                {t("steps.columnDid")}
              </th>
              <th scope="col" className={`${HEAD} text-right`} title={t("steps.contextHint")}>
                {t("steps.columnContext")}
              </th>
              <th scope="col" className={`${HEAD} text-right`} title={t("steps.outputHint")}>
                {t("steps.columnOutput")}
              </th>
              <th scope="col" className={`${HEAD} text-right`} title={t("steps.cacheHint")}>
                {t("steps.columnCache")}
              </th>
              <th scope="col" className={`${HEAD} text-right`} title={t("steps.ttftHint")}>
                {t("steps.columnTTFT")}
              </th>
              <th scope="col" className={`${HEAD} text-right`} title={t("steps.modelHint")}>
                {t("steps.columnModel")}
              </th>
              <th scope="col" className={`${HEAD} text-right`} title={t("steps.tpsHint")}>
                {t("steps.columnTPS")}
              </th>
              <th scope="col" className={`${HEAD} text-right`} title={t("steps.toolHint")}>
                {t("steps.columnTool")}
              </th>
              <th scope="col" className={`${HEAD} text-right`} title={t("steps.timeHint")}>
                {t("steps.columnTime")}
              </th>
            </tr>
          </thead>
          <tbody>
            {turns.map((turn) => {
              const aggregate = turnAggregate(turn);
              const open = openTurns.has(turnKey(turn));
              const range = turnRange(turn);
              const scale = stepScale(turn);
              const segments = timeBarSegments({
                wallMs: turn.wall_ms,
                modelMs: aggregate.modelMs,
                ttftMs: aggregate.ttftMs,
                toolWaitMs: aggregate.toolWaitMs,
              });
              return (
                <React.Fragment key={turnKey(turn)}>
                  <tr className="border-b border-border-subtle bg-secondary/40" data-turn-key={turnKey(turn)}>
                    <td className={CELL}>
                      {/* A real button, not a click handler on the row: the
                          table needs a keyboard-reachable control with
                          aria-expanded, and a <tr role="button"> would break
                          the table semantics a screen reader relies on. */}
                      <button
                        type="button"
                        className="flex items-center gap-1.5 rounded-sm text-left outline-none hover:text-brand focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-inset"
                        aria-expanded={open}
                        onClick={() => toggleTurn(turnKey(turn))}
                      >
                        <ChevronRight
                          size={12}
                          aria-hidden="true"
                          className={`shrink-0 text-faint transition-transform ${open ? "rotate-90" : ""}`}
                        />
                        <strong className="text-xs font-semibold text-foreground">{t("steps.turnLabel", { turn: turn.index })}</strong>
                      </button>
                      <div className="mt-0.5 flex flex-wrap items-center gap-1.5 text-label text-faint">
                        <span>{t("steps.stepsCount", { count: aggregate.steps })}</span>
                        {range ? (
                          <span className="font-mono">
                            #{range.first}–#{range.last}
                          </span>
                        ) : null}
                        {aggregate.failures ? <Badge tone="danger">{t("steps.failedCount", { count: aggregate.failures })}</Badge> : null}
                      </div>
                    </td>
                    <td className={CELL}>
                      <TriggerCell trigger={turn.trigger} />
                    </td>
                    <td className={CELL}>
                      <DidCell aggregate={aggregate} tools={turn.steps?.flatMap((step) => step.did?.tools || []) || []} />
                    </td>
                    <td className={NUM}>{formatTokens(contextValue(aggregate))}</td>
                    <td className={NUM}>{formatTokens(aggregate.output)}</td>
                    <td className={NUM}>{formatRatioPercent(aggregate.cacheHit)}</td>
                    <td className={NUM}>{formatMillis(aggregate.ttftMs)}</td>
                    <td className={NUM}>{formatMillis(aggregate.modelMs)}</td>
                    <td className={NUM}>{formatThroughput(aggregate.tps)}</td>
                    <td className={NUM}>{formatMillis(aggregate.toolWaitMs)}</td>
                    <td className={NUM}>
                      <TimeCell segments={segments} totalMs={turn.wall_ms} scale={turnsScale} wide />
                    </td>
                  </tr>
                  {open
                    ? turn.steps?.map((step, stepIndex) => {
                        const previous = stepIndex > 0 ? turn.steps[stepIndex - 1] : null;
                        const stepSegments = timeBarSegments({
                          wallMs: step.timing?.wall_ms ?? step.timing?.model_ms,
                          modelMs: step.timing?.model_ms,
                          ttftMs: step.timing?.ttft_ms,
                          toolWaitMs: step.timing?.tool_wait_ms,
                        });
                        return (
                          <tr
                            key={step.trace_id}
                            className={`border-b border-border-subtle ${step.trace_id === activeTraceID ? "bg-brand-soft/60" : ""}`}
                            data-trace-id={step.trace_id}
                          >
                            <td className={CELL}>
                              <span className="font-mono text-label text-faint">#{step.global_index}</span>
                              <button
                                type="button"
                                className="ml-1.5 rounded-sm text-xs text-brand underline-offset-2 outline-none hover:underline focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-inset"
                                title={t("steps.openTrace")}
                                onClick={() => onOpenTrace?.(step.trace_id)}
                              >
                                {t("steps.stepLabel", { step: step.index })}
                              </button>
                              <div className="mt-0.5 flex flex-wrap items-center gap-1.5">
                                {step.status >= 400 ? <Badge tone="danger">{step.status}</Badge> : null}
                                {step.estimated?.includes("duplicate_request") ? <Badge tone="warning">{t("steps.retryTag")}</Badge> : null}
                                {step.estimated?.includes("content_pending") ? <Badge tone="warning">{t("steps.partialTag")}</Badge> : null}
                              </div>
                            </td>
                            <td className={CELL}>
                              <span className="block font-mono text-label text-muted-foreground">{formatDateTime(step.started_at)}</span>
                              <StepGap step={step} previous={previous} />
                            </td>
                            <td className={CELL}>
                              <div className="text-xs text-muted-foreground">{toolSummary(step) || t("steps.noTools")}</div>
                              {step.did?.answer_chars ? (
                                <span className="text-label text-faint">{t("steps.answerChars", { count: step.did.answer_chars })}</span>
                              ) : null}
                            </td>
                            <td className={NUM}>{formatTokens(step.usage?.context)}</td>
                            <td className={NUM}>{formatTokens(step.usage?.output)}</td>
                            <td className={NUM}>{formatRatioPercent(step.usage?.cache_hit)}</td>
                            <td className={NUM}>{formatMillis(step.timing?.ttft_ms)}</td>
                            <td className={NUM}>{formatMillis(step.timing?.model_ms)}</td>
                            <td className={NUM}>{formatThroughput(step.timing?.tps)}</td>
                            <td className={NUM}>{formatMillis(step.timing?.tool_wait_ms)}</td>
                            <td className={NUM}>
                              <TimeCell segments={stepSegments} totalMs={step.timing?.wall_ms ?? step.timing?.model_ms} scale={scale} />
                            </td>
                          </tr>
                        );
                      })
                    : null}
                </React.Fragment>
              );
            })}
            {showTotals ? (
              <tr className="bg-secondary/60">
                <td className={CELL}>
                  <strong className="text-xs font-semibold text-foreground">{t("steps.totalsWindow")}</strong>
                </td>
                <td className={CELL}>{t("steps.totalsWindowHint", { turns: turns.length, steps: totals.steps })}</td>
                <td className={CELL}>{formatTokens(totals.calls)}</td>
                <td className={NUM}>{formatTokens(totals.context)}</td>
                <td className={NUM}>{formatTokens(totals.output)}</td>
                <td className={NUM}>{formatRatioPercent(totals.cacheHit)}</td>
                <td className={NUM}>{formatMillis(totals.ttftMs)}</td>
                <td className={NUM}>{formatMillis(totals.modelMs)}</td>
                <td className={NUM}>{formatThroughput(totals.tps)}</td>
                <td className={NUM}>{formatMillis(totals.toolWaitMs)}</td>
                <td className={NUM}>{formatMillis(totals.wallMs)}</td>
              </tr>
            ) : null}
          </tbody>
        </table>
      </div>
    </div>
  );
}

function TriggerCell({ trigger }) {
  const { t } = useI18n();
  if (!trigger || !trigger.kind) return <span className="text-faint">—</span>;
  if (trigger.kind === "user" && trigger.text) {
    return <span className="text-xs text-muted-foreground">{trigger.text}</span>;
  }
  return <Badge tone="accent">{t(`steps.trigger.${trigger.kind}`)}</Badge>;
}

function DidCell({ aggregate, tools }) {
  const { t } = useI18n();
  const summary = summarizeTools(tools);
  return (
    <>
      <div className="text-xs text-muted-foreground">{summary || t("steps.noTools")}</div>
      {aggregate.calls ? <span className="text-label text-faint">{t("steps.callsCount", { count: aggregate.calls })}</span> : null}
    </>
  );
}

function StepGap({ step, previous }) {
  const { t } = useI18n();
  if (!previous) return null;
  const previousEnd = new Date(previous.ended_at).getTime();
  const started = new Date(step.started_at).getTime();
  if (!Number.isFinite(previousEnd) || !Number.isFinite(started)) return null;
  const gap = Math.max(0, started - previousEnd);
  if (gap < 1000) return null;
  return <span className="text-label text-faint">{t("steps.gapFromPrevious", { value: formatMillis(gap) })}</span>;
}

function TimeCell({ segments, totalMs, scale, wide = false }) {
  const { t } = useI18n();
  const width = barWidthPercent(totalMs, scale);
  if (!Number.isFinite(Number(totalMs)) || Number(totalMs) <= 0) {
    return <span className="text-faint">—</span>;
  }
  return (
    <div className="flex items-center justify-end gap-2">
      <div className={`min-w-16 flex-1 overflow-hidden rounded-pill bg-[var(--surface-inset)] ${wide ? "h-2.5" : "h-1.5"}`} title={t("steps.timeHint")}>
        <div className="flex h-full min-w-0.5 overflow-hidden rounded-pill" style={{ width: `${Math.max(width, 4)}%` }}>
          {(segments.segments || []).map((segment) => (
            <span key={segment.key} className={`block h-full ${SEGMENT_TONE[segment.key] || "bg-border"}`} style={{ flexGrow: segment.ms }} />
          ))}
        </div>
      </div>
      <span className="min-w-14 text-right font-mono text-label text-muted-foreground tabular-nums">{formatMillis(totalMs)}</span>
    </div>
  );
}

function summarizeTools(tools) {
  const counts = new Map();
  for (const tool of tools) {
    if (!tool?.name) continue;
    counts.set(tool.name, (counts.get(tool.name) || 0) + Number(tool.calls || 1));
  }
  return [...counts.entries()].map(([name, calls]) => (calls > 1 ? `${name} ×${calls}` : name)).join(" · ");
}
