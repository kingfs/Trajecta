import { useCallback, useEffect, useMemo, useState } from "react";
import { PANEL } from "@/components/patterns/surface";
import { useSessionSteps } from "../../hooks/useSessionSteps";
import { useI18n } from "../../lib/i18n";
import { buildLedgerRows, formatMillis, formatRatioPercent, formatTokens, hasEstimates, matchedTraceIDs } from "../../lib/sessionSteps";
import { InlineTag } from "../patterns/badges";
import { EmptyState } from "../patterns/empty-state";
import { Button } from "../ui/button";
import { Card } from "../ui/card";
import { StepsStatsTable } from "./StepsStatsTable";
import { TrajectoryLedger } from "./TrajectoryLedger";
import { TrajectoryTimeline } from "./TrajectoryTimeline";

/*
 * The new visual system, written as utilities so the panel keeps its shape once
 * the legacy sheet is gone. Every legacy class token stays on its element: the
 * Playwright suite queries `steps-panel`, `panel-head`, `trace-tag-group` and
 * the pager, and the sibling panels share these same strings.
 */
const PANEL_HEAD = "mb-0 flex flex-wrap items-start justify-between gap-3 border-b border-border-subtle px-5 py-4";
const PANEL_BODY = "flex flex-col gap-4 p-5";
const SECTION_TITLE = "m-0 text-base font-semibold text-foreground";
const TAG_ROW = "flex flex-wrap items-center gap-1.5";
const MUTED = "text-xs leading-relaxed text-muted-foreground";

/*
 * The shell both step views share: fetch one window, explain how it was
 * derived, and hand the turns to the table or the ledger.
 *
 * The panel is deliberately loud about two things a reader would otherwise
 * misread: the turn grouping is inferred from the exchange sequence (the proxy
 * cannot see agent events), and a step whose cassette was not read in time has
 * numbers but no content. Both arrive as tags on the header rather than as
 * silent gaps.
 */

/*
 * The step model (`internal/sessionsteps`) narrowed to the members these two
 * views read. The endpoint has no schema in `lib/api/schemas.ts` and the hook
 * that fetches it is still `.js`, so the read arrives untyped and the cast in
 * the component is the one place the shape is committed to.
 *
 * These types are exported because the ledger renders the same turns: it
 * imports them rather than restating the payload, so the two files cannot drift
 * apart.
 */
export type SessionStepUsage = {
  input?: number;
  output?: number;
  context?: number;
  cache_read?: number;
  cache_write?: number;
  cache_hit?: number;
  reasoning?: number;
};

/** `ttft_ms` is null for a non-streamed exchange; null is "not measured". */
export type SessionStepTiming = {
  wall_ms?: number | null;
  model_ms?: number | null;
  ttft_ms?: number | null;
  tool_wait_ms?: number | null;
};

/** One entry of `did.tools`: a tool name and how often it ran in the step. */
export type SessionStepTool = {
  name?: string;
  calls?: number;
};

export type SessionStepToolCall = {
  id?: string;
  name?: string;
  /** The server's truncated argument preview, not the raw JSON. */
  args?: string;
};

export type SessionStepToolResult = {
  call_id?: string;
  text?: string;
  is_error?: boolean;
};

export type SessionStepContent = {
  answer?: string;
  tool_calls?: SessionStepToolCall[];
  tool_results?: SessionStepToolResult[];
};

export type SessionStep = {
  trace_id: string;
  global_index?: number;
  model?: string;
  status?: number;
  is_stream?: boolean;
  usage?: SessionStepUsage;
  timing?: SessionStepTiming;
  content?: SessionStepContent;
  did?: { calls?: number; answer_chars?: number; tools?: SessionStepTool[] };
  /** Which values were inferred rather than measured (`content_pending`, ...). */
  estimated?: string[];
  started_at?: string;
  ended_at?: string;
};

/** The first client-visible fact of a turn: what opened it. */
export type SessionTurnTrigger = {
  kind?: string;
  text?: string;
};

export type SessionStepsTurn = {
  index?: number;
  /** The merge's stable identity for the turn; see `turnKey` in the lib. */
  key?: string;
  wall_ms?: number;
  started_at?: string;
  trigger?: SessionTurnTrigger;
  steps?: SessionStep[];
};

export type SessionStepsWindow = {
  first_step?: number | null;
  last_step?: number | null;
  has_before?: boolean;
  has_after?: boolean;
  content_pending?: number;
  /** True for the numbers-only first response; content is the second request. */
  content_deferred?: boolean;
  budget_ms?: number;
  /** Number of pages merged into this view; set by the client, not the server. */
  pages?: number;
  returned?: number;
};

