import React, { useEffect, useMemo, useRef, useState } from "react";
import { ArrowLeft, Download, ListTree, PanelRight, RotateCcw, Wrench } from "lucide-react";
import { Link, useNavigate, useParams, useSearchParams } from "react-router-dom";
import { toast } from "sonner";
import { Badge } from "../components/ui/badge";
import { Button } from "../components/ui/button";
import { Sheet, SheetContent } from "../components/ui/sheet";
import { Surface } from "../components/ui/surface";
import { TabStrip, Tabs, TabsContent } from "../components/common/Tabs";
import { EmptyState } from "../components/common/EmptyState";
import { TraceLedger } from "./trace/TraceLedger";
import { TraceInspector } from "./trace/TraceInspector";
import { TraceConversationPane } from "./trace/TraceConversationPane";
import { TraceTrajectoryPane } from "./trace/TraceTrajectoryPane";
import { TraceStatsPane } from "./trace/TraceStatsPane";
import { TraceToolsPane } from "./trace/TraceToolsPane";
import { TraceAuditPane } from "./trace/TraceAuditPane";
import { TraceResourcesPane } from "./trace/TraceResourcesPane";
import { TraceRawPane } from "./trace/TraceRawPane";
import { readTraceURLState, resolveTraceHighlight, resolveTraceLocator, writeTraceURLState } from "./trace/tabs";
import { buildResponsesAuditLink, buildRoutePlan, buildRoutingDecision } from "./trace/routing";
import { useSessionSteps } from "../hooks/useSessionSteps";
import { useJSON } from "../hooks/useJSON";
import { apiPaths, downloadBlob, postJSON } from "../lib/api";
import { useI18n } from "../lib/i18n";
import { useWriteMutation } from "../lib/mutations";
import { credentialMaskItems, credentialMaskURLForTrace } from "../lib/credentialMasks";
import { locateFindingInConversation } from "../lib/findingLocate";
import { locateMaskInConversation } from "../lib/maskLocate";
import { locateResourceConversation } from "../lib/resourceLocate";
import {
  buildTraceLink,
  formatDateTime,
  formatDuration,
  formatEndpointTag,
  formatProviderTag,
  formatTokenCount,
  formatTokenRate,
  projectName,
  summarizeTraceFailure,
} from "../lib/monitor";
import { harnessBadgeLabel, harnessTagLabel, harnessTooltip, visibleHarnessTags } from "../lib/harness";
import { collectToolOutputs, collectTraceToolCalls, normalizeDeclaredTool } from "../lib/traceTools";

/*
 * The trace page: a three-column IDE over one recorded exchange.
 *
 * The page is the evidence chain. A finding, a masked credential or a resource
 * is found somewhere else in the console and opened here, on the step it was
 * proven in, with the value marked - so the two things this layout must not
 * lose are the address (`node`) and the highlight. Everything else is a view:
 *
 *   left     the session's steps, as a ledger (260px, collapsible, absent for a
 *            single-step trace)
 *   middle   the active tab - the exchange itself
 *   right    the evidence inspector (320px, always visible on a desktop, a
 *            sheet below 1280px), whose sections follow the active tab
 *
 * The evidence Sheet that used to hold the routing, usage and identity facts is
 * gone: a modal over the conversation is exactly what a reader checking those
 * facts while reading does not want. The facts are a column now.
 *
 * The seven tabs are `routes/trace/tabs.js`; the URL vocabulary (including the
 * four retired tab names) is there too, so a shared link keeps working.
 */

function labelTraceAction(action, t) {
  switch (action) {
    case "repair":
      return t("traceDetail.statsRepair");
    case "reanalyze":
      return t("traceDetail.analysisRefresh");
    case "reparse":
      return t("resources.reparse");
    default:
      return t("nav.analysis");
  }
}

function compactUpstreamID(value = "") {
  if (/^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i.test(String(value))) {
    return "upstream";
  }
  return String(value || "upstream").length > 18 ? `${String(value).slice(0, 10)}...` : String(value || "upstream");
}

function MetaItem({ label, value, mono = false }) {
  return (
    <div className="flex min-w-0 items-baseline gap-1.5">
      <dt className="shrink-0 text-label text-faint">{label}</dt>
      <dd className={`min-w-0 truncate text-label text-muted-foreground ${mono ? "font-mono" : ""}`}>{value}</dd>
    </div>
  );
}

