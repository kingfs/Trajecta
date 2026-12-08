/*
 * The channel pages' pure projections.
 *
 * /channels is a card grid and /channels/:id is the same object opened up, so
 * both read the same two payloads: the channel list (`GET /api/channels`:
 * configuration, models and the window's usage summary) and the live route
 * targets (`GET /api/upstreams`: the router's published health, error rate and
 * inflight). A route target is keyed `<channelID>:<credentialID>`, which is how
 * a channel is matched to its live state.
 *
 * None of this can live in the page components: `node --test` cannot import a
 * `.jsx` module, and the funnel's ordering rules are exactly the part that must
 * not regress silently. Keeping the projections here also stops the list and the
 * detail page from deriving "health" or "latency source" two different ways.
 */
import { computeTTFTRatio, resolveThresholdState } from "./monitor.js";

/** How many model chips a card shows before collapsing into `+n`. */
export const CARD_MODEL_LIMIT = 3;

/*
 * The router's total retry window (`internal/proxy/upstreamRetryBudget`). The
 * inspect payload does not carry it, so it is stated once here rather than
 * repeated in the component; the funnel says it is the proxy's window, not a
 * per-request option, and that the dry run itself never retried anything.
 */
export const RETRY_BUDGET_SECONDS = 30;

const HEALTH_SEVERITY = {
  healthy: 0,
  degraded: 1,
  probation: 2,
  open: 3,
};

const HEALTH_LABEL_KEYS = {
  healthy: "channels.health.healthy",
  degraded: "channels.health.degraded",
  probation: "channels.health.probation",
  open: "channels.health.open",
};

const HEALTH_BADGE_TONES = {
  healthy: "success",
  degraded: "warning",
  probation: "warning",
  open: "danger",
};

const CHANNEL_INTERFACE_LABEL_KEYS = {
  chat_completions: "providers.interfaceChat",
  native_responses: "channels.interfaceNativeResponses",
  responses_via_chat: "channels.interfaceResponsesLocal",
  messages: "channels.interfaceMessages",
  generate_content: "channels.interfaceGenerate",
};

const FILTER_REASON_KEYS = {
  unsupported_path: "channels.funnel.filter.unsupportedPath",
  unsupported_model: "channels.funnel.filter.unsupportedModel",
  unsupported_tools: "channels.funnel.filter.unsupportedTools",
  native_responses_required: "channels.funnel.filter.nativeResponsesRequired",
  target_open: "channels.funnel.filter.targetOpen",
  model_open: "channels.funnel.filter.modelOpen",
  target_probation_full: "channels.funnel.filter.targetProbationFull",
  model_probation_full: "channels.funnel.filter.modelProbationFull",
  excluded: "channels.funnel.filter.excluded",
};

const PLAN_REASON_KEYS = {
  selected: "channels.funnel.reason.selected",
  model_not_matched: "channels.funnel.reason.modelNotMatched",
  model_not_enabled: "channels.funnel.reason.modelNotEnabled",
  requires_chat_completions: "channels.funnel.reason.requiresChat",
  requires_responses: "channels.funnel.reason.requiresResponses",
  requires_anthropic_messages: "channels.funnel.reason.requiresMessages",
  requires_tool_calling: "channels.funnel.reason.requiresTools",
  no_route_candidate: "channels.funnel.reason.noCandidate",
  target_unhealthy: "channels.funnel.reason.targetUnhealthy",
  target_circuit_open: "channels.funnel.reason.targetCircuitOpen",
  model_circuit_open: "channels.funnel.reason.modelCircuitOpen",
  all_targets_open: "channels.funnel.reason.allTargetsOpen",
  excluded: "channels.funnel.filter.excluded",
};

const EXECUTION_MODE_KEYS = {
  proxy_pass: "channels.funnel.mode.proxyPass",
  responses_server: "channels.funnel.mode.responsesServer",
};

const UPSTREAM_ENDPOINT_KEYS = {
  chat_completions: "providers.interfaceChat",
  responses: "providers.interfaceResponses",
  anthropic_messages: "providers.interfaceMessages",
  generate_content: "providers.interfaceGemini",
};

