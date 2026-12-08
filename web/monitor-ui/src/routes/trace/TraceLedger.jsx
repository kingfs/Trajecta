import React, { useEffect, useMemo, useRef, useState } from "react";
import { ChevronDown, ChevronRight } from "lucide-react";
import { Badge } from "../../components/ui/badge";
import { Button } from "../../components/ui/button";
import { EmptyState } from "../../components/common/EmptyState";
import { SkeletonRows } from "../../components/ui/skeleton";
import { useI18n } from "../../lib/i18n";
import { formatMillis, formatTokens } from "../../lib/sessionSteps.js";
import {
  buildTraceLedger,
  defaultExpandedTurnKeys,
  hiddenTurnSteps,
  visibleTurnSteps,
} from "./ledger.js";

/*
 * The left column: the session's turns and steps, as a ledger.
 *
 * It is the page's index, not a second view of the exchange. A row answers
 * "which step is this, did it fail, was it slow, and how long did the model
 * take" - the questions a reader asks while scrolling a conversation - and
 * clicking one moves the middle column to that step.
 *
 * Only one turn is open at a time and a turn mounts at most LEDGER_STEP_LIMIT
 * steps, so a 1,107-step session cannot put 1,107 rows in the document. The
 * open turn is the one holding the step being read; a reader who opens another
 * turn is choosing a different place in the session, and the selection follows.
 *
 * The column is 260px on a desktop and collapses into a sheet below 1280px,
 * where three columns would leave the conversation too narrow to read. The
 * collapse control lives in the page header, so this component always renders
 * the full ledger and the page decides where it goes.
 */

function turnLabel(t, index) {
  return t("steps.turnLabel", { turn: index });
}

function triggerPreview(t, trigger) {
  if (!trigger?.kind) {
    return "";
  }
  if (trigger.kind === "user" && trigger.text) {
    return trigger.text;
  }
  return t(`steps.trigger.${trigger.kind}`);
}

