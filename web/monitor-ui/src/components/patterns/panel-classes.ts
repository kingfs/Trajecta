/*
 * Panel geometry as plain strings, kept out of the TSX module so the unit test
 * can import them without a JSX transform. The component composes these with
 * `cn`.
 */

export const panelShellClass = "rounded-lg border border-border-subtle bg-card";

/**
 * Header row: title on the left, actions on the right, wraps on narrow panels.
 * The legacy `panel-head` / `panel-head-actions` hooks stay on the elements
 * because the smoke suite and the pages that are not migrated yet query them.
 */
export const panelHeadClass =
  "panel-head flex flex-wrap items-start justify-between gap-3 border-b border-border-subtle px-[var(--panel-pad)] py-3";

/**
 * The title wrapper's typography. `font-semibold` sits on the wrapper, so a
 * page that nests body copy (a subtitle) inside `title` must put `font-normal`
 * on that child; the smoke suite guards this.
 */
export const panelTitleClass = "m-0 text-body font-semibold text-foreground";

export const panelActionsClass = "panel-head-actions flex flex-wrap items-center gap-2";

export function panelBodyClass(dense: boolean, bodyClassName?: string): string {
  const base = dense ? "flex flex-col gap-2 p-2" : "flex flex-col gap-3 p-[var(--panel-pad)]";
  return bodyClassName ? `${base} ${bodyClassName}` : base;
}

/** The pre-design-system header spelling for panels that head their own frame. */
export const legacyPanelHeadClass =
  "panel-head mb-0 flex flex-wrap items-start justify-between gap-3 border-b border-border-subtle px-5 py-4";
