import { useQueryClient } from "@tanstack/react-query";
import { Check, Copy, X } from "lucide-react";
import { forwardRef, lazy, type ReactNode, Suspense, useDeferredValue, useEffect, useMemo, useRef, useState } from "react";
import { Link, useNavigate, useParams, useSearchParams } from "react-router-dom";
import { DetailMetaPill, InlineTag } from "@/components/patterns/badges";
import { CodeBlock, CollapsibleCard, MessageContent } from "@/components/patterns/display";
import { EmptyState } from "@/components/patterns/empty-state";
import { ErrorState } from "@/components/patterns/error-state";
import { PageHeader } from "@/components/patterns/page-header";
import { SkeletonText } from "@/components/patterns/skeleton";
import { Stat, StatStrip } from "@/components/patterns/stat-strip";
import { TabStrip, Tabs, TabsContent } from "@/components/patterns/tabbed-page";
import { SegmentedControl, SegmentedControlItem } from "@/components/ui/segmented-control";
import { toast } from "@/components/ui/sonner";
import type { CredentialMaskItem } from "../components/monitor/CredentialMasks";
import { CredentialMaskSection } from "../components/monitor/CredentialMasks";
import type { ProtocolTreeNode } from "../components/monitor/ProtocolTree";
import { ProtocolTree } from "../components/monitor/ProtocolTree";
import { TraceConversation } from "../components/monitor/TraceConversation";
import { Button } from "../components/ui/button";
import { Card } from "../components/ui/card";
import { Dialog, DialogClose, DialogContent, DialogHeader, DialogTitle } from "../components/ui/dialog";
import { Input } from "../components/ui/input";
import { TraceActions } from "../features/traces/TraceActions";
import { TraceSummary } from "../features/traces/TraceSummary";
import {
  type PrimaryTraceTab,
  primaryTabParam,
  rawParam,
  resolveTraceTab,
  TRACE_PRIMARY_TABS,
  type TraceFoldName,
  type TraceRawView,
  type TraceTimelineView,
  timelineParam,
} from "../features/traces/traceTabs";
import { useJSON } from "../hooks/useJSON";
import { apiPaths, downloadBlob, postJSON, saveBlob } from "../lib/api";
import {
  type ChatMessage,
  type ContentBlock,
  type Finding,
  type FindingList,
  findingListSchema,
  type Performance,
  type RecordEvent,
  type ToolCall,
  type TraceDetail,
  type TraceListItem,
  traceDetailSchema,
} from "../lib/api/schemas";
import { copyText } from "../lib/clipboard";
import { describeConversationNode, formatEvidenceTarget } from "../lib/conversation";
import { groupFindings } from "../lib/findingGroups";
import { locateFindingInConversation } from "../lib/findingLocate";
import { useI18n } from "../lib/i18n";
import { countSchemaParameters, parseSchemaDocument } from "../lib/jsonSchema";
import { locateMaskInConversation } from "../lib/maskLocate";
import {
  buildProviderLink,
  buildRoutingDecisionSummary,
  buildTraceLink,
  buildTraceUpstreamHealthSummary,
  buildUpstreamLink,
  formatCacheRate,
  formatDateTime,
  formatDuration,
  formatEndpointTag,
  formatFailureReason,
  formatHealthLabel,
  formatProviderTag,
  formatRatio,
  formatRoutingScore,
  formatTokenCount,
  formatTokenRate,
  healthTone,
  metricThresholdTone,
  resolveThresholdState,
  setOrDeleteParam,
  summarizeTraceFailure,
} from "../lib/monitor";
import { useWriteMutation } from "../lib/mutations";
import { recallList } from "../lib/origin";
import { locateResourceConversation } from "../lib/resourceLocate";
import {
  formatRatioPercent,
  formatMillis as formatStepMillis,
  formatThroughput,
  formatTokens,
  isAnthropicExchange,
  observedUsage,
  throughput as stepThroughput,
} from "../lib/sessionSteps";
import {
  buildToolMessageSummary,
  collectToolOutputs,
  collectTraceToolCalls,
  findDeclaredToolForCall,
  formatJSONValue,
  isSameToolName,
  normalizeDeclaredTool,
} from "../lib/traceTools";

/* ------------------------------------------------------------------ types */

/**
 * What this page reads: one recorded exchange through six endpoints.
 *
 * The trace detail and the findings list have a contract in
 * `lib/api/schemas.ts`, so those two reads are parsed by it. The other four
 * endpoints return free-form JSON (the Observation IR, the recorded HTTP
 * halves, the resource rows, the performance wrapper) and are typed here.
 */
type Translate = (key: string, values?: Record<string, unknown>) => string;

/** What `useJSON` hands back: `data` stays null until the first response. */
type ReadState<T> = {
  loading: boolean;
  data: T | null;
  error: string;
};

const PROTOCOL_RENDER_PREVIEW_CHARS = 16000;
/** A full body is still bounded in the DOM: search and expand render at most this much. */
const RAW_DISPLAY_LIMIT = 200_000;
/** A search returns every matching line it can show; a huge match set stays bounded too. */
const RAW_SEARCH_LINE_LIMIT = 2000;

// The step ledger, the schema form and the resource tree carry their own
// dependencies, so they leave the route chunk until their tab or dialog opens.
const SessionStepsPanel = lazy(() =>
  import("../components/monitor/SessionStepsPanel").then((module) => ({ default: module.SessionStepsPanel })),
);
const ToolSchemaForm = lazy(() => import("../components/monitor/ToolSchemaForm").then((module) => ({ default: module.ToolSchemaForm })));
const TraceResources = lazy(() => import("../components/monitor/TraceResources").then((module) => ({ default: module.TraceResources })));

function clipProtocolText(value: string, limit: number): string {
  const text = String(value || "");
  if (text.length <= limit) {
    return text;
  }
  let cut = limit;
  const last = text.charCodeAt(cut - 1);
  if (last >= 0xd800 && last <= 0xdbff) {
    cut -= 1;
  }
  return `${text.slice(0, cut)}…`;
}

type RawBodyView = {
  text: string;
  /** The rendered body was trimmed by the display limit, not only the preview. */
  hardClipped: boolean;
  /** Matching lines in the complete value; only shown while a query is active. */
  matches: number;
};

/**
 * What one raw half should render. The search reads the complete recorded value
 * and only shapes the text handed to the DOM, so clearing the query or
 * downloading the cassette still sees every byte the server returned.
 */
function rawBodyView(value: string, query: string, expanded: boolean): RawBodyView {
  const needle = query.trim().toLowerCase();
  if (needle) {
    const matches = value.split("\n").filter((line) => line.toLowerCase().includes(needle));
    const joined = matches.slice(0, RAW_SEARCH_LINE_LIMIT).join("\n");
    return {
      text: clipProtocolText(joined, RAW_DISPLAY_LIMIT),
      hardClipped: matches.length > RAW_SEARCH_LINE_LIMIT || joined.length > RAW_DISPLAY_LIMIT,
      matches: matches.length,
    };
  }
  if (expanded) {
    return {
      text: clipProtocolText(value, RAW_DISPLAY_LIMIT),
      hardClipped: value.length > RAW_DISPLAY_LIMIT,
      matches: 0,
    };
  }
  return {
    text: clipProtocolText(value, PROTOCOL_RENDER_PREVIEW_CHARS),
    hardClipped: false,
    matches: 0,
  };
}

/** One node of the Observation IR (`internal/monitor.observationNodeView`). */
type ObservationNode = {
  id?: string;
  parent_id?: string;
  provider_type?: string;
  normalized_type?: string;
  role?: string;
  path?: string;
  index?: number;
  depth?: number;
  text_preview?: string;
  raw?: unknown;
  children?: ObservationNode[];
};

/** The parse summary the protocol tab prints; `warnings` is free-form. */
type ObservationSummary = {
  status?: string;
  parser?: string;
  parser_version?: string;
  provider?: string;
  model?: string;
  operation?: string;
  warnings?: unknown;
};

/** The exchange's own timings, when the observation carries them. */
type ObservationTimings = {
  ttft_ms?: number;
  duration_ms?: number;
};

/** `GET /api/traces/{id}/observation`: only these members are read here. */
type TraceObservationPayload = {
  nodes?: ObservationNode[];
  summary?: ObservationSummary;
  request_tree?: ProtocolTreeNode[];
  response_tree?: ProtocolTreeNode[];
  usage?: unknown;
  timings?: ObservationTimings;
};

/** `GET /api/traces/{id}/performance` wraps the shared aggregate. */
type TracePerformancePayload = {
  id: string;
  scope: string;
  performance?: Performance;
};

/** `GET /api/traces/{id}/raw`: the recorded request and response verbatim. */
type RawProtocolPayload = {
  request_protocol?: string;
  response_protocol?: string;
};

/** One row of `GET /api/traces/{id}/resources` (`store.TraceResource`). */
type TraceResourceItem = {
  id: number;
  kind: string;
  value: string;
  access_count: number;
  first_seen_at: string;
  last_seen_at: string;
};

type TraceResourcesPayload = {
  id: string;
  items: TraceResourceItem[];
  total: number;
};

/** A declared tool after `normalizeDeclaredTool` has filled the blanks in. */
type DeclaredTool = {
  id?: string;
  type?: string;
  source?: string;
  name?: string;
  description?: string;
  parameters?: string;
};

type ToolRow = {
  tool: DeclaredTool;
  declared: boolean;
};

/** One place a grouped finding was proven (`locationOf` in lib/findingGroups). */
type GroupLocation = {
  finding_id: string;
  node_id: string;
  node_path: string;
  source: string;
  finding: Finding;
};

/** A finding card: one value found in one or several places. */
type GroupedFinding = Omit<Finding, "locations"> & {
  key: string;
  occurrence_count: number;
  locations: GroupLocation[];
};

/*
 * The routing events are `map[string]interface{}` on the wire
 * (`recordEventView`), so every member is read through a narrowed accessor
 * rather than asserted into a shape the backend never documented.
 */
type RoutingAttributes = Record<string, unknown>;

type RoutingCandidate = {
  id?: string;
  route_target_id?: string;
  base_url?: string;
  provider_preset?: string;
  channel_id?: string;
  credential_id?: string;
  credential_hint?: string;
  filter_reason?: string;
  selectable?: boolean;
  health_state?: string;
  priority?: number;
  weight?: number;
  supports_path?: boolean;
  supports_model?: boolean;
  api_type?: string;
  mode?: string;
};

type StickyBreak = {
  routeTargetID: string;
  upstreamID: string;
  channelID: string;
  credentialID: string;
  credentialHint: string;
  previousRouteTargetID: string;
  previousUpstreamID: string;
  breakReason: string;
};

type RoutePlan = {
  event?: RecordEvent;
  clientEntrypoint: string;
  executionMode: string;
  strategy: string;
  requestedModel: string;
  upstreamModel: string;
  selectedRouteTargetID: string;
  selectedChannelID: string;
  selectedUpstreamID: string;
  upstreamEndpoint: string;
  failureReason: string;
  reason: string;
  candidateSummary: RoutingCandidate[];
};

type RoutingDecision = {
  events: RecordEvent[];
  candidates: RoutingCandidate[];
  stickyBreaks: StickyBreak[];
  model?: string;
  endpoint?: string;
  policy?: string;
  selectedID?: string;
  selectedRouteTargetID?: string;
  selectedChannelID?: string;
  selectedCredentialID?: string;
  selectedCredentialHint?: string;
  failureReason?: string;
  availableCount?: number;
  outcome?: RecordEvent | null;
};

/** The three members the route plan and the decision share. */
type ActiveRouting = {
  selectedRouteTargetID?: string;
  selectedUpstreamID?: string;
  selectedChannelID?: string;
};

/** The trace's upstream calls, plus the legacy members this panel still reads. */
type UpstreamCall = TraceListItem & {
  trace_id?: string;
  error_text?: string;
  cassette_path?: string;
  upstream_id?: string;
  route_target?: string;
};

type TraceActionName = "repair" | "reanalyze" | "reparse";

type TraceActionVariables = {
  action: TraceActionName;
  path: string;
  payload: Record<string, unknown>;
};

type TraceActionResponse = {
  job?: { id?: string; status?: string };
};

/** The chip primitive this page hands to its own panels. */
type InlineTagComponent = typeof InlineTag;

/** The display primitives this page hands to its own panels. */
type CodeBlockComponent = typeof CodeBlock;
type CollapsibleCardComponent = typeof CollapsibleCard;
type MessageContentComponent = typeof MessageContent;

