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
import { cn } from "../../lib/utils";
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
 * The new visual system, written as utilities so the ledger keeps its shape once
 * the legacy sheet is gone. Every legacy class token stays on its element: the
 * Playwright suite queries `ledger-row`, `ledger-row-tool`, `ledger-list`,
 * `ledger-turn` and the caret, and the timeline above it shares these strings.
 */
const TOOLBAR = "flex flex-wrap items-center gap-2 ledger-toolbar";
const SEARCH = "max-w-[22rem]";
const TOGGLE =
  "cursor-pointer rounded-md border border-border-subtle bg-transparent px-2 py-1 text-xs text-muted-foreground hover:border-border-strong hover:bg-accent/40 ledger-toggle";
const COUNT = "text-xs text-faint ledger-count";
const LIST = "flex flex-col overflow-hidden rounded-md border border-border-subtle ledger-list";
const TURN =
  "flex w-full cursor-pointer items-center gap-2 border-x-0 border-t-0 border-b border-solid border-border-subtle bg-secondary px-3 py-2 text-left text-foreground hover:bg-accent/40 max-[720px]:flex-wrap ledger-turn";
const CARET = "inline-block text-faint transition-transform ledger-caret";
const CARET_OPEN = "rotate-90 ledger-caret-open";
const TURN_TRIGGER =
  "min-w-0 flex-1 truncate text-muted-foreground max-[720px]:order-3 max-[720px]:basis-full max-[720px]:whitespace-normal ledger-turn-trigger";
const TURN_META = "inline-flex items-center gap-2 text-xs text-faint tabular-nums ledger-turn-meta";
const TURN_RANGE = "text-xs text-faint tabular-nums ledger-turn-range";
const ROW =
  "flex items-start gap-2 border-b border-border-subtle bg-background px-3 py-2 text-sm last:border-0 max-[720px]:flex-wrap ledger-row";
const ROW_CLICKABLE =
  "w-full cursor-pointer border-x-0 border-t-0 border-b border-solid border-border-subtle text-left text-inherit hover:bg-accent/40 ledger-row-clickable";
const ROW_ACTIVE = "bg-brand-soft shadow-[inset_2px_0_0_var(--accent)] ledger-row-active";
/** Marks a row covered by the timeline selection (the same highlight as the page's active trace). */
const SELECTED_MARK = "ledger-row-selected";
const ROW_STEP = "pl-6 max-[720px]:pl-4 ledger-row-step";
const ROW_INDENTED = "pl-8 max-[720px]:pl-6";
const KIND = "min-w-12 flex-none text-xs text-faint ledger-kind";
const KIND_STEP = "text-brand ledger-kind-step";
const KIND_ANSWER = "text-muted-foreground ledger-kind-answer";
const KIND_TOOL = "text-warning ledger-kind-tool";
const STEP_INDEX = "text-faint tabular-nums ledger-step-index";
const STEP_MODEL = "min-w-0 flex-1 truncate ledger-step-model";
const STEP_TAGS = "inline-flex gap-1 ledger-step-tags";
const STEP_USAGE =
  "inline-flex gap-3 text-xs text-muted-foreground tabular-nums max-[720px]:basis-full max-[720px]:pl-14 ledger-step-usage";
const TEXT = "min-w-0 flex-1 whitespace-pre-wrap break-words text-muted-foreground ledger-text";
const TOOL_BODY = "min-w-0 flex-1 ledger-tool-body";
const TOOL_HEAD = "flex min-w-0 items-baseline gap-2 ledger-tool-head";
const TOOL_ARGS = "truncate font-mono text-xs text-faint ledger-tool-args";
const TOOL_RESULT = "mt-1 flex items-baseline gap-2 whitespace-pre-wrap break-words text-xs text-faint ledger-tool-result";
const TOOL_PENDING = "italic ledger-tool-pending";
const FOCUS =
  "inline-flex items-center gap-1 rounded-pill border border-brand-border bg-brand-soft px-2 py-0.5 text-xs text-foreground ledger-focus";
