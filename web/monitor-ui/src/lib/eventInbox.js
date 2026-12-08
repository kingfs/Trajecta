/*
 * Pure projections for the events inbox.
 *
 * The page state is the URL, so these helpers turn a `URLSearchParams` into the
 * API query (and back) without touching React: that is what makes the inbox's
 * pagination and its "filters are shareable" promise testable, and it keeps the
 * one rule that is easy to break - a filter change resets the page - in one
 * place.
 *
 * The list endpoint already pages (`page` + `page_size`, capped at 50 by the
 * Monitor); the bug this fixes was the page never *asking* for more than the
 * first 50 rows. `EVENT_PAGE_SIZE` is deliberately the same 50 the API clamps
 * to, so the pager and the server agree on what page 3 means.
 */

export const EVENT_PAGE_SIZE = 50;

// The inbox opens on unread and on all time: "what has nobody looked at" is the
// question the page exists to answer, and a lifetime window is what makes the
// old failures reachable without guessing a date range.
export const DEFAULT_EVENT_WINDOW = "all";
export const DEFAULT_EVENT_STATUS = "unread";

export const EVENT_STATUS_OPTIONS = ["unread", "read", "resolved", "ignored", "all"];
export const EVENT_SEVERITY_OPTIONS = ["all", "critical", "error", "warning", "info"];
// Mirrors the emitters the backend has today; an unknown source from a newer
// build still filters correctly when typed into the URL, it just is not offered
// in the picker.
export const EVENT_SOURCE_OPTIONS = [
  "all",
  "parser",
  "analyzer",
  "router",
  "upstream",
  "proxy",
  "recorder",
  "monitor",
  "store",
  "auth",
  "mcp",
  "secretmask",
];

const PASS_THROUGH_KEYS = ["severity", "source", "category", "q"];

/** The effective value of one filter, before URL defaults are applied. */
export function currentEventFilter(searchParams, key, fallback) {
  const value = searchParams?.get?.(key);
  return value || fallback;
}

/**
 * Whether a filter value is the page default and therefore spelled as an absent
 * parameter. `status=all` is NOT a default: "all" is a distinct filter from
 * "unread", so it has to survive in the URL or the reader can never leave the
 * unread inbox.
 */
export function isDefaultEventFilterValue(key, value) {
  if (key === "window") {
    return value === DEFAULT_EVENT_WINDOW;
  }
  if (key === "status") {
    return value === DEFAULT_EVENT_STATUS;
  }
  return value === "all";
}

/** The requested page, clamped to 1 or more. */
export function eventPage(searchParams) {
  const value = Number(searchParams?.get?.("page"));
  if (!Number.isFinite(value) || value < 1) {
    return 1;
  }
  return Math.floor(value);
}

/**
 * The request URL's query: the two defaulted filters are always sent (the
 * server's metadata endpoints expect them), the pass-through filters only when
 * present, and the page is always explicit so `page=2` is a real request rather
 * than an ignored parameter.
 */
export function buildEventQuery(searchParams, { pageSize = EVENT_PAGE_SIZE } = {}) {
  const params = new URLSearchParams();
  params.set("window", currentEventFilter(searchParams, "window", DEFAULT_EVENT_WINDOW));
  params.set("status", currentEventFilter(searchParams, "status", DEFAULT_EVENT_STATUS));
  for (const key of PASS_THROUGH_KEYS) {
    const value = searchParams?.get?.(key);
    if (value && value !== "all") {
      params.set(key, value);
    }
  }
  params.set("page", String(eventPage(searchParams)));
  params.set("page_size", String(pageSize));
  return params;
}

/** Total pages for the pager; 0 rows is the single empty page rather than "0". */
export function eventTotalPages(total, pageSize = EVENT_PAGE_SIZE) {
  const rows = Number(total);
  if (!Number.isFinite(rows) || rows <= 0) {
    return 1;
  }
  return Math.max(1, Math.ceil(rows / pageSize));
}

/**
 * The row the detail panel shows: the reader's selection when it is on the
 * current page, otherwise the newest row. A selection does not survive a page
 * change, because the row it names is no longer in the list.
 */
export function selectedEvent(items, selectedID) {
  const list = Array.isArray(items) ? items : [];
  if (!list.length) {
    return null;
  }
  return list.find((item) => item.id === selectedID) || list[0];
}

/** The severity's verdict tone, shared by the row marker and the detail badge. */
export function eventSeverityTone(severity = "") {
  switch (severity) {
    case "critical":
    case "error":
      return "danger";
    case "warning":
      return "warning";
    default:
      return "default";
  }
}

/** The event statuses an action can move a row to, for the button guards. */
export function eventActionDisabled(event, action) {
  if (!event) {
    return true;
  }
  if (action === "read") {
    return event.status === "read";
  }
  if (action === "resolve") {
    return event.status === "resolved";
  }
  if (action === "ignore") {
    return event.status === "ignored";
  }
  return false;
}
