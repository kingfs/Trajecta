import type { UsageDimension, UsageFilters, UsageHotspots } from "../../lib/api/schemas.ts";

/*
 * Pure behaviour behind the Overview's API usage quality panel: the sort and
 * dimension vocabularies, percentage formatting, drill-down filter updates,
 * the traffic-list links and the hotspot row normalisation. Keeping these out
 * of the component lets `tests-unit/usage-quality.test.js` cover the edge cases
 * (empty labels, clearing, window links, all four hotspot metrics) without a
 * browser, while the component only lays the results out.
 */

export type UsageSort = "requests" | "tokens" | "failures" | "latency";
export type UsageHotspotMetric = "requests" | "tokens" | "failures" | "latency";

/** The fixed page size the panel requests; the contract's default is 50. */
export const USAGE_PAGE_SIZE = 20;

export const USAGE_DIMENSIONS: readonly UsageDimension[] = ["endpoint", "model", "provider"];
export const USAGE_SORTS: readonly UsageSort[] = ["requests", "tokens", "failures", "latency"];

/** No drill-down filters active. Callers copy this rather than mutating it. */
export const EMPTY_USAGE_FILTERS: Readonly<UsageFilters> = { model: "", provider: "", endpoint: "" };

/**
 * Success rates and shares are percentages already (the API multiplies by 100);
 * one decimal keeps 90 and 90.04 readable, and a non-finite value renders as
 * zero instead of "NaN%".
 */
export function formatUsagePercent(value: unknown): string {
  const number = Number(value ?? 0);
  if (!Number.isFinite(number)) {
    return "0.0%";
  }
  return `${number.toFixed(1)}%`;
}

/** Active drill-down filters as trimmed `{ dimension, value }` pairs in a stable order. */
export function activeUsageFilters(filters: UsageFilters): { dimension: UsageDimension; value: string }[] {
  return USAGE_DIMENSIONS.map((dimension) => ({ dimension, value: filters[dimension].trim() })).filter((entry) => entry.value !== "");
}

export function usageFiltersActive(filters: UsageFilters): boolean {
  return activeUsageFilters(filters).length > 0;
}

function textOrEmpty(value: unknown): string {
  return String(value ?? "").trim();
}

/**
 * Set one dimension's drill-down filter. Clicking the filter that is already in
 * force clears it, so a row or hotspot chip toggles its slice; a blank label
 * cannot be isolated by the API (empty query values mean "no filter") and is
 * therefore ignored.
 */
export function setUsageFilter(filters: UsageFilters, dimension: UsageDimension, label: unknown): UsageFilters {
  const value = textOrEmpty(label);
  if (value === "") {
    return { ...filters };
  }
  return { ...filters, [dimension]: filters[dimension].trim() === value ? "" : value };
}

export function removeUsageFilter(filters: UsageFilters, dimension: UsageDimension): UsageFilters {
  return { ...filters, [dimension]: "" };
}

export function clearUsageFilters(): UsageFilters {
  return { ...EMPTY_USAGE_FILTERS };
}

/**
 * The traffic list filtered to the same slice. An endpoint filters through `q`
 * (the request search covers endpoint), a model through `model` and a provider
 * through `provider` (exact match, matching the usage API). The traffic range
 * keeps its usual `today` default, so only a non-default window is written.
 */
export function buildUsageTrafficLink(filters: Partial<UsageFilters>, windowValue = "today"): string {
  const params = new URLSearchParams();
  const endpoint = textOrEmpty(filters.endpoint);
  const model = textOrEmpty(filters.model);
  const provider = textOrEmpty(filters.provider);
  if (endpoint) {
    params.set("q", endpoint);
  }
  if (model) {
    params.set("model", model);
  }
  if (provider) {
    params.set("provider", provider);
  }
  if (windowValue && windowValue !== "today") {
    params.set("window", windowValue);
  }
  const query = params.toString();
  return query ? `/traces?${query}` : "/traces";
}

/** Per-row/per-chip traffic link for one dimension label; blank labels have no slice. */
export function buildUsageTrafficLinkForLabel(dimension: UsageDimension, label: unknown, windowValue = "today"): string {
  const filters: Partial<UsageFilters> = {};
  const value = textOrEmpty(label);
  if (value) {
    filters[dimension] = value;
  }
  return buildUsageTrafficLink(filters, windowValue);
}

/**
 * Normalise one hotspot list into `{ label, value }` pairs. The backend sends a
 * metric-named field per list, so the panel renders all four with one shape.
 */
export function usageHotspotRows(metric: UsageHotspotMetric, hotspots: UsageHotspots): { label: string; value: number }[] {
  switch (metric) {
    case "requests":
      return hotspots.requests.map((entry) => ({ label: entry.label, value: entry.request_count }));
    case "tokens":
      return hotspots.tokens.map((entry) => ({ label: entry.label, value: entry.total_tokens }));
    case "failures":
      return hotspots.failures.map((entry) => ({ label: entry.label, value: entry.failed_request }));
    case "latency":
      return hotspots.latency.map((entry) => ({ label: entry.label, value: entry.p95_duration_ms }));
  }
}