const FOCUS_CLEAR = "cursor-pointer border-0 bg-transparent p-0 text-xs text-muted-foreground hover:text-foreground ledger-focus-clear";
const EMPTY = "m-0 p-3 text-center text-xs text-faint ledger-empty";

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
  /** Whether the row's step is inside the timeline selection. */
  selected: boolean;
  activeRef: RefObject<HTMLButtonElement | null> | null;
  selectedRef?: RefObject<HTMLButtonElement | null> | null;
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
  const selectedRef = useRef<HTMLButtonElement | null>(null);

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
  // A timeline click or range selects steps; bring the first selected row into
  // view, even when the ledger sits below the fold. `view` is a trigger, not a
  // value this effect reads: a row can only appear once its page is merged in.
  // biome-ignore lint/correctness/useExhaustiveDependencies: the selection and window are the trigger; the effect only reads the ref
  useEffect(() => {
    if (!focusTraceIDs || focusTraceIDs.size === 0) return;
    const node = selectedRef.current;
    if (node && typeof node.scrollIntoView === "function") {
      node.scrollIntoView({ block: "nearest" });
    }
  }, [focusTraceIDs, view]);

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
  let selectedRowAssigned = false;
  for (const row of visibleRows) {
    if (row.kind === "turn") {
      // `turnKey` always falls back to `turn-{index}`, so this is never empty.
      const key = turnKey(row.turn) as string;
      lastTurn = key;
      rendered.push(<TurnRow key={row.key} row={row} collapsed={collapsed.has(key)} onToggle={() => toggleTurn(key)} />);
      continue;
    }
    const selected = Boolean(row.step && focusTraceIDs?.has(row.step.trace_id));
    // A collapsed turn keeps its header and hides its facts, which is what
    // makes a two-hundred-step session scannable. A selected step stays
    // visible so the timeline can always highlight and scroll to its row.
    if (lastTurn !== null && collapsed.has(lastTurn) && !selected) continue;
    const firstSelected = selected && row.kind === "step" && !selectedRowAssigned;
    if (firstSelected) selectedRowAssigned = true;
    rendered.push(
      <Row
        key={row.key}
        row={row}
        active={row.step?.trace_id === activeTraceID}
        selected={selected}
        activeRef={row.step?.trace_id === activeTraceID ? activeRef : null}
        selectedRef={firstSelected ? selectedRef : null}
        onOpen={onOpenTrace}
      />,
    );
  }

  return (
    <>
      <div className={TOOLBAR}>
        {focusTraceIDs ? (
          <span className={FOCUS}>
            {t("steps.timelineSelection", { count: focusTraceIDs.size })}
            <button type="button" className={FOCUS_CLEAR} onClick={onClearFocus} title={t("steps.timelineClear")}>
              ✕
            </button>
          </span>
        ) : null}
        <Input
          className={SEARCH}
          type="search"
          value={query}
          placeholder={t("steps.ledgerSearchPlaceholder")}
          aria-label={t("steps.ledgerSearch")}
          onChange={(event) => onQueryChange(event.target.value)}
        />
        <button type="button" className={TOGGLE} onClick={toggleAll}>
          {collapsed.size === turnKeys.length ? t("steps.expandAll") : t("steps.collapseAll")}
        </button>
        {searchActive ? (
          <span className={COUNT}>{t("steps.ledgerMatches", { count: visibleRows.length - countTurns(visibleRows) })}</span>
        ) : null}
      </div>
      {focusTraceIDs && rendered.length === 0 ? (
        <p className={EMPTY}>{t("steps.timelineSelectionEmpty")}</p>
      ) : (
        <div className={LIST}>{rendered}</div>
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
    <button type="button" className={TURN} onClick={onToggle} aria-expanded={!collapsed}>
      <span className={collapsed ? CARET : `${CARET} ${CARET_OPEN}`} aria-hidden="true">
        ▸
      </span>
      <strong>{t("steps.turnLabel", { turn: row.index })}</strong>
      <span className={TURN_TRIGGER}>{trigger.text || t(`steps.trigger.${trigger.kind || "unknown"}`)}</span>
      <span className={TURN_META}>
        {t("steps.stepsCount", { count: row.aggregate?.steps ?? 0 })}
        {range ? (
          <span className={TURN_RANGE}>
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

function Row({ row, active, selected, activeRef, selectedRef, onOpen }: RowProps) {
  const { t } = useI18n();
  const className = cn(
    ROW,
    `ledger-row-${row.kind}`,
    row.kind === "step" && ROW_STEP,
    row.kind !== "step" && ROW_INDENTED,
    (active || selected) && ROW_ACTIVE,
    selected && SELECTED_MARK,
  );
  if (row.kind === "step") {
    const step = row.step || {};
    return (
      <button
        type="button"
        ref={(node) => {
          if (activeRef) activeRef.current = node;
          if (selectedRef) selectedRef.current = node;
        }}
        data-trace-id={step.trace_id}
        data-ledger-selected={selected ? "true" : undefined}
        className={cn(className, ROW_CLICKABLE)}
        onClick={() => onOpen?.(step.trace_id)}
        title={t("steps.openTrace")}
      >
        <span className={cn(KIND, KIND_STEP)}>{t("steps.kindStep")}</span>
        <span className={STEP_INDEX}>#{step.global_index}</span>
        <span className={STEP_MODEL}>{step.model || t("steps.unknownModel")}</span>
        <span className={STEP_TAGS}>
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
        <span className={STEP_USAGE}>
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
      <div className={className} data-ledger-selected={selected ? "true" : undefined}>
        <span className={cn(KIND, KIND_ANSWER)}>{t("steps.kindAnswer")}</span>
        <span className={TEXT}>{row.text}</span>
      </div>
    );
  }
  if (row.kind === "tool") {
    const call = row.call || {};
    const result = row.result;
    return (
      <div className={className} data-ledger-selected={selected ? "true" : undefined}>
        <span className={cn(KIND, KIND_TOOL)}>{t("steps.kindTool")}</span>
        <div className={TOOL_BODY}>
          <div className={TOOL_HEAD}>
            <strong>{call.name || t("steps.unknownTool")}</strong>
            {call.args ? <span className={TOOL_ARGS}>{call.args}</span> : null}
          </div>
          {result ? (
            <div className={TOOL_RESULT}>
              <span aria-hidden="true">→</span>
              <span>{result.text || t("steps.emptyResult")}</span>
              {result.is_error ? (
                <InlineTag tone="danger" title={undefined}>
                  {t("steps.toolError")}
                </InlineTag>
              ) : null}
            </div>
          ) : (
            <div className={cn(TOOL_RESULT, TOOL_PENDING)}>{t("steps.resultPending")}</div>
          )}
        </div>
      </div>
    );
  }
  return null;
}