export type SessionStepsTotals = {
  steps?: number;
  turns?: number;
  context?: number;
  output?: number;
  input?: number;
  cache_read?: number;
  cache_write?: number;
  cache_hit?: number | null;
  ttft_ms?: number | null;
  model_ms?: number | null;
  wall_ms?: number | null;
};

/** One window of the step model, as `lib/sessionSteps.mergeViews` returns it. */
export type SessionStepsView = {
  session_id?: string;
  focus_trace_id?: string;
  builder_version?: string;
  window?: SessionStepsWindow;
  totals?: SessionStepsTotals;
  turns?: SessionStepsTurn[];
  warnings?: string[];
};

export type SessionStepsPanelProps = {
  /** Which tab is showing; it picks the table or the ledger. */
  mode: "trajectory" | "stats";
  /** Read one trace's window, ending at that trace. */
  traceID?: string;
  /** Read a whole session's window. */
  sessionID?: string;
  /** The row the page is showing, highlighted in both views. */
  activeTraceID?: string;
  /** Open the trace a step row points at; the ledger and the table both call it. */
  onOpenTrace?: (traceID: string) => void;
};

/** Whether two id sets are the same, so a re-render does not replace the state. */
function sameIDSet(left: ReadonlySet<string> | null, right: ReadonlySet<string> | null): boolean {
  if (left === right) return true;
  if (!left || !right) return false;
  if (left.size !== right.size) return false;
  for (const value of left) {
    if (!right.has(value)) return false;
  }
  return true;
}

