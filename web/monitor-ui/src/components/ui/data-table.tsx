import React from "react";
import {
  columnVisibilityFeature,
  createSortedRowModel,
  functionalUpdate,
  rowSortingFeature,
  sortFn_basic,
  tableFeatures,
  useTable,
  type CellContext,
  type ColumnDef,
  type ColumnVisibilityState,
  type OnChangeFn,
  type RowData,
  type SortingState,
} from "@tanstack/react-table";
import { useVirtualizer } from "@tanstack/react-virtual";
import { ArrowDown, ArrowUp, ChevronsUpDown } from "lucide-react";
import { cn } from "../../lib/utils";
import {
  DENSITY_ROW_HEIGHT,
  clampRowIndex,
  initialColumnVisibility,
  nextRowIndex,
  toggleSort,
  type ColumnVisibility,
  type DataTableDensity,
  type DataTableSort,
} from "./data-table-logic";

export {
  DENSITY_ROW_HEIGHT,
  clampRowIndex,
  initialColumnVisibility,
  isColumnVisible,
  nextRowIndex,
  toggleColumnVisibility,
  toggleSort,
} from "./data-table-logic";
export type { ColumnVisibility, DataTableDensity, DataTableSort } from "./data-table-logic";

/*
 * The Console 2.0 table.
 *
 * The list it replaces was a 50-row page: no column control, no keyboard model,
 * and a full re-render on every page. This is the replacement, built on `@tanstack/react-table` for the state (sorting, visibility, row
 * model) and `@tanstack/react-virtual` for the window, while the markup stays
 * ours: a div-based grid so a cell can hold any node, a sticky header, and one
 * roving tab stop instead of `tabIndex=0` on every row.
 *
 * `columns` and `rows` should be memoised by the caller. TanStack reprocesses
 * the row model when either reference changes, so a fresh array on every render
 * turns a cheap update into a full re-sort; every caller in the console already
 * wraps its column list in `useMemo`.
 *
 * Control surfaces live in the page toolbar, not in this primitive: the sort
 * and visibility props are controlled so the page can keep them in the URL, and
 * the page toggles them with the exported `toggleSort` /
 * `toggleColumnVisibility` helpers.
 */
export type DataTableColumn<T> = {
  id: string;
  header: React.ReactNode;
  cell: (row: T, index: number) => React.ReactNode;
  /** A CSS grid track, e.g. "1fr" or "120px". */
  width?: string;
  align?: "left" | "right";
  /** Applied to the body cell. Kept alongside `cellClassName` for old callers. */
  className?: string;
  cellClassName?: string;
  headerClassName?: string;
  /** Whether the header offers a sort toggle. Needs `sortValue` to reorder rows. */
  sortable?: boolean;
  /** The value a client-side sort compares. Omit it when the server sorts. */
  sortValue?: (row: T, index: number) => unknown;
  /** Hidden until the page's column control shows it. */
  hidden?: boolean;
};

export type DataTableProps<T> = {
  columns: DataTableColumn<T>[];
  rows: T[];
  getRowId: (row: T, index: number) => string;
  /** Explicit row height; wins over `density`. Old callers pass 40/48. */
  rowHeight?: number;
  density?: DataTableDensity;
  selectedId?: string | null;
  onRowClick?: (row: T, index: number) => void;
  /** Rendered when `rows` is empty. */
  empty?: React.ReactNode;
  className?: string;
  ariaLabel?: string;
  /** Controlled sort. `null` means controlled but unsorted. */
  sort?: DataTableSort | null;
  onSortChange?: (sort: DataTableSort | null) => void;
  /** Controlled column visibility, as TanStack spells it (`false` = hidden). */
  columnVisibility?: ColumnVisibility;
  onColumnVisibilityChange?: (visibility: ColumnVisibility) => void;
};

const HEADER_HEIGHT = 34;
const OVERSCAN = 8;
/*
 * The row grid is `gap-3 px-3` and the template hands each column either a
 * fixed px track or a `minmax(0, Nfr)` share. On a phone the panel is far
 * narrower than the sum of those tracks, so the table takes an explicit
 * min-width (fixed tracks + a readable floor per flexible column + the gaps and
 * padding) and scrolls horizontally inside its panel instead of widening the
 * page. At desktop the panel is wider, `w-full` wins and nothing changes.
 */
const ROW_GAP = 12;
const ROW_PADDING_X = 12;
const FLEX_TRACK_MIN = 64;

