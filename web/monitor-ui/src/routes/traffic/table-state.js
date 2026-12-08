/*
 * The URL and browser-storage state of the traffic tables.
 *
 * The requests, sessions and projects tabs are the same table with different
 * columns, so the state that makes them shareable is the same too: the page, the
 * sort, the row density and the active facet all live in the query string, and
 * the set of visible columns, which is a view preference rather than a reading
 * of the data, lives in localStorage.
 *
 * Nothing here imports React or the table component: these are the pure
 * round-trips the panels call, which is what lets `node --test` pin them (the
 * panels themselves are `.jsx` and are not type-checked).
 */

import { toggleColumnVisibility } from "../../components/ui/data-table-logic.ts";

/** Persisted per browser, one key per tab, because the three tabs have different columns. */
export const TRAFFIC_COLUMNS_KEY = "trajecta.monitor.traffic.columns";
export const SESSIONS_COLUMNS_KEY = "trajecta.monitor.sessions.columns";
export const PROJECTS_COLUMNS_KEY = "trajecta.monitor.projects.columns";

export const DENSITY_COMPACT = "compact";
export const DENSITY_COMFORTABLE = "comfortable";

export function parsePageParam(value) {
  const page = Number.parseInt(String(value ?? ""), 10);
  return Number.isFinite(page) && page > 0 ? page : 1;
}

/*
 * `?sort=-duration` is descending duration. The sign is part of the value, not a
 * separate parameter, so a sort is one token that survives a copy-paste and one
 * `setOrDeleteParam` call when it is cleared.
 */
export function parseSortParam(value) {
  const raw = String(value ?? "").trim();
  if (!raw) {
    return null;
  }
  const direction = raw.startsWith("-") ? "desc" : "asc";
  const columnId = direction === "desc" ? raw.slice(1) : raw;
  return columnId ? { columnId, direction } : null;
}

/**
 * A sort from an old or hand-edited link can name a column this tab does not
 * render (the three tabs have different columns). Dropping it is better than
 * handing TanStack a column id it cannot resolve.
 */
export function sanitizeSort(sort, columnIds) {
  if (!sort || !sort.columnId || !columnIds.includes(sort.columnId)) {
    return null;
  }
  return sort;
}

export function formatSortParam(sort) {
  if (!sort || !sort.columnId) {
    return "";
  }
  return `${sort.direction === "desc" ? "-" : ""}${sort.columnId}`;
}

/* The design has two row heights: 36px compact and 44px comfortable (--row-h). */
export function parseDensityParam(value) {
  return String(value ?? "").trim() === DENSITY_COMFORTABLE ? DENSITY_COMFORTABLE : DENSITY_COMPACT;
}

export function formatDensityParam(density) {
  return density === DENSITY_COMFORTABLE ? DENSITY_COMFORTABLE : "";
}

/*
 * The faceted chips on /traces are URL filters, not component state, so one
 * chip maps onto the list API's own parameters:
 *
 *   all     - no filter
 *   failed  - status=failed, the vocabulary the store already knows
 *   429     - status_code=429
 *   slow    - min_duration_ms=5000, "slower than five seconds"
 *   stream  - is_stream=1
 *
 * Every facet owns the same parameter set; applying one clears the others, so
 * two chips can never be active at once and the pagination always starts over.
 */
export const FACET_PARAMS = ["status", "status_code", "min_duration_ms", "is_stream"];

export const TRAFFIC_FACETS = ["all", "failed", "429", "slow", "stream"];

export function facetOfSearchParams(params) {
  if (params.get("status") === "failed" || params.get("status") === "error") {
    return "failed";
  }
  if (params.get("status_code") === "429") {
    return "429";
  }
  if (params.get("min_duration_ms")) {
    return "slow";
  }
  if (params.get("is_stream") === "1") {
    return "stream";
  }
  return "all";
}

export function applyFacet(params, facet) {
  const next = new URLSearchParams(params);
  for (const key of FACET_PARAMS) {
    next.delete(key);
  }
  switch (facet) {
    case "failed":
      next.set("status", "failed");
      break;
    case "429":
      next.set("status_code", "429");
      break;
    case "slow":
      next.set("min_duration_ms", "5000");
      break;
    case "stream":
      next.set("is_stream", "1");
      break;
    default:
      break;
  }
  next.delete("page");
  return next;
}

/*
 * A stored visibility map can name a column that no longer exists (the column
 * list changes with the page), and it can hide every column (an older popover
 * allowed it). Both are repaired here, because a table with no columns has no
 * way back through the UI that would show it: the union of stored ids and the
 * current ids is filtered down to the current ones, and an all-hidden map is
 * dropped so the defaults apply.
 */
export function normalizeColumnVisibility(visibility, columnIds) {
  const next = {};
  for (const id of columnIds) {
    if (visibility && visibility[id] === false) {
      next[id] = false;
    }
  }
  const allHidden = columnIds.length > 0 && columnIds.every((id) => next[id] === false);
  return allHidden ? {} : next;
}

export function readColumnVisibility(storage, key, columnIds) {
  if (!storage) {
    return {};
  }
  try {
    return normalizeColumnVisibility(JSON.parse(storage.getItem(key) || "{}"), columnIds);
  } catch {
    // A corrupted entry is a preference, not data: start from the defaults.
    return {};
  }
}

export function toggleColumnAndPersist(storage, key, visibility, columnIds, columnId) {
  const next = toggleColumnVisibility(visibility, columnIds, columnId);
  if (storage) {
    try {
      storage.setItem(key, JSON.stringify(next));
    } catch {
      // Private mode can refuse the write; the toggle still applies to this view.
    }
  }
  return next;
}

function csvCell(value) {
  const text = value === null || value === undefined ? "" : String(value);
  return /[",\r\n]/.test(text) ? `"${text.replace(/"/g, '""')}"` : text;
}

/** Rows as CSV with a header line; CRLF because that is what spreadsheet apps expect. */
export function toCSV(header, rows) {
  const lines = [header, ...rows].map((cells) => cells.map(csvCell).join(","));
  return lines.join("\r\n");
}

/** Hands the current page to the browser as a download; the table is the source. */
export function downloadCSV(fileName, header, rows) {
  const blob = new Blob([toCSV(header, rows)], { type: "text/csv;charset=utf-8" });
  const href = URL.createObjectURL(blob);
  const link = document.createElement("a");
  link.href = href;
  link.download = fileName;
  link.click();
  URL.revokeObjectURL(href);
}
