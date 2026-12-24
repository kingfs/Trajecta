import i18next from "i18next";
import type { JSONPayload } from "./api";
import { currentLanguage } from "./i18nOptions.ts";

/*
 * Dates and raw numbers print in the language the reader picked, not in a
 * hardcoded one. They used to pass "zh-CN" and the browser default, so the
 * English console printed Chinese-ordered dates (`2026/10/09 12:05:17` instead
 * of `10/09/2026, 12:05:17 PM`) while every label around it was English.
 *
 * `Intl.DateTimeFormat` instances are expensive to construct and a trace table
 * asks for one per cell, so they are cached by locale and option set. The locale
 * is resolved at format time rather than captured: a component that re-renders
 * on a language change must not keep printing the previous language.
 */
const dateTimeFormats = new Map<JSONPayload, JSONPayload>();

function dateTimeFormat(locale: JSONPayload, options: JSONPayload) {
  const key = `${locale}|${options.year || ""}${options.month || ""}${options.day || ""}${options.hour || ""}${options.minute || ""}${options.second || ""}`;
  let format = dateTimeFormats.get(key);
  if (!format) {
    format = new Intl.DateTimeFormat(locale, options);
    dateTimeFormats.set(key, format);
  }
  return format;
}

// The same idea for the numbers inside tooltips, which are asserted verbatim.
function groupDigits(value: JSONPayload, locale = currentLanguage()) {
  return new Intl.NumberFormat(locale).format(Math.round(value));
}

export function formatEndpointTag(value = "") {
  const endpoint = String(value || "").toLowerCase();
  if (endpoint.includes("/v1/chat/completions")) {
    return "chat";
  }
  if (endpoint.includes("/v1/responses")) {
    return "resp";
  }
  if (endpoint.includes("/v1/messages")) {
    return "msg";
  }
  if (endpoint.includes("/v1/models")) {
    return "models";
  }
  return value || "api";
}

export function formatProviderTag(value = "") {
  if (!value) {
    return "unknown";
  }
  if (value === "openai_compatible") {
    return "openai";
  }
  return String(value).replaceAll("_", " ");
}

export function formatHealthLabel(value = "") {
  if (!value) {
    return "unknown";
  }
  return String(value).replaceAll("_", " ");
}

const HEALTH_LABEL_KEYS: Record<string, string> = {
  healthy: "channels.health.healthy",
  degraded: "channels.health.degraded",
  probation: "channels.health.probation",
  open: "channels.health.open",
  disabled: "channels.health.disabled",
};

/**
 * The locale key for a routing health state, or "" when the state has no
 * translated label. Callers fall back to `formatHealthLabel` for unknown
 * states, so a new backend enum still renders something readable.
 */
export function healthLabelKey(value = ""): string {
  return HEALTH_LABEL_KEYS[String(value || "").toLowerCase()] ?? "";
}

const PROBE_STATUS_LABEL_KEYS: Record<string, string> = {
  success: "channels.health.probeOk",
  failed: "channels.health.probeFailed",
};

/** The locale key for a channel probe status; "" leaves other statuses raw. */
export function probeStatusLabelKey(value = ""): string {
  return PROBE_STATUS_LABEL_KEYS[String(value || "").toLowerCase()] ?? "";
}

export function healthTone(value = "") {
  switch (value) {
    case "healthy":
      return "green";
    case "degraded":
    case "probation":
      return "gold";
    case "open":
      return "danger";
    default:
      return "default";
  }
}

export function formatRatio(value: JSONPayload) {
  const number = Number(value || 0);
  return `${(number * 100).toFixed(1)}%`;
}

export function formatCapacity(weight: JSONPayload, capacityHint: JSONPayload) {
  return `${Number(weight || 0).toFixed(1)} x ${Number(capacityHint || 0).toFixed(1)}`;
}

export function formatRoutingScore(value = 0) {
  return Number(value || 0).toFixed(2);
}

export function formatMultiplier(value = 0) {
  const number = Number(value || 0);
  if (number <= 0) {
    return "-";
  }
  return `${number.toFixed(2)}x`;
}

export function formatFailureReason(value = "") {
  if (!value) {
    return "-";
  }
  return String(value).replaceAll("_", " ");
}

