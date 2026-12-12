/*
 * Legacy panel recipe. The canonical component is `panel.tsx`; these exports
 * stay as aliases for one release so the pages build unchanged.
 *
 * @deprecated Import `Panel`/`PanelHead` from `./panel` instead. Removed in
 * Task 2.24 after the page migration.
 */
export { legacyPanelHeadClass as PANEL_HEAD } from "./panel-classes";

/** @deprecated Use `Panel` from `./panel`; this string is kept for one release. */
export const PANEL = "mb-0 rounded-xl border border-border-subtle bg-card p-0 shadow-[var(--shadow-xs)]";

/** @deprecated Use `Panel` from `./panel`. */
export const PANEL_ACTIONS = "panel-head-actions flex flex-wrap items-center gap-2";

/** @deprecated Use `PanelHead` from `./panel`. */
export const PANEL_TITLE = "m-0 text-base font-semibold text-foreground";

export const PANEL_BODY = "flex flex-col gap-4 p-5";

/** Uppercase micro-label. Uses the 12px token so CJK stays legible. */
export const LABEL = "text-label font-semibold tracking-[0.08em] uppercase text-faint";

export const MUTED = "text-xs leading-relaxed text-muted-foreground";

export const TAG_ROW = "trace-tag-group flex flex-wrap items-center gap-1.5";
