/*
 * Pure paging arithmetic behind `DataPagination`, kept in a `.ts` module so
 * the unit tests can exercise clamping without a JSX transform.
 */

/** The number of pages a pager offers; an empty or invalid list still has page 1. */
export function pageCount(totalPages: number): number {
  const count = Math.floor(Number(totalPages));
  return Number.isFinite(count) && count > 0 ? count : 1;
}

/** Clamps a page number into [1, totalPages], flooring fractional input. */
export function clampPage(page: number, totalPages: number): number {
  const max = pageCount(totalPages);
  const value = Number.isFinite(page) ? Math.floor(page) : 1;
  return Math.min(Math.max(1, value), max);
}

/**
 * Turns the page-number field's draft text into a valid page. Empty or
 * non-numeric input falls back to page 1 instead of leaving the pager blank.
 */
export function pageFromDraft(draft: string, totalPages: number): number {
  const trimmed = draft.trim();
  const parsed = trimmed.length === 0 ? Number.NaN : Number(trimmed);
  return clampPage(parsed, totalPages);
}