export function buildRoutingDecisionSummary({ upstreamID = "", policy = "", score = 0, candidateCount = 0, failureReason = "" }) {
  const target = upstreamID || "unknown upstream";
  const policyLabel = policy || "selected";
  if (!upstreamID && failureReason) {
    return `The router did not pick an upstream because it failed with ${formatFailureReason(failureReason)}.`;
  }
  if (candidateCount > 0) {
    return `${target} was chosen by ${policyLabel} from ${candidateCount} candidate${candidateCount > 1 ? "s" : ""} with score ${formatRoutingScore(score)}.`;
  }
  return `${target} was chosen by ${policyLabel} with score ${formatRoutingScore(score)}.`;
}

export function summarizeTraceFailure(detail: JSONPayload) {
  if (!detail?.header?.meta) {
    return null;
  }
  const header = detail.header.meta;
  const statusCode = Number(header.status_code || 0);
  const blocks = detail.ai_blocks || [];
  const providerError = blocks.find((block: JSONPayload) => block.title === "Provider Error");
  if (providerError) {
    return {
      title: i18next.t("traceDetail.failureProviderErrorTitle"),
      summary: i18next.t("traceDetail.failureProviderErrorSummary"),
      detail: providerError.text || providerError.meta || "",
    };
  }
  const refusal = blocks.find((block: JSONPayload) => block.title === "Refusal");
  if (refusal) {
    return {
      title: i18next.t("traceDetail.failureRefusalTitle"),
      summary: i18next.t("traceDetail.failureRefusalSummary"),
      detail: refusal.text || refusal.meta || "",
    };
  }
  if (header.error) {
    return {
      title: i18next.t("traceDetail.failureTraceErrorTitle"),
      summary: i18next.t("traceDetail.failureTraceErrorSummary"),
      detail: header.error,
    };
  }
  if (statusCode >= 400) {
    return {
      title: i18next.t("traceDetail.failureHttpTitle"),
      summary: i18next.t("traceDetail.failureHttpSummary", { status: statusCode }),
      detail: "",
    };
  }
  return null;
}

export function summarizeSessionItems(items: readonly JSONPayload[] = []) {
  const summary = items.reduce(
    (state, item) => {
      state.totalSessions += 1;
      state.totalRequests += Number(item.request_count || 0);
      state.totalTokens += Number(item.total_tokens || 0);
      state.successRateSum += Number(item.success_rate || 0);
      return state;
    },
    { totalSessions: 0, totalRequests: 0, totalTokens: 0, successRateSum: 0 },
  );
  return {
    totalSessions: summary.totalSessions,
    totalRequests: summary.totalRequests,
    totalTokens: summary.totalTokens,
    avgSuccessRate: summary.totalSessions ? summary.successRateSum / summary.totalSessions : 0,
  };
}

/** The last path segment of a project root, for a tag that stays narrow. */
export function projectName(root: JSONPayload) {
  const trimmed = String(root || "").replace(/[\\/]+$/, "");
  if (!trimmed) return "";
  const parts = trimmed.split(/[\\/]/);
  return parts[parts.length - 1] || trimmed;
}

export function buildTraceLink(traceID: JSONPayload, fromView = "", fromSessionID = "", tab = "", focus = "", anchor = "") {
  const params = new URLSearchParams();
  const normalizedTab = normalizeTraceTab(tab);
  if (fromView) {
    params.set("view", fromView);
  }
  if (fromSessionID) {
    params.set("from_session", fromSessionID);
  }
  if (tab && normalizedTab !== "conversation") {
    params.set("tab", normalizedTab);
  }
  if (focus) {
    params.set("focus", focus);
  }
  // `anchor` is a node id, a JSON path such as `$.input[159]`, or the composed
  // evidence path a finding stores. It travels in its own parameter because
  // `focus` is a pane sentinel (`failure`, `timeline_error`) and mixing the two
  // would make both undecidable.
  if (anchor) {
    params.set("node", anchor);
  }
  const query = params.toString();
  return query ? `/traces/${traceID}?${query}` : `/traces/${traceID}`;
}

export const MONITOR_WINDOW_OPTIONS = ["today", "7d", "30d", "all"];

// What a page shows when it is handed no window at all. Every windowed page in
// the console starts on 今天, including the traffic list, and 全部 is a choice a
// reader makes rather than the state they land in.
export const DEFAULT_WINDOW = "today";

