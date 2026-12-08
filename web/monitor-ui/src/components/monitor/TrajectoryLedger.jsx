import React, { useEffect, useMemo, useRef, useState } from "react";
import { ChevronRight } from "lucide-react";
import { Badge } from "../ui/badge";
import { Button } from "../ui/button";
import { Input } from "../ui/input";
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
      rendered.push(<TurnRow key={row.key} row={row} collapsed={collapsed.has(lastTurn)} onToggle={() => toggleTurn(lastTurn)} />);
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
    <div className="flex min-w-0 flex-col gap-2">
      <div className="flex min-w-0 flex-wrap items-center gap-2">
        {focusTraceIDs ? (
          <span className="flex items-center gap-1.5 text-label text-brand">
            {t("steps.timelineSelection", { count: focusTraceIDs.size })}
            <button
              type="button"
              className="rounded-sm px-1 text-faint outline-none hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring"
              onClick={onClearFocus}
              title={t("steps.timelineClear")}
            >
              ✕
            </button>
          </span>
        ) : null}
        <Input
          type="search"
          className="max-w-xs"
          value={query}
          placeholder={t("steps.ledgerSearchPlaceholder")}
          aria-label={t("steps.ledgerSearch")}
          onChange={(event) => onQueryChange(event.target.value)}
        />
        <Button variant="ghost" size="sm" onClick={toggleAll}>
          {collapsed.size === turnKeys.length ? t("steps.expandAll") : t("steps.collapseAll")}
        </Button>
        {searchActive ? (
          <span className="text-label text-faint">{t("steps.ledgerMatches", { count: visibleRows.length - countTurns(visibleRows) })}</span>
        ) : null}
      </div>
      {focusTraceIDs && rendered.length === 0 ? (
        <p className="text-xs text-faint">{t("steps.timelineSelectionEmpty")}</p>
      ) : (
        <ul className="flex min-w-0 flex-col gap-px">{rendered}</ul>
      )}
    </div>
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
    <li className="min-w-0">
      <button
        type="button"
        className="flex w-full min-w-0 flex-wrap items-center gap-2 rounded-sm bg-secondary/40 px-2 py-1.5 text-left outline-none hover:bg-accent focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-inset"
        onClick={onToggle}
        aria-expanded={!collapsed}
      >
        <ChevronRight
          size={12}
          aria-hidden="true"
          className={`shrink-0 text-faint transition-transform ${collapsed ? "" : "rotate-90"}`}
        />
        <strong className="shrink-0 text-xs font-semibold text-foreground">{t("steps.turnLabel", { turn: row.index })}</strong>
        <span className="min-w-0 flex-1 truncate text-label text-muted-foreground">
          {trigger.text || t(`steps.trigger.${trigger.kind || "unknown"}`)}
        </span>
        <span className="flex shrink-0 flex-wrap items-center gap-1.5 text-label text-faint">
          {t("steps.stepsCount", { count: row.aggregate?.steps ?? 0 })}
          {range ? (
            <span className="font-mono">
              #{range.first}–#{range.last}
            </span>
          ) : null}
          {row.aggregate?.failures ? <Badge tone="danger">{t("steps.failedCount", { count: row.aggregate.failures })}</Badge> : null}
          <span className="font-mono tabular-nums">{formatMillis(row.wallMs)}</span>
        </span>
      </button>
    </li>
  );
}

function Row({ row, active, activeRef, onOpen }) {
  const { t } = useI18n();
  const activeClass = active ? "bg-brand-soft" : "";
  if (row.kind === "step") {
    const step = row.step || {};
    return (
      <li className="min-w-0">
        <button
          type="button"
          ref={activeRef}
          data-trace-id={step.trace_id}
          className={`flex w-full min-w-0 flex-wrap items-center gap-2 rounded-sm px-2 py-1 text-left outline-none hover:bg-accent focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-inset ${activeClass}`}
          onClick={() => onOpen?.(step.trace_id)}
          title={t("steps.openTrace")}
        >
          <Badge tone="accent">{t("steps.kindStep")}</Badge>
          <span className="shrink-0 font-mono text-label text-faint">#{step.global_index}</span>
          <span className="min-w-0 flex-1 truncate text-xs text-foreground">{step.model || t("steps.unknownModel")}</span>
          <span className="flex shrink-0 items-center gap-1.5">
            {step.is_stream ? <Badge tone="accent">stream</Badge> : null}
            {step.status >= 400 ? <Badge tone="danger">{step.status}</Badge> : null}
            {step.estimated?.includes("content_pending") ? <Badge tone="warning">{t("steps.partialTag")}</Badge> : null}
          </span>
          <span className="flex shrink-0 flex-wrap items-center gap-2 font-mono text-label text-faint tabular-nums">
            <span>{t("steps.contextShort", { value: formatTokens(step.usage?.context) })}</span>
            <span>{t("steps.outputShort", { value: formatTokens(step.usage?.output) })}</span>
            <span>{formatRatioPercent(step.usage?.cache_hit)}</span>
            <span>{formatMillis(step.timing?.model_ms)}</span>
          </span>
        </button>
      </li>
    );
  }
  if (row.kind === "answer") {
    return (
      <li className="flex min-w-0 items-start gap-2 rounded-sm px-2 py-1">
        <Badge tone="success">{t("steps.kindAnswer")}</Badge>
        <span className="min-w-0 flex-1 text-xs leading-relaxed text-muted-foreground">{row.text}</span>
      </li>
    );
  }
  if (row.kind === "tool") {
    const call = row.call || {};
    const result = row.result;
    return (
      <li className="flex min-w-0 items-start gap-2 rounded-sm px-2 py-1">
        <Badge tone="warning">{t("steps.kindTool")}</Badge>
        <div className="flex min-w-0 flex-1 flex-col gap-1">
          <div className="flex min-w-0 flex-wrap items-baseline gap-2">
            <strong className="truncate text-xs font-semibold text-foreground">{call.name || t("steps.unknownTool")}</strong>
            {call.args ? <span className="min-w-0 truncate font-mono text-label text-faint">{call.args}</span> : null}
          </div>
          {result ? (
            <div className="flex min-w-0 items-start gap-1.5 text-xs text-muted-foreground">
              <span aria-hidden="true" className="text-faint">
                →
              </span>
              <span className="min-w-0 flex-1 break-words">{result.text || t("steps.emptyResult")}</span>
              {result.is_error ? <Badge tone="danger">{t("steps.toolError")}</Badge> : null}
            </div>
          ) : (
            <div className="text-xs text-faint">{t("steps.resultPending")}</div>
          )}
        </div>
      </li>
    );
  }
  return null;
}