export function TraceDetailPage() {
  const { traceID = "" } = useParams();
  const { t } = useI18n();
  const navigate = useNavigate();
  const queryClient = useQueryClient();
  const [searchParams, setSearchParams] = useSearchParams();
  const focusTarget = searchParams.get("focus") || "";
  const resolvedTab = resolveTraceTab(searchParams.get("tab"), focusTarget);
  const { primary: activeTab, requested: requestedTab, timelineView, rawView, openFold } = resolvedTab;
  const conversationTab = activeTab === "conversation";
  const rawTab = activeTab === "raw";
  const protocolView = rawTab && rawView === "protocol";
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
  const [highlightAnchors, setHighlightAnchors] = useState<string[]>([]);
  // The three conversation folds (tools, resources, audit). A legacy tab link
  // opens the fold it names; a reader can toggle any of them afterwards.
  const [folds, setFolds] = useState<Record<TraceFoldName, boolean>>(() => ({
    tools: openFold === "tools",
    resources: openFold === "resources",
    audit: openFold === "audit",
  }));
  const [downloading, setDownloading] = useState(false);

  const failureSummaryRef = useRef<HTMLDivElement | null>(null);
  const detail = useJSON<TraceDetail>(apiPaths.trace(traceID), [traceID], { schema: traceDetailSchema });
  const traceExists = Boolean(detail.data);
  // A trace can carry a multi-megabyte body. Only the view that needs a
  // sub-resource asks for it: the conversation (and the audit fold inside it)
  // reads the flat nodes, the protocol view reads the two trees, and the raw
  // view reads the recorded exchange. The observation endpoint also accepts a
  // compact flag that drops the duplicated parent text and the raw field of
  // text nodes; the protocol tree keeps raw (its dialog reads it) and trims
  // only the row preview.
  //
  // A write on this page invalidates the whole `GET /api/traces/<id>` prefix
  // instead (see runTraceAction), which is the one thing that can change them.
  const observationView = protocolView ? "trees" : "flat";
  const needsObservation = conversationTab || protocolView;
  const observation = useJSON<TraceObservationPayload>(
    traceExists && needsObservation ? `${apiPaths.traceObservation(traceID)}?view=${observationView}&compact=1` : null,
    [traceID, observationView],
  );
  const conversationFallbackRaw = traceExists && conversationTab && detail.data !== null && !hasConversation(detail.data);
  const rawViewActive = rawTab && rawView === "body";
  const needsRaw = rawViewActive || conversationFallbackRaw;
  const raw = useJSON<RawProtocolPayload>(traceExists && needsRaw ? apiPaths.traceRaw(traceID) : null, [traceID]);
  // The audit and resource reads are deferred until their fold opens, so the
  // default conversation still costs only the detail and the flat observation.
  const auditOpen = conversationTab && folds.audit;
  const resourcesOpen = conversationTab && folds.resources;
  const findings = useJSON<FindingList>(traceExists && auditOpen ? apiPaths.traceFindings(traceID) : null, [traceID], {
    schema: findingListSchema,
  });
  const resources = useJSON<TraceResourcesPayload>(traceExists && resourcesOpen ? apiPaths.traceResources(traceID) : null, [traceID]);

  // A legacy tab token opens its fold; changing the token (a locate action
  // clearing `tab=audit`, or a page-level tab click) resets the folds to what
  // the new token names.
  useEffect(() => {
    setFolds({
      tools: openFold === "tools",
      resources: openFold === "resources",
      audit: openFold === "audit",
    });
  }, [openFold]);

  const header = detail.data?.header?.meta;
  const usage = detail.data?.header?.usage;
  const session = detail.data?.session;
  const failureSummary = summarizeTraceFailure(detail.data);
  const selectedUpstreamID = header?.selected_upstream_id || "";
  const selectedUpstreamBaseURL = header?.selected_upstream_base_url || "";
  const selectedUpstreamProviderPreset = header?.selected_upstream_provider_preset || "";
  const routingPolicy = header?.routing_policy || "";
  const routingScore = Number(header?.routing_score || 0);
  const routingCandidateCount = Number(header?.routing_candidate_count || 0);
  const routingFailureReason = header?.routing_failure_reason || "";
  const selectedUpstreamHealth = detail.data?.selected_upstream_health;
  const declaredTools: DeclaredTool[] = (detail.data?.tools ?? [])
    .map((tool, index) => normalizeDeclaredTool(tool, index))
    .filter((tool) => tool.name || tool.description || tool.parameters);
  const traceToolCalls: ToolCall[] = collectTraceToolCalls(detail.data);
  const toolOutputsByCallID = collectToolOutputs(detail.data) as Map<string, ChatMessage>;
  const anchor = searchParams.get("node") || "";
  // The value a locate action asked the conversation to mark; `hl` is set only
  // by that action, never by a finding link.
  const resourceHighlight = searchParams.get("hl") || "";
  const conversationHighlight = maskHighlight || findingHighlight || resourceHighlight;
  const fromSessionID = searchParams.get("from_session") || "";
  const fromView = searchParams.get("view");
  // The list this trace was opened from, with its filters, its page and its time
  // window. `view` names the section the reader came from and the shell
  // remembers that section's last list URL, so going back lands on the list they
  // left rather than on a fresh one - a hardcoded "/traces" dropped all three,
  // and a trace opened from the review queue or from a channel landed on a
  // traffic list that had nothing to do with where they were.
  const ORIGIN_SECTIONS: Record<string, string> = {
    live: "live",
    overview: "overview",
    events: "events",
    quality: "audit",
    providers: "channels",
  };
  const originSection = (fromView && ORIGIN_SECTIONS[fromView]) || "traces";
  const backLink = fromSessionID
    ? `/sessions/${encodeURIComponent(fromSessionID)}`
    : recallList(originSection) || (fromView === "sessions" ? "/traces?tab=sessions" : fromView === "live" ? "/live" : "/traces");
  const backLabel = fromSessionID ? t("traceDetail.backToSession") : t("traceDetail.backToList");
  // The fold's count is the number the panel lists: the declared tools plus any
  // tool that was called without a recorded declaration. Counting declarations
  // alone made the fold read "0 tools" directly under a conversation that
  // showed a tool call and its result.
  const toolCount = useMemo(() => {
    const names = new Set<string>();
    declaredTools.forEach((tool, index) => {
      names.add((tool.name || `#${index + 1}`).trim().toLowerCase());
    });
    for (const call of traceToolCalls) {
      const name = call.function?.name;
      if (name) {
        names.add(String(name).trim().toLowerCase());
      }
    }
    return names.size;
  }, [declaredTools, traceToolCalls]);
  const routingDecision = buildRoutingDecision(detail.data?.events || []);
  const routePlan = buildRoutePlan(detail.data?.events || []);
  const activeRouting: ActiveRouting = routePlan || routingDecision;
  const selectedRouteIdentity = activeRouting.selectedRouteTargetID || activeRouting.selectedUpstreamID || selectedUpstreamID;
  const selectedChannelID = activeRouting.selectedChannelID || selectedUpstreamID;
  const responsesAuditLink = buildResponsesAuditLink(detail.data);
  const upstreamCalls: UpstreamCall[] = detail.data?.upstream_calls ?? [];
  const findingsData = findings.data;
  const findingsCount = findingsData && Array.isArray(findingsData.items) ? findingsData.items.length : Number(findingsData?.total || 0);
  // The audit fold's badge stays the tally the list row's audit tag shows: one
  // per replacement event and one per finding row. It is deliberately not the
  // number of cards: the list groups one value found in several places into one
  // card (and the badge must still agree with the list row, whose count is per
  // event), while each panel states its own card count. The findings list is
  // the live half of the tally, so it wins once it has loaded; the detail total
  // covers a server that does not return the audit field.
  const auditCount = Number(detail.data?.audit?.total || 0) || findingsCount;
  // The list endpoint is the live count: it refreshes after a reparse, while
  // the detail payload is only re-read on navigation. It falls back to the
  // detail field for a server that predates the list.
  const resourceCount = Number(resources.data?.total ?? detail.data?.resources ?? 0);
  // `GET /api/traces/{id}` already carries the exchange's performance aggregate;
  // the request-info panel reads it from there rather than paying for a second
  // read of the same numbers.
  const performanceState: ReadState<TracePerformancePayload> = {
    loading: false,
    data: detail.data?.performance ? { id: traceID, scope: "trace", performance: detail.data.performance } : null,
    error: "",
  };

  const traceTabs = TRACE_PRIMARY_TABS.map((tab) => ({ id: tab.id, label: t(tab.labelKey) }));

  // While the observation is in flight the recorded messages would flash and
  // then be replaced by the parsed steps, which reads as a jump on a long
  // conversation.
  const conversationFallback =
    observation.loading && !observation.data ? (
      <EmptyState title={t("traceDetail.loading")} detail={t("conversation.loadingObservation")} />
    ) : (
      <TraceMessagesFallback
        detail={detail.data}
        raw={raw}
        renderMarkdown={renderMarkdown}
        onRenderMarkdownChange={setRenderMarkdown}
        declaredTools={declaredTools}
        t={t}
      />
    );

  const updateParams = (mutate: (next: URLSearchParams) => void) => {
    const next = new URLSearchParams(searchParams);
    mutate(next);
    setSearchParams(next, { replace: true });
  };

  const selectPrimaryTab = (nextTab: PrimaryTraceTab) => {
    if (nextTab !== "conversation") {
      setMaskHighlight("");
      setFindingHighlight("");
      setHighlightAnchors([]);
    }
    if (nextTab === "conversation") {
      setFolds({ tools: false, resources: false, audit: false });
    }
    updateParams((next) => {
      const token = primaryTabParam(nextTab);
      setOrDeleteParam(next, "tab", token);
      // A resource highlight belongs to the conversation step that opened it;
      // leaving the conversation must not mark an unrelated sentence on return.
      next.delete("hl");
    });
  };

  const selectTimelineView = (next: TraceTimelineView) => {
    updateParams((nextParams) => setOrDeleteParam(nextParams, "tab", timelineParam(next)));
  };

  const selectRawView = (next: TraceRawView) => {
    updateParams((nextParams) => setOrDeleteParam(nextParams, "tab", rawParam(next)));
  };

  const setFold = (name: TraceFoldName, next: boolean) => {
    setFolds((current) => ({ ...current, [name]: next }));
    // Keep a legacy fold address honest when the reader closes the fold it
    // opened: the page returns to the plain conversation URL.
    if (requestedTab === name && !next) {
      updateParams((nextParams) => nextParams.delete("tab"));
    }
  };

  const applyTraceFocus = (nextTab: PrimaryTraceTab, nextFocus = "", nextAnchor: string = anchor, nextHighlight = "") => {
    if (nextTab === "conversation") {
      setFolds({ tools: false, resources: false, audit: false });
    }
    updateParams((next) => {
      setOrDeleteParam(next, "tab", primaryTabParam(nextTab));
      setOrDeleteParam(next, "focus", nextFocus);
      setOrDeleteParam(next, "node", nextAnchor);
      setOrDeleteParam(next, "hl", nextHighlight);
    });
  };

  // Opening another step from the trajectory or statistics view is a
  // navigation, not a panel switch: a different trace is a different request
  // with its own readings. The link keeps the current sub-view so the ledger
  // stays an index of the session rather than a detour through the
  // conversation tab. `timeline` is written directly because the shared link
  // helper predates the four-tab shell and normalizes it to conversation.
  const openTraceStep = (nextTraceID: string) => {
    if (!nextTraceID || nextTraceID === traceID) return;
    const params = new URLSearchParams();
    const sessionID = detail.data?.session?.session_id || "";
    if (sessionID) {
      params.set("from_session", sessionID);
    }
    params.set("tab", timelineParam(timelineView));
    navigate(`/traces/${encodeURIComponent(nextTraceID)}?${params.toString()}`);
  };

  // Selecting an anchor is a link, not just a scroll: the URL keeps the target
  // so the sentence a finding was about can be shared.
  const setTraceAnchor = (value: string) => {
    updateParams((next) => {
      setOrDeleteParam(next, "node", value);
      // A finding link names its own location; a resource highlight left over
      // from an earlier locate must not mark an unrelated sentence.
      next.delete("hl");
    });
    setMaskHighlight("");
    setFindingHighlight("");
    setHighlightAnchors([]);
  };

  // The resource fold's locate action: the server finds the node the indexed
  // value was detected in, and the conversation opens on that step with the
  // value marked. The request lives here rather than in the tree component so
  // both resource surfaces (the trace fold and the catalogue) share one outcome
  // and one error message.
  const locateResource = async (item: TraceResourceItem) => {
    try {
      const located = await locateResourceConversation(traceID, item);
      if (!located.anchor) {
        toast.error(t("resources.locateMissing"));
        return;
      }
      setMaskHighlight("");
      setFindingHighlight("");
      // Every step the indexed value occurs in, not just the one the server
      // picked: a resource read reports all of them.
      const anchors = ((located.payload?.items || []) as Array<{ anchor?: string }>)
        .map((item) => item.anchor)
        .filter((anchor): anchor is string => Boolean(anchor));
      setHighlightAnchors([...new Set(anchors)]);
      applyTraceFocus("conversation", "", located.anchor, located.highlight);
    } catch (error) {
      toast.error(t("resources.locateFailed"), {
        description: describeError(error),
      });
    }
  };

  // The audit fold's locate action. The stored finding carries a redacted
  // excerpt, so the value is recomputed by the server for this read and kept in
  // component state; the URL carries only the step anchor.
  const locateFinding = async (finding: Finding) => {
    try {
      const located = await locateFindingInConversation(traceID, finding.id);
      if (!located.anchor) {
        toast.error(t("audit.locateMissing"));
        return;
      }
      setMaskHighlight("");
      setFindingHighlight(located.value || "");
      setHighlightAnchors(located.anchor ? [located.anchor] : []);
      applyTraceFocus("conversation", "", located.anchor, "");
    } catch (error) {
      toast.error(t("audit.locateFailed"), {
        description: describeError(error),
      });
    }
  };

  // The audit fold's credential-mask locate. The row already carries the
  // original bytes; the read returns every conversation step that contains them
  // so all occurrences can be marked and expanded, while the value stays out of
  // the URL.
  const locateMask = async (mask: CredentialMaskItem) => {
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
      toast.error(t("masks.locateFailed"), {
        description: describeError(error),
      });
    }
  };

  const downloadTrace = async () => {
    if (!traceID || downloading) return;
    setDownloading(true);
    try {
      const blob = await downloadBlob(apiPaths.traceDownload(traceID));
      saveBlob(blob, `${traceID}.http`);
    } catch {
      // Ignore a cancelled or failed download; the browser already reported it.
    } finally {
      setDownloading(false);
    }
  };

  // The action name is the mutation's own variable now, so the toolbar can still
  // tell "repair" from "reanalyze" while one of them is in flight.
  const runTraceAction = useWriteMutation({
    mutationFn: ({ path, payload }: TraceActionVariables) => postJSON(path, payload),
    // The page no longer subscribes to the traffic topic (a recorded trace is a
    // snapshot), so the write is what refreshes the derived panels. Query keys
    // compare their array elements as a prefix, so the detail key does not cover
    // `/api/traces/<id>/...`; list each derived read (including both observation
    // views) explicitly. The cached response stays on screen while each
    // refetches, so the action does not raise the loading mask.
    invalidate: [
      ["GET", apiPaths.trace(traceID)],
      ["GET", `${apiPaths.traceObservation(traceID)}?view=flat&compact=1`],
      ["GET", `${apiPaths.traceObservation(traceID)}?view=trees&compact=1`],
      ["GET", apiPaths.traceRaw(traceID)],
      ["GET", apiPaths.traceFindings(traceID)],
      ["GET", apiPaths.traceResources(traceID)],
    ],
    error: (err: { message?: string }, variables: TraceActionVariables) =>
      `${labelTraceAction(variables.action, t)} failed: ${err?.message || t("common.actionFailed")}`,
    onSuccess: (response: TraceActionResponse, variables: TraceActionVariables) => {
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
  const runTraceActionWith = (action: TraceActionName, path: string, payload: Record<string, unknown> = {}) =>
    runTraceAction.mutate({ action, path, payload });

  useEffect(() => {
    if (focusTarget !== "failure" || !failureSummary || !failureSummaryRef.current) {
      return;
    }
    failureSummaryRef.current?.scrollIntoView({ block: "start", behavior: "smooth" });
  }, [failureSummary, focusTarget]);

  const actions = (
    <TraceActions
      backLink={backLink}
      backLabel={backLabel}
      disabled={!traceExists}
      pending={jobBusy === "reanalyze"}
      repairPending={jobBusy === "repair"}
      onReanalyze={() => runTraceActionWith("reanalyze", apiPaths.traceReanalyze(traceID), { mode: "sync" })}
      onRepair={() => runTraceActionWith("repair", apiPaths.traceRepairUsage(traceID), { mode: "sync" })}
      onDownload={downloadTrace}
      responsesAuditLink={responsesAuditLink}
    />
  );

  // The shell publishes the combined height of the sticky header and tab strip
  // as --sticky-chrome-h. Applying it as scroll padding keeps the first message
  // header (and any step brought into view) below that chrome instead of under
  // it; the saved value is restored on unmount so other pages are unaffected.
  useEffect(() => {
    const targets = [document.documentElement, document.getElementById("main-content")];
    const saved = targets.map((element) => element?.style.getPropertyValue("scroll-padding-top") ?? "");
    targets.forEach((element, index) => {
      if (element && !saved[index]) {
        element.style.setProperty("scroll-padding-top", "var(--sticky-chrome-h, 5.5rem)");
      }
    });
    return () => {
      targets.forEach((element, index) => {
        if (element && !saved[index]) {
          element.style.removeProperty("scroll-padding-top");
        }
      });
    };
  }, []);

  return (
    <div className="shell shell-detail flex w-full flex-col gap-4 px-6 pt-2 pb-12">
      <PageHeader
        title={header?.model || t("traceDetail.traceFallback")}
        actions={actions}
        meta={
          header ? (
            <TraceIdentity traceID={traceID} statusCode={header.status_code ?? 0} time={header.time} durationMs={header.duration_ms ?? 0} />
          ) : undefined
        }
      />

      {detail.error ? (
        <ErrorState
          title={t("traceDetail.loadError")}
          message={detail.error}
          onRetry={() => {
            void queryClient.invalidateQueries({ queryKey: ["GET", apiPaths.trace(traceID)] });
          }}
        />
      ) : null}
      {detail.loading && !detail.data ? (
        <div className="rounded-lg border border-border-subtle bg-card p-4">
          <SkeletonText lines={6} />
        </div>
      ) : null}

      {detail.data ? (
        <>
          <TraceSummary detail={detail.data} />

          {failureSummary ? (
            <Card
              as="section"
              ref={failureSummaryRef}
              className={
                focusTarget === "failure"
                  ? "mb-0 block rounded-xl border-danger-border bg-danger-soft/40 p-0 shadow-[var(--shadow-xs)] ring-2 ring-danger-border trace-failure-panel trace-failure-panel-focused"
                  : "mb-0 block rounded-xl border-danger-border bg-danger-soft/40 p-0 shadow-[var(--shadow-xs)] trace-failure-panel"
              }
            >
              <div className="mb-0 flex flex-wrap items-start justify-between gap-3 border-b border-danger-border px-5 py-4 trace-failure-head">
                <div className="min-w-0">
                  <p className="m-0 mb-1 text-label font-semibold uppercase tracking-[0.08em] text-faint eyebrow">
                    {t("traceDetail.failureSummary")}
                  </p>
                  <h2 className="m-0 text-base leading-[1.3] font-semibold text-foreground">{failureSummary.title}</h2>
                </div>
                <InlineTag tone="danger">{header?.status_code || 0}</InlineTag>
              </div>
              <div className="flex flex-col gap-3 p-5">
                <p className="m-0 leading-relaxed text-foreground trace-failure-summary">{failureSummary.summary}</p>
                <div className="mb-0 flex flex-wrap items-center gap-3 text-xs text-muted-foreground trace-failure-meta">
                  <span>{header?.endpoint || header?.url || "-"}</span>
                  <span>
                    {t("sessions.duration")} {formatDuration(header?.duration_ms || 0, { precise: true })}
                  </span>
                  <span>ttft {formatDuration(header?.ttft_ms || 0, { precise: true })}</span>
                  <span>
                    {t("traceDetail.tokensLabel")} {formatTokenCount(usage?.total_tokens || 0)}
                  </span>
                  <span>
                    {t("traceDetail.metaRate")} {formatTokenRate(usage?.total_tokens || 0, header?.duration_ms || 0)}
                  </span>
                </div>
                <div className="mb-0 flex flex-wrap items-center gap-2 trace-failure-actions">
                  <Button variant={activeTab === "conversation" ? "primary" : "ghost"} onClick={() => applyTraceFocus("conversation", "")}>
                    {t("traceDetail.openConversation")}
                  </Button>
                  <Button
                    variant={activeTab === "timeline" ? "primary" : "ghost"}
                    onClick={() => applyTraceFocus("timeline", "timeline_error")}
                  >
                    {t("requests.timeline")}
                  </Button>
                  <Button variant={activeTab === "raw" ? "primary" : "ghost"} onClick={() => applyTraceFocus("raw", "response")}>
                    {t("traceDetail.openRawProtocol")}
                  </Button>
                  {session?.session_id ? (
                    <Button asChild variant="ghost">
                      <Link to={`/sessions/${encodeURIComponent(session.session_id)}`}>{t("traceDetail.backToSession")}</Link>
                    </Button>
                  ) : null}
                </div>
                {failureSummary.detail ? (
                  <pre className="m-0 overflow-auto whitespace-pre-wrap break-words rounded-md border border-border-subtle bg-input p-3 font-mono text-xs leading-relaxed text-muted-foreground trace-failure-detail">
                    {failureSummary.detail}
                  </pre>
                ) : null}
              </div>
            </Card>
          ) : null}

          <Tabs value={activeTab} onValueChange={(next) => selectPrimaryTab(next as PrimaryTraceTab)}>
            {/*
              The strip pins itself under the page's sticky header. The reader
              arrives at the bottom of a long conversation, and a tab row that
              scrolled away would send them back to the top to change panels.
              AppShell measures every `data-sticky-chrome` row and hands it the
              offset to pin at. It stays inside the content column: the old
              negative margin bled into the page padding and pushed the tabs
              root 24px past its own box at 1440px.
            */}
            <div
              className="sticky top-[var(--sticky-offset,0px)] z-[15] min-w-0 border-b border-border-subtle bg-background pt-1 pb-2 supports-[backdrop-filter]:bg-background/80 supports-[backdrop-filter]:backdrop-blur-[14px] trace-tabs [&_[role=tablist]]:mb-0 max-md:[&_[role=tablist]]:grid max-md:[&_[role=tablist]]:grid-cols-4 max-md:[&_[role=tablist]]:overflow-visible max-md:[&_[role=tab]]:min-w-0 max-md:[&_[role=tab]]:justify-center max-md:[&_[role=tab]]:px-1 [&_[role=tab]]:min-h-11"
              data-sticky-chrome
            >
              <TabStrip
                tabs={traceTabs}
                activeId={activeTab}
                onSelect={(id) => selectPrimaryTab(id as PrimaryTraceTab)}
                label={t("common.pageSections")}
              />
            </div>

            <TabsContent value="conversation" className="pt-4">
              <div className="flex flex-col gap-4">
                <div className="grid grid-cols-1 items-start gap-4.5 detail-grid">
                  <TraceConversation
                    observation={observation.data}
                    anchor={anchor}
                    highlight={conversationHighlight}
                    highlightAnchors={highlightAnchors}
                    renderMarkdown={renderMarkdown}
                    onRenderMarkdownChange={setRenderMarkdown}
                    onSelectAnchor={setTraceAnchor}
                    fallback={conversationFallback}
                  />
                </div>
                {/*
                  Tools, resources and audit used to be three separate tabs.
                  They are readings of the same conversation, so they fold below
                  it now. The old addresses (`?tab=tools`, `?tab=resources`,
                  `?tab=audit`) open the fold they name, and every row, dialog,
                  locate action and refresh button inside each panel is unchanged.
                */}
                <div className="flex flex-col gap-3">
                  <TraceFold
                    title={t("traceDetail.tabTools")}
                    subtitle={t("traceDetail.toolsCount", { count: toolCount })}
                    open={folds.tools}
                    onToggle={() => setFold("tools", !folds.tools)}
                    t={t}
                  >
                    <ToolsPanel
                      tools={declaredTools}
                      toolCalls={traceToolCalls}
                      toolOutputs={toolOutputsByCallID}
                      CodeBlock={CodeBlock}
                      InlineTag={InlineTag}
                      t={t}
                    />
                  </TraceFold>
                  <TraceFold
                    title={t("resources.tab")}
                    subtitle={t("resources.count", { count: resourceCount })}
                    open={folds.resources}
                    onToggle={() => setFold("resources", !folds.resources)}
                    t={t}
                  >
                    <Suspense fallback={<SkeletonText lines={4} />}>
                      <TraceResources
                        data={resources.data}
                        loading={resources.loading}
                        error={resources.error}
                        refreshing={jobBusy === "reparse"}
                        onRefresh={() => runTraceActionWith("reparse", apiPaths.traceReparse(traceID), { mode: "sync" })}
                        onLocate={locateResource}
                        t={t}
                      />
                    </Suspense>
                  </TraceFold>
                  <TraceFold
                    title={t("nav.audit")}
                    subtitle={t("audit.totalFindings", { count: auditCount })}
                    open={folds.audit}
                    onToggle={() => setFold("audit", !folds.audit)}
                    t={t}
                  >
                    <CredentialMaskSection traceID={traceID} t={t} InlineTag={InlineTag} onLocate={locateMask} />
                    <AuditPanel
                      findings={findings}
                      observation={observation.data}
                      onLocateFinding={locateFinding}
                      InlineTag={InlineTag}
                      CodeBlock={CodeBlock}
                      t={t}
                    />
                  </TraceFold>
                </div>
              </div>
            </TabsContent>

            {/*
              Timeline gathers the time readings: the recorder's event stream
              (the reference's Timeline), the session trajectory and the session
              statistics. The legacy `?tab=trajectory` and `?tab=stats` addresses
              select their sub-view, so the step ledger and numbers are still one
              link away.
            */}
            <TabsContent value="timeline" className="pt-4">
              <div className="flex flex-col gap-3">
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <SegmentedControl
                    value={timelineView}
                    aria-label={t("common.pageSections")}
                    onValueChange={(next: string) => selectTimelineView(next as TraceTimelineView)}
                  >
                    <SegmentedControlItem value="events" active={timelineView === "events"}>
                      {t("traceDetail.recordedEvents")}
                    </SegmentedControlItem>
                    <SegmentedControlItem value="trajectory" active={timelineView === "trajectory"}>
                      {t("traceDetail.tabTrajectory")}
                    </SegmentedControlItem>
                    <SegmentedControlItem value="stats" active={timelineView === "stats"}>
                      {t("traceDetail.tabStats")}
                    </SegmentedControlItem>
                  </SegmentedControl>
                </div>
                {timelineView === "events" ? (
                  <EventStreamPanel
                    events={detail.data.events || []}
                    focusTarget={focusTarget}
                    CodeBlock={CodeBlock}
                    InlineTag={InlineTag}
                    t={t}
                  />
                ) : (
                  <Suspense fallback={<SkeletonText lines={4} />}>
                    <SessionStepsPanel
                      mode={timelineView}
                      traceID={traceID}
                      sessionID={detail.data?.session?.session_id || ""}
                      activeTraceID={traceID}
                      onOpenTrace={openTraceStep}
                    />
                  </Suspense>
                )}
              </div>
            </TabsContent>

            {/*
              Usage holds the exchange's counters and the request facts that used
              to be the Request info tab: the performance strip, the selected
              route target and its decision, and the trace's related upstream
              calls. `?tab=request` still lands here.
            */}
            <TabsContent value="usage" className="pt-4">
              <div className="flex flex-col gap-4">
                <UsageStats detail={detail.data} t={t} />
                <PerformancePanel performance={performanceState} t={t} />
                {selectedUpstreamID || routingFailureReason || routingDecision.events.length ? (
                  <Card as="section" className="mb-0 block rounded-xl p-0 shadow-[var(--shadow-xs)]">
                    <div className="mb-0 flex flex-wrap items-start justify-between gap-3 border-b border-border-subtle px-5 py-4 panel-head">
                      <div className="min-w-0">
                        <h2 className="m-0 text-base font-semibold leading-[1.3] tracking-[-0.01em] text-foreground">
                          {selectedRouteIdentity ? t("traceDetail.selectedRouteTarget") : t("traceDetail.routingFailure")}
                        </h2>
                      </div>
                      <div className="flex flex-wrap items-center gap-2 panel-head-actions">
                        {selectedChannelID ? (
                          <Button asChild variant="primary">
                            <Link to={buildProviderLink(selectedChannelID)}>{t("traceDetail.openChannel")}</Link>
                          </Button>
                        ) : null}
                        {selectedUpstreamID ? (
                          <Button asChild variant="ghost">
                            <Link to={buildUpstreamLink(selectedUpstreamID)}>{t("traceDetail.openUpstream")}</Link>
                          </Button>
                        ) : null}
                      </div>
                    </div>
                    <div className="flex flex-col gap-4 p-5">
                      <div className="flex min-w-0 max-w-full flex-wrap items-center gap-2 detail-meta-strip">
                        <DetailMetaPill label={t("traceDetail.metaRouteTarget")} value={selectedRouteIdentity || "-"} mono />
                        <DetailMetaPill label={t("traceDetail.metaChannel")} value={selectedChannelID || "-"} mono />
                        {routePlan?.selectedUpstreamID ? (
                          <DetailMetaPill label={t("traceDetail.metaUpstream")} value={routePlan.selectedUpstreamID} mono />
                        ) : null}
                        {routingDecision.selectedCredentialID && !routePlan ? (
                          <DetailMetaPill label={t("traceDetail.metaCredential")} value={routingDecision.selectedCredentialID} mono />
                        ) : null}
                        {routingDecision.selectedCredentialHint && !routePlan ? (
                          <DetailMetaPill label={t("traceDetail.metaHint")} value={routingDecision.selectedCredentialHint} mono />
                        ) : null}
                        <DetailMetaPill label={t("providers.providerFallback")} value={selectedUpstreamProviderPreset || "-"} />
                        {routePlan ? (
                          <DetailMetaPill label={t("traceDetail.metaEntrypoint")} value={routePlan.clientEntrypoint || "-"} />
                        ) : null}
                        {routePlan ? (
                          <DetailMetaPill label={t("traceDetail.metaMode")} value={formatRoutePlanValue(routePlan.executionMode)} />
                        ) : null}
                        {routePlan ? (
                          <DetailMetaPill
                            label={t("traceDetail.metaStrategy")}
                            value={formatRoutePlanValue(routePlan.strategy || routingPolicy)}
                          />
                        ) : (
                          <DetailMetaPill label={t("traceDetail.metaPolicy")} value={routingPolicy || "-"} />
                        )}
                        {!routePlan ? <DetailMetaPill label={t("traceDetail.metaScore")} value={formatRoutingScore(routingScore)} /> : null}
                        <DetailMetaPill
                          label={t("traceDetail.metaCandidates")}
                          value={routePlan ? routePlan.candidateSummary.length : routingCandidateCount || 0}
                        />
                        {routePlan?.failureReason || routingFailureReason ? (
                          <DetailMetaPill
                            label={t("traceDetail.metaFailure")}
                            value={formatFailureReason(routePlan?.failureReason || routingFailureReason)}
                          />
                        ) : null}
                      </div>
                      {routePlan ? (
                        <RoutePlanSummary
                          plan={routePlan}
                          selectedUpstreamBaseURL={selectedUpstreamBaseURL}
                          selectedUpstreamProviderPreset={selectedUpstreamProviderPreset}
                          InlineTag={InlineTag}
                          t={t}
                        />
                      ) : (
                        <div className="mt-0 grid grid-cols-1 gap-4 sm:grid-cols-2 routing-summary-grid">
                          <section className="min-w-0 break-words rounded-lg border border-border-subtle bg-card p-4 breakdown-card">
                            <div className="mb-3 text-label font-semibold uppercase tracking-[0.08em] text-faint breakdown-title">
                              {selectedRouteIdentity ? t("traceDetail.resolvedRouteTarget") : t("traceDetail.failureClass")}
                            </div>
                            <div className="grid min-w-0 gap-2 break-words routing-summary-stack">
                              <strong className="block max-w-full break-words text-sm text-muted-foreground trace-model-name">
                                {selectedRouteIdentity || formatFailureReason(routingFailureReason) || t("traceDetail.routingFailure")}
                              </strong>
                              <span className="mt-1 inline-block font-mono text-sm text-muted-foreground trace-subline mono">
                                {selectedUpstreamBaseURL || "-"}
                              </span>
                              {selectedRouteIdentity || routingPolicy ? (
                                <div className="flex flex-wrap items-center gap-1.5 trace-tag-group">
                                  {selectedUpstreamProviderPreset ? (
                                    <InlineTag tone="accent">{selectedUpstreamProviderPreset}</InlineTag>
                                  ) : null}
                                  {routingDecision.selectedCredentialID ? (
                                    <InlineTag tone="gold">{routingDecision.selectedCredentialID}</InlineTag>
                                  ) : null}
                                  {routingPolicy ? <InlineTag>{routingPolicy}</InlineTag> : null}
                                </div>
                              ) : null}
                            </div>
                          </section>
                          <section className="min-w-0 break-words rounded-lg border border-border-subtle bg-card p-4 breakdown-card">
                            <div className="mb-3 text-label font-semibold uppercase tracking-[0.08em] text-faint breakdown-title">
                              {t("traceDetail.decisionExplanation")}
                            </div>
                            <div className="grid min-w-0 gap-2 break-words routing-summary-stack">
                              <span className="mt-1 inline-block text-sm text-muted-foreground trace-subline">
                                {buildRoutingDecisionSummary({
                                  upstreamID: selectedRouteIdentity,
                                  policy: routingPolicy,
                                  score: routingScore,
                                  candidateCount: routingCandidateCount,
                                  failureReason: routingFailureReason,
                                })}
                              </span>
                            </div>
                          </section>
                        </div>
                      )}
                      {routingDecision.stickyBreaks.length || selectedUpstreamHealth ? (
                        <div className="mt-0 grid grid-cols-1 gap-4 sm:grid-cols-2 routing-summary-grid">
                          {routingDecision.stickyBreaks.length ? (
                            <section className="min-w-0 break-words rounded-lg border border-border-subtle bg-card p-4 breakdown-card">
                              <div className="mb-3 text-label font-semibold uppercase tracking-[0.08em] text-faint breakdown-title">
                                {t("traceDetail.stickyCredentialBreak")}
                              </div>
                              <div className="grid min-w-0 gap-2 break-words routing-summary-stack">
                                {routingDecision.stickyBreaks.map((event, index) => (
                                  <div
                                    className="grid min-w-0 gap-1.5 border-t border-border-subtle py-2.5 first:border-t-0 first:pt-0 credential-break-row"
                                    // biome-ignore lint/suspicious/noArrayIndexKey: a sticky break carries no id, so the position keeps the row distinct
                                    key={`sticky-break-${index}`}
                                  >
                                    <div className="flex flex-wrap items-center gap-1.5 trace-tag-group">
                                      <InlineTag tone="danger">{t("traceDetail.breakTag")}</InlineTag>
                                      {event.channelID ? <InlineTag>{event.channelID}</InlineTag> : null}
                                      {event.credentialID ? <InlineTag tone="gold">{event.credentialID}</InlineTag> : null}
                                    </div>
                                    <span className="mt-1 inline-block font-mono text-sm text-muted-foreground trace-subline mono">
                                      {event.previousRouteTargetID || event.previousUpstreamID || "-"} {"->"}{" "}
                                      {event.routeTargetID || event.upstreamID || "-"}
                                    </span>
                                    {event.breakReason ? (
                                      <span className="mt-1 inline-block text-sm text-muted-foreground trace-subline">
                                        {formatFailureReason(event.breakReason)}
                                      </span>
                                    ) : null}
                                  </div>
                                ))}
                              </div>
                            </section>
                          ) : null}
                          {selectedUpstreamHealth ? (
                            <section className="min-w-0 break-words rounded-lg border border-border-subtle bg-card p-4 breakdown-card">
                              <div className="mb-3 text-label font-semibold uppercase tracking-[0.08em] text-faint breakdown-title">
                                {t("traceDetail.upstreamHealthAtReview")}
                              </div>
                              <div className="grid min-w-0 gap-2 break-words routing-summary-stack">
                                <div className="flex flex-wrap items-center gap-1.5 trace-tag-group">
                                  <InlineTag tone={healthTone(selectedUpstreamHealth.health_state)}>
                                    {formatHealthLabel(selectedUpstreamHealth.health_state)}
                                  </InlineTag>
                                  <InlineTag
                                    tone={metricThresholdTone(
                                      resolveThresholdState(
                                        selectedUpstreamHealth.error_rate,
                                        selectedUpstreamHealth.health_thresholds?.error_rate_degraded,
                                        selectedUpstreamHealth.health_thresholds?.error_rate_open,
                                      ),
                                    )}
                                  >
                                    {t("traceDetail.errorLabel")}{" "}
                                    {resolveThresholdState(
                                      selectedUpstreamHealth.error_rate,
                                      selectedUpstreamHealth.health_thresholds?.error_rate_degraded,
                                      selectedUpstreamHealth.health_thresholds?.error_rate_open,
                                    )}
                                  </InlineTag>
                                  <InlineTag
                                    tone={metricThresholdTone(
                                      resolveThresholdState(
                                        selectedUpstreamHealth.timeout_rate,
                                        selectedUpstreamHealth.health_thresholds?.timeout_rate_degraded,
                                        selectedUpstreamHealth.health_thresholds?.timeout_rate_open,
                                      ),
                                    )}
                                  >
                                    {t("traceDetail.timeoutLabel")}{" "}
                                    {resolveThresholdState(
                                      selectedUpstreamHealth.timeout_rate,
                                      selectedUpstreamHealth.health_thresholds?.timeout_rate_degraded,
                                      selectedUpstreamHealth.health_thresholds?.timeout_rate_open,
                                    )}
                                  </InlineTag>
                                </div>
                                <span className="mt-1 inline-block text-sm text-muted-foreground trace-subline">
                                  {buildTraceUpstreamHealthSummary(selectedUpstreamHealth)}
                                </span>
                                <div className="flex min-w-0 max-w-full flex-wrap items-center gap-2 detail-meta-strip">
                                  <DetailMetaPill
                                    label={t("traceDetail.errorLabel")}
                                    value={formatRatio(selectedUpstreamHealth.error_rate)}
                                  />
                                  <DetailMetaPill
                                    label={t("traceDetail.timeoutLabel")}
                                    value={formatRatio(selectedUpstreamHealth.timeout_rate)}
                                  />
                                  <DetailMetaPill label="ttft" value={formatDuration(selectedUpstreamHealth.ttft_fast_ms || 0)} />
                                  <DetailMetaPill
                                    label={t("traceDetail.latencyLabel")}
                                    value={formatDuration(selectedUpstreamHealth.latency_fast_ms || 0)}
                                  />
                                </div>
                              </div>
                            </section>
                          ) : null}
                        </div>
                      ) : null}
                      <RoutingDecisionPanel
                        decision={routingDecision}
                        InlineTag={InlineTag}
                        CodeBlock={CodeBlock}
                        showCandidates={!routePlan}
                        t={t}
                      />
                    </div>
                  </Card>
                ) : null}
                {upstreamCalls.length ? (
                  <RelatedUpstreamCallsPanel
                    calls={upstreamCalls}
                    currentTraceID={traceID}
                    fromSessionID={fromSessionID || session?.session_id || ""}
                    t={t}
                  />
                ) : null}
              </div>
            </TabsContent>

            {/*
              Raw is the exchange's own bytes and its parsed protocol tree; the
              two readings switch in place and the tree half is fetched only
              when the reader asks for it.
            */}
            <TabsContent value="raw" className="pt-4">
              <div className="flex flex-col gap-3">
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <SegmentedControl
                    value={rawView}
                    aria-label={t("common.pageSections")}
                    onValueChange={(next: string) => selectRawView(next as TraceRawView)}
                  >
                    <SegmentedControlItem value="body" active={rawView === "body"}>
                      {t("traceDetail.requestResponseBody")}
                    </SegmentedControlItem>
                    <SegmentedControlItem value="protocol" active={rawView === "protocol"}>
                      {t("audit.protocol")}
                    </SegmentedControlItem>
                  </SegmentedControl>
                </div>
                {rawView === "protocol" ? (
                  <ProtocolPanel
                    observation={observation}
                    isStream={Boolean(detail.data?.header?.layout?.is_stream)}
                    CodeBlock={CodeBlock}
                    InlineTag={InlineTag}
                    busy={jobBusy === "reanalyze"}
                    focusTarget={focusTarget}
                    onRefresh={() => runTraceActionWith("reanalyze", apiPaths.traceReanalyze(traceID), { mode: "sync" })}
                    t={t}
                  />
                ) : (
                  <RawProtocolPanel raw={raw} focusTarget={focusTarget} onDownload={downloadTrace} downloading={downloading} t={t} />
                )}
              </div>
            </TabsContent>
          </Tabs>
        </>
      ) : null}
    </div>
  );
}

/*
 * The usage tab: the exchange's counters and timings, mirroring the rewritten
 * Usage panel. A counter the cassette did not record renders as "—", never as a
 * zero, because "not measured" and "zero tokens" are different answers.
 */
function UsageStats({ detail, t }: { detail: TraceDetail; t: Translate }) {
  const usage = detail.header.usage;
  const header = detail.header.meta;
  const performance = detail.performance;
  const promptTokens = usage?.prompt_tokens ?? performance?.prompt_tokens;
  const completionTokens = usage?.completion_tokens ?? performance?.completion_tokens;
  const cachedTokens = usage?.prompt_tokens_details?.cached_tokens ?? performance?.cached_tokens;
  const totalTokens = usage?.total_tokens ?? performance?.total_tokens;
  const durationMs = header?.duration_ms ?? performance?.duration_ms;
  const ttftMs = header?.ttft_ms ?? performance?.ttft_ms;
  const DASH = "—";
  const countValue = (value: number | undefined) => (value === undefined ? DASH : formatTokenCount(value));
  return (
    <div className="flex flex-col gap-4">
      <StatStrip columns={4}>
        <Stat label={t("metric.inputTokens")} value={countValue(promptTokens)} />
        <Stat label={t("metric.outputTokens")} value={countValue(completionTokens)} />
        <Stat label={t("metric.cachedTokens")} value={countValue(cachedTokens)} />
        <Stat label={t("metric.totalTokens")} value={countValue(totalTokens)} />
      </StatStrip>
      <StatStrip columns={4}>
        <Stat label={t("sessions.duration")} value={durationMs === undefined ? DASH : formatDuration(durationMs, { precise: true })} />
        <Stat label="ttft" value={ttftMs === undefined ? DASH : formatDuration(ttftMs, { precise: true })} />
        <Stat
          label={t("traceDetail.metaRate")}
          value={totalTokens === undefined || !durationMs ? DASH : formatTokenRate(totalTokens, durationMs)}
        />
        <Stat
          label={t("metric.cacheRate")}
          value={cachedTokens === undefined || totalTokens === undefined ? DASH : formatCacheRate(cachedTokens, totalTokens)}
        />
      </StatStrip>
    </div>
  );
}

/*
 * One collapsed reading of the conversation. The trigger is a real button with
 * `aria-expanded`; the panels it opens are already framed cards, so the fold
 * does not draw a second frame around them. A legacy `?tab=tools` (and
 * resources, audit) opens its fold on arrival.
 */
function TraceFold({
  title,
  subtitle,
  open,
  onToggle,
  t,
  children,
}: {
  title: string;
  subtitle: string;
  open: boolean;
  onToggle: () => void;
  t: Translate;
  children: ReactNode;
}) {
  return (
    <section className="flex min-w-0 flex-col gap-3" data-slot="trace-fold">
      <button
        type="button"
        aria-expanded={open}
        onClick={onToggle}
        className="flex w-full cursor-pointer flex-wrap items-center justify-between gap-3 rounded-lg border border-border-subtle bg-card px-4 py-3 text-left text-foreground transition-colors hover:bg-accent/40"
      >
        <span className="flex min-w-0 flex-wrap items-baseline gap-2">
          <strong className="text-sm font-semibold text-foreground">{title}</strong>
          {subtitle ? <span className="text-xs text-muted-foreground">{subtitle}</span> : null}
        </span>
        <span className="text-xs text-faint">{open ? t("common.hide") : t("common.show")}</span>
      </button>
      {open ? <div className="flex min-w-0 flex-col gap-4">{children}</div> : null}
    </section>
  );
}

function RelatedUpstreamCallsPanel({
  calls = [],
  currentTraceID = "",
  fromSessionID = "",
  t,
}: {
  calls?: UpstreamCall[];
  currentTraceID?: string;
  fromSessionID?: string;
  t: Translate;
}) {
  return (
    <Card as="section" className="mb-0 block rounded-xl p-0 shadow-[var(--shadow-xs)] related-upstream-panel">
      <div className="mb-0 flex flex-wrap items-start justify-between gap-3 border-b border-border-subtle px-5 py-4 panel-head">
        <div className="min-w-0">
          <h2 className="m-0 text-base font-semibold leading-[1.3] tracking-[-0.01em] text-foreground">
            {t(calls.length === 1 ? "traceDetail.childCallsOne" : "traceDetail.childCalls", { count: calls.length })}
          </h2>
        </div>
        <InlineTag tone="gold">{t("traceDetail.lineage")}</InlineTag>
      </div>
      <div className="flex flex-col related-upstream-list">
        {calls.map((call, index) => {
          const traceID = call.trace_id || call.id || "";
          const statusCode = Number(call.status_code || 0);
          const failed = statusCode >= 400 || Boolean(call.error_text);
          return (
            <article
              key={traceID || `${call.exchange_kind || "call"}-${index}`}
              className="grid gap-3 border-t-0 border-b border-border-subtle px-5 py-3 last:border-b-0 hover:bg-accent/40 related-upstream-card"
            >
              <div className="flex flex-wrap items-start justify-between gap-4 related-upstream-main">
                <div>
                  <strong className="block max-w-full break-words text-sm text-muted-foreground trace-model-name">
                    {call.model || t("traceDetail.unknownModel")}
                  </strong>
                  <span className="mt-1 inline-block font-mono text-sm text-muted-foreground trace-subline mono">
                    {traceID || call.cassette_path || "-"}
                  </span>
                </div>
                <div className="flex flex-wrap items-center gap-1.5 trace-tag-group">
                  <InlineTag tone={failed ? "danger" : "green"}>
                    {statusCode || (failed ? t("traceDetail.errorLabel") : t("traceDetail.statusOk"))}
                  </InlineTag>
                  <InlineTag tone={call.exchange_kind === "model" ? "gold" : "default"}>
                    {exchangeLabel(call.exchange_role || call.exchange_kind || "model", t)}
                  </InlineTag>
                  <InlineTag tone="accent">{formatEndpointTag(call.endpoint || call.operation)}</InlineTag>
                  <InlineTag>{formatProviderTag(call.provider)}</InlineTag>
                  {call.selected_upstream_id || call.upstream_id || call.route_target ? (
                    <InlineTag tone="green">{call.selected_upstream_id || call.upstream_id || call.route_target}</InlineTag>
                  ) : null}
                </div>
              </div>
              <div className="flex min-w-0 max-w-full flex-wrap items-start gap-2 detail-meta-strip related-upstream-meta">
                <DetailMetaPill label={t("traceDetail.metaSequence")} value={formatSequence(call.sequence_index)} />
                <DetailMetaPill label={t("sessions.duration")} value={formatDuration(call.duration_ms || 0, { precise: true })} />
                <DetailMetaPill label="ttft" value={formatDuration(call.ttft_ms || 0, { precise: true })} />
                {call.response_id ? <DetailMetaPill label={t("traceDetail.metaResponse")} value={call.response_id} mono /> : null}
                {call.request_audit_id ? <DetailMetaPill label={t("traceDetail.metaAudit")} value={call.request_audit_id} mono /> : null}
                {call.parent_exchange_id ? (
                  <DetailMetaPill label={t("traceDetail.metaParent")} value={call.parent_exchange_id} mono />
                ) : null}
              </div>
              {call.error_text ? (
                <pre className="mb-0 whitespace-pre-wrap break-words rounded-md font-mono text-sm leading-relaxed text-danger timeline-message responses-audit-error">
                  {call.error_text}
                </pre>
              ) : null}
              <div className="flex flex-wrap justify-end gap-2.5 related-upstream-actions">
                {traceID && traceID !== currentTraceID ? (
                  <Button asChild variant="primary">
                    <Link to={buildTraceLink(traceID, "requests", fromSessionID, "", failed ? "failure" : "")}>
                      {t("traceDetail.openChildTrace")}
                    </Link>
                  </Button>
                ) : null}
                {traceID ? (
                  <Button asChild variant="ghost">
                    <Link to={buildTraceLink(traceID, "requests", fromSessionID, "raw", failed ? "response" : "")}>
                      {t("requests.raw")}
                    </Link>
                  </Button>
                ) : null}
              </div>
            </article>
          );
        })}
      </div>
    </Card>
  );
}

/*
 * The identity that travels with the page title: was this exchange a success or
 * a failure, which trace is it, when did it happen and how long did it take.
 *
 * The summary below the header carries the same facts in full, but it scrolls
 * away, and a reader who lands on the last turn of a long conversation is then
 * looking at a model name with nothing that says which of the hundred traces of
 * that model it is. Status is an icon and a word as well as a colour, so it does
 * not depend on telling green from red.
 */
function TraceIdentity({
  traceID,
  statusCode,
  time,
  durationMs,
}: {
  traceID: string;
  statusCode: number;
  time?: string;
  durationMs: number;
}) {
  const { t } = useI18n();
  const [copied, setCopied] = useState(false);
  const succeeded = statusCode >= 200 && statusCode < 300;
  const failed = statusCode >= 400;
  return (
    <div className="flex min-w-0 flex-wrap items-center gap-2 text-xs text-muted-foreground" data-slot="trace-identity">
      {statusCode ? (
        <InlineTag tone={succeeded ? "green" : failed ? "danger" : "default"} className="gap-1">
          {succeeded ? <Check className="size-3" aria-hidden="true" /> : null}
          {failed ? <X className="size-3" aria-hidden="true" /> : null}
          <span className="tabular-nums">{statusCode}</span>
          {succeeded || failed ? <span>{succeeded ? t("common.success") : t("common.failed")}</span> : null}
        </InlineTag>
      ) : null}
      <button
        type="button"
        className="inline-flex min-h-7 cursor-pointer items-center gap-1 rounded-sm border-0 bg-transparent px-1 font-mono text-xs text-muted-foreground transition-colors outline-none hover:bg-accent hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring"
        title={traceID}
        aria-label={`${t("common.copy")} ${traceID}`}
        onClick={() => {
          void copyText(traceID).then((done) => {
            if (!done) {
              return;
            }
            setCopied(true);
            window.setTimeout(() => setCopied(false), 1500);
          });
        }}
      >
        <span>{traceID.slice(0, 8)}</span>
        {copied ? <Check className="size-3 text-success" aria-hidden="true" /> : <Copy className="size-3" aria-hidden="true" />}
      </button>
      {time ? <span className="tabular-nums">{formatDateTime(time)}</span> : null}
      <span className="tabular-nums">
        {t("common.duration")} {formatDuration(durationMs)}
      </span>
    </div>
  );
}

/*
 * ToolsPanel is the 工具调用 tab: one row per tool this request involved, and the
 * two things a reader can do with a row - read its definition, or read every
 * call it received.
 *
 * Both used to live in one card: the list on the left, the selected tool's
 * overview and its call arguments on the right. The right column was mostly
 * empty for the common case (a tool that was never called, or a definition that
 * is one schema), and a long transcript in it made the row tall instead of the
 * dialog tall. Each row carries its own summary now, the definition opens as a
 * modal, and the calls open as a second, wider modal with every input and the
 * output that answered it.
 */
function ToolsPanel({
  tools,
  toolCalls = [],
  toolOutputs = new Map(),
  CodeBlock,
  InlineTag,
  t,
}: {
  tools: DeclaredTool[];
  toolCalls?: ToolCall[];
  toolOutputs?: Map<string, ChatMessage>;
  CodeBlock: CodeBlockComponent;
  InlineTag: InlineTagComponent;
  t: Translate;
}) {
  const [definitionTool, setDefinitionTool] = useState<DeclaredTool | null>(null);
  const [callsTool, setCallsTool] = useState<DeclaredTool | null>(null);
  const callsOf = (name: string | undefined) => toolCalls.filter((call) => isSameToolName(call.function?.name, name));
  // The declaration arrives wrapped, flat, as an Anthropic `input_schema`, or as
  // the JSON text of any of those; the dialog reads it once and draws the form.
  const definitionSchema = useMemo(() => parseSchemaDocument(definitionTool?.parameters), [definitionTool]);
  // A chat request can declare forty tools. The rows are one per tool and the
  // reader usually has a name in mind, so the list filters as they type - over
  // the same words the description shows, plus the name of the tool that a call
  // carries, because a call is how a reader arrives here knowing the name.
  const [query, setQuery] = useState("");

  /*
   * The declared tools, plus any tool that was called without a recorded
   * declaration. A chat request can call a tool whose declaration the recorder
   * never captured, and the tab is named for the calls: a reader who followed a
   * call out of the conversation must not land on an empty list.
   */
  const rows = useMemo<ToolRow[]>(() => {
    const byName = new Map<string, ToolRow>();
    tools.forEach((tool, index) => {
      const name = tool.name || t("traceDetail.toolFallback", { index: index + 1 });
      const key = name.trim().toLowerCase();
      if (!byName.has(key)) {
        byName.set(key, { tool: { ...tool, name }, declared: true });
      }
    });
    for (const call of toolCalls) {
      const name = call.function?.name;
      if (!name) {
        continue;
      }
      const key = String(name).trim().toLowerCase();
      if (!byName.has(key)) {
        byName.set(key, { tool: { name, type: call.type || "function", source: "", description: "", parameters: "" }, declared: false });
      }
    }
    return [...byName.values()];
  }, [tools, toolCalls, t]);

  const visible = useMemo(() => {
    const needle = query.trim().toLowerCase();
    if (!needle) {
      return rows;
    }
    return rows.filter(({ tool }) =>
      [tool.name, tool.description, tool.source, tool.type].filter(Boolean).join(" ").toLowerCase().includes(needle),
    );
  }, [rows, query]);

  return (
    <>
      <Card as="section" className="mb-0 block rounded-xl p-0 shadow-[var(--shadow-xs)]">
        <div className="mb-0 flex flex-wrap items-start justify-between gap-3 border-b border-border-subtle px-5 py-4 panel-head">
          <div className="min-w-0">
            <h2 className="m-0 text-base font-semibold leading-[1.3] tracking-[-0.01em] text-foreground">
              {t("traceDetail.requestTools")}
            </h2>
          </div>
          {rows.length ? (
            <InlineTag>{t(rows.length === 1 ? "traceDetail.toolsCountOne" : "traceDetail.toolsCount", { count: rows.length })}</InlineTag>
          ) : null}
        </div>
        {/* One name is enough to find a tool in a catalog of forty, so the field
            only appears once the list is longer than a glance covers. */}
        {rows.length > 3 ? (
          <div className="px-5 pt-4">
            <label className="block tool-filter" htmlFor="trace-tool-filter">
              <span className="sr-only visually-hidden">{t("traceDetail.filterTools")}</span>
              <Input
                id="trace-tool-filter"
                type="search"
                value={query}
                placeholder={t("traceDetail.filterToolsPlaceholder")}
                onChange={(event) => setQuery(event.target.value)}
                className="w-full sm:w-[260px]"
              />
            </label>
          </div>
        ) : null}
        {visible.length ? (
          <div className="flex flex-col tool-rows">
            {visible.map(({ tool, declared }) => {
              const calls = callsOf(tool.name);
              const name = tool.name || t("traceDetail.toolFallback", { index: 1 });
              // A tool without a declaration has no definition to show, so its
              // row opens the calls instead of an empty modal.
              const openDefinition = () => (declared ? setDefinitionTool(tool) : setCallsTool(tool));
              return (
                <article
                  className="flex items-stretch gap-3 border-t-0 border-b border-border-subtle px-5 py-3 last:border-b-0 hover:bg-accent/40 tool-row"
                  key={`${name}-${declared ? "declared" : "called"}`}
                >
                  <button
                    type="button"
                    className="grid min-w-0 flex-1 cursor-pointer gap-1.5 border-0 bg-transparent p-0 text-left tool-row-main"
                    onClick={openDefinition}
                  >
                    <span className="flex flex-wrap items-center justify-between gap-2.5 tool-row-head">
                      <strong>{name}</strong>
                      <span className="flex flex-wrap items-center gap-1.5 trace-tag-group">
                        <InlineTag tone="accent">{tool.source || tool.type || t("traceDetail.toolLabel")}</InlineTag>
                        {declared ? null : <InlineTag>{t("traceDetail.undeclaredTool")}</InlineTag>}
                        <InlineTag tone={calls.length ? "green" : "default"}>
                          {calls.length
                            ? t(calls.length > 1 ? "traceDetail.toolCallCount" : "traceDetail.toolCallCountOne", { count: calls.length })
                            : t("traceDetail.notInvoked")}
                        </InlineTag>
                      </span>
                    </span>
                    <span className="m-0 text-sm leading-relaxed text-muted-foreground tool-description">
                      {declared ? tool.description || t("traceDetail.noDescription") : t("traceDetail.undeclaredToolHint")}
                    </span>
                  </button>
                  {calls.length ? (
                    <div className="flex items-center gap-2 tool-row-actions">
                      <Button variant="ghost" size="sm" onClick={() => setCallsTool(tool)}>
                        {t("traceDetail.viewCalls", { count: calls.length })}
                      </Button>
                    </div>
                  ) : null}
                </article>
              );
            })}
          </div>
        ) : rows.length ? (
          <div className="p-5">
            <EmptyState
              title={t("traceDetail.noMatchingTools")}
              detail={t("traceDetail.noMatchingToolsDetail", { query: query.trim() })}
              compact
            />
          </div>
        ) : (
          <div className="p-5">
            <EmptyState title={t("traceDetail.noDeclaredTools")} detail={t("traceDetail.noDeclaredToolsDetail")} />
          </div>
        )}
      </Card>
      {definitionTool ? (
        <Dialog open onOpenChange={(next) => (next ? undefined : setDefinitionTool(null))}>
          {/* Radix generates the aria-labelledby pair from DialogTitle, so the
              hand-written aria-label and its interpolation key are gone. */}
          <DialogContent
            className="w-[min(960px,calc(100vw_-_32px))] max-h-[min(82vh,920px)] overflow-auto rounded-xl border border-border bg-card p-[22px] shadow-[var(--shadow-lg)] tool-modal"
            aria-describedby={undefined}
          >
            <DialogHeader className="mb-3.5 flex items-start justify-between gap-4 tool-modal-head">
              <div>
                <p className="m-0 mb-1 text-label font-semibold uppercase tracking-[0.08em] text-faint eyebrow">
                  {t("traceDetail.toolDefinition")}
                </p>
                <DialogTitle>{definitionTool.name}</DialogTitle>
              </div>
              <DialogClose asChild>
                <Button variant="default" size="icon" aria-label={t("traceDetail.closeToolDefinition")}>
                  <span className="font-sans text-sm leading-none uppercase tool-modal-close">x</span>
                </Button>
              </DialogClose>
            </DialogHeader>
            <div className="flex flex-wrap items-center gap-1.5 trace-tag-group">
              <InlineTag tone="accent">{definitionTool.source || definitionTool.type || t("traceDetail.toolLabel")}</InlineTag>
              <InlineTag>{t("traceDetail.schemaParamCount", { count: countSchemaParameters(definitionSchema) })}</InlineTag>
            </div>
            {definitionTool.description ? (
              <p className="m-0 text-sm leading-relaxed text-muted-foreground tool-description">{definitionTool.description}</p>
            ) : null}
            {/*
              The declaration as the form it describes. The raw JSON Schema is
              what the recorder stored, so it stays - folded - for the keywords a
              form cannot draw; the form is what answers "what can I pass".
            */}
            <Suspense fallback={<SkeletonText lines={2} />}>
              <ToolSchemaForm schema={definitionSchema} t={t} />
            </Suspense>
            {definitionTool.parameters ? (
              <CollapsibleCard title={t("traceDetail.schemaRaw")} subtitle={definitionTool.name} defaultOpen={false}>
                <CodeBlock value={formatJSONValue(definitionTool.parameters)} />
              </CollapsibleCard>
            ) : null}
          </DialogContent>
        </Dialog>
      ) : null}
      {callsTool ? (
        <Dialog open onOpenChange={(next) => (next ? undefined : setCallsTool(null))}>
          <DialogContent
            className="w-[min(1180px,calc(100vw_-_32px))] max-h-[min(82vh,920px)] overflow-auto rounded-xl border border-border bg-card p-[22px] shadow-[var(--shadow-lg)] tool-modal tool-modal-wide"
            aria-describedby={undefined}
          >
            <DialogHeader className="mb-3.5 flex items-start justify-between gap-4 tool-modal-head">
              <div>
                <p className="m-0 mb-1 text-label font-semibold uppercase tracking-[0.08em] text-faint eyebrow">
                  {t("traceDetail.toolCallsDialog")}
                </p>
                <DialogTitle>{callsTool.name}</DialogTitle>
              </div>
              <DialogClose asChild>
                <Button variant="default" size="icon" aria-label={t("traceDetail.closeToolCalls")}>
                  <span className="font-sans text-sm leading-none uppercase tool-modal-close">x</span>
                </Button>
              </DialogClose>
            </DialogHeader>
            <div className="flex flex-wrap items-center gap-1.5 trace-tag-group">
              <InlineTag tone="accent">{callsTool.source || callsTool.type || t("traceDetail.toolLabel")}</InlineTag>
              <InlineTag tone="green">
                {t(callsOf(callsTool.name).length > 1 ? "traceDetail.toolCallCount" : "traceDetail.toolCallCountOne", {
                  count: callsOf(callsTool.name).length,
                })}
              </InlineTag>
            </div>
            <div className="grid gap-3.5 tool-call-list">
              {callsOf(callsTool.name).map((call, index) => {
                const output = call.id ? toolOutputs.get(call.id) : null;
                return (
                  <article
                    className="mt-3 rounded-xl border border-border border-l-2 border-l-agent-tool-solid bg-secondary p-3.5 tool-call-box"
                    // biome-ignore lint/suspicious/noArrayIndexKey: two calls can repeat the call id or the function name
                    key={`${call.id || call.function?.name}-${index}`}
                  >
                    <div className="flex flex-wrap items-center justify-between gap-2.5 tool-call-head">
                      <div className="mb-2.5 text-label font-semibold uppercase tracking-[0.08em] text-foreground tool-call-title">
                        {call.function?.name || t("traceDetail.toolLabel")}
                      </div>
                      {call.id ? (
                        <span className="font-mono text-xs text-muted-foreground tool-call-id mono">
                          {t("traceDetail.callID", { id: call.id })}
                        </span>
                      ) : null}
                    </div>
                    <div className="mt-3 tool-call-section">
                      <div className="mb-3 text-label font-semibold uppercase tracking-[0.08em] text-faint breakdown-title">
                        {t("traceDetail.callInput")}
                      </div>
                      <CodeBlock value={formatJSONValue(call.function?.arguments)} />
                    </div>
                    <div className="mt-3 tool-call-section">
                      <div className="mb-3 text-label font-semibold uppercase tracking-[0.08em] text-faint breakdown-title">
                        {t("traceDetail.callOutput")}
                      </div>
                      {output?.content ? (
                        <CodeBlock value={output.content} />
                      ) : (
                        <p className="mt-1.5 text-sm leading-relaxed text-muted-foreground tool-call-missing">
                          {t("traceDetail.noCallOutput")}
                        </p>
                      )}
                    </div>
                  </article>
                );
              })}
            </div>
          </DialogContent>
        </Dialog>
      ) : null}
    </>
  );
}

function ProtocolPanel({
  observation,
  isStream = false,
  CodeBlock,
  InlineTag,
  busy = false,
  focusTarget = "",
  onRefresh,
  t,
}: {
  observation: ReadState<TraceObservationPayload>;
  isStream?: boolean;
  CodeBlock: CodeBlockComponent;
  InlineTag: InlineTagComponent;
  busy?: boolean;
  focusTarget?: string;
  onRefresh: () => void;
  t: Translate;
}) {
  const panelRef = useRef<HTMLDivElement | null>(null);

  // A notification about a parse failure links here with `focus=observation`:
  // the tab is already the answer, and scrolling the panel up is what puts the
  // summary - status, parser, warnings - in front of the reader who followed it.
  useEffect(() => {
    if (focusTarget !== "observation" || !panelRef.current) {
      return;
    }
    panelRef.current?.scrollIntoView({ block: "start", behavior: "smooth" });
  }, [focusTarget]);

  if (observation.error) {
    return (
      <Card as="section" className="mb-0 block rounded-xl p-0 shadow-[var(--shadow-xs)] protocol-panel">
        <div className="mb-0 flex flex-wrap items-start justify-between gap-3 border-b border-border-subtle px-5 py-4 panel-head">
          <div className="min-w-0">
            <h2 className="m-0 text-base font-semibold leading-[1.3] tracking-[-0.01em] text-foreground">{t("audit.protocol")}</h2>
          </div>
          <Button variant="primary" type="button" disabled={busy} onClick={onRefresh}>
            {busy ? t("traceDetail.refreshing") : t("traceDetail.refreshAnalysis")}
          </Button>
        </div>
        <div className="p-5">
          <EmptyState title={t("traceDetail.protocolUnavailable")} detail={observation.error} tone="danger" compact />
        </div>
      </Card>
    );
  }
  if (observation.loading && !observation.data) {
    return <EmptyState title={t("traceDetail.loadingProtocol")} detail={t("traceDetail.loadingProtocolDetail")} />;
  }
  const summary = observation.data?.summary;
  const requestTree = observation.data?.request_tree || [];
  const responseTree = observation.data?.response_tree || [];
  if (!observation.data) {
    return (
      <Card as="section" className="mb-0 block rounded-xl p-0 shadow-[var(--shadow-xs)] protocol-panel">
        <div className="mb-0 flex flex-wrap items-start justify-between gap-3 border-b border-border-subtle px-5 py-4 panel-head">
          <div className="min-w-0">
            <h2 className="m-0 text-base font-semibold leading-[1.3] tracking-[-0.01em] text-foreground">{t("audit.protocol")}</h2>
          </div>
          <Button variant="primary" type="button" disabled={busy} onClick={onRefresh}>
            {busy ? t("traceDetail.refreshing") : t("traceDetail.refreshAnalysis")}
          </Button>
        </div>
        <div className="p-5">
          <EmptyState title={t("traceDetail.noProtocolObservation")} detail={t("traceDetail.noProtocolObservationDetail")} compact />
        </div>
      </Card>
    );
  }
  // The exchange's own cost, in the same vocabulary as the 统计 tab: the parsed
  // body carries the provider's counters (including cache creation and
  // reasoning tokens, which the index row does not), and the index row fills in
  // the timing a minimal cassette dropped.
  const usage = observation.data?.usage;
  const timings = observation.data?.timings;
  const normalized = usage
    ? observedUsage(usage, {
        anthropic: isAnthropicExchange({ provider: summary?.provider, operation: summary?.operation }),
      })
    : null;
  const ttftMs = timings?.ttft_ms ?? 0;
  const durationMs = timings?.duration_ms ?? 0;
  const ttft = ttftMs > 0 && isStream ? ttftMs : null;
  const decodeMs = ttft !== null && durationMs > 0 ? Math.max(0, durationMs - ttft) : null;
  const tps = normalized ? stepThroughput(normalized.output, decodeMs, durationMs) : null;
  const hasExchangeFacts = Boolean(normalized || timings);
  return (
    <Card
      as="section"
      ref={panelRef}
      className={
        focusTarget === "observation"
          ? "mb-0 block rounded-xl p-0 shadow-[var(--shadow-xs)] ring-2 ring-brand-border protocol-panel protocol-panel-focused"
          : "mb-0 block rounded-xl p-0 shadow-[var(--shadow-xs)] protocol-panel"
      }
    >
      <div className="mb-0 flex flex-wrap items-start justify-between gap-3 border-b border-border-subtle px-5 py-4 panel-head">
        <div className="min-w-0">
          <h2 className="m-0 text-base font-semibold leading-[1.3] tracking-[-0.01em] text-foreground">{t("audit.protocol")}</h2>
        </div>
        <div className="flex flex-wrap items-center gap-1.5 trace-tag-group">
          <InlineTag tone={summary?.status === "parsed" ? "green" : "gold"}>{summary?.status || t("traceDetail.unknownStatus")}</InlineTag>
          <InlineTag>{summary?.parser || t("traceDetail.parser")}</InlineTag>
          <InlineTag>{summary?.provider || t("providers.providerFallback")}</InlineTag>
        </div>
        <Button variant="ghost" type="button" disabled={busy} onClick={onRefresh}>
          {busy ? t("traceDetail.refreshing") : t("traceDetail.refreshAnalysis")}
        </Button>
      </div>
      <div className="flex flex-col gap-4 p-5">
        <div className="flex min-w-0 max-w-full flex-wrap items-center gap-2 detail-meta-strip">
          <DetailMetaPill label={t("traceDetail.metaModel")} value={summary?.model || "-"} />
          <DetailMetaPill label={t("traceDetail.metaOperation")} value={summary?.operation || "-"} />
          <DetailMetaPill label={t("traceDetail.parser")} value={`${summary?.parser || "-"} ${summary?.parser_version || ""}`.trim()} />
        </div>
        {hasExchangeFacts ? (
          <div className="flex min-w-0 max-w-full flex-wrap items-center gap-2 detail-meta-strip" data-exchange-facts>
            {normalized ? (
              <>
                <DetailMetaPill
                  label={t("steps.columnContext")}
                  value={formatTokens(normalized.context)}
                  title={t("steps.cacheBreakdown", {
                    read: formatTokens(normalized.cacheRead),
                    write: formatTokens(normalized.cacheWrite),
                  })}
                />
                <DetailMetaPill label={t("steps.columnOutput")} value={formatTokens(normalized.output)} />
                <DetailMetaPill label={t("steps.columnCache")} value={formatRatioPercent(normalized.cacheHit)} />
                {normalized.reasoning > 0 ? (
                  <DetailMetaPill label={t("steps.reasoningTokens")} value={formatTokens(normalized.reasoning)} />
                ) : null}
              </>
            ) : null}
            {timings ? (
              <>
                <DetailMetaPill label={t("steps.columnTTFT")} value={formatStepMillis(ttft)} />
                <DetailMetaPill label={t("steps.columnModel")} value={formatStepMillis(timings.duration_ms)} />
                <DetailMetaPill label={t("steps.columnTPS")} value={formatThroughput(tps)} />
              </>
            ) : null}
          </div>
        ) : null}
        {summary?.warnings ? (
          <CollapsibleCard title={t("traceDetail.parserWarnings")} subtitle={t("traceDetail.tolerantParseNotes")} defaultOpen={false}>
            <CodeBlock value={JSON.stringify(summary.warnings, null, 2)} />
          </CollapsibleCard>
        ) : null}
        {/*
        Both halves of the parsed exchange, each one a tree that stays collapsed
        until a node is opened. This panel used to render the response tree alone,
        which is why reading it looked like the parser had only seen the last
        turn - and then rendered every node of both trees at once, which put the
        response half of a long request past the end of the page.
      */}
        {requestTree.length || responseTree.length ? (
          <div className="grid gap-4.5 protocol-sections">
            <ProtocolSection
              title={t("traceDetail.parsedRequest")}
              hint={t("traceDetail.parsedRequestHint")}
              nodes={requestTree}
              InlineTag={InlineTag}
              t={t}
            />
            <ProtocolSection
              title={t("traceDetail.parsedResponse")}
              hint={t("traceDetail.parsedResponseHint")}
              nodes={responseTree}
              InlineTag={InlineTag}
              t={t}
            />
          </div>
        ) : (
          <EmptyState title={t("traceDetail.noSemanticNodes")} detail={t("traceDetail.noSemanticNodesDetail")} compact />
        )}
      </div>
    </Card>
  );
}

function ProtocolSection({
  title,
  hint,
  nodes = [],
  InlineTag,
  t,
}: {
  title: string;
  hint?: string;
  nodes?: ProtocolTreeNode[];
  InlineTag: InlineTagComponent;
  t: Translate;
}) {
  return (
    <section className="grid gap-3 protocol-section">
      <div className="flex flex-wrap items-start justify-between gap-3.5 border-b border-border-subtle pb-2 protocol-section-head">
        <div>
          <h3 className="m-0 text-sm font-semibold text-foreground">{title}</h3>
          {hint ? <p className="mt-1 max-w-[90ch] text-xs leading-relaxed text-muted-foreground protocol-section-hint">{hint}</p> : null}
        </div>
        <InlineTag>{t("traceDetail.nodeCount", { count: countSemanticNodes(nodes) })}</InlineTag>
      </div>
      {nodes.length ? (
        <ProtocolTree nodes={nodes} t={t} />
      ) : (
        <EmptyState title={t("traceDetail.emptyProtocolSection")} detail={t("traceDetail.emptyProtocolSectionDetail")} compact />
      )}
    </section>
  );
}

function countSemanticNodes(nodes: ProtocolTreeNode[] = []): number {
  let total = 0;
  for (const node of nodes) {
    total += 1 + countSemanticNodes(node.children || []);
  }
  return total;
}

/*
 * The fallback conversation: the recorder's own reading of the exchange, used
 * when a trace has no parsed Observation IR to render (or nothing in it that is
 * a step). It is the view the 会话 tab used to be, kept because an unparsed
 * trace is still worth reading - it just has no node addresses to link to.
 */
function TraceMessagesFallback({
  detail,
  raw,
  renderMarkdown,
  onRenderMarkdownChange,
  declaredTools,
  t,
}: {
  detail: TraceDetail | null;
  raw: ReadState<RawProtocolPayload>;
  renderMarkdown: boolean;
  onRenderMarkdownChange: (value: boolean) => void;
  declaredTools: DeclaredTool[];
  t: Translate;
}) {
  // `hasConversation` is the switch between the recorded messages and the raw
  // bodies. Holding the narrowed value in one place is what lets both branches
  // read the payload without a second null check.
  const conversation = detail && hasConversation(detail) ? detail : null;
  return (
    <Card as="section" className="mb-0 block rounded-xl p-0 shadow-[var(--shadow-xs)]">
      <div className="mb-0 flex flex-wrap items-start justify-between gap-3 border-b border-border-subtle px-5 py-4 panel-head">
        <div className="min-w-0">
          <h2 className="m-0 text-base font-semibold leading-[1.3] tracking-[-0.01em] text-foreground">
            {conversation ? t("traceDetail.requestAndResponse") : t("traceDetail.requestResponseBody")}
          </h2>
        </div>
        <label className="inline-flex min-h-8 cursor-pointer items-center justify-center gap-2 rounded-md border border-border bg-secondary px-3 font-sans text-sm leading-none font-medium whitespace-nowrap text-foreground transition-colors hover:border-border-strong hover:bg-accent wrap-toggle">
          <input type="checkbox" checked={renderMarkdown} onChange={(event) => onRenderMarkdownChange(event.target.checked)} />
          {t("traceDetail.renderMarkdown")}
        </label>
      </div>
      {conversation ? (
        <div className="flex flex-col gap-3.5 p-5 message-list">
          {(conversation.messages ?? []).map((message, index) => (
            <MessageCard
              // biome-ignore lint/suspicious/noArrayIndexKey: two recorded messages can share a role
              key={`${message.role}-${index}`}
              message={message}
              renderMarkdown={renderMarkdown}
              declaredTools={declaredTools}
              CollapsibleCard={CollapsibleCard}
              CodeBlock={CodeBlock}
              InlineTag={InlineTag}
              MessageContent={MessageContent}
              t={t}
            />
          ))}
          {conversation.ai_reasoning ? (
            <CollapsibleCard title={t("traceDetail.reasoning")} subtitle={t("traceDetail.assistantReasoning")} defaultOpen={false}>
              <CodeBlock value={conversation.ai_reasoning} />
            </CollapsibleCard>
          ) : null}
          {conversation.ai_content ? (
            <article className="rounded-lg border border-border-subtle bg-info-soft px-4 py-3 text-base text-muted-foreground message-card message-assistant">
              <div className="mb-2 flex flex-wrap items-center gap-2.5 message-meta">
                <span className="rounded-pill bg-border-subtle px-2.5 py-1 font-sans text-label font-semibold tracking-[0.08em] uppercase text-muted-foreground role-pill">
                  assistant
                </span>
                <span className="text-sm text-muted-foreground message-kind">{t("traceDetail.finalOutput")}</span>
              </div>
              <MessageContent
                value={conversation.ai_content}
                format="markdown"
                renderMarkdown={renderMarkdown}
                className="whitespace-pre-wrap break-words message-body"
              />
            </article>
          ) : null}
          {conversation.tool_calls?.length ? (
            <CollapsibleCard
              title={t("traceDetail.toolCalls")}
              subtitle={t("traceDetail.callCount", { count: conversation.tool_calls.length })}
              defaultOpen={false}
            >
              {(conversation.tool_calls ?? []).map((call) => (
                <ToolCallView
                  key={call.id || call.function?.name}
                  call={call}
                  match={findDeclaredToolForCall(call, declaredTools)}
                  CodeBlock={CodeBlock}
                  InlineTag={InlineTag}
                  t={t}
                />
              ))}
            </CollapsibleCard>
          ) : null}
          {conversation.ai_blocks?.length ? (
            <CollapsibleCard
              title={t("traceDetail.outputBlocks")}
              subtitle={t("traceDetail.blockCount", { count: conversation.ai_blocks.length })}
              defaultOpen={false}
            >
              {(conversation.ai_blocks ?? []).map((block, index) => (
                // biome-ignore lint/suspicious/noArrayIndexKey: two blocks can repeat their kind
                <BlockView key={`${block.kind}-${index}`} block={block} CodeBlock={CodeBlock} />
              ))}
            </CollapsibleCard>
          ) : null}
        </div>
      ) : (
        <div className="p-5">
          <PayloadSummary raw={raw} CodeBlock={CodeBlock} t={t} />
        </div>
      )}
    </Card>
  );
}

/*
 * AuditPanel lists the deterministic findings for one trace.
 *
 * A finding names a place with an evidence path like
 * `trace#ba27…#node#node_1bf9…#path#$.input[159]`, which is precise and
 * unreadable, and until now it was printed as-is with no way to go there. The
 * observation nodes are already loaded on this page, so the node the finding
 * names is resolved to the same words the conversation uses ("#160 · tool call ·
 * exec_command") and the row opens the conversation at that step.
 *
 * It is the second card of the audit tab now: the credential replacements sit
 * above it, because "these bytes left the machine" is a fact about the request
 * while a finding is a detector's reading of it.
 */
function AuditPanel({
  findings,
  observation,
  onLocateFinding,
  InlineTag,
  CodeBlock,
  t,
}: {
  findings: ReadState<FindingList>;
  observation: TraceObservationPayload | null;
  onLocateFinding: (finding: Finding) => void | Promise<void>;
  InlineTag: InlineTagComponent;
  CodeBlock: CodeBlockComponent;
  t: Translate;
}) {
  const [locatingID, setLocatingID] = useState("");
  if (findings.error) {
    return <EmptyState title={t("audit.loadFindingsError")} detail={findings.error} tone="danger" />;
  }
  if (findings.loading && !findings.data) {
    return <EmptyState title={t("audit.loadingFindings")} detail={t("traceDetail.loadingFindingsDetail")} />;
  }
  // `findingListResponse` is an object; the array fallback covers a server that
  // predates it, which is why the read is not keyed on the schema's shape alone.
  const payload: FindingList | Finding[] | null = findings.data;
  const items: Finding[] = Array.isArray(payload) ? payload : payload && Array.isArray(payload.items) ? payload.items : [];
  const groups = groupFindings(items) as GroupedFinding[];
  const nodes: ObservationNode[] = Array.isArray(observation?.nodes) ? observation.nodes : [];
  const nodesById = new Map<string, ObservationNode>(nodes.map((node) => [node.id ?? "", node]));
  const labelFor = (location: GroupLocation | null | undefined): string => {
    const node = location?.node_id ? nodesById.get(location.node_id) : null;
    return node ? describeConversationNode(node, t) : formatEvidenceTarget(location?.node_path || location?.node_id || "");
  };
  const locate = async (finding: Finding) => {
    if (locatingID || !onLocateFinding) {
      return;
    }
    setLocatingID(finding.id);
    try {
      await onLocateFinding(finding);
    } finally {
      setLocatingID("");
    }
  };
  return (
    <Card as="section" className="mb-0 block rounded-xl p-0 shadow-[var(--shadow-xs)] audit-panel">
      <div className="mb-0 flex flex-wrap items-start justify-between gap-3 border-b border-border-subtle px-5 py-4 panel-head">
        <div className="min-w-0">
          <h2 className="m-0 text-base font-semibold leading-[1.3] tracking-[-0.01em] text-foreground">{t("overview.findings")}</h2>
        </div>
        {/* The count is the cards below, not the raw rows: one value found in
            several places is one issue. */}
        <InlineTag tone={groups.length ? "danger" : "green"}>
          {t(groups.length === 1 ? "traceDetail.findingCountOne" : "traceDetail.findingCount", { count: groups.length })}
        </InlineTag>
      </div>
      {groups.length ? (
        <div className="flex flex-col finding-list">
          {groups.map((group) => {
            const locations = Array.isArray(group.locations) ? group.locations : [];
            const single = locations.length <= 1;
            const only = locations[0] || null;
            return (
              <article
                key={group.key || group.id}
                className="grid gap-3 border-t-0 border-b border-border-subtle px-5 py-3 last:border-b-0 hover:bg-accent/40 finding-card"
              >
                <div className="flex flex-wrap items-start justify-between gap-3.5 finding-card-head">
                  <div>
                    <strong className="block text-base font-semibold">{group.title || group.category}</strong>
                    <span className="block text-sm text-muted-foreground">{group.description || group.category}</span>
                  </div>
                  <div className="flex flex-wrap items-center gap-1.5 trace-tag-group">
                    <InlineTag tone={group.severity === "high" || group.severity === "critical" ? "danger" : "gold"}>
                      {group.severity}
                    </InlineTag>
                    <InlineTag>{group.category}</InlineTag>
                  </div>
                </div>
                <div className="flex flex-wrap items-center gap-2 finding-card-where">
                  {single && only ? (
                    <Button
                      variant="ghost"
                      size="sm"
                      disabled={locatingID === only.finding_id}
                      aria-busy={locatingID === only.finding_id ? "true" : "false"}
                      onClick={() => locate(only.finding)}
                      title={`${t("audit.locateHint")} · ${only.node_path || only.node_id || ""}`}
                    >
                      {t("audit.locate")}
                      <span className="font-mono text-label tracking-[0.08em] uppercase text-muted-foreground finding-card-where-label mono">
                        {labelFor(only) || group.node_id}
                      </span>
                    </Button>
                  ) : locations.length > 1 ? (
                    <div className="flex flex-1 basis-full flex-wrap items-center gap-2 finding-location-list">
                      <span className="text-label tracking-[0.08em] uppercase text-muted-foreground finding-card-where-label">
                        {t("audit.occurrences", { count: locations.length })}
                      </span>
                      {locations.map((location) => (
                        <Button
                          key={location.finding_id || location.node_path}
                          variant="ghost"
                          size="sm"
                          disabled={locatingID === location.finding_id}
                          aria-busy={locatingID === location.finding_id ? "true" : "false"}
                          onClick={() => locate(location.finding)}
                          title={`${t("audit.locateHint")} · ${location.node_path || location.node_id || ""}`}
                        >
                          {t("audit.locate")}
                          <span className="font-mono text-label tracking-[0.08em] uppercase text-muted-foreground finding-card-where-label mono">
                            {labelFor(location)}
                          </span>
                        </Button>
                      ))}
                    </div>
                  ) : (
                    <span className="mt-1 inline-block text-sm text-muted-foreground trace-subline">
                      {t("traceDetail.findingNoAnchor")}
                    </span>
                  )}
                  <span className="text-label tracking-[0.08em] uppercase text-faint finding-card-where-meta">
                    {`${group.detector || "-"} ${group.detector_version || ""}`.trim()} · {Number(group.confidence || 0).toFixed(2)}
                  </span>
                </div>
                {group.evidence_excerpt ? <CodeBlock value={group.evidence_excerpt} /> : null}
              </article>
            );
          })}
        </div>
      ) : (
        <div className="p-5">
          <EmptyState title={t("audit.noFindings")} detail={t("traceDetail.noFindingsDetail")} compact />
        </div>
      )}
    </Card>
  );
}

function buildResponsesAuditLink(trace: TraceDetail | null | undefined): string {
  if (!trace) {
    return "";
  }
  const responseID = firstAuditIdentifier(trace, "response_id");
  const requestAuditID = firstAuditIdentifier(trace, "request_audit_id");
  const params = new URLSearchParams();
  if (responseID) {
    params.set("response_id", responseID);
  } else if (requestAuditID) {
    params.set("request_audit_id", requestAuditID);
  }
  const query = params.toString();
  return query ? `/audit?${query}` : "";
}

/**
 * One string member of a free-form audit payload, trimmed.
 *
 * The detail response mixes typed values with the recorder's `map[string]any`
 * events, so a lookup is narrowed rather than asserted into a shape.
 */
function auditStringField(source: unknown, key: string): string {
  if (typeof source !== "object" || source === null) {
    return "";
  }
  const value = (source as Record<string, unknown>)[key];
  return typeof value === "string" ? value.trim() : "";
}

/** An error's message for a toast, falling back to its string form. */
function describeError(error: unknown): string {
  if (typeof error === "object" && error !== null) {
    const message = (error as { message?: unknown }).message;
    if (message) {
      return String(message);
    }
  }
  return String(error);
}

function firstAuditIdentifier(trace: TraceDetail, key: string): string {
  // `request_audit` and `upstream_exchanges` are legacy members the recorder
  // once put on a trace and the detail schema does not carry; they are read
  // through the loose record so a payload that still has them resolves.
  const loose = trace as unknown as Record<string, unknown>;
  const upstreamExchanges = Array.isArray(loose.upstream_exchanges) ? (loose.upstream_exchanges as unknown[]) : [];
  const sources: unknown[] = [
    trace,
    trace.header?.meta,
    loose.request_audit,
    trace.responses_audit,
    trace.audit,
    ...upstreamExchanges,
    ...(Array.isArray(trace.events) ? trace.events : []),
  ];
  for (const source of sources) {
    const value = auditStringField(source, key);
    if (value) {
      return value;
    }
  }
  return "";
}

function formatSequence(value: number | string | null | undefined): string {
  if (value === null || value === undefined || value === "") {
    return "-";
  }
  return `#${value}`;
}

function exchangeLabel(value = "", t: Translate) {
  switch (String(value || "").trim()) {
    case "primary_model_call":
      return t("traceDetail.exchangeModel");
    case "client_request":
      return t("traceDetail.exchangeRequest");
    case "upstream_model_call":
    case "model_call":
      return t("traceDetail.exchangeModel");
    case "model":
      return t("traceDetail.exchangeModel");
    case "entry":
      return t("traceDetail.exchangeRequest");
    default:
      return value || t("traceDetail.exchangeModel");
  }
}

function PerformancePanel({ performance, t }: { performance: ReadState<TracePerformancePayload>; t: Translate }) {
  if (performance.error) {
    return <EmptyState title={t("traceDetail.loadPerformanceError")} detail={performance.error} tone="danger" />;
  }
  if (performance.loading && !performance.data) {
    return <EmptyState title={t("traceDetail.loadingPerformance")} detail={t("traceDetail.loadingPerformanceDetail")} />;
  }
  const perf = performance.data?.performance;
  if (!perf) {
    return <EmptyState title={t("traceDetail.noPerformanceData")} detail={t("traceDetail.noPerformanceDataDetail")} />;
  }
  return (
    <Card as="section" className="mb-0 block min-w-0 rounded-xl p-0 shadow-[var(--shadow-xs)] performance-panel">
      <div className="mb-0 flex flex-wrap items-start justify-between gap-3 border-b border-border-subtle px-5 py-4 panel-head">
        <div className="min-w-0">
          <h2 className="m-0 text-base font-semibold leading-[1.3] tracking-[-0.01em] text-foreground">
            {t("traceDetail.requestMetrics")}
          </h2>
        </div>
      </div>
      <div className="flex flex-col gap-4 p-5">
        <StatStrip>
          <Stat label={t("traceDetail.duration")} value={formatDuration(perf.duration_ms || 0, { precise: true })} />
          <Stat label="TTFT" value={formatDuration(perf.ttft_ms || 0, { precise: true })} />
          <Stat label={t("traceDetail.tokensPerSec")} value={Number(perf.tokens_per_sec || 0).toFixed(2)} tone="success" />
          <Stat label={t("traceDetail.cache")} value={`${Number(perf.cache_ratio || 0).toFixed(1)}%`} tone="warning" />
        </StatStrip>
        <div className="flex min-w-0 max-w-full flex-wrap items-center gap-2 detail-meta-strip">
          <DetailMetaPill label={t("traceDetail.metaStatus")} value={perf.status_code || 0} />
          <DetailMetaPill label={t("traceDetail.totalTokens")} value={formatTokenCount(perf.total_tokens || 0)} />
          <DetailMetaPill label={t("traceDetail.input")} value={formatTokenCount(perf.prompt_tokens || 0)} />
          <DetailMetaPill label={t("traceDetail.output")} value={formatTokenCount(perf.completion_tokens || 0)} />
          <DetailMetaPill label={t("traceDetail.cached")} value={formatTokenCount(perf.cached_tokens || 0)} />
          <DetailMetaPill label={t("routing.stream")} value={perf.is_stream ? t("traceDetail.yes") : t("traceDetail.no")} />
          <DetailMetaPill label={t("traceDetail.metaUpstream")} value={perf.selected_upstream_id || "-"} mono />
          <DetailMetaPill label={t("traceDetail.metaPolicy")} value={perf.routing_policy || "-"} />
        </div>
        {perf.provider_error ? (
          <pre className="m-0 overflow-auto whitespace-pre-wrap break-words rounded-md border border-border-subtle bg-input p-3 font-mono text-xs leading-relaxed text-muted-foreground trace-failure-detail">
            {perf.provider_error}
          </pre>
        ) : null}
      </div>
    </Card>
  );
}

function RawProtocolPanel({
  raw,
  focusTarget = "",
  onDownload,
  downloading = false,
  t,
}: {
  raw: ReadState<RawProtocolPayload>;
  focusTarget?: string;
  onDownload?: () => void;
  downloading?: boolean;
  t: Translate;
}) {
  const [wrap, setWrap] = useState(false);
  const [query, setQuery] = useState("");
  const deferredQuery = useDeferredValue(query);
  const requestRef = useRef<HTMLDivElement | null>(null);
  const responseRef = useRef<HTMLDivElement | null>(null);

  useEffect(() => {
    if (focusTarget === "request" && requestRef.current) {
      requestRef.current?.scrollIntoView({ block: "start", behavior: "smooth" });
      return;
    }
    if (focusTarget === "response" && responseRef.current) {
      responseRef.current?.scrollIntoView({ block: "start", behavior: "smooth" });
    }
  }, [focusTarget]);

  if (raw.error) {
    return <EmptyState title={t("traceDetail.loadRawError")} detail={raw.error} tone="danger" />;
  }
  if (raw.loading && !raw.data) {
    return <EmptyState title={t("traceDetail.loadingRaw")} detail={t("traceDetail.loadingRawDetail")} />;
  }

  return (
    <Card as="section" className="mb-0 block w-full rounded-xl p-0 shadow-[var(--shadow-xs)] raw-panel">
      <div className="mb-0 flex flex-wrap items-start justify-between gap-3 border-b border-border-subtle px-5 py-4 panel-head">
        <div className="min-w-0">
          <h2 className="m-0 text-base font-semibold leading-[1.3] tracking-[-0.01em] text-foreground">
            {t("traceDetail.requestResponse")}
          </h2>
        </div>
        <div className="flex flex-wrap items-center justify-end gap-2 panel-head-actions">
          {onDownload ? (
            <Button variant="default" type="button" disabled={downloading} onClick={onDownload}>
              {t("traceDetail.downloadHttp")}
            </Button>
          ) : null}
          <Input
            value={query}
            onChange={(event) => setQuery(event.target.value)}
            placeholder={t("common.search")}
            aria-label={t("common.search")}
            className="h-8 w-40"
          />
          <label className="inline-flex min-h-8 cursor-pointer items-center justify-center gap-2 rounded-md border border-border bg-secondary px-3 font-sans text-sm leading-none font-medium whitespace-nowrap text-foreground transition-colors hover:border-border-strong hover:bg-accent wrap-toggle">
            <input type="checkbox" checked={wrap} onChange={(event) => setWrap(event.target.checked)} />
            {t("traceDetail.wrapLines")}
          </label>
        </div>
      </div>
      <div className="p-5">
        <div className="grid grid-cols-1 gap-4 md:grid-cols-2 raw-grid">
          <ProtocolColumn
            ref={requestRef}
            title={t("traceDetail.request")}
            value={raw.data?.request_protocol || ""}
            wrap={wrap}
            focused={focusTarget === "request"}
            query={deferredQuery}
            t={t}
          />
          <ProtocolColumn
            ref={responseRef}
            title={t("traceDetail.response")}
            value={raw.data?.response_protocol || ""}
            wrap={wrap}
            focused={focusTarget === "response"}
            query={deferredQuery}
            t={t}
          />
        </div>
      </div>
    </Card>
  );
}

/*
 * EventStreamPanel is the recorder's own view of the exchange: one row per
 * recorded event - the request, the response, and whatever the pipeline
 * recorded around them (routing decisions, errors).
 *
 * It used to be the second card of 原始数据 and to expand every chat message and
 * every tool call into a nested tree. That tree was the conversation tab again
 * in a different typeface, and on a long agent trajectory it was the bulk of
 * the response. What remains is the part the conversation cannot show: when
 * each side of the exchange happened, over which URL, with which status, and
 * how many bytes each side carried.
 */
function EventStreamPanel({
  events,
  focusTarget = "",
  CodeBlock,
  InlineTag,
  t,
}: {
  events: RecordEvent[];
  focusTarget?: string;
  CodeBlock: CodeBlockComponent;
  InlineTag: InlineTagComponent;
  t: Translate;
}) {
  const panelRef = useRef<HTMLDivElement | null>(null);

  useEffect(() => {
    if ((focusTarget !== "timeline" && focusTarget !== "timeline_error") || !panelRef.current) {
      return;
    }
    panelRef.current?.scrollIntoView({ block: "start", behavior: "smooth" });
  }, [focusTarget]);

  if (!events.length) {
    return <EmptyState title={t("traceDetail.noTimelineEvents")} detail={t("traceDetail.noTimelineEventsDetail")} />;
  }

  return (
    <Card
      as="section"
      ref={panelRef}
      className={
        focusTarget === "timeline" || focusTarget === "timeline_error"
          ? "mb-0 block rounded-xl p-0 shadow-[var(--shadow-xs)] ring-2 ring-brand-border timeline-panel timeline-panel-focused"
          : "mb-0 block rounded-xl p-0 shadow-[var(--shadow-xs)] timeline-panel"
      }
    >
      <div className="mb-0 flex flex-wrap items-start justify-between gap-3 border-b border-border-subtle px-5 py-4 panel-head">
        <div className="min-w-0">
          <h2 className="m-0 text-base font-semibold leading-[1.3] tracking-[-0.01em] text-foreground">
            {t("traceDetail.recordedEvents")}
          </h2>
        </div>
        <InlineTag>{t("traceDetail.eventCount", { count: events.length })}</InlineTag>
      </div>
      <div className="flex flex-col timeline-list">
        {events.map((event, index) => (
          <article
            // biome-ignore lint/suspicious/noArrayIndexKey: two recorded events can share their type
            key={`${event.type}-${index}`}
            className="grid grid-cols-[26px_minmax(0,1fr)] items-start gap-3.5 border-t-0 border-b border-border-subtle px-5 py-3 last:border-b-0 hover:bg-accent/40 timeline-item"
          >
            <div className="flex justify-center pt-2.5 timeline-rail">
              <span
                className={
                  event.type === "error"
                    ? "size-[11px] rounded-pill bg-danger-solid shadow-[0_0_0_6px_var(--danger-soft)] timeline-dot timeline-dot-danger"
                    : event.type?.startsWith("llm.")
                      ? "size-[11px] rounded-pill bg-brand-solid shadow-[0_0_0_6px_var(--accent-soft)] timeline-dot timeline-dot-live"
                      : "size-[11px] rounded-pill bg-border-strong shadow-[0_0_0_6px_var(--border-subtle)] timeline-dot"
                }
              />
            </div>
            <div className="flex min-w-0 flex-col border-0 p-0 shadow-none timeline-card">
              <div className="mb-2.5 flex flex-wrap items-center justify-between gap-2 timeline-head">
                <div>
                  <strong className="block">{event.type || t("traceDetail.eventFallback")}</strong>
                  <span className="text-sm text-muted-foreground">{formatDateTime(event.time)}</span>
                </div>
                <div className="flex flex-wrap items-center gap-1.5 trace-tag-group">
                  {event.status_code ? (
                    <InlineTag tone={Number(event.status_code) >= 400 ? "danger" : "green"}>{event.status_code}</InlineTag>
                  ) : null}
                  {event.method ? <InlineTag>{event.method}</InlineTag> : null}
                  <span className="text-label font-semibold uppercase tracking-[0.08em] text-faint timeline-badge">
                    {event.is_stream ? t("routing.stream") : t("traceDetail.recordTag")}
                  </span>
                </div>
              </div>
              {event.url ? (
                <div className="mb-2.5 break-words font-mono text-sm text-muted-foreground timeline-event-url mono">{event.url}</div>
              ) : null}
              {event.header_bytes || event.body_bytes ? (
                <div className="flex min-w-0 max-w-full flex-wrap items-center gap-2 detail-meta-strip">
                  {event.header_bytes ? (
                    <DetailMetaPill label={t("traceDetail.headerBytes")} value={formatTokenCount(event.header_bytes)} />
                  ) : null}
                  {event.body_bytes ? (
                    <DetailMetaPill label={t("traceDetail.bodyBytes")} value={formatTokenCount(event.body_bytes)} />
                  ) : null}
                </div>
              ) : null}
              {/* When the backend expanded this event into a tree, `message`
                  holds that whole rendering, which is the duplication this
                  panel no longer shows. A message of its own - an error - has
                  no tree and is the one worth printing. */}
              {event.message && !event.timeline_items?.length ? (
                <div className="mb-3 whitespace-pre-wrap break-words font-mono text-sm leading-relaxed timeline-message">
                  {event.message}
                </div>
              ) : null}
              {event.attributes ? (
                <CollapsibleCard
                  title={t("traceDetail.eventAttributes")}
                  subtitle={t("traceDetail.eventAttributesHint")}
                  defaultOpen={false}
                >
                  <CodeBlock value={JSON.stringify(event.attributes, null, 2)} />
                </CollapsibleCard>
              ) : null}
            </div>
          </article>
        ))}
      </div>
    </Card>
  );
}

function RoutePlanSummary({
  plan,
  selectedUpstreamBaseURL = "",
  selectedUpstreamProviderPreset = "",
  InlineTag,
  t,
}: {
  plan: RoutePlan;
  selectedUpstreamBaseURL?: string;
  selectedUpstreamProviderPreset?: string;
  InlineTag: InlineTagComponent;
  t: Translate;
}) {
  const selectedID = plan.selectedRouteTargetID || plan.selectedUpstreamID || "";
  const modelAliased = Boolean(plan.requestedModel && plan.upstreamModel && plan.requestedModel !== plan.upstreamModel);
  return (
    <div className="mt-0 grid grid-cols-1 gap-4 sm:grid-cols-2 routing-summary-grid">
      <section className="min-w-0 break-words rounded-lg border border-border-subtle bg-card p-4 breakdown-card">
        <div className="mb-3 text-label font-semibold uppercase tracking-[0.08em] text-faint breakdown-title">
          {selectedID ? t("traceDetail.resolvedRouteTarget") : t("traceDetail.failureClass")}
        </div>
        <div className="grid min-w-0 gap-2 break-words routing-summary-stack">
          <strong className="block max-w-full break-words text-sm text-muted-foreground trace-model-name">
            {selectedID || formatFailureReason(plan.failureReason) || t("traceDetail.routingFailure")}
          </strong>
          <span className="mt-1 inline-block font-mono text-sm text-muted-foreground trace-subline mono">
            {plan.upstreamEndpoint || selectedUpstreamBaseURL || "-"}
          </span>
          <div className="flex flex-wrap items-center gap-1.5 trace-tag-group">
            {selectedUpstreamProviderPreset ? <InlineTag tone="accent">{selectedUpstreamProviderPreset}</InlineTag> : null}
            {plan.selectedChannelID ? <InlineTag>{plan.selectedChannelID}</InlineTag> : null}
            {plan.selectedUpstreamID ? <InlineTag tone="green">{compactUpstreamID(plan.selectedUpstreamID)}</InlineTag> : null}
            {plan.strategy ? <InlineTag>{formatRoutePlanValue(plan.strategy)}</InlineTag> : null}
          </div>
        </div>
      </section>
      <section className="min-w-0 break-words rounded-lg border border-border-subtle bg-card p-4 breakdown-card">
        <div className="mb-3 text-label font-semibold uppercase tracking-[0.08em] text-faint breakdown-title">
          {t("traceDetail.modelMapping")}
        </div>
        <div className="grid min-w-0 gap-2 break-words routing-summary-stack">
          <div className="flex min-w-0 max-w-full flex-wrap items-center gap-2 detail-meta-strip">
            <DetailMetaPill label={t("traceDetail.metaRequested")} value={plan.requestedModel || "-"} mono />
            <DetailMetaPill label={t("traceDetail.metaUpstream")} value={plan.upstreamModel || "-"} mono />
          </div>
          {modelAliased ? (
            <div className="flex flex-wrap items-center gap-1.5 trace-tag-group">
              <InlineTag tone="gold">{t("traceDetail.aliasRewrite")}</InlineTag>
              <span className="mt-1 inline-block font-mono text-sm text-muted-foreground trace-subline mono">
                {plan.requestedModel} {"->"} {plan.upstreamModel}
              </span>
            </div>
          ) : (
            <span className="mt-1 inline-block text-sm text-muted-foreground trace-subline">{t("traceDetail.modelNamesMatch")}</span>
          )}
        </div>
      </section>
      <section className="min-w-0 break-words rounded-lg border border-border-subtle bg-card p-4 breakdown-card">
        <div className="mb-3 text-label font-semibold uppercase tracking-[0.08em] text-faint breakdown-title">{t("routing.execution")}</div>
        <div className="grid min-w-0 gap-2 break-words routing-summary-stack">
          <div className="flex min-w-0 max-w-full flex-wrap items-center gap-2 detail-meta-strip">
            <DetailMetaPill label={t("traceDetail.metaEntrypoint")} value={plan.clientEntrypoint || "-"} />
            <DetailMetaPill label={t("traceDetail.metaMode")} value={formatRoutePlanValue(plan.executionMode)} />
            <DetailMetaPill label={t("traceDetail.metaEndpoint")} value={plan.upstreamEndpoint || "-"} />
            <DetailMetaPill label={t("traceDetail.metaStrategy")} value={formatRoutePlanValue(plan.strategy)} />
          </div>
        </div>
      </section>
      {plan.failureReason ? (
        <section className="min-w-0 break-words rounded-lg border border-border-subtle bg-card p-4 breakdown-card">
          <div className="mb-3 text-label font-semibold uppercase tracking-[0.08em] text-faint breakdown-title">
            {t("traceDetail.failureReason")}
          </div>
          <div className="grid min-w-0 gap-2 break-words routing-summary-stack">
            <strong>{formatFailureReason(plan.failureReason)}</strong>
            {plan.reason && plan.reason !== plan.failureReason ? (
              <span className="mt-1 inline-block text-sm text-muted-foreground trace-subline">{formatFailureReason(plan.reason)}</span>
            ) : null}
          </div>
        </section>
      ) : null}
      {plan.candidateSummary.length ? (
        <section className="min-w-0 break-words rounded-lg border border-border-subtle bg-card p-4 breakdown-card route-plan-candidates">
          <div className="mb-3 text-label font-semibold uppercase tracking-[0.08em] text-faint breakdown-title">
            {t("traceDetail.candidateSummary")}
          </div>
          <div className="mt-1 grid grid-cols-1 gap-3 sm:grid-cols-2 routing-candidate-list routing-candidate-list-compact">
            {plan.candidateSummary.map((candidate, index) => (
              <article
                // biome-ignore lint/suspicious/noArrayIndexKey: two candidates can repeat the target id
                key={`${candidate.route_target_id || candidate.id || "candidate"}-${index}`}
                className={
                  candidate.selectable
                    ? "grid min-w-0 gap-3 rounded-lg border border-success-border bg-success-soft p-3.5 routing-candidate-card routing-candidate-card-active"
                    : "grid min-w-0 gap-3 rounded-lg border border-border bg-secondary p-3.5 routing-candidate-card"
                }
              >
                <div className="flex min-w-0 flex-wrap items-start justify-between gap-3.5 routing-candidate-head">
                  <div>
                    <strong>{candidate.route_target_id || candidate.id || t("routing.unknownTarget")}</strong>
                    {candidate.channel_id ? (
                      <span className="mt-1 inline-block font-mono text-sm text-muted-foreground trace-subline mono">
                        {candidate.channel_id}
                      </span>
                    ) : null}
                  </div>
                  <div className="flex flex-wrap items-center gap-1.5 trace-tag-group">
                    {candidate.api_type ? <InlineTag tone="accent">{candidate.api_type}</InlineTag> : null}
                    {candidate.mode ? <InlineTag>{candidate.mode}</InlineTag> : null}
                    <InlineTag tone={candidate.selectable ? "green" : "gold"}>
                      {candidate.selectable ? t("routing.selectable") : candidate.filter_reason || t("routing.filtered")}
                    </InlineTag>
                  </div>
                </div>
                <div className="flex min-w-0 max-w-full flex-wrap items-center gap-2 detail-meta-strip">
                  <DetailMetaPill
                    label={t("traceDetail.metaPath")}
                    value={candidate.supports_path ? t("traceDetail.yes") : t("traceDetail.no")}
                  />
                  <DetailMetaPill
                    label={t("traceDetail.metaModel")}
                    value={candidate.supports_model ? t("traceDetail.yes") : t("traceDetail.no")}
                  />
                </div>
              </article>
            ))}
          </div>
        </section>
      ) : null}
    </div>
  );
}

function RoutingDecisionPanel({
  decision,
  InlineTag,
  CodeBlock,
  showCandidates = true,
  t,
}: {
  decision: RoutingDecision;
  InlineTag: InlineTagComponent;
  CodeBlock: CodeBlockComponent;
  showCandidates?: boolean;
  t: Translate;
}) {
  if (!decision || (!decision.candidates.length && !decision.events.length)) {
    return null;
  }
  const selectedID = decision.selectedRouteTargetID || decision.selectedID || "";
  const outcomeStatus = numberField(routingAttributes(decision.outcome), "status_code");
  return (
    <section className="mt-0 grid gap-3.5 border-t border-border-subtle pt-4 routing-decision-panel">
      <div className="flex min-w-0 flex-wrap items-start justify-between gap-3.5 routing-decision-head">
        <div>
          <div className="mb-3 text-label font-semibold uppercase tracking-[0.08em] text-faint breakdown-title">
            {t("traceDetail.decisionTrace")}
          </div>
          <strong className="block leading-[1.2]">
            {selectedID
              ? t("traceDetail.selectedTarget", { target: selectedID })
              : decision.failureReason
                ? formatFailureReason(decision.failureReason)
                : t("traceDetail.routingEvents")}
          </strong>
        </div>
        <div className="flex flex-wrap items-center gap-1.5 trace-tag-group">
          {decision.policy ? <InlineTag>{decision.policy}</InlineTag> : null}
          {decision.selectedChannelID ? <InlineTag tone="accent">{decision.selectedChannelID}</InlineTag> : null}
          {decision.selectedCredentialID ? <InlineTag tone="gold">{decision.selectedCredentialID}</InlineTag> : null}
          {outcomeStatus ? <InlineTag tone={outcomeStatus >= 400 ? "danger" : "green"}>{outcomeStatus}</InlineTag> : null}
        </div>
      </div>
      {showCandidates && decision.candidates.length ? (
        <div className="grid grid-cols-1 gap-3 sm:grid-cols-2 routing-candidate-list">
          {decision.candidates.map((candidate, index) => (
            <article
              // biome-ignore lint/suspicious/noArrayIndexKey: two candidates can repeat the target id
              key={`${candidate.id || "candidate"}-${index}`}
              className={
                candidate.selectable
                  ? "grid min-w-0 gap-3 rounded-lg border border-success-border bg-success-soft p-3.5 routing-candidate-card routing-candidate-card-active"
                  : "grid min-w-0 gap-3 rounded-lg border border-border bg-secondary p-3.5 routing-candidate-card"
              }
            >
              <div className="flex min-w-0 flex-wrap items-start justify-between gap-3.5 routing-candidate-head">
                <div>
                  <strong className="block leading-[1.2]">{candidate.route_target_id || candidate.id || t("routing.unknownTarget")}</strong>
                  <span className="mt-1 inline-block font-mono text-sm text-muted-foreground trace-subline mono">
                    {candidate.base_url || "-"}
                  </span>
                </div>
                <div className="flex flex-wrap items-center gap-1.5 trace-tag-group">
                  {candidate.provider_preset ? <InlineTag tone="accent">{candidate.provider_preset}</InlineTag> : null}
                  {candidate.channel_id ? <InlineTag>{candidate.channel_id}</InlineTag> : null}
                  {candidate.credential_id ? <InlineTag tone="gold">{candidate.credential_id}</InlineTag> : null}
                  <InlineTag tone={candidate.selectable ? "green" : "gold"}>
                    {candidate.selectable ? t("routing.selectable") : candidate.filter_reason || t("routing.filtered")}
                  </InlineTag>
                  {candidate.health_state ? (
                    <InlineTag tone={healthTone(candidate.health_state)}>{formatHealthLabel(candidate.health_state)}</InlineTag>
                  ) : null}
                </div>
              </div>
              <div className="flex min-w-0 max-w-full flex-wrap items-center gap-2 detail-meta-strip">
                <DetailMetaPill label={t("traceDetail.metaPriority")} value={candidate.priority ?? "-"} />
                <DetailMetaPill label={t("traceDetail.metaWeight")} value={candidate.weight ?? "-"} />
                <DetailMetaPill
                  label={t("traceDetail.metaPath")}
                  value={candidate.supports_path ? t("traceDetail.yes") : t("traceDetail.no")}
                />
                <DetailMetaPill
                  label={t("traceDetail.metaModel")}
                  value={candidate.supports_model ? t("traceDetail.yes") : t("traceDetail.no")}
                />
                {candidate.credential_hint ? (
                  <DetailMetaPill label={t("traceDetail.metaHint")} value={candidate.credential_hint} mono />
                ) : null}
              </div>
            </article>
          ))}
        </div>
      ) : showCandidates ? (
        <EmptyState title={t("traceDetail.noCandidateDetail")} detail={t("traceDetail.noCandidateDetailText")} compact />
      ) : null}
      {decision.events.length ? (
        <CollapsibleCard
          title={t("traceDetail.routingEventPayloads")}
          subtitle={t("traceDetail.eventCount", { count: decision.events.length })}
          defaultOpen={false}
        >
          <CodeBlock value={JSON.stringify(decision.events, null, 2)} />
        </CollapsibleCard>
      ) : null}
    </section>
  );
}

/** One routing event's attributes, or null when the event carried none. */
function eventAttributes(event: RecordEvent | null | undefined): RoutingAttributes | null {
  const attributes = event?.attributes;
  return typeof attributes === "object" && attributes !== null ? (attributes as RoutingAttributes) : null;
}

/** The same, defaulted to an empty object: most routing events carry none. */
function routingAttributes(event: RecordEvent | null | undefined): RoutingAttributes {
  return eventAttributes(event) ?? {};
}

function textField(attributes: RoutingAttributes, key: string): string {
  const value = attributes[key];
  return typeof value === "string" ? value : "";
}

function numberField(attributes: RoutingAttributes, key: string): number {
  const value = attributes[key];
  return typeof value === "number" ? value : 0;
}

function candidateList(value: unknown): RoutingCandidate[] {
  return Array.isArray(value) ? (value as RoutingCandidate[]) : [];
}

function buildRoutingDecision(events: RecordEvent[] = []): RoutingDecision {
  const routingEvents = events.filter((event) => event.type?.startsWith("routing."));
  if (!routingEvents.length) {
    return { events: [], candidates: [], stickyBreaks: [] };
  }
  const classified = routingAttributes(routingEvents.find((event) => event.type === "routing.classified"));
  const candidatesEvent = routingAttributes(routingEvents.find((event) => event.type === "routing.candidates"));
  const selected = routingAttributes(routingEvents.find((event) => event.type === "routing.selected"));
  const filtered = routingAttributes(routingEvents.find((event) => event.type === "routing.filtered"));
  const outcome = [...routingEvents].reverse().find((event) => event.type === "routing.outcome") || null;
  const outcomeAttrs = routingAttributes(outcome);
  const stickyBreaks = routingEvents
    .filter((event) => event.type === "routing.sticky.break")
    .map((event) => normalizeStickyBreak(routingAttributes(event)));
  const selectedRouteTargetID =
    textField(selected, "route_target_id") ||
    textField(outcomeAttrs, "route_target_id") ||
    textField(selected, "upstream_id") ||
    textField(outcomeAttrs, "upstream_id") ||
    "";
  const selectedChannelID =
    textField(selected, "channel_id") ||
    textField(outcomeAttrs, "channel_id") ||
    textField(selected, "upstream_id") ||
    textField(outcomeAttrs, "upstream_id") ||
    "";
  const selectedCredentialID = textField(selected, "credential_id") || textField(outcomeAttrs, "credential_id") || "";
  const selectedCredentialHint = textField(selected, "credential_hint") || textField(outcomeAttrs, "credential_hint") || "";
  return {
    events: routingEvents,
    model: textField(classified, "model") || textField(outcomeAttrs, "model") || "",
    endpoint: textField(classified, "endpoint") || "",
    policy: textField(classified, "routing_policy") || "",
    selectedID: textField(selected, "upstream_id") || textField(outcomeAttrs, "upstream_id") || "",
    selectedRouteTargetID,
    selectedChannelID,
    selectedCredentialID,
    selectedCredentialHint,
    failureReason: textField(filtered, "routing_failure_reason") || "",
    availableCount: numberField(candidatesEvent, "available_count"),
    candidates: candidateList(candidatesEvent.candidates),
    stickyBreaks,
    outcome,
  };
}

function buildRoutePlan(events: RecordEvent[] = []): RoutePlan | null {
  const routePlanEvent = [...events].reverse().find((event) => event.type === "routing.route_plan");
  const attrs = eventAttributes(routePlanEvent);
  if (!attrs) {
    return null;
  }
  return {
    event: routePlanEvent,
    clientEntrypoint: textField(attrs, "client_entrypoint") || textField(attrs, "entrypoint") || "",
    executionMode: textField(attrs, "execution_mode") || "",
    strategy: textField(attrs, "strategy") || textField(attrs, "routing_policy") || "",
    requestedModel: textField(attrs, "requested_model") || "",
    upstreamModel: textField(attrs, "upstream_model") || "",
    selectedRouteTargetID: textField(attrs, "selected_route_target_id") || textField(attrs, "route_target_id") || "",
    selectedChannelID: textField(attrs, "selected_channel_id") || textField(attrs, "channel_id") || "",
    selectedUpstreamID: textField(attrs, "selected_upstream_id") || textField(attrs, "upstream_id") || "",
    upstreamEndpoint: textField(attrs, "upstream_endpoint") || textField(attrs, "endpoint") || "",
    failureReason: textField(attrs, "failure_reason") || textField(attrs, "routing_failure_reason") || "",
    reason: textField(attrs, "reason") || "",
    candidateSummary: candidateList(attrs.candidate_summary),
  };
}

function formatRoutePlanValue(value: string | undefined = "") {
  const text = String(value || "").trim();
  if (!text) {
    return "-";
  }
  return text.replaceAll("_", " ");
}

function normalizeStickyBreak(attrs: RoutingAttributes = {}): StickyBreak {
  return {
    routeTargetID: textField(attrs, "route_target_id") || textField(attrs, "upstream_id") || "",
    upstreamID: textField(attrs, "upstream_id") || textField(attrs, "target_id") || "",
    channelID: textField(attrs, "channel_id") || "",
    credentialID: textField(attrs, "credential_id") || "",
    credentialHint: textField(attrs, "credential_hint") || "",
    previousRouteTargetID: textField(attrs, "previous_route_target_id") || textField(attrs, "previous_upstream_id") || "",
    previousUpstreamID: textField(attrs, "previous_upstream_id") || textField(attrs, "break_id") || "",
    breakReason: textField(attrs, "break_reason") || textField(attrs, "reason") || textField(attrs, "routing_failure_reason") || "",
  };
}

function PreviewCodeBlock({ value, CodeBlock, t }: { value: string; CodeBlock: CodeBlockComponent; t: Translate }) {
  const [expanded, setExpanded] = useState(false);
  const long = value.length > PROTOCOL_RENDER_PREVIEW_CHARS;
  const shown = expanded || !long ? value : clipProtocolText(value, PROTOCOL_RENDER_PREVIEW_CHARS);
  return (
    <>
      <CodeBlock value={shown} />
      {long ? (
        <button
          type="button"
          className="mt-1 inline-flex cursor-pointer items-center gap-1 border-0 bg-transparent p-0 text-xs font-medium text-brand hover:text-brand-hover"
          onClick={() => setExpanded((current) => !current)}
        >
          {expanded ? t("common.hide") : t("common.show")}
        </button>
      ) : null}
    </>
  );
}

function PayloadSummary({ raw, CodeBlock, t }: { raw: ReadState<RawProtocolPayload>; CodeBlock: CodeBlockComponent; t: Translate }) {
  const requestBody = extractHTTPBody(raw.data?.request_protocol || "");
  const responseBody = extractHTTPBody(raw.data?.response_protocol || "");

  return (
    <div className="grid grid-cols-1 gap-4 md:grid-cols-2 payload-grid">
      <section className="rounded-xl border border-border bg-secondary p-3.5 payload-card">
        <div className="mb-2.5 text-label font-semibold uppercase tracking-[0.08em] text-faint protocol-head">
          {t("traceDetail.requestBody")}
        </div>
        <PreviewCodeBlock value={formatBodyForDisplay(requestBody, t)} CodeBlock={CodeBlock} t={t} />
      </section>
      <section className="rounded-xl border border-border bg-secondary p-3.5 payload-card">
        <div className="mb-2.5 text-label font-semibold uppercase tracking-[0.08em] text-faint protocol-head">
          {t("traceDetail.responseBody")}
        </div>
        <PreviewCodeBlock value={formatBodyForDisplay(responseBody, t)} CodeBlock={CodeBlock} t={t} />
      </section>
    </div>
  );
}

type ProtocolColumnProps = {
  title: string;
  value: string;
  wrap: boolean;
  focused?: boolean;
  query: string;
  t: Translate;
};

const ProtocolColumn = forwardRef<HTMLDivElement, ProtocolColumnProps>(function ProtocolColumn(
  { title, value, wrap, focused = false, query, t },
  ref,
) {
  const [expanded, setExpanded] = useState(false);
  const long = value.length > PROTOCOL_RENDER_PREVIEW_CHARS;
  const searching = query.trim().length > 0;
  // The deferred query re-renders with the previous value first, and the wrap
  // toggle re-renders this column too; memoizing keeps a full-body search from
  // scanning the same multi-megabyte value more than once per change.
  const view = useMemo(() => rawBodyView(value, query, expanded), [value, query, expanded]);
  return (
    <div
      ref={ref}
      className={
        focused
          ? "rounded-lg border border-brand-border bg-secondary p-4.5 shadow-[0_0_0_3px_var(--accent-soft)] protocol-column protocol-column-focused"
          : "rounded-lg bg-secondary p-4.5 protocol-column"
      }
    >
      <div className="mb-2.5 text-label font-semibold uppercase tracking-[0.08em] text-faint protocol-head">
        {title}
        {searching ? (
          <span className="ml-2 normal-case tracking-normal text-faint" data-raw-matches aria-live="polite">
            {t("traceDetail.searchMatches", { count: view.matches })}
          </span>
        ) : null}
      </div>
      <pre
        data-slot="raw-body"
        className={
          wrap
            ? "m-0 min-h-[65vh] overflow-auto rounded-lg bg-input p-4 font-mono text-sm whitespace-pre-wrap break-words text-foreground protocol-code protocol-code-wrap"
            : "m-0 min-h-[65vh] overflow-auto rounded-lg bg-input p-4 font-mono text-sm whitespace-pre text-foreground protocol-code"
        }
      >
        {view.text}
      </pre>
      {view.hardClipped ? (
        <p className="mt-1 mb-0 text-xs text-faint" data-raw-clipped>
          {t("traceDetail.rawClipped")}
        </p>
      ) : null}
      {long && !searching ? (
        <button
          type="button"
          className="mt-1 inline-flex cursor-pointer items-center gap-1 border-0 bg-transparent p-0 text-xs font-medium text-brand hover:text-brand-hover"
          onClick={() => setExpanded((current) => !current)}
        >
          {expanded ? t("common.hide") : t("common.show")}
        </button>
      ) : null}
    </div>
  );
});

function MessageCard({
  message,
  renderMarkdown,
  declaredTools = [],
  CollapsibleCard,
  CodeBlock,
  InlineTag,
  MessageContent,
  t,
}: {
  message: ChatMessage;
  renderMarkdown: boolean;
  declaredTools?: DeclaredTool[];
  CollapsibleCard: CollapsibleCardComponent;
  CodeBlock: CodeBlockComponent;
  InlineTag: InlineTagComponent;
  MessageContent: MessageContentComponent;
  t: Translate;
}) {
  const alignClass = message.role === "assistant" ? "message-assistant" : message.role === "tool" ? "message-tool" : "message-user";
  const toneClass = message.role === "assistant" ? "bg-info-soft" : "bg-card";
  const isCollapsible = message.message_type === "tool_use" || message.message_type === "tool_result";
  const toolSummary = buildToolMessageSummary(message, declaredTools);
  const callID = message.tool_call_id || "";
  const outputAnchor = callID ? toolOutputAnchor(callID) : "";
  const cardID = outputAnchor || undefined;

  const body = (
    <article
      id={cardID}
      className={`rounded-lg border border-border-subtle ${toneClass} px-4 py-3 text-base text-muted-foreground message-card ${alignClass}`}
    >
      <div className="mb-2 flex flex-wrap items-center gap-2.5 message-meta">
        <span className="rounded-pill bg-border-subtle px-2.5 py-1 font-sans text-label font-semibold tracking-[0.08em] uppercase text-muted-foreground role-pill">
          {message.role}
        </span>
        <span className="text-sm text-muted-foreground message-kind">{message.message_type || "message"}</span>
        {callID ? (
          <>
            <span className="font-mono text-xs text-muted-foreground message-call-id">{t("traceDetail.callID", { id: callID })}</span>
            <a className="font-mono text-xs text-brand no-underline hover:underline message-jump-link" href={`#${toolCallAnchor(callID)}`}>
              {t("traceDetail.callLink")}
            </a>
          </>
        ) : null}
      </div>
      {toolSummary ? <div className="mt-2.5 text-sm leading-relaxed text-muted-foreground tool-message-summary">{toolSummary}</div> : null}
      {message.content ? (
        <MessageContent
          value={message.content}
          format={message.content_format}
          renderMarkdown={renderMarkdown}
          className="whitespace-pre-wrap break-words message-body"
        />
      ) : null}
      {message.tool_calls?.length
        ? message.tool_calls.map((call) => (
            <ToolCallView
              key={call.id || call.function?.name}
              call={call}
              match={findDeclaredToolForCall(call, declaredTools)}
              CodeBlock={CodeBlock}
              InlineTag={InlineTag}
              t={t}
            />
          ))
        : null}
      {message.blocks?.length
        ? message.blocks.map((block, index) => (
            // biome-ignore lint/suspicious/noArrayIndexKey: two blocks can repeat their kind
            <BlockView key={`${block.kind}-${index}`} block={block} CodeBlock={CodeBlock} />
          ))
        : null}
      {!message.content && !message.tool_calls?.length && !message.blocks?.length ? (
        <div className="mt-2.5 text-sm leading-relaxed text-muted-foreground tool-message-placeholder">
          {t("traceDetail.noStructuredPayload")}
        </div>
      ) : null}
    </article>
  );

  if (!isCollapsible) {
    return body;
  }

  return (
    <CollapsibleCard
      title={`${message.role} / ${message.message_type}`}
      subtitle={toolSummary || message.name || message.tool_call_id || ""}
      defaultOpen={false}
      bodyClassName="collapse-plain"
    >
      {body}
    </CollapsibleCard>
  );
}

function ToolCallView({
  call,
  match = null,
  CodeBlock,
  InlineTag,
  t,
}: {
  call: ToolCall;
  match?: DeclaredTool | null;
  CodeBlock: CodeBlockComponent;
  InlineTag: InlineTagComponent;
  t: Translate;
}) {
  const callID = call.id || "";
  return (
    <div
      id={callID ? toolCallAnchor(callID) : undefined}
      className="mt-3 rounded-xl border border-border border-l-2 border-l-agent-tool-solid bg-secondary p-3.5 tool-call-box"
    >
      <div className="flex flex-wrap items-center justify-between gap-2.5 tool-call-head">
        <div className="mb-2.5 text-label font-semibold uppercase tracking-[0.08em] text-foreground tool-call-title">
          {call.function?.name || t("traceDetail.toolLabel")}
        </div>
        {match?.name ? <InlineTag tone="accent">{t("traceDetail.declared")}</InlineTag> : null}
      </div>
      {callID ? (
        <div className="mt-2.5 text-sm leading-relaxed text-muted-foreground tool-call-meta">
          {t("traceDetail.callID", { id: callID })}
          <a className="font-mono text-xs text-brand no-underline hover:underline message-jump-link" href={`#${toolOutputAnchor(callID)}`}>
            {t("traceDetail.output")}
          </a>
        </div>
      ) : null}
      <CodeBlock value={formatJSONValue(call.function?.arguments)} />
    </div>
  );
}

function toolCallAnchor(callID = "") {
  return `call-${anchorToken(callID)}`;
}

function toolOutputAnchor(callID = "") {
  return `output-${anchorToken(callID)}`;
}

function anchorToken(value = "") {
  return encodeURIComponent(String(value || "").trim()).replaceAll("%", "_");
}

function BlockView({ block, CodeBlock }: { block: ContentBlock; CodeBlock: CodeBlockComponent }) {
  return (
    <div className="mt-3 rounded-xl border border-border border-l-2 border-l-agent-tool-solid bg-secondary p-3.5 tool-call-box">
      <div className="mb-2.5 text-label font-semibold uppercase tracking-[0.08em] text-muted-foreground tool-call-title">
        {block.title || block.kind}
      </div>
      <CodeBlock value={block.text || block.meta || ""} />
    </div>
  );
}

function extractHTTPBody(value = "") {
  if (!value) {
    return "";
  }
  const separator = value.includes("\r\n\r\n") ? "\r\n\r\n" : "\n\n";
  const index = value.indexOf(separator);
  if (index === -1) {
    return value;
  }
  return value.slice(index + separator.length);
}

function formatBodyForDisplay(value = "", t: Translate) {
  const trimmed = String(value || "").trim();
  if (!trimmed) {
    return t("traceDetail.emptyBody");
  }
  try {
    return JSON.stringify(JSON.parse(trimmed), null, 2);
  } catch {
    return trimmed;
  }
}

function hasConversation(detail: TraceDetail | null | undefined): boolean {
  return Boolean(
    detail?.messages?.length || detail?.ai_content || detail?.ai_reasoning || detail?.ai_blocks?.length || detail?.tool_calls?.length,
  );
}

function labelTraceAction(action: string, t: Translate) {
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
