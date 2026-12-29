/*
 * Multi-value filter parameters for the traffic page.
 *
 * The traffic list filters (channel/model/provider/harness/observation) changed
 * from single text inputs to multi-selects, and a multi-select is only useful
 * if the URL can carry it: every selected value is its own repeated query
 * parameter (`?channel=a&channel=b`), which is also what the backend accepts
 * (`?channel=a,b` is read as the same OR set). These helpers keep that
 * read/write rule in one pure module so the request panels, the chip row and
 * the unit tests cannot disagree about trimming, deduplication or the page
 * reset every change implies.
 *
 * Every writer returns a new `URLSearchParams`; the caller decides when to
 * hand it to the router. Unrelated parameters (`window`, `tab`, `project`, ...)
 * are preserved.
 */

/** Filter keys whose values are multi-valued on both tabs. */
export const TRAFFIC_FILTER_KEYS = ["channel", "model", "provider", "harness", "observation"] as const;

export type TrafficFilterKey = (typeof TRAFFIC_FILTER_KEYS)[number];

export type MultiParamUpdateOptions = {
  /** Drop `page` when this edit changes the filter set (default true). */
  resetPage?: boolean;
};

/** Trim, drop empty entries and de-duplicate while keeping first-seen order. */
export function normalizeFilterValues(values: readonly string[]): string[] {
  const seen = new Set<string>();
  const out: string[] = [];
  for (const entry of values) {
    const value = String(entry ?? "").trim();
    if (!value || seen.has(value)) {
      continue;
    }
    seen.add(value);
    out.push(value);
  }
  return out;
}

/**
 * Read one multi-value parameter. Repeated parameters are the contract, and a
 * comma-separated value is accepted too because that is how the backend parses
 * old links; both are trimmed and de-duplicated.
 */
export function readMultiParam(params: URLSearchParams, key: string): string[] {
  const values: string[] = [];
  for (const entry of params.getAll(key)) {
    values.push(...entry.split(","));
  }
  return normalizeFilterValues(values);
}

/** Read every traffic filter parameter in one pass. */
export function readTrafficFilters(params: URLSearchParams): Record<TrafficFilterKey, string[]> {
  const out = {} as Record<TrafficFilterKey, string[]>;
  for (const key of TRAFFIC_FILTER_KEYS) {
    out[key] = readMultiParam(params, key);
  }
  return out;
}

/** Fresh all-empty selection, one list per multi-value filter. */
export function emptyTrafficFilters(): Record<TrafficFilterKey, string[]> {
  const out = {} as Record<TrafficFilterKey, string[]>;
  for (const key of TRAFFIC_FILTER_KEYS) {
    out[key] = [];
  }
  return out;
}

/** Content equality for two facet selections, independent of array identity. */
export function sameFilterSelections(left: Record<TrafficFilterKey, string[]>, right: Record<TrafficFilterKey, string[]>): boolean {
  return TRAFFIC_FILTER_KEYS.every((key) => {
    const a = left[key];
    const b = right[key];
    return a.length === b.length && a.every((value, index) => value === b[index]);
  });
}

function resetPageIfChanged(next: URLSearchParams, changed: boolean, resetPage: boolean) {
  if (changed && resetPage) {
    next.delete("page");
  }
}

/** A stable identity for a value list, suitable for `useJSON` deps. */
export function multiParamKey(values: readonly string[]): string {
  return JSON.stringify(values);
}

/** Replace one multi-value parameter, keeping every other parameter intact. */
export function withMultiParam(
  params: URLSearchParams,
  key: string,
  values: readonly string[],
  { resetPage = true }: MultiParamUpdateOptions = {},
): URLSearchParams {
  const next = new URLSearchParams(params);
  const normalized = normalizeFilterValues(values);
  const changed = multiParamKey(normalized) !== multiParamKey(readMultiParam(params, key));
  next.delete(key);
  for (const value of normalized) {
    next.append(key, value);
  }
  resetPageIfChanged(next, changed, resetPage);
  return next;
}

/** Remove one selected value; the other values of the same parameter stay. */
export function withoutMultiValue(
  params: URLSearchParams,
  key: string,
  value: string,
  { resetPage = true }: MultiParamUpdateOptions = {},
): URLSearchParams {
  const current = readMultiParam(params, key);
  const remaining = current.filter((entry) => entry !== value);
  return withMultiParam(params, key, remaining, { resetPage });
}

/** Delete single-valued parameters (`q`, `project`, ...). */
export function withoutParams(
  params: URLSearchParams,
  keys: readonly string[],
  { resetPage = true }: MultiParamUpdateOptions = {},
): URLSearchParams {
  const next = new URLSearchParams(params);
  for (const key of keys) {
    next.delete(key);
  }
  // A clear/reset action always returns to the first page, even when none of
  // the named parameters was present (for example a stale `page=3` and a
  // freshly emptied selection).
  resetPageIfChanged(next, true, resetPage);
  return next;
}

/**
 * Append every multi-value traffic filter to a request's query parameters.
 * List requests carry repeated parameters, matching the URL contract.
 */
export function appendTrafficFilters(target: URLSearchParams, params: URLSearchParams): URLSearchParams {
  for (const key of TRAFFIC_FILTER_KEYS) {
    for (const value of readMultiParam(params, key)) {
      target.append(key, value);
    }
  }
  return target;
}
