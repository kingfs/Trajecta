import type { ReactNode, RefObject } from "react";
import { useEffect, useMemo, useRef, useState } from "react";
import { useI18n } from "../../lib/i18n";
import {
  buildLedgerRows,
  filterLedgerRows,
  filterRowsByTraceIDs,
  formatMillis,
  formatRatioPercent,
  formatTokens,
  turnKey,
  turnRange,
} from "../../lib/sessionSteps";
import { InlineTag } from "../patterns/badges";
import { Input } from "../ui/input";
import type {
  SessionStep,
  SessionStepsTurn,
  SessionStepsView,
  SessionStepToolCall,
  SessionStepToolResult,
  SessionTurnTrigger,
} from "./SessionStepsPanel";

/*
 * The 轨迹 tab: a session read as an event ledger.
 *
 * One row per fact - a turn opens, a step is one model exchange, the assistant
 * answered, a tool was called, its result came back - so a reader can scan what
 * happened in order instead of opening exchanges one at a time. Clicking a
 * step's row opens that trace; the ledger is an index, not a second detail
 * view, and every payload here is a server-truncated preview.
 *
 * The turn grouping is inferred (the proxy sees HTTP, not agent events), which
 * is why the header carries an "推断" tag and the turn rules are explained in
 * the panel description rather than hidden.
 */

/*
 * `turnAggregate` is the row's own summary, not a step measurement: the turn
 * header shows how many exchanges it held and how many failed.
 */
type TurnAggregate = {
  steps: number;
  failures: number;
};

/** The rows `lib/sessionSteps.buildLedgerRows` emits, discriminated by `kind`. */
type LedgerTurnRow = {
  kind: "turn";
  key: string;
  turn: SessionStepsTurn;
  index?: number;
  startedAt?: string;
  wallMs?: number;
  trigger: SessionTurnTrigger;
  aggregate?: TurnAggregate;
};

type LedgerStepRow = {
  kind: "step";
  key: string;
  step: SessionStep;
  turn: SessionStepsTurn;
  failed: boolean;
  tools: string;
};

type LedgerAnswerRow = {
  kind: "answer";
  key: string;
  step: SessionStep;
  turn: SessionStepsTurn;
  text?: string;
};

type LedgerToolRow = {
  kind: "tool";
  key: string;
  step: SessionStep;
  turn: SessionStepsTurn;
  call: SessionStepToolCall;
  result?: SessionStepToolResult | null;
};

type LedgerRow = LedgerTurnRow | LedgerStepRow | LedgerAnswerRow | LedgerToolRow;

export type TrajectoryLedgerProps = {
  /** The window the panel fetched; the ledger renders its turns. */
  view: SessionStepsView | null;
  /** Open the trace a step row points at. */
  onOpenTrace?: (traceID: string) => void;
  /** The row the page is showing, kept in view and highlighted. */
  activeTraceID?: string;
  /** The timeline's range selection, or null when nothing is selected. */
  focusTraceIDs?: ReadonlySet<string> | null;
  /** Drop the timeline's selection. */
  onClearFocus?: () => void;
  /** The panel's search box; it narrows the ledger as it is typed. */
  query: string;
  onQueryChange: (value: string) => void;
};

type TurnRowProps = {
  row: LedgerTurnRow;
  collapsed: boolean;
  onToggle: () => void;
};

type RowProps = {
  row: LedgerStepRow | LedgerAnswerRow | LedgerToolRow;
  active: boolean;
  activeRef: RefObject<HTMLButtonElement | null> | null;
  onOpen?: (traceID: string) => void;
};