export function buildUpstreamLink(upstreamID: JSONPayload, windowValue = "today", modelValue = "") {
  const params = new URLSearchParams();
  if (windowValue && windowValue !== "today") {
    params.set("window", windowValue);
  }
  if (modelValue) {
    params.set("model", modelValue);
  }
  const query = params.toString();
  return query ? `/upstreams/${encodeURIComponent(upstreamID)}?${query}` : `/upstreams/${encodeURIComponent(upstreamID)}`;
}

export function buildModelLink(model: JSONPayload, windowValue = "today", tab = "") {
  const params = new URLSearchParams();
  if (windowValue && windowValue !== "today") {
    params.set("window", windowValue);
  }
  if (tab) {
    params.set("tab", tab);
  }
  const query = params.toString();
  return query ? `/models/${encodeURIComponent(model)}?${query}` : `/models/${encodeURIComponent(model)}`;
}

export function buildProviderLink(providerID: JSONPayload, windowValue = "today") {
  const params = new URLSearchParams();
  if (windowValue && windowValue !== "today") {
    params.set("window", windowValue);
  }
  const query = params.toString();
  // Channels are the canonical surface now: the console calls a provider a
  // channel, and `/channels` is the route that survives (the old `/providers`
  // URL only redirects here).
  return query ? `/channels/${encodeURIComponent(providerID)}?${query}` : `/channels/${encodeURIComponent(providerID)}`;
}

export function buildRoutingLink(upstreamWindow = "today", upstreamModel = "") {
  // Route diagnostics live on the traffic page; the routing strategy, limits
  // and inspector are on their own /routing page. Keep this helper pointing at
  // the observed traffic for the same window/model.
  const params = new URLSearchParams();
  if (upstreamWindow && upstreamWindow !== "today") {
    params.set("window", upstreamWindow);
  }
  if (upstreamModel) {
    params.set("model", upstreamModel);
  }
  const query = params.toString();
  return query ? `/traces?${query}` : "/traces";
}

// The traffic list takes the same window as every other page, with the same
// default: the console always sends the parameter explicitly, so 今天 is what a
// reader sees even though the API itself treats a missing `window` as 全部 for
// the callers that predate the range control.
export function normalizeListWindow(value = "") {
  return normalizeAnalyticsWindow(value);
}

export function normalizeAnalyticsWindow(value = "") {
  switch (value) {
    case "today":
    case "7d":
    case "30d":
    case "all":
      return value;
    default:
      return DEFAULT_WINDOW;
  }
}

export function normalizeTraceTab(value = "") {
  switch (value) {
    case "conversation":
    case "protocol":
    case "trajectory":
    case "stats":
    case "tools":
    case "audit":
    case "resources":
    case "request":
    case "raw":
    case "timeline":
    case "usage":
      return value;
    // `performance` is what the request-info tab was called when it held
    // nothing but timings; the four-tab page reads those facts on Usage. The
    // legacy token stays in shared links, `timeline` is now a primary tab.
    case "performance":
      return "usage";
    default:
      return "conversation";
  }
}

export function setOrDeleteParam(params: JSONPayload, key: JSONPayload, value: JSONPayload) {
  if (value && String(value).trim()) {
    params.set(key, String(value).trim());
    return;
  }
  params.delete(key);
}

export function normalizeUpstreamWindow(value = "") {
  switch (value) {
    case "today":
    case "7d":
    case "30d":
    case "all":
      return value;
    default:
      return "today";
  }
}

export function buildFailureContexts(timeline: readonly JSONPayload[] = []) {
  const failures: JSONPayload[] = [];
  for (let index = 0; index < timeline.length; index += 1) {
    const current = timeline[index];
    if (!current) {
      continue;
    }
    if (current.status_code >= 200 && current.status_code < 300) {
      continue;
    }
    failures.push({
      previous: index > 0 ? timeline[index - 1] : null,
      current,
      next: index < timeline.length - 1 ? timeline[index + 1] : null,
    });
  }
  return failures;
}

// Durations scale up on their own so a slow trace stays readable in a narrow
// metric chip: 1200 ms -> "1.2s", 120000 ms -> "2m", 3725000 ms -> "1h 2m".
export function formatDuration(value: JSONPayload, { precise = false } = {}) {
  const ms = Number(value || 0);
  const safeMs = Number.isFinite(ms) ? Math.max(0, Math.round(ms)) : 0;
  const label = formatDurationShort(safeMs);
  if (precise && safeMs > 0) {
    return `${label} (${safeMs} ms)`;
  }
  return label;
}

