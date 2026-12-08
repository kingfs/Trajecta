/*
 * The routing facts of one recorded exchange, read out of the recorded events.
 *
 * The proxy records what the router decided as events (`routing.classified`,
 * `routing.candidates`, `routing.selected`, `routing.filtered`,
 * `routing.outcome`, `routing.sticky.break`, and the newer
 * `routing.route_plan`), and the inspector has to turn that event stream back
 * into the decision: which target was chosen, which candidates were ruled out
 * and why, whether a sticky binding was kept, and how many retries it took.
 *
 * Two shapes exist and both are supported. The older one is a set of separate
 * events; the newer one is a single `routing.route_plan` event that already
 * carries the summary. The plan wins when it is present, because it is the
 * router's own account of the decision rather than a reconstruction of it.
 *
 * This module is React-free so the mapping can be asserted directly
 * (tests-unit/traceTabs.test.js covers the tab vocabulary; the routing shape is
 * covered by the page's own smoke assertions in the browser suite).
 */

function normalizeStickyBreak(attrs = {}) {
  return {
    routeTargetID: attrs.route_target_id || attrs.upstream_id || "",
    upstreamID: attrs.upstream_id || attrs.target_id || "",
    channelID: attrs.channel_id || "",
    credentialID: attrs.credential_id || "",
    credentialHint: attrs.credential_hint || "",
    previousRouteTargetID: attrs.previous_route_target_id || attrs.previous_upstream_id || "",
    previousUpstreamID: attrs.previous_upstream_id || attrs.break_id || "",
    breakReason: attrs.break_reason || attrs.reason || attrs.routing_failure_reason || "",
  };
}

/** The legacy event-set view of the decision. */
export function buildRoutingDecision(events = []) {
  const routingEvents = (Array.isArray(events) ? events : []).filter((event) => event.type?.startsWith("routing."));
  if (!routingEvents.length) {
    return { events: [], candidates: [], stickyBreaks: [] };
  }
  const classified = routingEvents.find((event) => event.type === "routing.classified")?.attributes || {};
  const candidatesEvent = routingEvents.find((event) => event.type === "routing.candidates")?.attributes || {};
  const selected = routingEvents.find((event) => event.type === "routing.selected")?.attributes || {};
  const filtered = routingEvents.find((event) => event.type === "routing.filtered")?.attributes || {};
  const outcome = [...routingEvents].reverse().find((event) => event.type === "routing.outcome") || null;
  const stickyBreaks = routingEvents
    .filter((event) => event.type === "routing.sticky.break")
    .map((event) => normalizeStickyBreak(event.attributes || {}));
  const selectedRouteTargetID =
    selected.route_target_id || outcome?.attributes?.route_target_id || selected.upstream_id || outcome?.attributes?.upstream_id || "";
  const selectedChannelID =
    selected.channel_id || outcome?.attributes?.channel_id || selected.upstream_id || outcome?.attributes?.upstream_id || "";
  const selectedCredentialID = selected.credential_id || outcome?.attributes?.credential_id || "";
  const selectedCredentialHint = selected.credential_hint || outcome?.attributes?.credential_hint || "";
  return {
    events: routingEvents,
    model: classified.model || outcome?.attributes?.model || "",
    endpoint: classified.endpoint || "",
    policy: classified.routing_policy || "",
    selectedID: selected.upstream_id || outcome?.attributes?.upstream_id || "",
    selectedRouteTargetID,
    selectedChannelID,
    selectedCredentialID,
    selectedCredentialHint,
    failureReason: filtered.routing_failure_reason || "",
    availableCount: Number(candidatesEvent.available_count || 0),
    candidates: Array.isArray(candidatesEvent.candidates) ? candidatesEvent.candidates : [],
    stickyBreaks,
    outcome,
  };
}

/** The router's own summary of the decision, when the exchange recorded one. */
export function buildRoutePlan(events = []) {
  const routePlanEvent = [...(Array.isArray(events) ? events : [])].reverse().find((event) => event.type === "routing.route_plan");
  const attrs = routePlanEvent?.attributes || null;
  if (!attrs) {
    return null;
  }
  return {
    event: routePlanEvent,
    clientEntrypoint: attrs.client_entrypoint || attrs.entrypoint || "",
    executionMode: attrs.execution_mode || "",
    strategy: attrs.strategy || attrs.routing_policy || "",
    requestedModel: attrs.requested_model || "",
    upstreamModel: attrs.upstream_model || "",
    selectedRouteTargetID: attrs.selected_route_target_id || attrs.route_target_id || "",
    selectedChannelID: attrs.selected_channel_id || attrs.channel_id || "",
    selectedUpstreamID: attrs.selected_upstream_id || attrs.upstream_id || "",
    upstreamEndpoint: attrs.upstream_endpoint || attrs.endpoint || "",
    failureReason: attrs.failure_reason || attrs.routing_failure_reason || "",
    reason: attrs.reason || "",
    retryCount: Number(attrs.retry_count || 0),
    sticky: attrs.sticky || "",
    candidateSummary: Array.isArray(attrs.candidate_summary) ? attrs.candidate_summary : [],
  };
}

/** A snake_case enum value as the words the page shows. */
export function formatRoutePlanValue(value = "") {
  const text = String(value || "").trim();
  if (!text) {
    return "-";
  }
  return text.replaceAll("_", " ");
}

/** The first Responses audit identifier the trace recorded, for the audit link. */
export function firstAuditIdentifier(trace, key) {
  if (!trace) {
    return "";
  }
  const sources = [
    trace,
    trace.header?.meta,
    trace.request_audit,
    trace.responses_audit,
    trace.audit,
    ...(Array.isArray(trace.upstream_exchanges) ? trace.upstream_exchanges : []),
    ...(Array.isArray(trace.events) ? trace.events : []),
  ];
  for (const source of sources) {
    const value = typeof source?.[key] === "string" ? source[key].trim() : "";
    if (value) {
      return value;
    }
  }
  return "";
}

/** The `/audit` link for a trace that took part in a Responses exchange. */
export function buildResponsesAuditLink(trace) {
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

/** The exchange role as a word, for the related-calls list. */
export function exchangeLabel(value = "", t) {
  switch (String(value || "").trim()) {
    case "primary_model_call":
      return t("traceDetail.exchangeModel");
    case "client_request":
      return t("traceDetail.exchangeRequest");
    case "upstream_model_call":
    case "model_call":
    case "model":
      return t("traceDetail.exchangeModel");
    case "entry":
      return t("traceDetail.exchangeRequest");
    default:
      return value || t("traceDetail.exchangeModel");
  }
}

/** A sequence number as the `#n` the ledger and related-calls list show. */
export function formatSequence(value) {
  if (value === null || value === undefined || value === "") {
    return "-";
  }
  return `#${value}`;
}