/** The i18n key for a router health state, or `null` for an unknown value. */
export function healthLabelKey(state) {
  return HEALTH_LABEL_KEYS[String(state || "").toLowerCase()] || null;
}

/** The kit `Badge` tone (never a status colour for a non-status datum). */
export function healthBadgeTone(state) {
  return HEALTH_BADGE_TONES[String(state || "").toLowerCase()] || "default";
}

/** Whether an `/api/upstreams` row is one of this channel's route targets. */
export function isChannelTarget(targetID, channelID) {
  if (!targetID || !channelID) {
    return false;
  }
  return targetID === `${channelID}:default` || targetID.startsWith(`${channelID}:`);
}

/** The live route targets that belong to a channel (one per credential). */
export function liveTargetsForChannel(targets, channelID) {
  return (Array.isArray(targets) ? targets : []).filter((target) => isChannelTarget(target?.id, channelID));
}

/** The most severe state in a set; an empty set is "unknown". */
export function worstHealthState(states) {
  let worst = "";
  let severity = -1;
  for (const raw of states || []) {
    const state = String(raw || "").toLowerCase();
    const rank = HEALTH_SEVERITY[state];
    if (rank === undefined || rank <= severity) {
      continue;
    }
    worst = state;
    severity = rank;
  }
  return worst;
}

/*
 * A card states health once: the left edge is the tone, the badge is the words.
 * Live router state wins because it is what routing actually consults; when the
 * inspector has no snapshot (a channel that has not been reloaded into the
 * router, or a probe-only deployment) the last probe is the only recorded fact -
 * so it is labelled as the probe verdict, not as live health.
 */
export function channelCardHealth(channel, liveTargets = []) {
  if (!channel?.enabled) {
    return { state: "disabled", labelKey: "channels.health.disabled", tone: "default", live: false };
  }
  const liveState = worstHealthState(liveTargets.map((target) => target?.health_state));
  if (liveState) {
    return { state: liveState, labelKey: healthLabelKey(liveState), tone: healthBadgeTone(liveState), live: true };
  }
  if (channel.last_probe_status === "success") {
    return { state: "probe_ok", labelKey: "channels.health.probeOk", tone: "success", live: false };
  }
  if (channel.last_probe_status) {
    return { state: "probe_failed", labelKey: "channels.health.probeFailed", tone: "warning", live: false };
  }
  return { state: "unprobed", labelKey: "channels.health.unprobed", tone: "default", live: false };
}

/** The protocol surfaces a channel's enabled models serve, as badge entries. */
export function channelProtocols(channel) {
  const surfaces = Array.isArray(channel?.interfaces) ? channel.interfaces : [];
  return surfaces
    .filter((surface) => CHANNEL_INTERFACE_LABEL_KEYS[surface])
    .map((surface) => ({ id: surface, labelKey: CHANNEL_INTERFACE_LABEL_KEYS[surface] }));
}

/** Enabled models, busiest first, which is the order a reader scans for. */
export function enabledChannelModels(channel) {
  return (Array.isArray(channel?.models_usage) ? channel.models_usage : [])
    .filter((model) => model?.enabled === true)
    .slice()
    .sort((left, right) => {
      const leftRequests = Number(left?.summary?.request_count || 0);
      const rightRequests = Number(right?.summary?.request_count || 0);
      if (leftRequests !== rightRequests) {
        return rightRequests - leftRequests;
      }
      return String(left?.model || "").localeCompare(String(right?.model || ""));
    });
}

/**
 * The card's model chips: the first `limit` enabled models plus the names that
 * did not fit, so the tooltip can list them instead of the card growing.
 */
export function channelModelChips(channel, limit = CARD_MODEL_LIMIT) {
  const models = enabledChannelModels(channel);
  const name = (model) => model?.display_name || model?.model || "";
  return {
    chips: models.slice(0, limit).map((model) => ({ id: model.model, name: name(model) })),
    extra: models.slice(limit).map((model) => name(model)),
    total: models.length,
  };
}

/**
 * Latency and error rate, each with the source it came from.
 *
 * The channel list has no per-channel latency series, so no card may draw a
 * trend line. The window summary's average duration and the live target's
 * rolling error rate are different measurements and are labelled as such; a
 * missing live target is not an error, it just moves the source to the window.
 */