export function TrajectoryLedger({
  view,
  onOpenTrace,
  activeTraceID,
  focusTraceIDs,
  onClearFocus,
  query,
  onQueryChange,
}: TrajectoryLedgerProps) {
  const { t } = useI18n();
  const [collapsed, setCollapsed] = useState<Set<string>>(() => new Set());
  const activeRef = useRef<HTMLButtonElement | null>(null);

  const rows = useMemo(() => buildLedgerRows(view?.turns || []) as LedgerRow[], [view]);
  // The timeline's range selection narrows the ledger to the steps it touches,
  // and the text search narrows it further.
  const scopedRows = useMemo(() => filterRowsByTraceIDs(rows, focusTraceIDs) as LedgerRow[], [rows, focusTraceIDs]);
  const visibleRows = useMemo(() => filterLedgerRows(scopedRows, query) as LedgerRow[], [scopedRows, query]);
  const searchActive = query.trim().length > 0;
  const turnKeys = useMemo(() => rows.filter((row) => row.kind === "turn").map((row) => turnKey(row.turn) as string), [rows]);

  // `view` is a trigger, not a value this effect reads: the row to scroll to can
  // only appear after a page is merged in.
  // biome-ignore lint/correctness/useExhaustiveDependencies: the window is the trigger; the effect only reads the ref
  useEffect(() => {
    if (!activeTraceID) return;
    const node = activeRef.current;
    if (node && typeof node.scrollIntoView === "function") {
      node.scrollIntoView({ block: "nearest" });
    }
  }, [activeTraceID, view]);

  if (!rows.length) return null;

  const toggleAll = () => {
    if (collapsed.size === turnKeys.length) setCollapsed(new Set());
    else setCollapsed(new Set(turnKeys));
  };

  const toggleTurn = (key: string) => {
    const next = new Set(collapsed);
    if (next.has(key)) next.delete(key);
    else next.add(key);
    setCollapsed(next);
  };

  const rendered: ReactNode[] = [];
  let lastTurn: string | null = null;
  for (const row of visibleRows) {
    if (row.kind === "turn") {
      // `turnKey` always falls back to `turn-{index}`, so this is never empty.
      const key = turnKey(row.turn) as string;
      lastTurn = key;
      rendered.push(<TurnRow key={row.key} row={row} collapsed={collapsed.has(key)} onToggle={() => toggleTurn(key)} />);
      continue;
    }
    // A collapsed turn keeps its header and hides its facts, which is what
    // makes a two-hundred-step session scannable.
    if (lastTurn !== null && collapsed.has(lastTurn)) continue;
    rendered.push(
      <Row
        key={row.key}
        row={row}
        active={row.step?.trace_id === activeTraceID}
        activeRef={row.step?.trace_id === activeTraceID ? activeRef : null}
        onOpen={onOpenTrace}
      />,
    );
  }

  return (
    <>
      <div className="ledger-toolbar">
        {focusTraceIDs ? (
          <span className="ledger-focus">
            {t("steps.timelineSelection", { count: focusTraceIDs.size })}
            <button type="button" className="ledger-focus-clear" onClick={onClearFocus} title={t("steps.timelineClear")}>
              ✕
            </button>
          </span>
        ) : null}
        <Input
          type="search"
          value={query}
          placeholder={t("steps.ledgerSearchPlaceholder")}
          aria-label={t("steps.ledgerSearch")}
          onChange={(event) => onQueryChange(event.target.value)}
        />
        <button type="button" className="ledger-toggle" onClick={toggleAll}>
          {collapsed.size === turnKeys.length ? t("steps.expandAll") : t("steps.collapseAll")}
        </button>
        {searchActive ? (
          <span className="ledger-count">{t("steps.ledgerMatches", { count: visibleRows.length - countTurns(visibleRows) })}</span>
        ) : null}
      </div>
      {focusTraceIDs && rendered.length === 0 ? (
        <p className="ledger-empty">{t("steps.timelineSelectionEmpty")}</p>
      ) : (
        <div className="ledger-list">{rendered}</div>
      )}
    </>
  );
}

function countTurns(rows: LedgerRow[]): number {
  return rows.filter((row) => row.kind === "turn").length;
}