function trackMinWidth(track: string): number {
  const value = track.trim();
  const px = /^(\d+(?:\.\d+)?)px$/.exec(value);
  if (px) return Number(px[1]);
  const minmax = /^minmax\(\s*([^,]+?)\s*,\s*(.+?)\s*\)$/.exec(value);
  if (minmax) {
    const fixed = /^(\d+(?:\.\d+)?)px$/.exec(minmax[1] ?? "");
    if (fixed) return Number(fixed[1]);
    const flex = /^(\d+(?:\.\d+)?)fr$/.exec(minmax[2] ?? "");
    return FLEX_TRACK_MIN * (flex ? Number(flex[1]) : 1);
  }
  const flex = /^(\d+(?:\.\d+)?)fr$/.exec(value);
  return flex ? FLEX_TRACK_MIN * Number(flex[1]) : 0;
}

function templateMinWidth(template: string): number {
  const tracks = template.trim().split(/\s+/).filter(Boolean);
  if (tracks.length === 0) return 0;
  return (
    tracks.reduce((total, track) => total + trackMinWidth(track), 0) +
    ROW_GAP * Math.max(0, tracks.length - 1) +
    ROW_PADDING_X * 2
  );
}

/*
 * Registered once at module scope because TanStack keys its row-model cache on
 * the feature object: rebuilding it per render would rebuild every model.
 */
const TABLE_FEATURES = tableFeatures({
  rowSortingFeature,
  columnVisibilityFeature,
  sortedRowModel: createSortedRowModel(),
});

type TableFeatures = typeof TABLE_FEATURES;

/*
 * `header` is deliberately re-rendered from the column config below, but
 * TanStack still needs a template here for its own header model. A function is
 * the only shape v9 accepts for rich header content.
 */
function toColumnDef<T extends RowData>(column: DataTableColumn<T>): ColumnDef<TableFeatures, T> {
  const shared = {
    id: column.id,
    header: () => column.header,
    cell: ({ row }: CellContext<TableFeatures, T>) => column.cell(row.original, row.index),
    enableSorting: column.sortable === true,
    enableHiding: true,
  };
  if (column.sortValue) {
    return {
      ...shared,
      accessorFn: (row: T, index: number) => column.sortValue?.(row, index),
      // Passed directly rather than named: v9 only allows names registered on
      // the feature object, and a direct comparator needs no registry.
      sortFn: sortFn_basic,
    };
  }
  return shared;
}

const SORT_INDICATOR = {
  asc: ArrowUp,
  desc: ArrowDown,
  none: ChevronsUpDown,
} as const;

function SortIndicator({ direction }: { direction: "asc" | "desc" | null }) {
  const Icon = SORT_INDICATOR[direction ?? "none"];
  return (
    <Icon
      aria-hidden="true"
      strokeWidth={2}
      className={cn("size-3 shrink-0", direction ? "text-foreground" : "text-faint")}
    />
  );
}

