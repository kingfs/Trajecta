/*
 * Panel geometry as plain strings, kept out of the TSX module so the unit test
 * can import them without a JSX transform. The component composes these with
 * `cn`.
 */

export const panelShellClass = "rounded-lg border border-border-subtle bg-card";

/** Header row: title on the left, actions on the right, wraps on narrow panels. */
export const panelHeadClass = "flex flex-wrap items-start justify-between gap-3 border-b border-border-subtle px-[var(--panel-pad)] py-3";

export const panelTitleClass = "m-0 text-body font-semibold text-foreground";

export const panelActionsClass = "flex flex-wrap items-center gap-2";

export function panelBodyClass(dense: boolean, bodyClassName?: string): string {
  const base = dense ? "flex flex-col gap-2 p-2" : "flex flex-col gap-3 p-[var(--panel-pad)]";
  return bodyClassName ? `${base} ${bodyClassName}` : base;
}

/**
 * The pre-2.21 header spelling. No page aliases it any more (Task 2.21), so it
 * survives only as the recorded shape the unit test pins.
 */
export const legacyPanelHeadClass = "panel-head flex flex-wrap items-start justify-between gap-3 border-b border-border-subtle px-5 py-4";