function formatDurationShort(ms: JSONPayload) {
  if (ms < 60_000) {
    return `${formatSeconds(ms / 1000)}s`;
  }
  const totalSeconds = Math.floor(ms / 1000);
  const hours = Math.floor(totalSeconds / 3600);
  const minutes = Math.floor((totalSeconds % 3600) / 60);
  const seconds = totalSeconds % 60;
  if (hours > 0) {
    return minutes > 0 ? `${hours}h ${minutes}m` : `${hours}h`;
  }
  return seconds > 0 ? `${minutes}m ${seconds}s` : `${minutes}m`;
}

// The unshortened counterpart for tooltips, where the exact millisecond value is
// what the reader is hovering for.
export function formatRawDuration(value: JSONPayload) {
  const ms = Number(value || 0);
  if (!Number.isFinite(ms) || ms <= 0) {
    return "0 ms";
  }
  return `${groupDigits(ms)} ms`;
}

export function formatRawNumber(value = 0) {
  const number = Number(value || 0);
  if (!Number.isFinite(number)) {
    return "0";
  }
  return groupDigits(number);
}

export function totalTokensPerSecond(tokens = 0, durationMs = 0) {
  const tokenCount = Number(tokens || 0);
  const ms = Number(durationMs || 0);
  if (!Number.isFinite(tokenCount) || !Number.isFinite(ms) || tokenCount <= 0 || ms <= 0) {
    return 0;
  }
  return tokenCount / (ms / 1000);
}

export function prefillTokensPerSecond(promptTokens = 0, ttftMs = 0, durationMs = 0, isStream = false) {
  // stream: prefill ≈ ttft; non-stream: ttft == total, use total as denominator
  const ms = isStream ? Number(ttftMs || 0) : Number(durationMs || 0);
  const tokens = Number(promptTokens || 0);
  if (!Number.isFinite(tokens) || !Number.isFinite(ms) || tokens <= 0 || ms <= 0) {
    return 0;
  }
  return tokens / (ms / 1000);
}

export function generationTokensPerSecond(completionTokens = 0, durationMs = 0, ttftMs = 0, isStream = false) {
  const totalMs = Number(durationMs || 0);
  const tokens = Number(completionTokens || 0);
  // non-stream: all tokens arrive at once, denominator = total
  // stream: tokens generated after ttft, denominator = total - ttft
  const genMs = isStream ? totalMs - Number(ttftMs || 0) : totalMs;
  if (!Number.isFinite(tokens) || !Number.isFinite(genMs) || tokens <= 0 || genMs < 10) {
    return 0;
  }
  return tokens / (genMs / 1000);
}

// Rates compact harder than counts do: a decimal on a four-digit magnitude keeps
// the chip as wide as the raw number, so anything past 100 whole units is rounded.
function formatRateMagnitude(value: JSONPayload) {
  const number = Number(value || 0);
  if (!Number.isFinite(number)) {
    return "0";
  }
  const abs = Math.abs(number);
  if (abs >= 1_000_000_000) {
    return `${trimRateMagnitude(number / 1_000_000_000)}B`;
  }
  if (abs >= 1_000_000) {
    return `${trimRateMagnitude(number / 1_000_000)}M`;
  }
  if (abs >= 1_000) {
    return `${trimRateMagnitude(number / 1_000)}k`;
  }
  if (abs >= 100) {
    return String(Math.round(number));
  }
  if (abs >= 10) {
    return number.toFixed(1).replace(/\.0$/, "");
  }
  return number.toFixed(2).replace(/0+$/, "").replace(/\.$/, "");
}

function trimRateMagnitude(scaled: JSONPayload) {
  if (Math.abs(scaled) >= 100) {
    return String(Math.round(scaled));
  }
  return scaled.toFixed(1).replace(/\.0$/, "");
}

export function formatRate(value: JSONPayload, unit = "tok/s") {
  const number = Number(value || 0);
  if (!Number.isFinite(number) || number <= 0) {
    return "-";
  }
  return `${formatRateMagnitude(number)} ${unit}`;
}

export function formatRawRate(value: JSONPayload, unit = "tok/s") {
  const number = Number(value || 0);
  if (!Number.isFinite(number) || number <= 0) {
    return `0 ${unit}`;
  }
  return `${groupDigits(number)} ${unit}`;
}