function FailurePanel({ summary, header, usage, tab, onOpenTab, onOpenRaw, sessionID, innerRef }) {
  const { t } = useI18n();
  return (
    <Surface
      as="section"
      ref={innerRef}
      className="flex shrink-0 flex-col gap-2 border-danger-border px-4 py-3"
    >
      <div className="flex flex-wrap items-start justify-between gap-2">
        <div className="flex min-w-0 flex-col gap-0.5">
          <span className="text-label font-semibold tracking-[0.08em] text-faint uppercase">{t("traceDetail.failureSummary")}</span>
          <h2 className="truncate text-sm font-semibold text-foreground">{summary.title}</h2>
        </div>
        <Badge tone="danger">{header?.status_code || 0}</Badge>
      </div>
      <p className="text-xs leading-relaxed text-muted-foreground">{summary.summary}</p>
      <dl className="flex flex-wrap gap-x-4 gap-y-1 text-label">
        <MetaItem label={t("traceDetail.metaEndpoint")} value={header?.endpoint || header?.url || "-"} />
        <MetaItem label={t("sessions.duration")} value={formatDuration(header?.duration_ms || 0, { precise: true })} />
        <MetaItem label="ttft" value={formatDuration(header?.ttft_ms || 0, { precise: true })} />
        <MetaItem label={t("traceDetail.tokensLabel")} value={formatTokenCount(usage?.total_tokens || 0)} />
        <MetaItem label={t("traceDetail.metaRate")} value={formatTokenRate(usage?.total_tokens || 0, header?.duration_ms || 0)} />
      </dl>
      <div className="flex flex-wrap gap-1.5">
        <Button variant={tab === "conversation" ? "primary" : "ghost"} size="sm" onClick={() => onOpenTab("conversation")}>
          {t("traceDetail.openConversation")}
        </Button>
        <Button variant={tab === "stats" ? "primary" : "ghost"} size="sm" onClick={() => onOpenTab("stats")}>
          {t("requests.timeline")}
        </Button>
        <Button variant={tab === "raw" ? "primary" : "ghost"} size="sm" onClick={onOpenRaw}>
          {t("traceDetail.openRawProtocol")}
        </Button>
        {sessionID ? (
          <Button asChild variant="ghost" size="sm">
            <Link to={`/sessions/${encodeURIComponent(sessionID)}`}>{t("traceDetail.backToSession")}</Link>
          </Button>
        ) : null}
      </div>
      {summary.detail ? (
        <pre className="m-0 max-h-40 overflow-auto rounded-md border border-border-subtle bg-[var(--surface-inset)] p-2 font-mono text-xs whitespace-pre-wrap text-muted-foreground">
          {summary.detail}
        </pre>
      ) : null}
    </Surface>
  );
}