function TurnRow({ row, collapsed, onToggle }: TurnRowProps) {
  const { t } = useI18n();
  const trigger = row.trigger || {};
  const range = turnRange(row.turn);
  return (
    <button type="button" className="ledger-turn" onClick={onToggle} aria-expanded={!collapsed}>
      <span className={collapsed ? "ledger-caret" : "ledger-caret ledger-caret-open"} aria-hidden="true">
        ▸
      </span>
      <strong>{t("steps.turnLabel", { turn: row.index })}</strong>
      <span className="ledger-turn-trigger">{trigger.text || t(`steps.trigger.${trigger.kind || "unknown"}`)}</span>
      <span className="ledger-turn-meta">
        {t("steps.stepsCount", { count: row.aggregate?.steps ?? 0 })}
        {range ? (
          <span className="ledger-turn-range">
            #{range.first}–#{range.last}
          </span>
        ) : null}
        {row.aggregate?.failures ? (
          <InlineTag tone="danger" title={undefined}>
            {t("steps.failedCount", { count: row.aggregate.failures })}
          </InlineTag>
        ) : null}
        <span>{formatMillis(row.wallMs)}</span>
      </span>
    </button>
  );
}

function Row({ row, active, activeRef, onOpen }: RowProps) {
  const { t } = useI18n();
  const className = ["ledger-row", `ledger-row-${row.kind}`, active ? "ledger-row-active" : ""].filter(Boolean).join(" ");
  if (row.kind === "step") {
    const step = row.step || {};
    return (
      <button
        type="button"
        ref={activeRef}
        data-trace-id={step.trace_id}
        className={`${className} ledger-row-clickable`}
        onClick={() => onOpen?.(step.trace_id)}
        title={t("steps.openTrace")}
      >
        <span className="ledger-kind ledger-kind-step">{t("steps.kindStep")}</span>
        <span className="ledger-step-index">#{step.global_index}</span>
        <span className="ledger-step-model">{step.model || t("steps.unknownModel")}</span>
        <span className="ledger-step-tags">
          {step.is_stream ? (
            <InlineTag tone="accent" title={undefined}>
              stream
            </InlineTag>
          ) : null}
          {(step.status ?? 0) >= 400 ? (
            <InlineTag tone="danger" title={undefined}>
              {step.status}
            </InlineTag>
          ) : null}
          {step.estimated?.includes("content_pending") ? (
            <InlineTag tone="gold" title={undefined}>
              {t("steps.partialTag")}
            </InlineTag>
          ) : null}
        </span>
        <span className="ledger-step-usage">
          <span>{t("steps.contextShort", { value: formatTokens(step.usage?.context) })}</span>
          <span>{t("steps.outputShort", { value: formatTokens(step.usage?.output) })}</span>
          <span>{formatRatioPercent(step.usage?.cache_hit)}</span>
          <span>{formatMillis(step.timing?.model_ms)}</span>
        </span>
      </button>
    );
  }
  if (row.kind === "answer") {
    return (
      <div className={className}>
        <span className="ledger-kind ledger-kind-answer">{t("steps.kindAnswer")}</span>
        <span className="ledger-text">{row.text}</span>
      </div>
    );
  }
  if (row.kind === "tool") {
    const call = row.call || {};
    const result = row.result;
    return (
      <div className={className}>
        <span className="ledger-kind ledger-kind-tool">{t("steps.kindTool")}</span>
        <div className="ledger-tool-body">
          <div className="ledger-tool-head">
            <strong>{call.name || t("steps.unknownTool")}</strong>
            {call.args ? <span className="ledger-tool-args">{call.args}</span> : null}
          </div>
          {result ? (
            <div className="ledger-tool-result">
              <span aria-hidden="true">→</span>
              <span>{result.text || t("steps.emptyResult")}</span>
              {result.is_error ? (
                <InlineTag tone="danger" title={undefined}>
                  {t("steps.toolError")}
                </InlineTag>
              ) : null}
            </div>
          ) : (
            <div className="ledger-tool-result ledger-tool-pending">{t("steps.resultPending")}</div>
          )}
        </div>
      </div>
    );
  }
  return null;
}