export function formatTokenRate(tokens = 0, durationMs = 0) {
  return formatRate(totalTokensPerSecond(tokens, durationMs));
}

export function formatCacheRate(cachedTokens = 0, totalTokens = 0) {
  const cached = Number(cachedTokens || 0);
  const total = Number(totalTokens || 0);
  if (!Number.isFinite(cached) || !Number.isFinite(total) || total <= 0) {
    return "-";
  }
  const rate = (cached / total) * 100;
  if (rate < 0.1 && cached > 0) {
    return "<0.1%";
  }
  return `${rate.toFixed(1)}%`;
}

// The tooltip form of the cache hit rate: two decimals plus the operand pair, so
// "45.2%" can be checked against the numbers it came from without a second look.
export function formatRawCacheRate(cachedTokens = 0, totalTokens = 0) {
  const cached = Number(cachedTokens || 0);
  const total = Number(totalTokens || 0);
  if (!Number.isFinite(cached) || !Number.isFinite(total) || total <= 0) {
    return "";
  }
  const rate = (cached / total) * 100;
  return `${rate.toFixed(2)}% (${groupDigits(cached)} / ${groupDigits(total)})`;
}

export function formatCount(value = 0) {
  const number = Number(value || 0);
  if (!Number.isFinite(number)) {
    return "0";
  }
  if (Math.abs(number) >= 1_000_000_000) {
    return `${(number / 1_000_000_000).toFixed(1).replace(/\.0$/, "")}B`;
  }
  if (Math.abs(number) >= 1_000_000) {
    return `${(number / 1_000_000).toFixed(1).replace(/\.0$/, "")}M`;
  }
  if (Math.abs(number) >= 1_000) {
    return `${(number / 1_000).toFixed(1).replace(/\.0$/, "")}K`;
  }
  return String(Math.round(number));
}

export function formatTokenCount(value = 0) {
  return formatCount(value);
}

// Averages (avg_rpm/avg_tpm) are fractional by construction: an integer count
// over a window that can exceed 3600 minutes yields values below 1, which
// formatCount would round to 0. Show up to two decimals for small rates while
// keeping formatCount compaction for larger ones.
export function formatRateAvg(value = 0) {
  const number = Number(value || 0);
  if (!Number.isFinite(number) || number < 0) {
    return "0";
  }
  if (number < 10) {
    return number
      .toFixed(2)
      .replace(/\.00$/, "")
      .replace(/(\.\d)0$/, "$1");
  }
  return formatCount(number);
}

function formatSeconds(value = 0) {
  const number = Number(value || 0);
  if (!Number.isFinite(number)) {
    return "0";
  }
  if (number >= 100 || Number.isInteger(number)) {
    return String(Math.round(number));
  }
  if (number >= 10) {
    return number.toFixed(1).replace(/\.0$/, "");
  }
  return number.toFixed(2).replace(/0+$/, "").replace(/\.$/, "");
}

export function buildFailureSummary(context: JSONPayload) {
  const endpoint = formatEndpointTag(context.current.endpoint);
  const provider = formatProviderTag(context.current.provider);
  const status = context.current.status_code || 0;
  if (context.previous) {
    const durationDelta = formatSignedMetric(context.current.duration_ms - context.previous.duration_ms);
    return `${provider} ${endpoint} failed with HTTP ${status}; duration ${durationDelta} ms vs previous request.`;
  }
  return `${provider} ${endpoint} failed with HTTP ${status}.`;
}

export function buildFailureDelta(previous: JSONPayload, current: JSONPayload) {
  if (!previous || !current) {
    return null;
  }
  return {
    duration_ms: current.duration_ms - previous.duration_ms,
    total_tokens: current.total_tokens - previous.total_tokens,
  };
}

export function buildFailureDetail(item: JSONPayload) {
  const parts: JSONPayload[] = [];
  if (item.endpoint) {
    parts.push(item.endpoint);
  }
  if (item.provider) {
    parts.push(formatProviderTag(item.provider));
  }
  if (item.ttft_ms) {
    parts.push(`ttft ${formatDuration(item.ttft_ms)}`);
  }
  return parts.join(" · ");
}

