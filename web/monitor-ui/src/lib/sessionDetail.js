/*
 * The pure derivations behind the session and upstream detail pages.
 *
 * Both pages are the same shape - a header, a request table with an inspector,
 * and a few distributions - and the arithmetic a reader would check by hand
 * lives here rather than in the `.jsx` files, because `node --test` can import a
 * module and cannot import a page. The two pages also share a request-row
 * vocabulary: a timeline row spells its trace id `trace_id`, a list row spells
 * it `id`, and every link on either page has to resolve both.
 */

import { computeTTFTRatio, resolveThresholdState } from "./monitor.js";

/** The request-table facets, in reading order. */
export const REQUEST_FILTER_ALL = "all";
export const REQUEST_FILTER_FAILED = "failed";
export const REQUEST_FILTERS = [REQUEST_FILTER_ALL, REQUEST_FILTER_FAILED];

/**
 * A request failed when the proxy recorded an error or the status is outside
 * 2xx. The recorded error is checked first because a stream can fail after a
 * 200 status line was already written, and that row still has to read as a
 * failure.
 */
export function isFailedRequest(item) {
  if (!item) {
    return false;
  }
  if (item.error) {
    return true;
  }
  const status = Number(item.status_code);
  return !Number.isFinite(status) || status < 200 || status >= 300;
}

/** The trace id a row addresses: the timeline spells it `trace_id`, the list `id`. */
export function requestTraceID(item) {
  return String(item?.id || item?.trace_id || "");
}

/** The rows the 仅失败 facet keeps. */
export function filterRequestRows(items = [], filter = REQUEST_FILTER_ALL) {
  if (filter !== REQUEST_FILTER_FAILED) {
    return items;
  }
  return items.filter(isFailedRequest);
}

/**
 * The header preview: the most recent request's opening message.
 *
 * Both detail reads return their traces newest first (`recorded_at DESC`), so
 * the first request that carries a preview is the latest one. A leading request
 * without a preview (a legacy cassette, a non-chat protocol) must not blank the
 * line, so the scan continues rather than stopping at the newest row.
 */
export function latestRequestPreview(items = []) {
  for (const item of items) {
    const preview = String(item?.request_preview || "").trim();
    if (preview) {
      return preview;
    }
  }
  return "";
}

/*
 * The session page's tabs and the URL vocabulary that names them.
 *
 * `timeline`, `traces` and `audit` were three tabs of the same list - the
 * session's requests - so a link written against the old page lands on 请求.
 * The mapping is one-way on purpose: a new link is always written with a new
 * name, and only a reader arriving from an old one is translated.
 */
const SESSION_TABS = ["trajectory", "stats", "requests", "performance", "analysis"];
const LEGACY_SESSION_TABS = { timeline: "requests", traces: "requests", audit: "requests" };
export const DEFAULT_SESSION_TAB = "trajectory";

export function normalizeSessionTab(value = "") {
  const raw = String(value || "").trim();
  if (!raw) {
    return DEFAULT_SESSION_TAB;
  }
  const mapped = LEGACY_SESSION_TABS[raw] || raw;
  return SESSION_TABS.includes(mapped) ? mapped : DEFAULT_SESSION_TAB;
}

/** The tab a `?tab=` value names, with the default absent from the address. */
export function sessionTabParam(tab) {
  return tab === DEFAULT_SESSION_TAB ? "" : tab;
}

const UPSTREAM_TABS = ["overview", "requests", "failures"];
export const DEFAULT_UPSTREAM_TAB = "overview";

export function normalizeUpstreamTab(value = "") {
  const raw = String(value || "").trim();
  return UPSTREAM_TABS.includes(raw) ? raw : DEFAULT_UPSTREAM_TAB;
}

export function upstreamTabParam(tab) {
  return tab === DEFAULT_UPSTREAM_TAB ? "" : tab;
}

/** The 全部/仅失败 facet a `?status=` value names. */
export function requestFilterFromParam(value = "") {
  return String(value || "").trim() === REQUEST_FILTER_FAILED ? REQUEST_FILTER_FAILED : REQUEST_FILTER_ALL;
}

/** The `?status=` value for a facet; the default is absent from the address. */
export function requestFilterParam(filter) {
  return filter === REQUEST_FILTER_FAILED ? REQUEST_FILTER_FAILED : "";
}

/**
 * The threshold rows the upstream page renders.
 *
 * Each row is a measurement, the state it lands in, and the two thresholds it
 * is compared against. The TTFT ratio has no circuit breaker - only a degraded
 * line - so its `open` is `null` rather than a second number that would read as
 * a real gate.
 */
export function upstreamThresholdChecks(target, thresholds = null) {
  const limits = thresholds || {};
  const ttftRatio = computeTTFTRatio(target);
  return [
    {
      id: "error_rate",
      state: resolveThresholdState(target?.error_rate, limits.error_rate_degraded, limits.error_rate_open),
      value: Number(target?.error_rate || 0),
      degraded: Number(limits.error_rate_degraded || 0),
      open: Number(limits.error_rate_open || 0),
    },
    {
      id: "timeout_rate",
      state: resolveThresholdState(target?.timeout_rate, limits.timeout_rate_degraded, limits.timeout_rate_open),
      value: Number(target?.timeout_rate || 0),
      degraded: Number(limits.timeout_rate_degraded || 0),
      open: Number(limits.timeout_rate_open || 0),
    },
    {
      id: "ttft_ratio",
      state: resolveThresholdState(ttftRatio, limits.ttft_degraded_ratio, null),
      value: ttftRatio,
      degraded: Number(limits.ttft_degraded_ratio || 0),
      open: null,
    },
  ];
}

/**
 * The height of one failure-timeline bar, as a percentage of the tallest bucket.
 *
 * A bucket with a non-zero count keeps a floor so a single failure is still
 * visible beside a spike, and an empty bucket keeps a hairline so the axis
 * reads as a timeline rather than as a row of gaps.
 */
export function failureBarHeight(count, maxCount) {
  const value = Number(count) || 0;
  const max = Number(maxCount) || 0;
  if (max <= 0) {
    return 6;
  }
  return Math.max((value / max) * 100, value > 0 ? 16 : 6);
}

/** The tallest bucket in a failure timeline, for the bar denominator. */
export function failureTimelineMax(items = []) {
  return items.reduce((max, item) => Math.max(max, Number(item?.count || 0)), 0);
}

/**
 * The upstream page's model lists, filtered by the search box.
 *
 * The two lists are filtered independently: a model can be in the recently
 * routed list without being in the indexed catalogue, and a query that matches
 * one must not blank the other.
 */
export function filterModelNames(models = [], query = "") {
  const needle = String(query || "").trim().toLowerCase();
  if (!needle) {
    return models;
  }
  return models.filter((model) => String(model || "").toLowerCase().includes(needle));
}