export function DataTable<T extends RowData>({
  columns,
  rows,
  getRowId,
  rowHeight,
  density = "compact",
  selectedId = null,
  onRowClick,
  empty,
  className,
  ariaLabel,
  sort,
  onSortChange,
  columnVisibility,
  onColumnVisibilityChange,
}: DataTableProps<T>) {
  const rootRef = React.useRef<HTMLDivElement>(null);
  // The one scroll container: the header and the virtual window scroll together
  // horizontally, and the virtualizer windows against the same element.
  const scrollRef = React.useRef<HTMLDivElement>(null);
  const gridId = React.useId().replace(/[^a-zA-Z0-9_-]/g, "");
  const [activeIndex, setActiveIndex] = React.useState(0);
  const [focused, setFocused] = React.useState(false);

  const tableColumns = React.useMemo(() => columns.map(toColumnDef), [columns]);
  const columnById = React.useMemo(
    () => new Map(columns.map((column) => [column.id, column])),
    [columns],
  );

  const rowHeightPx = rowHeight ?? DENSITY_ROW_HEIGHT[density];
  const sortingControlled = sort !== undefined;
  const visibilityControlled = columnVisibility !== undefined;

  // Page state usually arrives as a fresh object on every render (the URL is
  // parsed per render). Memoise by value, not reference, so a rerender does not
  // invalidate TanStack's sorted row-model cache.
  const sortColumnId = sort?.columnId ?? null;
  const sortDirection = sort?.direction ?? null;
  const sortingState = React.useMemo<SortingState>(
    () => (sortColumnId ? [{ id: sortColumnId, desc: sortDirection === "desc" }] : []),
    [sortColumnId, sortDirection],
  );

  const handleSortingChange = React.useCallback<OnChangeFn<SortingState>>(
    (updater) => {
      const next = functionalUpdate(updater, sortingState);
      const first = next[0];
      onSortChange?.(first ? { columnId: first.id, direction: first.desc ? "desc" : "asc" } : null);
    },
    [onSortChange, sortingState],
  );

  /*
   * Uncontrolled visibility starts from the declarative `hidden` flags; once the
   * page passes `columnVisibility`, this callback is what makes the map
   * round-trip through the URL.
   */
  const handleVisibilityChange = React.useCallback<OnChangeFn<ColumnVisibilityState>>(
    (updater) => {
      onColumnVisibilityChange?.(functionalUpdate(updater, columnVisibility ?? {}));
    },
    [columnVisibility, onColumnVisibilityChange],
  );

  const initialState = React.useMemo(
    () => ({ columnVisibility: initialColumnVisibility(columns) }),
    [columns],
  );
  const controlledState = React.useMemo(
    () => ({
      ...(sortingControlled ? { sorting: sortingState } : {}),
      ...(visibilityControlled && columnVisibility ? { columnVisibility } : {}),
    }),
    [sortingControlled, sortingState, visibilityControlled, columnVisibility],
  );

  const table = useTable({
    features: TABLE_FEATURES,
    columns: tableColumns,
    data: rows,
    getRowId: (row, index) => getRowId(row, index),
    initialState,
    ...(sortingControlled || visibilityControlled ? { state: controlledState } : {}),
    ...(sortingControlled && onSortChange ? { onSortingChange: handleSortingChange } : {}),
    ...(visibilityControlled && onColumnVisibilityChange
      ? { onColumnVisibilityChange: handleVisibilityChange }
      : {}),
  });

  const rowModel = table.getRowModel().rows;
  const rowVirtualizer = useVirtualizer({
    count: rowModel.length,
    getScrollElement: () => scrollRef.current,
    estimateSize: () => rowHeightPx,
    // Until the element is measured, assume a table-height viewport; without
    // it the first paint would show the header and an empty body.
    initialRect: { width: 0, height: 600 },
    overscan: OVERSCAN,
    getItemKey: (index) => rowModel[index]?.id ?? index,
  });

  // The virtualizer caches measurements against the estimate it was built with;
  // a density switch changes only that number, so it has to be told to remeasure.
  React.useEffect(() => {
    rowVirtualizer.measure();
  }, [rowHeightPx, rowVirtualizer]);

  const selectedIndex = React.useMemo(
    () => (selectedId == null ? -1 : rowModel.findIndex((row) => row.id === selectedId)),
    [rowModel, selectedId],
  );

  // Keep the keyboard cursor on the selection, including when the selection was
  // restored from the URL before the table had rendered.
  React.useEffect(() => {
    if (selectedIndex < 0) return;
    setActiveIndex(selectedIndex);
    rowVirtualizer.scrollToIndex(selectedIndex, { align: "auto" });
  }, [selectedIndex, rowVirtualizer]);

  const rowCount = rowModel.length;
  const activeRowIndex = clampRowIndex(activeIndex, rowCount);

  const activateRow = (index: number) => {
    const row = rowModel[index];
    if (!row || !onRowClick) return;
    onRowClick(row.original, row.index);
  };

  const handleKeyDown = (event: React.KeyboardEvent<HTMLDivElement>) => {
    // Roving tabindex: the grid itself is the only tab stop in the body, so a
    // key from a header sort button belongs to that button, not to the grid.
    if (event.target !== event.currentTarget) return;
    // The command palette owns Cmd/Ctrl-K and the browser owns Alt chords.
    if (event.metaKey || event.ctrlKey || event.altKey) return;
    if (event.key === "Enter") {
      if (activeRowIndex < 0 || !onRowClick) return;
      event.preventDefault();
      activateRow(activeRowIndex);
      return;
    }
    const viewport = scrollRef.current?.clientHeight ?? rowHeightPx * 10;
    const pageSize = Math.max(1, Math.floor(viewport / rowHeightPx));
    const next = nextRowIndex(event.key, activeRowIndex, rowCount, pageSize);
    if (next === null) return;
    event.preventDefault();
    setActiveIndex(next);
    rowVirtualizer.scrollToIndex(next, { align: "auto" });
  };

  const headers = table.getHeaderGroups()[0]?.headers ?? [];
  const gridTemplate = headers
    .map((header) => columnById.get(header.column.id)?.width ?? "minmax(0, 1fr)")
    .join(" ");
  const gridMinWidth = React.useMemo(() => templateMinWidth(gridTemplate), [gridTemplate]);

  const virtualItems = rowVirtualizer.getVirtualItems();
  // The active row can be scrolled out of the window; referencing an id that is
  // no longer mounted would be a dangling `aria-activedescendant`.
  const activeRowRendered = virtualItems.some((item) => item.index === activeRowIndex);
  const activeDescendant =
    focused && activeRowIndex >= 0 && activeRowRendered ? `${gridId}-row-${activeRowIndex}` : undefined;

  /*
   * One header element, rendered in both the populated and the empty branch.
   * It is `sticky top-0` inside the horizontal scroller: the header and the
   * rows share one scroll container, so a wide table never drags its column
   * labels out of line with its cells.
   */
  const headerRow = (
    <div
      role="row"
      aria-rowindex={1}
      className="sticky top-0 z-10 grid shrink-0 items-center gap-3 border-b border-border-subtle bg-secondary px-3 text-label font-semibold tracking-[0.08em] text-faint uppercase"
      style={{ gridTemplateColumns: gridTemplate, height: HEADER_HEIGHT }}
    >
      {headers.map((header, headerIndex) => {
        const column = columnById.get(header.column.id);
        if (!column) return null;
        const sorted = sort?.columnId === column.id ? sort.direction : null;
        const canSort = column.sortable === true && Boolean(onSortChange);
        return (
          <div
            key={column.id}
            role="columnheader"
            aria-colindex={headerIndex + 1}
            aria-sort={column.sortable ? (sorted === "asc" ? "ascending" : sorted === "desc" ? "descending" : "none") : undefined}
            className={cn("min-w-0", column.align === "right" && "text-right", column.headerClassName)}
          >
            {canSort ? (
              <button
                type="button"
                onClick={() => onSortChange?.(toggleSort(sort ?? null, column.id))}
                className={cn(
                  "inline-flex w-full cursor-pointer items-center gap-1 rounded-xs text-left outline-none focus-visible:ring-2 focus-visible:ring-ring",
                  column.align === "right" && "justify-end",
                )}
              >
                <span className="truncate">{column.header}</span>
                <SortIndicator direction={sorted} />
              </button>
            ) : (
              <span className="block truncate">{column.header}</span>
            )}
          </div>
        );
      })}
    </div>
  );

  return (
    <div
      ref={rootRef}
      role="grid"
      aria-label={ariaLabel}
      aria-rowcount={rowCount + 1}
      aria-colcount={headers.length}
      aria-activedescendant={activeDescendant}
      tabIndex={rowCount > 0 ? 0 : undefined}
      onKeyDown={handleKeyDown}
      onFocus={(event) => setFocused(event.target === event.currentTarget)}
      onBlur={(event) => {
        if (!event.currentTarget.contains(event.relatedTarget as Node | null)) setFocused(false);
      }}
      className={cn(
        "flex min-h-0 min-w-0 flex-col overflow-hidden rounded-lg border border-border-subtle bg-card outline-none",
        className,
      )}
    >
      {rowCount === 0 ? (
        <>
          {/* The empty state is deliberately outside the scroller: a table with
              no rows has nothing to scroll sideways, and the message should not
              be dragged off-screen by the header's own width. */}
          <div className="shrink-0 overflow-x-auto">{headerRow}</div>
          {empty ? <div className="min-h-0 flex-1 overflow-y-auto p-8">{empty}</div> : null}
        </>
      ) : (
        <div ref={scrollRef} className="min-h-0 flex-1 overflow-auto">
          <div className="flex min-h-full flex-col" style={{ minWidth: gridMinWidth }}>
            {headerRow}
            <div role="rowgroup" style={{ height: rowVirtualizer.getTotalSize(), position: "relative" }}>
              {virtualItems.map((virtualRow) => {
                const row = rowModel[virtualRow.index];
                if (!row) return null;
                const selected = selectedId != null && row.id === selectedId;
                const active = focused && virtualRow.index === activeRowIndex;
                return (
                  <div
                    key={row.id}
                    id={`${gridId}-row-${virtualRow.index}`}
                    role="row"
                    aria-rowindex={virtualRow.index + 2}
                    aria-selected={selected}
                    onClick={
                      onRowClick
                        ? () => {
                            setActiveIndex(virtualRow.index);
                            rootRef.current?.focus({ preventScroll: true });
                            onRowClick(row.original, row.index);
                          }
                        : undefined
                    }
                    className={cn(
                      "absolute inset-x-0 top-0 grid items-center gap-3 border-b border-border-subtle px-3 text-sm",
                      onRowClick && "cursor-pointer",
                      selected ? "bg-accent" : active ? "bg-accent/60" : "hover:bg-accent/60",
                      active && "ring-2 ring-ring ring-inset",
                    )}
                    style={{
                      gridTemplateColumns: gridTemplate,
                      height: rowHeightPx,
                      transform: `translateY(${virtualRow.start}px)`,
                    }}
                  >
                    {row.getVisibleCells().map((cell, cellIndex) => {
                      const column = columnById.get(cell.column.id);
                      return (
                        <div
                          key={cell.id}
                          role="gridcell"
                          aria-colindex={cellIndex + 1}
                          className={cn(
                            "min-w-0 truncate",
                            column?.align === "right" && "text-right",
                            column?.cellClassName ?? column?.className,
                          )}
                        >
                          <table.FlexRender cell={cell} />
                        </div>
                      );
                    })}
                  </div>
                );
              })}
            </div>
          </div>
        </div>
      )}
    </div>
  );
}
