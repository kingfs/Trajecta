import React, { useEffect, useMemo, useRef, useState } from "react";
import { InlineTag } from "../common/Badges";
import { Input } from "../ui/input";
import { useI18n } from "../../lib/i18n";
import { buildLedgerRows, filterLedgerRows, filterRowsByTraceIDs, formatMillis, formatRatioPercent, formatTokens, turnKey, turnRange } from "../../lib/sessionSteps";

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
export function TrajectoryLedger({ view, onOpenTrace, activeTraceID, focusTraceIDs, onClearFocus, query, onQueryChange }) {
  const { t } = useI18n();
  const [collapsed, setCollapsed] = useState(() => new Set());
  const activeRef = useRef(null);

  const rows = useMemo(() => buildLedgerRows(view?.turns || []), [view]);
  // The timeline's range selection narrows the ledger to the steps it touches,
  // and the text search narrows it further.
  const scopedRows = useMemo(() => filterRowsByTraceIDs(rows, focusTraceIDs), [rows, focusTraceIDs]);
  const visibleRows = useMemo(() => filterLedgerRows(scopedRows, query), [scopedRows, query]);
  const searchActive = query.trim().length > 0;
  const turnKeys = useMemo(() => rows.filter((row) => row.kind === "turn").map((row) => turnKey(row.turn)), [rows]);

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

  const toggleTurn = (key) => {
    const next = new Set(collapsed);
    if (next.has(key)) next.delete(key);
    else next.add(key);
    setCollapsed(next);
  };

  const rendered = [];
  let lastTurn = null;
  for (const row of visibleRows) {
    if (row.kind === "turn") {
      lastTurn = turnKey(row.turn);
      rendered.push(
        <TurnRow
          key={row.key}
          row={row}
          collapsed={collapsed.has(lastTurn)}
          onToggle={() => toggleTurn(lastTurn)}
        />,
      );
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
      <div className="ledger-toolbar border-b border-border-subtle font-mono text-[12px]">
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
        {searchActive ? <span className="ledger-count">{t("steps.ledgerMatches", { count: visibleRows.length - countTurns(visibleRows) })}</span> : null}
      </div>
      {focusTraceIDs && rendered.length === 0 ? (
        <p className="ledger-empty">{t("steps.timelineSelectionEmpty")}</p>
      ) : (
        <div className="ledger-list">{rendered}</div>
      )}
    </>
  );
}

function countTurns(rows) {
  return rows.filter((row) => row.kind === "turn").length;
}

function TurnRow({ row, collapsed, onToggle }) {
  const { t } = useI18n();
  const trigger = row.trigger || {};
  const range = turnRange(row.turn);
  return (
    <button type="button" className="ledger-turn" onClick={onToggle} aria-expanded={!collapsed}>
      <span className={collapsed ? "ledger-caret" : "ledger-caret ledger-caret-open"} aria-hidden="true">
        ▸
      </span>
      <span aria-hidden="true" className="inline-block size-2 shrink-0 rounded-full bg-sky-500" />
      <strong>{t("steps.turnLabel", { turn: row.index })}</strong>
      <span className="ledger-turn-trigger">
        {trigger.text || t(`steps.trigger.${trigger.kind || "unknown"}`)}
      </span>
      <span className="ledger-turn-meta">
        {t("steps.stepsCount", { count: row.aggregate?.steps ?? 0 })}
        {range ? <span className="ledger-turn-range">#{range.first}–#{range.last}</span> : null}
        {row.aggregate?.failures ? <InlineTag tone="danger">{t("steps.failedCount", { count: row.aggregate.failures })}</InlineTag> : null}
        <span>{formatMillis(row.wallMs)}</span>
      </span>
    </button>
  );
}

function Row({ row, active, activeRef, onOpen }) {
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
        <span className="ledger-kind ledger-kind-step"><span aria-hidden="true" className="mr-1.5 inline-block size-2 rounded-full bg-emerald-500" />{t("steps.kindStep")}</span>
        <span className="ledger-step-index">#{step.global_index}</span>
        <span className="ledger-step-model">{step.model || t("steps.unknownModel")}</span>
        <span className="ledger-step-tags">
          {step.is_stream ? <InlineTag tone="accent">stream</InlineTag> : null}
          {step.status >= 400 ? <InlineTag tone="danger">{step.status}</InlineTag> : null}
          {step.estimated?.includes("content_pending") ? <InlineTag tone="gold">{t("steps.partialTag")}</InlineTag> : null}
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
      <div className={`${className} border-l-2 border-l-emerald-400`}>
        <span className="ledger-kind ledger-kind-answer"><span aria-hidden="true" className="mr-1.5 inline-block size-2 rounded-full bg-emerald-500" />{t("steps.kindAnswer")}</span>
        <span className="ledger-text">{row.text}</span>
      </div>
    );
  }
  if (row.kind === "tool") {
    const call = row.call || {};
    const result = row.result;
    return (
      <div className={`${className} border-l-2 ${result?.is_error ? "border-l-rose-400 bg-rose-500/[0.06]" : "border-l-amber-400 bg-amber-500/[0.05]"}`}>
        <span className="ledger-kind ledger-kind-tool"><span aria-hidden="true" className="mr-1.5 inline-block size-2 rounded-full bg-amber-500" />{t("steps.kindTool")}</span>
        <div className="ledger-tool-body font-mono text-[12px]">
          <div className="ledger-tool-head">
            <strong>{call.name || t("steps.unknownTool")}</strong>
            {call.args ? <span className="ledger-tool-args">{call.args}</span> : null}
          </div>
          {result ? (
            <div className="ledger-tool-result">
              <span aria-hidden="true">→</span>
              <span>{result.text || t("steps.emptyResult")}</span>
              {result.is_error ? <InlineTag tone="danger">{t("steps.toolError")}</InlineTag> : null}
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