export function TraceLedger({
  view,
  loading = false,
  error = "",
  activeTraceID = "",
  selectedTraceID = "",
  onSelectStep,
  onLoadOlder,
  onLoadNewer,
  loadingOlder = false,
  loadingNewer = false,
  canLoadOlder = false,
  canLoadNewer = false,
  onRetry,
  className = "",
}) {
  const { t } = useI18n();
  const ledger = useMemo(
    () => buildTraceLedger(view?.turns || [], { activeTraceID, selectedTraceID }),
    [view, activeTraceID, selectedTraceID],
  );
  const [expanded, setExpanded] = useState(null);
  const [showAll, setShowAll] = useState(() => new Set());
  const activeRef = useRef(null);

  // The default open turn depends on which trace is being read, and the
  // reader's own toggles have to survive a refetch of the same window, so an
  // explicit choice is kept aside instead of being folded into the default.
  const defaultOpen = useMemo(() => defaultExpandedTurnKeys(ledger), [ledger]);
  const openTurns = expanded ?? defaultOpen;

  useEffect(() => {
    const node = activeRef.current;
    if (node && typeof node.scrollIntoView === "function") {
      node.scrollIntoView({ block: "nearest" });
    }
  }, [activeTraceID, selectedTraceID, view]);

  const toggleTurn = (key) => {
    const next = new Set(openTurns);
    if (next.has(key)) {
      next.delete(key);
    } else {
      next.add(key);
    }
    setExpanded(next);
  };

  const toggleShowAll = (key) => {
    setShowAll((current) => {
      const next = new Set(current);
      if (next.has(key)) {
        next.delete(key);
      } else {
        next.add(key);
      }
      return next;
    });
  };

  if (loading && !view) {
    return (
      <div className={`flex min-w-0 flex-col gap-2 ${className}`} aria-busy="true" aria-label={t("traceDetail.ledgerLoading")}>
        <SkeletonRows rows={10} columns={2} rowHeight={30} showHeader={false} />
      </div>
    );
  }
  if (error && !view) {
    return (
      <EmptyState
        title={t("traceDetail.ledgerLoadError")}
        detail={error}
        tone="danger"
        compact
        action={onRetry ? <Button variant="ghost" size="sm" onClick={onRetry}>{t("traceDetail.retry")}</Button> : null}
      />
    );
  }
  if (!ledger.turns.length) {
    return <EmptyState title={t("traceDetail.ledgerEmpty")} detail={t("traceDetail.ledgerEmptyDetail")} compact />;
  }

  const window = view?.window || {};
  const totals = view?.totals || {};

  return (
    <div data-trace-ledger="" className={`flex min-w-0 flex-col gap-1 ${className}`}>
      <div className="flex items-center justify-between gap-2 px-1 pb-1">
        <span className="text-label font-semibold tracking-[0.08em] text-faint uppercase">{t("traceDetail.ledgerTitle")}</span>
        <span className="font-mono text-label text-faint tabular-nums">
          {t("traceDetail.ledgerWindow", {
            first: window.first_step ?? 0,
            last: window.last_step ?? 0,
            total: totals.steps ?? ledger.stepCount,
          })}
        </span>
      </div>

      {window.has_before || window.has_after ? (
        <div className="flex items-center gap-1 px-1">
          {window.has_before ? (
            <Button variant="subtle" size="sm" onClick={onLoadOlder} disabled={!canLoadOlder || loadingOlder}>
              {loadingOlder ? t("steps.loadingOlder") : t("steps.loadOlder")}
            </Button>
          ) : null}
          {window.has_after ? (
            <Button variant="subtle" size="sm" onClick={onLoadNewer} disabled={!canLoadNewer || loadingNewer}>
              {loadingNewer ? t("steps.loadingNewer") : t("steps.loadNewer")}
            </Button>
          ) : null}
        </div>
      ) : null}

      <ol className="flex min-w-0 flex-col gap-0.5" aria-label={t("traceDetail.ledgerTitle")}>
        {ledger.turns.map((group) => {
          const open = openTurns.has(group.key);
          const all = showAll.has(group.key);
          const steps = visibleTurnSteps(group, all);
          const hidden = hiddenTurnSteps(group, all);
          return (
            <li key={group.key} className="min-w-0">
              <button
                type="button"
                className="flex w-full min-w-0 items-center gap-1.5 rounded-sm px-1.5 py-1 text-left outline-none hover:bg-accent focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-inset"
                aria-expanded={open}
                onClick={() => toggleTurn(group.key)}
              >
                <span aria-hidden="true" className="shrink-0 text-faint">
                  {open ? <ChevronDown size={12} /> : <ChevronRight size={12} />}
                </span>
                <strong className="truncate text-xs font-semibold text-foreground">{turnLabel(t, group.index)}</strong>
                <span className="min-w-0 flex-1 truncate text-label text-faint">{triggerPreview(t, group.trigger)}</span>
                <span className="shrink-0 font-mono text-label text-faint tabular-nums">{formatMillis(group.wallMs)}</span>
                {group.failed ? <Badge tone="danger">{t("steps.failedCount", { count: group.failed })}</Badge> : null}
              </button>

              {open ? (
                <ol className="flex min-w-0 flex-col gap-px border-l border-border-subtle pl-1.5">
                  {steps.map((step) => {
                    const selected = step.key === ledger.selectedStepKey;
                    const current = step.traceID === activeTraceID;
                    return (
                      <li key={step.key} className="min-w-0">
                        <button
                          type="button"
                          ref={current || selected ? activeRef : null}
                          data-trace-id={step.traceID}
                          data-active={current ? "true" : undefined}
                          aria-current={current || selected ? "step" : undefined}
                          title={t("steps.openTrace")}
                          onClick={() => onSelectStep?.(step)}
                          className={[
                            "flex w-full min-w-0 items-center gap-1.5 rounded-sm px-1.5 py-1 text-left outline-none focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-inset",
                            current || selected ? "bg-brand-soft text-foreground" : "text-muted-foreground hover:bg-accent",
                          ].join(" ")}
                        >
                          <span className="w-8 shrink-0 font-mono text-label text-faint tabular-nums">#{step.globalIndex ?? "-"}</span>
                          <span className="min-w-0 flex-1 truncate text-xs">
                            {step.model || t("steps.unknownModel")}
                          </span>
                          <span className="flex shrink-0 items-center gap-1">
                            {step.stream ? <span className="text-label text-brand">{t("routing.stream")}</span> : null}
                            {step.failed ? <Badge tone="danger">{step.status || t("conversation.failed")}</Badge> : null}
                            {step.slow ? <Badge tone="warning">{t("traceDetail.ledgerSlow")}</Badge> : null}
                            {step.partial ? <Badge tone="warning">{t("steps.partialTag")}</Badge> : null}
                          </span>
                          <span className="shrink-0 font-mono text-label text-faint tabular-nums" title={t("steps.columnTTFT")}>
                            {step.ttftMs === null ? "-" : formatMillis(step.ttftMs)}
                          </span>
                          <span className="shrink-0 font-mono text-label text-faint tabular-nums" title={t("steps.columnTool")}>
                            {step.toolWaitMs === null ? "-" : formatMillis(step.toolWaitMs)}
                          </span>
                        </button>
                      </li>
                    );
                  })}
                  {hidden ? (
                    <li>
                      <Button variant="subtle" size="sm" className="w-full justify-start" onClick={() => toggleShowAll(group.key)}>
                        {t("traceDetail.ledgerShowAll", { count: group.stepCount })}
                      </Button>
                    </li>
                  ) : null}
                  {all && group.stepCount > 0 ? (
                    <li>
                      <Button variant="subtle" size="sm" className="w-full justify-start" onClick={() => toggleShowAll(group.key)}>
                        {t("traceDetail.ledgerShowLess")}
                      </Button>
                    </li>
                  ) : null}
                </ol>
              ) : null}
            </li>
          );
        })}
      </ol>

      <p className="px-1 pt-2 text-label leading-relaxed text-faint">{t("steps.footnote")}</p>
    </div>
  );
}
