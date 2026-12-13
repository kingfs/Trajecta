/*
 * The UI cutover switch (Task 2.17).
 *
 * A route can serve the legacy page and the rewritten page at the same time.
 * The choice comes from `?ui=next|legacy` first, then from the stored
 * preference, then defaults to `legacy`; the page batches flip their own
 * default once their replacement is ready. There is no remote flag service.
 */

export type UiVariant = "legacy" | "next";

export const UI_VARIANT_KEY = "trajecta.monitor.ui";
export const UI_VARIANT_PARAM = "ui";

/**
 * Per-route cutover defaults. A page batch flips its entry once its replacement
 * and its e2e assertions are both ready; the legacy page stays reachable with
 * `?ui=legacy` until the release that deletes it.
 */
export const ROUTE_UI_DEFAULTS = {
  traceDetail: "legacy",
  sessionDetail: "legacy",
  overview: "legacy",
  quality: "legacy",
  system: "legacy",
  models: "legacy",
  channels: "legacy",
  routing: "legacy",
} as const;

/** The route's default variant when neither the URL nor storage chose one. */
export function defaultUiVariant(pathname: string): UiVariant {
  if (/^\/traces\/[^/]+/.test(pathname)) return ROUTE_UI_DEFAULTS.traceDetail;
  if (/^\/sessions\/[^/]+/.test(pathname)) return ROUTE_UI_DEFAULTS.sessionDetail;
  if (pathname === "/overview" || pathname.startsWith("/overview/")) return ROUTE_UI_DEFAULTS.overview;
  if (pathname === "/quality") return ROUTE_UI_DEFAULTS.quality;
  if (pathname === "/system") return ROUTE_UI_DEFAULTS.system;
  if (pathname === "/models" || pathname.startsWith("/models/")) return ROUTE_UI_DEFAULTS.models;
  if (pathname === "/channels" || pathname.startsWith("/channels/")) return ROUTE_UI_DEFAULTS.channels;
  if (pathname === "/routing") return ROUTE_UI_DEFAULTS.routing;
  return "legacy";
}

/** URL beats storage; an unknown value falls through to storage, then fallback. */
export function uiVariantFrom(search: string, stored: string | null, fallback: UiVariant = "legacy"): UiVariant {
  const value = new URLSearchParams(search).get(UI_VARIANT_PARAM);
  if (value === "next" || value === "legacy") {
    return value;
  }
  if (stored === "next" || stored === "legacy") {
    return stored;
  }
  return fallback;
}

/** Resolve for the current page and remember an explicit URL choice. */
export function useUiVariant(): UiVariant {
  if (typeof window === "undefined") {
    return "legacy";
  }
  const stored = window.localStorage.getItem(UI_VARIANT_KEY);
  const variant = uiVariantFrom(window.location.search, stored, defaultUiVariant(window.location.pathname));
  if (variant !== stored) {
    try {
      window.localStorage.setItem(UI_VARIANT_KEY, variant);
    } catch {
      // Private mode: the current navigation still uses the resolved variant.
    }
  }
  return variant;
}

/** Pick the element for a route: one expression per route, no branching in JSX. */
export function pickUi<V>(variant: UiVariant, legacy: V, next: V): V {
  return variant === "next" ? next : legacy;
}