export function buildUpstreamHealthSummary(
  target: JSONPayload,
  failureReasons: readonly JSONPayload[] = [],
  thresholds: JSONPayload = null,
) {
  const health = formatHealthLabel(target?.health_state || "unknown");
  const errorRate = formatRatio(target?.error_rate);
  const timeoutRate = formatRatio(target?.timeout_rate);
  const topReason = failureReasons[0]?.label ? formatFailureReason(failureReasons[0].label) : "no dominant failure reason";
  const signals: JSONPayload[] = [];
  const errorState = resolveThresholdState(target?.error_rate, thresholds?.error_rate_degraded, thresholds?.error_rate_open);
  if (errorState !== "healthy" && errorState !== "unknown") {
    signals.push(`error ${errorState}`);
  }
  const timeoutState = resolveThresholdState(target?.timeout_rate, thresholds?.timeout_rate_degraded, thresholds?.timeout_rate_open);
  if (timeoutState !== "healthy" && timeoutState !== "unknown") {
    signals.push(`timeout ${timeoutState}`);
  }
  const ttftState = resolveThresholdState(computeTTFTRatio(target), thresholds?.ttft_degraded_ratio, null);
  if (ttftState !== "healthy" && ttftState !== "unknown") {
    signals.push(`ttft ${ttftState}`);
  }
  const signalText = signals.length ? ` Thresholds: ${signals.join(", ")}.` : "";
  return `${health} with error ${errorRate}, timeout ${timeoutRate}, dominant failure ${topReason}.${signalText}`;
}

export function buildTraceUpstreamHealthSummary(health: JSONPayload) {
  if (!health) {
    return "No upstream health context available.";
  }
  const thresholds = health.health_thresholds || {};
  const errorState = resolveThresholdState(health.error_rate, thresholds.error_rate_degraded, thresholds.error_rate_open);
  const timeoutState = resolveThresholdState(health.timeout_rate, thresholds.timeout_rate_degraded, thresholds.timeout_rate_open);
  const ttftState = resolveThresholdState(computeTTFTRatio(health), thresholds.ttft_degraded_ratio, null);
  return `${formatHealthLabel(health.health_state)} now; error ${formatRatio(health.error_rate)} (${errorState}), timeout ${formatRatio(health.timeout_rate)} (${timeoutState}), ttft ratio ${formatMultiplier(computeTTFTRatio(health))} (${ttftState}).`;
}

export function computeTTFTRatio(target: JSONPayload) {
  const fast = Number(target?.ttft_fast_ms || 0);
  const slow = Number(target?.ttft_slow_ms || 0);
  if (fast <= 0 || slow <= 0) {
    return 0;
  }
  return fast / slow;
}

export function resolveThresholdState(value: JSONPayload, degradedThreshold: JSONPayload, openThreshold: JSONPayload) {
  const current = Number(value || 0);
  const degraded = Number(degradedThreshold || 0);
  const open = openThreshold == null ? 0 : Number(openThreshold || 0);
  if (current <= 0 || degraded <= 0) {
    return "unknown";
  }
  if (open > 0 && current >= open) {
    return "open";
  }
  if (current >= degraded) {
    return "degraded";
  }
  return "healthy";
}

export function metricThresholdTone(value = "") {
  switch (value) {
    case "open":
      return "danger";
    case "degraded":
      return "gold";
    case "healthy":
      return "green";
    default:
      return "default";
  }
}

export function formatSignedMetric(value = 0) {
  const number = Number(value || 0);
  if (number > 0) {
    return `+${number}`;
  }
  return String(number);
}

export function formatDateTime(value: JSONPayload) {
  if (!value) {
    return "-";
  }
  return dateTimeFormat(currentLanguage(), {
    year: "numeric",
    month: "2-digit",
    day: "2-digit",
    hour: "2-digit",
    minute: "2-digit",
    second: "2-digit",
  }).format(new Date(value));
}

export function formatTime(value: JSONPayload) {
  if (!value) {
    return "-";
  }
  return dateTimeFormat(currentLanguage(), {
    hour: "2-digit",
    minute: "2-digit",
    second: "2-digit",
  }).format(new Date(value));
}

export function formatTimelineBucketLabel(value: JSONPayload) {
  if (!value) {
    return "-";
  }
  // The bucket axis keeps the clock time only when the range stays inside one
  // day, which is what the month/day/hour/minute set already produced.
  return dateTimeFormat(currentLanguage(), {
    month: "2-digit",
    day: "2-digit",
    hour: "2-digit",
    minute: "2-digit",
  }).format(new Date(value));
}