export function SessionStepsPanel({ mode, traceID, sessionID, onOpenTrace, activeTraceID }: SessionStepsPanelProps) {
  const { t } = useI18n();
  const {
    view: rawView,
    loading,
    error,
    canLoadOlder,
    canLoadNewer,
    loadingOlder,
    loadingNewer,
    loadOlder,
    loadNewer,
    contentLoaded,
    contentLoading,
    contentError,
    loadContent,
    retryContent,
  } = useSessionSteps({ traceID, sessionID });
  // The hook still returns an untyped page; this is where it becomes the view
  // model above.
  const view = rawView as SessionStepsView | null;
  // The timeline's range selection, as the set of steps it touches. It is
  // state here because both the timeline (marks) and the ledger (filter) read
  // it, and only the timeline knows the geometry.
  const [focusTraceIDs, setFocusTraceIDs] = useState<Set<string> | null>(null);
  // The search drives the ledger's filter and the timeline's highlight, so it
  // lives here rather than inside the ledger.
  const [query, setQuery] = useState("");
  const ledgerRows = useMemo(() => (view ? buildLedgerRows(view.turns || []) : []), [view]);
  const searchMatches = useMemo(() => matchedTraceIDs(ledgerRows, query), [ledgerRows, query]);
  const handleSelection = useCallback((ids: Set<string> | null) => {
    setFocusTraceIDs((current) => (sameIDSet(current, ids) ? current : ids));
  }, []);
  // A different trace or session is a different timeline, so the selection the
  // previous one made no longer applies.
  // biome-ignore lint/correctness/useExhaustiveDependencies: the ids are the trigger; the effect itself only resets state
  useEffect(() => {
    setFocusTraceIDs(null);
  }, [traceID, sessionID]);

  if (loading && !view) {
    return <EmptyState title={t("steps.loading")} detail={t("steps.loadingDetail")} icon={undefined} />;
  }
  // A failed page fetch must not throw away the pages already on screen; only
  // a failure with nothing loaded is a full error state.
  if (error && !view) {
    return <EmptyState title={t("steps.loadError")} detail={error} tone="danger" icon={undefined} />;
  }
  const window = view?.window || {};
  const totals = view?.totals || {};
  // The numbers half has no turns, but it is not an empty session: the panel
  // keeps its summary and offers the explicit content request instead.
  const numbersOnly = Boolean(window.content_deferred) && !contentLoaded;
  const hasSteps = Number(window.returned || 0) > 0 || Number(totals.steps || 0) > 0;
  if (!view || (numbersOnly && !hasSteps) || (!numbersOnly && !(view.turns || []).length)) {
    return <EmptyState title={t("steps.empty")} detail={sessionID ? t("steps.emptyDetail") : t("steps.emptyNoSession")} icon={undefined} />;
  }
  const pending = numbersOnly ? 0 : Number(window.content_pending || 0);
  const estimated = !numbersOnly && hasEstimates(view);
  const numberMetrics = [
    { label: t("steps.columnContext"), value: formatTokens(totals.context) },
    { label: t("steps.columnOutput"), value: formatTokens(totals.output) },
    { label: t("steps.columnCache"), value: formatRatioPercent(totals.cache_hit) },
    { label: t("steps.columnTTFT"), value: formatMillis(totals.ttft_ms) },
    { label: t("steps.columnModel"), value: formatMillis(totals.model_ms) },
    { label: t("steps.columnTime"), value: formatMillis(totals.wall_ms) },
  ];

  return (
    <Card as="section" className={`${PANEL} steps-panel`}>
      <div className={`${PANEL_HEAD} panel-head`}>
        <div className="min-w-0">
          <h2 className={SECTION_TITLE}>{mode === "trajectory" ? t("traceDetail.tabTrajectory") : t("traceDetail.tabStats")}</h2>
          <p className={`mt-1 mb-0 ${MUTED} panel-subtitle`}>
            {t("steps.windowSummary", {
              first: window.first_step ?? 0,
              last: window.last_step ?? 0,
              steps: totals.steps ?? 0,
            })}
          </p>
        </div>
        <div className={`${TAG_ROW} trace-tag-group`}>
          {numbersOnly ? (
            <InlineTag tone="gold" title={undefined}>
              {t("steps.partialTag")}
            </InlineTag>
          ) : null}
          {estimated ? (
            <InlineTag tone="gold" title={undefined}>
              {t("steps.inferred")}
            </InlineTag>
          ) : null}
          {pending ? (
            <InlineTag tone="gold" title={undefined}>
              {t("steps.contentPending", { count: pending })}
            </InlineTag>
          ) : null}
          {(window.pages ?? 0) > 1 ? (
            <InlineTag tone="accent" title={undefined}>
              {t("steps.pagesLoaded", { count: window.pages })}
            </InlineTag>
          ) : null}
        </div>
      </div>
      <div className={PANEL_BODY}>
        {error ? <p className="m-0 text-xs text-danger steps-page-error">{error}</p> : null}
        {numbersOnly ? (
          <div className="steps-numbers" data-numbers-only="true">
            <p className={`m-0 ${MUTED} steps-numbers-hint`}>{t("steps.numbersHint")}</p>
            <dl className="m-0 grid grid-cols-2 gap-2 sm:grid-cols-3 lg:grid-cols-6">
              {numberMetrics.map((metric) => (
                <div key={metric.label} className="rounded-lg border border-border-subtle bg-secondary/40 px-3 py-2">
                  <dt className="text-xs text-faint">{metric.label}</dt>
                  <dd className="m-0 text-sm font-semibold tabular-nums text-foreground">{metric.value}</dd>
                </div>
              ))}
            </dl>
            <div className="flex flex-wrap items-center gap-2">
              <Button
                size="sm"
                onClick={contentError ? retryContent : loadContent}
                disabled={contentLoading}
                className="steps-load-content"
              >
                {contentLoading ? t("steps.loadingContent") : contentError ? t("steps.retryContent") : t("steps.loadContent")}
              </Button>
              {contentError ? (
                <p role="alert" className="m-0 text-xs text-danger steps-content-error">
                  {t("steps.contentLoadError", { detail: contentError })}
                </p>
              ) : null}
            </div>
          </div>
        ) : (
          <>
            {window.has_before || window.has_after ? (
              <div className="flex justify-center gap-2 steps-pager">
                {window.has_before ? (
                  <Button variant="ghost" size="sm" onClick={loadOlder} disabled={!canLoadOlder}>
                    {loadingOlder ? t("steps.loadingOlder") : t("steps.loadOlder")}
                  </Button>
                ) : null}
                {window.has_after ? (
                  <Button variant="ghost" size="sm" onClick={loadNewer} disabled={!canLoadNewer}>
                    {loadingNewer ? t("steps.loadingNewer") : t("steps.loadNewer")}
                  </Button>
                ) : null}
              </div>
            ) : null}
            {mode === "trajectory" ? (
              <>
                <TrajectoryTimeline
                  turns={view.turns}
                  activeTraceID={activeTraceID}
                  searchMatches={searchMatches}
                  onSelectionChange={handleSelection}
                  hasBefore={Boolean(window.has_before)}
                  onLoadOlder={loadOlder}
                  loadingOlder={loadingOlder}
                />
                <TrajectoryLedger
                  view={view}
                  onOpenTrace={onOpenTrace}
                  activeTraceID={activeTraceID}
                  focusTraceIDs={focusTraceIDs}
                  onClearFocus={() => setFocusTraceIDs(null)}
                  query={query}
                  onQueryChange={setQuery}
                />
              </>
            ) : (
              <StepsStatsTable view={view} onOpenTrace={onOpenTrace} activeTraceID={activeTraceID} />
            )}
            <p className={`m-0 ${MUTED} steps-footnote`}>{t("steps.footnote")}</p>
          </>
        )}
      </div>
    </Card>
  );
}