export function channelCardMetrics(channel, liveTargets = []) {
  const summary = channel?.summary || {};
  const live = liveTargets[0] || null;
  const liveLatency = live && Number(live.latency_fast_ms) > 0 ? Number(live.latency_fast_ms) : null;
  const windowLatency = Number(summary.avg_duration_ms || 0) > 0 ? Number(summary.avg_duration_ms) : null;
  const liveErrorRaw = live?.error_rate;
  const liveError = liveErrorRaw === null || liveErrorRaw === undefined ? null : Number(liveErrorRaw);
  const requests = Number(summary.request_count || 0);
  const failed = Number(summary.failed_request || 0);
  const windowError = requests > 0 ? failed / requests : null;
  return {
    latency: liveLatency !== null
      ? { value: liveLatency, sourceKey: "channels.metricSourceLive" }
      : windowLatency !== null
        ? { value: windowLatency, sourceKey: "channels.metricSourceWindow" }
        : { value: null, sourceKey: "" },
    errorRate: liveError !== null
      ? { value: liveError, sourceKey: "channels.metricSourceLive" }
      : windowError !== null
        ? { value: windowError, sourceKey: "channels.metricSourceWindow" }
        : { value: null, sourceKey: "" },
    inflight: live ? Number(live.inflight || 0) : null,
    priority: Number(channel?.priority || 0),
    requests,
    failed,
  };
}

/*
 * The detail page's live bullets: a measured value against the threshold the
 * router actually compares it with. The thresholds come from
 * `GET /api/upstreams/{id}`, which reads the running router - so the bullet is
 * not a hard-coded guess about what "degraded" means.
 */
export function thresholdSignals(liveDetail) {
  const target = liveDetail?.target || {};
  const thresholds = liveDetail?.health_thresholds || {};
  const errorRate = Number(target?.error_rate || 0);
  const timeoutRate = Number(target?.timeout_rate || 0);
  const ttftRatio = computeTTFTRatio(target);
  return [
    {
      id: "errorRate",
      value: errorRate,
      degraded: Number(thresholds.error_rate_degraded || 0),
      open: Number(thresholds.error_rate_open || 0),
      state: resolveThresholdState(errorRate, thresholds.error_rate_degraded, thresholds.error_rate_open),
    },
    {
      id: "timeoutRate",
      value: timeoutRate,
      degraded: Number(thresholds.timeout_rate_degraded || 0),
      open: Number(thresholds.timeout_rate_open || 0),
      state: resolveThresholdState(timeoutRate, thresholds.timeout_rate_degraded, thresholds.timeout_rate_open),
    },
    {
      id: "ttftRatio",
      value: ttftRatio,
      degraded: Number(thresholds.ttft_degraded_ratio || 0),
      open: 0,
      state: resolveThresholdState(ttftRatio, thresholds.ttft_degraded_ratio, null),
    },
  ];
}

// ---------------------------------------------------------------------------
// Dry-run Explain
// ---------------------------------------------------------------------------

function asNumber(value) {
  const number = Number(value);
  return Number.isFinite(number) ? number : 0;
}

function secondsUntil(availableAt, now) {
  if (!availableAt) {
    return null;
  }
  const at = new Date(availableAt).getTime();
  if (!Number.isFinite(at)) {
    return null;
  }
  return Math.max(0, Math.round((at - now) / 1000));
}

