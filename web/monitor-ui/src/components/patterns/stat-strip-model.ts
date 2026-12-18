/*
 * Pure helpers behind `stat-strip.tsx`, kept in a `.ts` module so the unit test
 * can import them without a JSX transform.
 */

export const MAX_STAT_COLUMNS = 6;

export type StatColumns = 4 | 5 | 6;

/**
 * Caps a requested column count at MAX and warns when the caller asked for
 * more: a silently truncated eight-column strip used to hide the mistake.
 */
export function normalizeStatColumns(requested: number, warn: (message: string) => void): StatColumns {
  if (requested > MAX_STAT_COLUMNS) {
    warn(`StatStrip supports at most ${MAX_STAT_COLUMNS} columns; got ${requested}`);
    return MAX_STAT_COLUMNS;
  }
  if (requested === 4 || requested === 5) {
    return requested;
  }
  return 6;
}

/** Shell classes for a cell: emphasis carries the brand tint, spark adds a slot. */
export function statCellClass(emphasis: boolean): string {
  return emphasis ? "stat-card border-brand-border bg-brand-soft/40" : "stat-card";
}
