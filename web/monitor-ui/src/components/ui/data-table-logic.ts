/*
 * The pure state helpers behind `DataTable`.
 *
 * They live in their own `.ts` module rather than inside the component so the
 * semantics the page lanes depend on - the URL round-trip of the sort, which
 * columns are visible, where the roving cursor goes - can be pinned by
 * `node --test` without a DOM library. Nothing here imports React or TanStack;
 * the component is the only caller.
 */

/** A single-column sort, shaped so it can sit in the URL (`?sort=-time`). */
export type DataTableSort = {
  columnId: string;
  direction: "asc" | "desc";
};

/** The two row heights the design defines. */
export type DataTableDensity = "compact" | "comfortable";

/** TanStack's column-visibility state: a column is visible unless it is `false`. */
export type ColumnVisibility = Record<string, boolean>;

/*
 * Mirrors `--row-h` / `--row-h-comfortable` in `styles/tokens.css`. The
 * virtualizer needs the number in JavaScript, and a custom property cannot be
 * read back in time to lay out the first frame; the pair is asserted in
 * `tests-unit/data-table.test.js` so the two sources cannot drift silently.
 */
export const DENSITY_ROW_HEIGHT: Record<DataTableDensity, number> = {
  compact: 36,
  comfortable: 44,
};

/** Clamps a row index into the window, or `-1` when there are no rows. */
export function clampRowIndex(index: number, rowCount: number): number {
  if (rowCount <= 0) return -1;
  return Math.min(Math.max(index, 0), rowCount - 1);
}

/**
 * The tri-state header click: first click sorts ascending, second descending,
 * third returns the list to its natural order. Clicking another column starts
 * that column ascending, which is why the transition never depends on the
 * previous direction alone.
 */
export function toggleSort(current: DataTableSort | null | undefined, columnId: string): DataTableSort | null {
  if (!current || current.columnId !== columnId) return { columnId, direction: "asc" };
  return current.direction === "asc" ? { columnId, direction: "desc" } : null;
}

/**
 * Translates the declarative `hidden` flag on a column into TanStack's
 * `columnVisibility` state, which only records deviations from visible.
 */
export function initialColumnVisibility(
  columns: readonly { id: string; hidden?: boolean }[],
): ColumnVisibility {
  const visibility: ColumnVisibility = {};
  for (const column of columns) {
    if (column.hidden) visibility[column.id] = false;
  }
  return visibility;
}

/** A column is visible unless the map says otherwise, matching TanStack. */
export function isColumnVisible(visibility: ColumnVisibility, columnId: string): boolean {
  return visibility[columnId] !== false;
}

/**
 * Flips one column and returns a new map. Two guards matter to callers that
 * persist the result in the URL: an unknown id is a no-op, and the last
 * visible column cannot be hidden, because a table with no columns has no way
 * back through the UI that hid the last one.
 */
export function toggleColumnVisibility(
  visibility: ColumnVisibility,
  columnIds: readonly string[],
  columnId: string,
): ColumnVisibility {
  if (!columnIds.includes(columnId)) return visibility;
  const visible = isColumnVisible(visibility, columnId);
  if (visible) {
    const remaining = columnIds.filter((id) => id !== columnId && isColumnVisible(visibility, id));
    if (remaining.length === 0) return visibility;
  }
  return { ...visibility, [columnId]: !visible };
}

/**
 * The roving-tabindex reducer: one table is one tab stop, and this decides
 * where the active row goes for a key that the grid owns. Returns `null` for a
 * key the grid does not handle, which is what lets the caller leave
 * `preventDefault` alone for everything else (including Cmd-K, which the
 * command palette owns).
 */
export function nextRowIndex(
  key: string,
  activeIndex: number,
  rowCount: number,
  pageSize = 10,
): number | null {
  if (rowCount <= 0) return null;
  const active = clampRowIndex(activeIndex, rowCount);
  switch (key) {
    case "ArrowDown":
    case "j":
      return clampRowIndex(active + 1, rowCount);
    case "ArrowUp":
    case "k":
      return clampRowIndex(active - 1, rowCount);
    case "Home":
      return 0;
    case "End":
      return rowCount - 1;
    case "PageDown":
      return clampRowIndex(active + Math.max(1, pageSize), rowCount);
    case "PageUp":
      return clampRowIndex(active - Math.max(1, pageSize), rowCount);
    default:
      return null;
  }
}