/** One candidate reduced to what the funnel renders. */
export function funnelCandidate(candidate, index = 0, now = Date.now()) {
  const selectable = candidate?.selectable === true;
  const selected = candidate?.selected === true;
  const filterReason = String(candidate?.filter_reason || "");
  return {
    id: String(candidate?.candidate_id || candidate?.route_target_id || candidate?.channel_id || `candidate-${index}`),
    target: String(candidate?.route_target_id || candidate?.candidate_id || candidate?.channel_id || ""),
    channelID: String(candidate?.channel_id || ""),
    model: String(candidate?.upstream_model || ""),
    executionMode: String(candidate?.execution_mode || ""),
    executionModeKey: EXECUTION_MODE_KEYS[candidate?.execution_mode] || null,
    upstreamEndpoint: String(candidate?.upstream_endpoint || ""),
    upstreamEndpointKey: UPSTREAM_ENDPOINT_KEYS[candidate?.upstream_endpoint] || null,
    selectable,
    selected,
    reason: String(candidate?.reason || ""),
    reasonKey: PLAN_REASON_KEYS[candidate?.reason] || null,
    filterReason,
    filterReasonKey: FILTER_REASON_KEYS[filterReason] || null,
    healthState: String(candidate?.health_state || ""),
    healthLabelKey: healthLabelKey(candidate?.health_state),
    modelHealthState: String(candidate?.model_health_state || ""),
    modelHealthLabelKey: healthLabelKey(candidate?.model_health_state),
    circuitOpen: candidate?.circuit_open === true,
    availableAt: candidate?.available_at || null,
    availableInSeconds: secondsUntil(candidate?.available_at, now),
    score: asNumber(candidate?.routing_score),
    rank: asNumber(candidate?.rank),
  };
}

/*
 * Excluded candidates come first, then the selectable ones best-score-first:
 * the reader's question is "why not this one", so the ruled-out rows are the
 * ones that must be visible rather than the ones the router already chose.
 */
export function orderFunnelCandidates(candidates) {
  return candidates.slice().sort((left, right) => {
    if (left.selectable !== right.selectable) {
      return left.selectable ? 1 : -1;
    }
    if (left.selectable) {
      if (left.score !== right.score) {
        return left.score - right.score;
      }
      return left.rank - right.rank;
    }
    if (left.rank !== right.rank) {
      return left.rank - right.rank;
    }
    return left.target.localeCompare(right.target);
  });
}

/**
 * The whole dry run reduced to one render model. `payload` is the
 * `POST /api/routing/inspect` response; every field degrades to an empty value
 * rather than throwing, because the inspector also answers a documented
 * rejection (`{error}` with no plan) and must keep rendering that.
 */
export function deriveFunnel(payload, now = Date.now()) {
  const request = payload?.request || {};
  const plan = payload?.result?.plan || {};
  const rawCandidates = Array.isArray(payload?.result?.candidates) ? payload.result.candidates : [];
  const candidates = orderFunnelCandidates(rawCandidates.map((candidate, index) => funnelCandidate(candidate, index, now)));
  const selectedCandidate = candidates.find((candidate) => candidate.selected) || null;
  return {
    request: {
      endpoint: String(request.endpoint || ""),
      model: String(request.model || ""),
      stream: request.stream === true,
      tools: request.tools === true,
    },
    plan: {
      executionMode: String(plan.execution_mode || ""),
      executionModeKey: EXECUTION_MODE_KEYS[plan.execution_mode] || null,
      upstreamEndpoint: String(plan.upstream_endpoint || ""),
      upstreamEndpointKey: UPSTREAM_ENDPOINT_KEYS[plan.upstream_endpoint] || null,
      upstreamModel: String(plan.upstream_model || ""),
      selectedTarget: String(plan.selected_route_target_id || plan.selected_candidate_id || ""),
      selectedChannelID: String(plan.selected_channel_id || ""),
      strategy: String(plan.strategy || ""),
      reason: String(plan.reason || ""),
      reasonKey: PLAN_REASON_KEYS[plan.reason] || null,
      priorityMode: String(plan.priority_mode || ""),
      protocolConversion: plan.protocol_conversion || null,
    },
    candidates,
    selectedCandidate,
    counts: {
      total: candidates.length,
      selectable: candidates.filter((candidate) => candidate.selectable).length,
      excluded: candidates.filter((candidate) => !candidate.selectable).length,
    },
    // Only an explicit `true` is a claim: a payload from an older backend that
    // does not state it must not be reported as a dry run note it never sent.
    stickyDryRun: payload?.sticky_dry_run === true,
    // A dry run reads no binding; it also never retried, so the plan's silence
    // about retries is a fact (0), not missing data.
    retryBudgetSeconds: RETRY_BUDGET_SECONDS,
    error: String(payload?.error || ""),
  };
}