export function TraceDetailPage() {
  const { traceID = "" } = useParams();
  const { t } = useI18n();
  const navigate = useNavigate();
  const [searchParams, setSearchParams] = useSearchParams();
  const urlState = readTraceURLState(searchParams);
  const tab = urlState.tab;
  const [renderMarkdown, setRenderMarkdown] = useState(true);
  // A finding's matched value must not travel in the URL: it may be a personal
  // number or a credential. The locate action keeps it in component state for
  // the step it opened, while a resource's path or URL uses the shareable `hl`.
  const [findingHighlight, setFindingHighlight] = useState("");
  // A replaced credential's original value is just as sensitive as a finding's
  // match, so it is kept here rather than in `hl`.
  const [maskHighlight, setMaskHighlight] = useState("");
  // Steps to expand beyond the one the locator scrolls to: a value that occurs
  // in several messages should be visible in all of them, not only the first.
  const [highlightAnchors, setHighlightAnchors] = useState([]);
  // Below 1280px the two side columns become sheets; on a desktop they are
  // columns and these flags are never read.
  const [ledgerOpen, setLedgerOpen] = useState(false);
  const [inspectorOpen, setInspectorOpen] = useState(false);

  const failureSummaryRef = useRef(null);
  // The middle column's scroll container: selecting a step in the ledger moves
  // it, which is what makes the ledger an index of the exchange beside it.
  const middleRef = useRef(null);
  const detail = useJSON(apiPaths.trace(traceID), [traceID]);
  // The sub-resources all live under the same trace: when the main lookup fails
  // (an unknown id returns 404) there is nothing to load, so they stay parked
  // instead of firing five more doomed requests at the backend.
  //
  // None of them is keyed by the active tab. The URL is the request's identity,
  // and a tab switch asks for a view of a response that is already in cache, not
  // for a different response; keying on the tab only refetched the same endpoint
  // and put the loading mask back over content the reader had already opened.
  // A write on this page invalidates the whole `GET /api/traces/<id>` prefix
  // instead (see runTraceAction), which is the one thing that can change them.
  const traceExists = Boolean(detail.data);
  const raw = useJSON(traceExists ? apiPaths.traceRaw(traceID) : null, [traceID]);
  const observation = useJSON(traceExists ? apiPaths.traceObservation(traceID) : null, [traceID]);
  const findings = useJSON(traceExists ? apiPaths.traceFindings(traceID) : null, [traceID]);
  const resources = useJSON(traceExists ? apiPaths.traceResources(traceID) : null, [traceID]);
  const performance = useJSON(traceExists ? apiPaths.tracePerformance(traceID) : null, [traceID]);
  // The transform diff shows what the proxy rewrote between the client body and
  // the wire body, so it needs the per-trace replacement pairs. The audit tab's
  // section reads the same endpoint through its own hook; TanStack serves the
  // second read from the first request's cache entry.
  const credentialMasks = useJSON(traceExists ? credentialMaskURLForTrace(traceID) : null, [traceID]);
  // The ledger reads the same trace, so an unknown id parks it too instead of
  // firing a second request the 404 has already answered.
  const sessionSteps = useSessionSteps({ traceID: traceExists ? traceID : "" });

  const header = detail.data?.header?.meta;
  const usage = detail.data?.header?.usage;
  // The harness badge and the capability chips that accompany it. The backend
  // stores the classification inside header.meta, next to the routing facts.
  const harnessLabel = harnessBadgeLabel(header);
  const harnessTags = visibleHarnessTags(header?.client_harness_tags);
  const session = detail.data?.session;
  const sessionID = session?.session_id || "";
  const failureSummary = summarizeTraceFailure(detail.data);
  const selectedUpstreamID = header?.selected_upstream_id || "";
  const selectedUpstreamHealth = detail.data?.selected_upstream_health;
  const declaredTools = (detail.data?.tools || [])
    .map((tool, index) => normalizeDeclaredTool(tool, index))
    .filter((tool) => tool.name || tool.description || tool.parameters);
  const traceToolCalls = collectTraceToolCalls(detail.data);
  const toolOutputsByCallID = collectToolOutputs(detail.data);
  const toolCount = declaredTools.length;
  const routingDecision = useMemo(() => buildRoutingDecision(detail.data?.events || []), [detail.data]);
  const routePlan = useMemo(() => buildRoutePlan(detail.data?.events || []), [detail.data]);
  const responsesAuditLink = buildResponsesAuditLink(detail.data);
  const upstreamCalls = Array.isArray(detail.data?.upstream_calls) ? detail.data.upstream_calls : [];
  const findingsCount = Array.isArray(findings.data?.items) ? findings.data.items.length : Number(findings.data?.total || 0);
  // The audit tab holds the credential replacements and the findings, so its
  // badge stays the tally the list row's audit tag shows: one per replacement
  // event and one per finding row. It is deliberately not the number of cards:
  // the list groups one value found in several places into one card (and the
  // badge must still agree with the list row, whose count is per event), while
  // each panel states its own card count. The findings list is the live half of
  // the tally, so it wins once it has loaded; the detail total covers a server
  // that does not return the audit field.
  const auditCount = Number(detail.data?.audit?.total || 0) || findingsCount;
  // The list endpoint is the live count: it refreshes after a reparse, while
  // the detail payload is only re-read on navigation. It falls back to the
  // detail field for a server that predates the list.
  const resourceCount = Number(resources.data?.total ?? detail.data?.resources ?? 0);
  const maskCount = credentialMaskItems(credentialMasks.data).length;
  const sessionStepCount = (sessionSteps.view?.turns || []).reduce((total, turn) => total + (turn.steps?.length || 0), 0);
  // A trace with one step has nothing to index: the ledger is not rendered at
  // all, and the middle column takes the whole width.
  const showLedger = sessionStepCount > 1;
  const conversationHighlight = resolveTraceHighlight({
    mask: maskHighlight,
    finding: findingHighlight,
    resource: urlState.highlight,
  });

  const traceTabs = useMemo(
    () =>
      [
        { id: "conversation", label: t("traceDetail.tabConversation") },
        { id: "trajectory", label: t("traceDetail.tabTrajectory") },
        { id: "stats", label: t("traceDetail.tabStats") },
        { id: "tools", label: t("traceDetail.tabTools"), count: toolCount || undefined },
        { id: "audit", label: t("nav.audit"), count: auditCount || undefined },
        { id: "resources", label: t("resources.tab"), count: resourceCount || undefined },
        { id: "raw", label: t("traceDetail.tabRaw") },
      ],
    [t, toolCount, auditCount, resourceCount],
  );

  // The URL is rewritten from a ref rather than from the render's own
  // `searchParams`: the `?finding=` effect below runs after a locate read and
  // must not clobber a parameter the reader changed while that read was in
  // flight.
  const searchParamsRef = useRef(searchParams);
  searchParamsRef.current = searchParams;
  const applyURL = (patch) => {
    setSearchParams(writeTraceURLState(searchParamsRef.current, patch), { replace: true });
  };

  const applyTraceFocus = (nextTab, nextFocus = "", nextAnchor = urlState.anchor, nextHighlight = "") => {
    applyURL({ tab: nextTab, focus: nextFocus, anchor: nextAnchor, highlight: nextHighlight });
  };

  const setTraceTab = (nextTab) => {
    if (nextTab !== "conversation") {
      setMaskHighlight("");
      setFindingHighlight("");
      setHighlightAnchors([]);
    }
    // The focus sentinel is a one-shot landing: it names the pane that has to
    // open for the link, and leaving it behind would make every later tab
    // switch resolve back to that pane.
    applyURL({
      tab: nextTab,
      focus: "",
      anchor: urlState.anchor,
      highlight: nextTab === "conversation" ? urlState.highlight : "",
    });
  };

  // Selecting an anchor is a link, not just a scroll: the URL keeps the target
  // so the sentence a finding was about can be shared.
  const setTraceAnchor = (value) => {
    setMaskHighlight("");
    setFindingHighlight("");
    setHighlightAnchors([]);
    applyURL({ anchor: value, highlight: "" });
  };

  // Opening another step from the ledger is a navigation when it belongs to a
  // different trace, and a selection when it is the trace being read. The link
  // keeps the current tab so the ledger stays an index of the session rather
  // than a detour through the conversation tab.
  const selectStep = (step) => {
    if (!step?.traceID) {
      return;
    }
    if (step.traceID === traceID) {
      // The step being read is this trace, so the middle column is already
      // showing it: the selection moves the reader to the top of the exchange
      // rather than loading a page that is already open.
      applyURL({ step: step.traceID });
      middleRef.current?.scrollTo?.({ top: 0, behavior: "smooth" });
      return;
    }
    navigate(buildTraceLink(step.traceID, urlState.fromView, sessionID || urlState.fromSessionID, tab, "", ""));
  };

  // The resource tab's locate action: the server finds the node the indexed
  // value was detected in, and the conversation opens on that step with the
  // value marked. The request lives here rather than in the tree component so
  // both resource surfaces (the trace tab and the catalogue) share one outcome
  // and one error message.
  const locateResource = async (item) => {
    try {
      const located = await locateResourceConversation(traceID, item);
      if (!located.anchor) {
        toast.error(t("resources.locateMissing"));
        return;
      }
      setMaskHighlight("");
      setFindingHighlight("");
      setHighlightAnchors([...new Set((located.payload?.items || []).map((entry) => entry.anchor).filter(Boolean))]);
      applyTraceFocus("conversation", "", located.anchor, located.highlight);
    } catch (error) {
      toast.error(t("resources.locateFailed"), { description: String(error?.message || error) });
    }
  };

  // The audit tab's locate action. The stored finding carries a redacted
  // excerpt, so the value is recomputed by the server for this read and kept in
  // component state; the URL carries only the step anchor.
  //
  // The read is its own function because two entry points share it: a row click
  // in the audit tab, and the `?finding=` parameter the quality inbox links
  // with. The inbox cannot carry the matched bytes, so it hands over the id and
  // the page recomputes them - which is only safe if both doors run the same
  // code.
  const locateFindingByID = async (findingID, { silent = false } = {}) => {
    try {
      const located = await locateFindingInConversation(traceID, findingID);
      if (!located.anchor) {
        if (!silent) {
          toast.error(t("audit.locateMissing"));
        }
        return null;
      }
      setMaskHighlight("");
      setFindingHighlight(located.value || "");
      setHighlightAnchors(located.anchor ? [located.anchor] : []);
      applyTraceFocus("conversation", "", located.anchor, "");
      return located;
    } catch (error) {
      if (!silent) {
        toast.error(t("audit.locateFailed"), { description: String(error?.message || error) });
      }
      return null;
    }
  };

  const locateFinding = (finding) => locateFindingByID(finding?.id || "");

  // The audit tab's credential-mask locate. The row already carries the
  // original bytes; the read returns every conversation step that contains them
  // so all occurrences can be marked and expanded, while the value stays out of
  // the URL.
  const locateMask = async (mask) => {
    try {
      const located = await locateMaskInConversation(traceID, mask.id);
      if (!located.anchor) {
        toast.error(t("masks.locateMissing"));
        return;
      }
      setFindingHighlight("");
      setMaskHighlight(String(mask.original || ""));
      setHighlightAnchors(located.anchors);
      applyTraceFocus("conversation", "", located.anchor, "");
    } catch (error) {
      toast.error(t("masks.locateFailed"), { description: String(error?.message || error) });
    }
  };

  const downloadTrace = async () => {
    let blob;
    try {
      blob = await downloadBlob(apiPaths.traceDownload(traceID));
    } catch {
      return;
    }
    const url = window.URL.createObjectURL(blob);
    const link = document.createElement("a");
    link.href = url;
    link.download = `${traceID}.http`;
    document.body.appendChild(link);
    link.click();
    link.remove();
    window.URL.revokeObjectURL(url);
  };

  // The action name is the mutation's own variable now, so the toolbar can still
  // tell "repair" from "reanalyze" while one of them is in flight.
  const runTraceAction = useWriteMutation({
    mutationFn: ({ path, payload }) => postJSON(path, payload),
    // This page no longer subscribes to the traffic topic (a recorded trace is a
    // snapshot), so the write is what refreshes the derived panels. A prefix key
    // invalidates the detail and every `/api/traces/<id>/...` read; the cached
    // response stays on screen while each refetches, so the action does not
    // raise the loading mask.
    invalidate: [["GET", apiPaths.trace(traceID)]],
    error: (err, variables) => `${labelTraceAction(variables.action, t)} failed: ${err?.message || t("common.actionFailed")}`,
    onSuccess: (response, variables) => {
      // The request succeeded either way; whether the job it queued failed is a
      // property of the result, which is why this picks its own toast.
      const text = `${labelTraceAction(variables.action, t)} job #${response.job?.id || "-"} ${response.job?.status || "queued"}`;
      if (response.job?.status === "failed") {
        toast.error(text);
      } else {
        toast.success(text);
      }
    },
  });
  const jobBusy = runTraceAction.isPending ? runTraceAction.variables?.action || "" : "";
  const runTraceActionWith = (action, path, payload = {}) => runTraceAction.mutate({ action, path, payload });

  const runInspectorAction = (action) => {
    switch (action) {
      case "reparse":
        runTraceActionWith("reparse", apiPaths.traceReparse(traceID), { mode: "sync" });
        return;
      case "repair":
        runTraceActionWith("repair", apiPaths.traceRepairUsage(traceID), { mode: "sync" });
        return;
      case "reanalyze":
        runTraceActionWith("reanalyze", apiPaths.traceReanalyze(traceID), { mode: "sync" });
        return;
      default:
        return;
    }
  };

  useEffect(() => {
    if (urlState.focus !== "failure" || !failureSummary || !failureSummaryRef.current) {
      return;
    }
    failureSummaryRef.current.scrollIntoView({ block: "start", behavior: "smooth" });
  }, [failureSummary, urlState.focus]);

  /*
   * `?finding=<id>`: the quality inbox's jump.
   *
   * The inbox stores a redacted excerpt, so it cannot put the matched bytes in
   * the URL; it hands over the finding id and this page recomputes the value
   * through the same locate read the audit tab's rows use. The value is kept in
   * component state and never written back, which is what keeps a personal
   * number out of the address bar and the browser history.
   *
   * `node` may arrive alongside it (the inbox keeps the anchor it already had as
   * a fallback). `finding` wins because it is the more specific locator; a
   * finding that no longer resolves - deleted, or repointed by a reparse -
   * falls back to `node`, and with neither the conversation simply opens where
   * it always does.
   */
  const locatedFindingRef = useRef("");
  const locatingFindingRef = useRef("");
  useEffect(() => {
    const findingID = urlState.finding;
    if (!findingID) {
      // The parameter was removed: the highlight it produced must not outlive it.
      if (locatedFindingRef.current) {
        locatedFindingRef.current = "";
        setFindingHighlight("");
        setHighlightAnchors([]);
      }
      return undefined;
    }
    if (locatedFindingRef.current === findingID || locatingFindingRef.current === findingID) {
      return undefined;
    }
    let cancelled = false;
    locatingFindingRef.current = findingID;
    (async () => {
      // A link is not a click: a finding that no longer resolves falls back
      // silently rather than raising a toast the reader did not ask for.
      const located = await locateFindingByID(findingID, { silent: true });
      if (cancelled) {
        return;
      }
      locatingFindingRef.current = "";
      // The id is marked handled whether or not it resolved: the fallback below
      // rewrites the anchor, and a re-run of this effect must not repeat the
      // read (or loop on the rewrite).
      locatedFindingRef.current = findingID;
      if (located?.anchor) {
        return;
      }
      // The finding is gone. The anchor the link carried is the fallback; with
      // none, the conversation stays at its default position rather than
      // failing the page.
      const fallback = resolveTraceLocator({ anchor: urlState.anchor });
      if (fallback.kind === "anchor") {
        applyURL({ anchor: fallback.value, highlight: "" });
      }
    })();
    return () => {
      cancelled = true;
    };
    // `locateFindingByID` is recreated every render; the finding id is the
    // request's identity, so it is the only dependency that may re-run the read.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [urlState.finding, urlState.anchor, traceID]);

  // The list the reader came from, so the back control returns there: the
  // quality inbox and the events feed both open a trace, and neither is the
  // traffic table. `overview` was retired into `/live`.
  const backLink = urlState.fromSessionID
    ? `/sessions/${encodeURIComponent(urlState.fromSessionID)}`
    : {
        sessions: "/traces?tab=sessions",
        quality: "/quality",
        events: "/events",
        live: "/live",
        overview: "/live",
      }[urlState.fromView] || "/traces";

  const ledger = showLedger ? (
    <TraceLedger
      view={sessionSteps.view}
      loading={sessionSteps.loading}
      error={sessionSteps.error}
      activeTraceID={traceID}
      selectedTraceID={urlState.step}
      onSelectStep={selectStep}
      onLoadOlder={sessionSteps.loadOlder}
      onLoadNewer={sessionSteps.loadNewer}
      loadingOlder={sessionSteps.loadingOlder}
      loadingNewer={sessionSteps.loadingNewer}
      canLoadOlder={sessionSteps.canLoadOlder}
      canLoadNewer={sessionSteps.canLoadNewer}
      onRetry={sessionSteps.loadOlder}
    />
  ) : null;

  const inspector = (
    <TraceInspector
      tab={tab}
      tabLabel={traceTabs.find((entry) => entry.id === tab)?.label}
      header={header}
      usage={usage}
      routingDecision={routingDecision}
      routePlan={routePlan}
      selectedUpstreamHealth={selectedUpstreamHealth}
      findingsCount={findingsCount}
      maskCount={maskCount}
      resourceCount={resourceCount}
      toolCount={toolCount}
      stepCount={sessionStepCount}
      jobBusy={jobBusy}
      onAction={runInspectorAction}
      onDownload={downloadTrace}
    />
  );

  return (
    <div className="flex w-full min-w-0 flex-col px-6 pb-10">
      <header
        data-page-header=""
        className="sticky top-14 z-20 -mx-6 mb-4 flex flex-col gap-2 border-b border-border-subtle bg-[var(--chrome-bg)] px-6 py-3 backdrop-blur-md"
      >
        <div className="flex flex-wrap items-start justify-between gap-3">
          <div className="flex min-w-0 items-start gap-2">
            <Button asChild variant="ghost" size="icon-sm">
              <Link
                to={backLink}
                title={urlState.fromSessionID ? t("traceDetail.backToSession") : t("traceDetail.backToList")}
                aria-label={urlState.fromSessionID ? t("traceDetail.backToSession") : t("traceDetail.backToList")}
              >
                <ArrowLeft size={15} aria-hidden="true" />
              </Link>
            </Button>
            <div className="flex min-w-0 flex-col gap-1">
              <div className="flex min-w-0 flex-wrap items-center gap-2">
                <span className="shrink-0 text-label text-faint">
                  {t("nav.traffic")} / trace <span className="font-mono">{traceID.slice(0, 8) || "-"}</span>
                </span>
                <h1 className="min-w-0 truncate text-xl leading-tight font-semibold tracking-[-0.02em] text-foreground">
                  {header?.model || t("traceDetail.traceFallback")}
                </h1>
                <div className="flex flex-wrap items-center gap-1.5">
                  <Badge tone="accent">{formatEndpointTag(header?.endpoint || header?.operation)}</Badge>
                  <Badge>{formatProviderTag(header?.provider)}</Badge>
                  {harnessLabel ? (
                    <Badge tone="accent" title={`${t("traceDetail.harness")} · ${harnessTooltip(header, t)}`}>
                      {harnessLabel}
                    </Badge>
                  ) : null}
                  {harnessTags.map((tag) => (
                    <Badge key={tag}>{harnessTagLabel(tag, t)}</Badge>
                  ))}
                  {detail.data?.project?.root ? (
                    <Link
                      to={`/traces?tab=sessions&project=${encodeURIComponent(detail.data.project.root_key || "")}`}
                      title={[
                        detail.data.project.root,
                        detail.data.project.multiple_roots ? t("traceDetail.projectMultiple") : "",
                        detail.data.project.source || "",
                      ]
                        .filter(Boolean)
                        .join(" · ")}
                    >
                      <Badge tone="success">{projectName(detail.data.project.root)}</Badge>
                    </Link>
                  ) : null}
                  {selectedUpstreamID ? (
                    <Badge tone="success" title={selectedUpstreamID}>
                      {header?.selected_upstream_provider_preset || compactUpstreamID(selectedUpstreamID)}
                    </Badge>
                  ) : null}
                  {detail.data?.header?.layout?.is_stream ? <Badge tone="warning">{t("routing.stream")}</Badge> : null}
                  <Badge tone={header?.status_code >= 200 && header?.status_code < 300 ? "success" : "danger"} dot>
                    {header?.status_code || 0}
                  </Badge>
                  <span className="font-mono text-label text-muted-foreground tabular-nums">
                    {formatDuration(header?.duration_ms || 0, { precise: true })}
                  </span>
                  <span className="font-mono text-label text-muted-foreground tabular-nums">
                    {formatTokenCount(usage?.total_tokens || 0)} tok
                  </span>
                </div>
              </div>
              <dl className="flex min-w-0 flex-wrap gap-x-4 gap-y-1 text-label">
                {sessionID ? <MetaItem label={t("traceDetail.metaSession")} value={sessionID} mono /> : null}
                <MetaItem label={t("traceDetail.metaTime")} value={formatDateTime(header?.time)} />
                <MetaItem label={t("traceDetail.metaEndpoint")} value={header?.endpoint || header?.url || "-"} />
                <MetaItem label="ttft" value={formatDuration(header?.ttft_ms || 0, { precise: true })} />
                <MetaItem label={t("traceDetail.metaRate")} value={formatTokenRate(usage?.total_tokens || 0, header?.duration_ms || 0)} />
                <MetaItem label={t("traceDetail.metaRequestID")} value={header?.request_id || "-"} mono />
              </dl>
            </div>
          </div>
          <div className="flex flex-wrap items-center gap-1.5">
            {showLedger ? (
              <Button variant="ghost" size="sm" className="xl:hidden" onClick={() => setLedgerOpen(true)}>
                <ListTree size={13} aria-hidden="true" />
                {t("traceDetail.ledgerTitle")}
              </Button>
            ) : null}
            <Button variant="ghost" size="sm" className="xl:hidden" onClick={() => setInspectorOpen(true)}>
              <PanelRight size={13} aria-hidden="true" />
              {t("traceDetail.inspector")}
            </Button>
            {sessionID ? (
              <Button asChild variant="ghost" size="sm">
                <Link to={`/sessions/${encodeURIComponent(sessionID)}`} title={t("requests.viewSession")}>
                  {t("traceDetail.backToSession")}
                </Link>
              </Button>
            ) : null}
            <Button variant="ghost" size="sm" onClick={downloadTrace} title={t("traceDetail.downloadHttp")}>
              <Download size={13} aria-hidden="true" />
              {t("traceDetail.downloadHttp")}
            </Button>
            <Button
              variant="ghost"
              size="sm"
              disabled={!traceExists || jobBusy === "repair"}
              onClick={() => runInspectorAction("repair")}
            >
              <Wrench size={13} aria-hidden="true" />
              {jobBusy === "repair" ? t("traceDetail.repairing") : t("traceDetail.repairStats")}
            </Button>
            <Button
              variant="primary"
              size="sm"
              disabled={!traceExists || jobBusy === "reanalyze"}
              onClick={() => runInspectorAction("reanalyze")}
            >
              <RotateCcw size={13} aria-hidden="true" />
              {jobBusy === "reanalyze" ? t("traceDetail.reanalyzing") : t("traceDetail.reanalyze")}
            </Button>
            {responsesAuditLink ? (
              <Button asChild variant="ghost" size="sm">
                <Link to={responsesAuditLink}>{t("traceDetail.responsesAudit")}</Link>
              </Button>
            ) : null}
          </div>
        </div>
      </header>

      {detail.error ? <EmptyState title={t("traceDetail.loadError")} detail={detail.error} tone="danger" /> : null}
      {detail.loading && !detail.data ? <EmptyState title={t("traceDetail.loading")} detail={t("traceDetail.loadingDetail")} /> : null}

      {detail.data ? (
        <div className="flex min-h-0 flex-col gap-4 xl:h-[calc(100dvh-var(--sticky-chrome-h,0px)-3.5rem)]">
          {failureSummary ? (
            <FailurePanel
              innerRef={failureSummaryRef}
              summary={failureSummary}
              header={header}
              usage={usage}
              tab={tab}
              sessionID={sessionID}
              onOpenTab={(nextTab) => applyTraceFocus(nextTab, "")}
              onOpenRaw={() => applyTraceFocus("raw", "response")}
            />
          ) : null}

          {/* A single-step trace has no ledger, so the middle column takes the
              260px back instead of leaving an empty track beside it. */}
          <div
            className={
              showLedger
                ? "grid min-h-0 flex-1 grid-cols-1 gap-4 xl:grid-cols-[260px_minmax(0,1fr)_320px]"
                : "grid min-h-0 flex-1 grid-cols-1 gap-4 xl:grid-cols-[minmax(0,1fr)_320px]"
            }
          >
            {showLedger ? (
              <aside
                aria-label={t("traceDetail.ledgerTitle")}
                className="hidden min-h-0 min-w-0 xl:flex xl:flex-col xl:overflow-y-auto xl:pr-1"
              >
                {ledger}
              </aside>
            ) : null}

            <div className="flex min-h-0 min-w-0 flex-col">
              <Tabs value={tab} onValueChange={setTraceTab} className="flex min-h-0 min-w-0 flex-1 flex-col">
                {/*
                  The strip pins itself under the page's sticky header while the
                  page scrolls, and is a static row inside the fixed-height
                  column on a desktop. AppShell measures the page header and
                  hands it the offset to pin at.
                */}
                <div className="sticky top-[var(--sticky-chrome-h,0px)] z-10 shrink-0 bg-[var(--chrome-bg)] backdrop-blur-md [&_[role=tablist]]:mb-0 xl:static xl:top-auto">
                  <TabStrip tabs={traceTabs} activeId={tab} onSelect={setTraceTab} label={t("common.pageSections")} />
                </div>

                <div ref={middleRef} className="min-h-0 min-w-0 xl:flex-1 xl:overflow-y-auto xl:pr-1">
                  <TabsContent value="conversation">
                    <TraceConversationPane
                      observation={observation}
                      anchor={urlState.anchor}
                      highlight={conversationHighlight}
                      highlightAnchors={highlightAnchors}
                      renderMarkdown={renderMarkdown}
                      onRenderMarkdownChange={setRenderMarkdown}
                      onSelectAnchor={setTraceAnchor}
                      detail={detail.data}
                      raw={raw.data}
                      declaredTools={declaredTools}
                    />
                  </TabsContent>

                  {/*
                    The 轨迹 and 统计 tabs are session-scoped: one HTTP exchange
                    is a step, not a story, so both read the session the trace
                    belongs to and end the window at this trace. A trace
                    recorded without a session still renders its own single
                    step.
                  */}
                  <TabsContent value="trajectory">
                    <TraceTrajectoryPane
                      traceID={traceID}
                      sessionID={sessionID}
                      activeTraceID={traceID}
                      onOpenTrace={(nextTraceID) => {
                        if (nextTraceID && nextTraceID !== traceID) {
                          navigate(buildTraceLink(nextTraceID, urlState.fromView, sessionID || urlState.fromSessionID, tab));
                        }
                      }}
                    />
                  </TabsContent>

                  <TabsContent value="stats">
                    <TraceStatsPane
                      performance={performance}
                      header={header}
                      events={detail.data.events || []}
                      upstreamCalls={upstreamCalls}
                      currentTraceID={traceID}
                      fromSessionID={urlState.fromSessionID || sessionID}
                      focusTarget={urlState.focus}
                    />
                  </TabsContent>

                  <TabsContent value="tools">
                    <TraceToolsPane tools={declaredTools} toolCalls={traceToolCalls} toolOutputs={toolOutputsByCallID} />
                  </TabsContent>

                  <TabsContent value="audit">
                    <TraceAuditPane
                      traceID={traceID}
                      findings={findings}
                      observation={observation.data}
                      onLocateFinding={locateFinding}
                      onLocateMask={locateMask}
                    />
                  </TabsContent>

                  <TabsContent value="resources">
                    <TraceResourcesPane
                      data={resources.data}
                      loading={resources.loading}
                      error={resources.error}
                      refreshing={jobBusy === "reparse"}
                      onRefresh={() => runTraceActionWith("reparse", apiPaths.traceReparse(traceID), { mode: "sync" })}
                      onLocate={locateResource}
                    />
                  </TabsContent>

                  <TabsContent value="raw">
                    <TraceRawPane
                      header={header}
                      raw={raw}
                      maskPairs={credentialMaskItems(credentialMasks.data)}
                      observation={observation}
                      isStream={Boolean(detail.data?.header?.layout?.is_stream)}
                      busy={jobBusy === "reanalyze"}
                      focusTarget={urlState.focus}
                      onRefresh={() => runTraceActionWith("reanalyze", apiPaths.traceReanalyze(traceID), { mode: "sync" })}
                    />
                  </TabsContent>
                </div>
              </Tabs>
            </div>

            <aside
              aria-label={t("traceDetail.inspector")}
              className="hidden min-h-0 min-w-0 xl:block xl:overflow-y-auto xl:pl-1"
            >
              {inspector}
            </aside>
          </div>
        </div>
      ) : null}

      {/*
        Below 1280px the two side columns are sheets. They are the same content
        the desktop renders as columns - a reader on a laptop gets the same
        evidence, one layer up - and they are not rendered at all above that
        breakpoint, where the columns are already on screen.
      */}
      {showLedger ? (
        <Sheet open={ledgerOpen} onOpenChange={setLedgerOpen}>
          <SheetContent title={t("traceDetail.ledgerTitle")} closeLabel={t("common.close")} className="w-[320px]">
            <div className="p-3">{ledger}</div>
          </SheetContent>
        </Sheet>
      ) : null}
      <Sheet open={inspectorOpen} onOpenChange={setInspectorOpen}>
        <SheetContent title={t("traceDetail.inspector")} closeLabel={t("common.close")} className="w-[360px]">
          <div className="p-3">{inspector}</div>
        </SheetContent>
      </Sheet>
    </div>
  );
}
