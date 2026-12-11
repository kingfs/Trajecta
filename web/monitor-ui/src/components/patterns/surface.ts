/*
 * The shared panel recipe.
 *
 * A panel is one frame with a header/body split, not a card of cards. These
 * strings used to be re-declared in every page with small differences (a stray
 * `mb-0` here, a missing Playwright hook there), so a future panel redesign
 * meant editing twenty files. Keep the geometry here: a component imports the
 * piece it needs and adds only its own class hooks.
 *
 * The `panel-head`, `trace-tag-group` and similar names are DOM hooks the
 * smoke suite queries. They stay even though no stylesheet targets them.
 */

export const PANEL = "mb-0 rounded-xl border border-border-subtle bg-card p-0 shadow-[var(--shadow-xs)]";

export const PANEL_HEAD = "panel-head flex flex-wrap items-start justify-between gap-3 border-b border-border-subtle px-5 py-4";

export const PANEL_BODY = "flex flex-col gap-4 p-5";

export const PANEL_ACTIONS = "panel-head-actions flex flex-wrap items-center gap-2";

export const PANEL_TITLE = "m-0 text-base font-semibold text-foreground";

/** Uppercase micro-label. Uses the 12px token so CJK stays legible. */
export const LABEL = "text-label font-semibold tracking-[0.08em] uppercase text-faint";

export const MUTED = "text-xs leading-relaxed text-muted-foreground";

export const TAG_ROW = "trace-tag-group flex flex-wrap items-center gap-1.5";
