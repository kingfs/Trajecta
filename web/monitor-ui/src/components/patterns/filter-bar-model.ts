/*
 * Pure filter-bar helpers, kept in a `.ts` module so the unit test can import
 * them without a JSX transform.
 */

export type FilterChipLike = { key: string };

export function filterChipCount(items: readonly FilterChipLike[]): number {
  return items.length;
}

/** Removes one chip by key, leaving the others in order. */
export function removeFilterChip<T extends FilterChipLike>(items: readonly T[], key: string): T[] {
  return items.filter((item) => item.key !== key);
}

/**
 * The toggle is labelled with the count as well as the word, so a collapsed
 * bar still tells the reader something is applied.
 */
export function filterToggleText(label: string, count: number): string {
  return `${label} (${count})`;
}
