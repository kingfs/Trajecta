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

/** URL beats storage; an unknown value falls through to storage, then legacy. */
export function uiVariantFrom(search: string, stored: string | null): UiVariant {
  const value = new URLSearchParams(search).get(UI_VARIANT_PARAM);
  if (value === "next" || value === "legacy") {
    return value;
  }
  if (stored === "next" || stored === "legacy") {
    return stored;
  }
  return "legacy";
}

/** Resolve for the current page and remember an explicit URL choice. */
export function useUiVariant(): UiVariant {
  if (typeof window === "undefined") {
    return "legacy";
  }
  const stored = window.localStorage.getItem(UI_VARIANT_KEY);
  const variant = uiVariantFrom(window.location.search, stored);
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
