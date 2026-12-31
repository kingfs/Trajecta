import {
  type ColumnDef,
  type ColumnVisibilityState,
  columnVisibilityFeature,
  createSortedRowModel,
  functionalUpdate,
  type RowData,
  type RowSelectionState,
  rowSelectionFeature,
  rowSortingFeature,
  type SortingState,
  tableFeatures,
  type Updater,
  useTable,
} from "@tanstack/react-table";
import { ArrowDown, ArrowUp, ArrowUpDown, Columns3 } from "lucide-react";
import { type KeyboardEvent, type MouseEvent, type ReactNode, useCallback, useEffect, useMemo, useState } from "react";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import {
  DropdownMenu,
  DropdownMenuCheckboxItem,
  DropdownMenuContent,
  DropdownMenuLabel,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { useI18n } from "@/lib/i18n";
import { cn } from "@/lib/utils";
import { EmptyState } from "./empty-state";
import { ErrorState } from "./error-state";
import { SkeletonTable } from "./skeleton";

/*
 * The one table.
 *
 * The console's lists are `div` grids with no table semantics: a screen reader
 * reads each row as an unrelated run of strings, there is no header to sort by,
 * no way to hide a column, and every list re-implements its loading, error and
 * empty states slightly differently. This component is what they become.
 *
 * TanStack Table v9 owns the three pieces of state a table has - sorting,
 * column visibility, row selection - and the sorted row model. The markup is
 * ours, because the semantics are ours: real `<table>` parts, `aria-sort` on
 * the sorted column, a tri-state header checkbox, and rows that are focusable
 * only when they are activatable.
 *
 * Sorting applies to the rows on screen. None of the list endpoints accepts a
 * sort parameter, and inventing one is a backend change; a header that sorts
 * the current page is honest about that, which is what the tooltip says.
 *
 * The header is not sticky. The table sits in a horizontally scrollable
 * wrapper so a wide table cannot widen the page, and `position: sticky` inside
 * a scroll container sticks to that container - which never scrolls vertically
 * - instead of to the viewport. A sticky header needs a table that owns its
 * vertical scrolling, which is the virtualised variant, not this one.
 */
export type DataTableColumn<T> = {
  id: string;
  header: ReactNode;
  cell: (row: T) => ReactNode;
  /** Enables the header sort control. The sort applies to the rows on screen only. */
  sortValue?: (row: T) => string | number | null | undefined;
  align?: "start" | "end";
  /** Hidden until the column menu turns it on. */
  hidden?: boolean;
  /** Not offered in the column menu (a selection or actions column). */
  fixed?: boolean;
  className?: string;
};

export type DataTableProps<T> = {
  /** Stable name; column visibility and density are persisted under `trajecta.monitor.table.<name>`. */
  name: string;
  /** Pass a memoised array: a new identity on every render rebuilds the row model. */
  rows: T[];
  columns: DataTableColumn<T>[];
  getRowId: (row: T) => string;
  /** Accessible name of the table. */
  label: string;
  /** Click / Enter / Space on the row itself. Rows become focusable when this is set. */
  onRowClick?: (row: T) => void;
  /** Controlled selection. Omit to disable selection. */
  selection?: { selected: string[]; onChange: (ids: string[]) => void };
  /** Rendered in the toolbar while a selection exists. */
  bulkActions?: (selectedIds: string[]) => ReactNode;
  /** Extra controls on the right of the toolbar. */
  toolbar?: ReactNode;
  loading?: boolean;
  error?: string | null;
  onRetry?: () => void;
  empty?: ReactNode;
  /**
   * Below the 900px design-system breakpoint the table becomes these stacked
   * cards instead of a horizontally scrolling grid. The hook is the row's
   * whole content, so a page can choose the two lines it shows on a phone.
   */
  renderMobileRow?: (row: T) => ReactNode;
  /** Footer pagination, composed by the page (`DataPagination`); the table owns the slot. */
  pagination?: ReactNode;
  /** Draw the table's own rounded card frame (for tables placed inside a panel body). */
  framed?: boolean;
  className?: string;
};

type Density = "comfortable" | "compact";
type TablePrefs = { visibility: ColumnVisibilityState; density: Density };

const features = tableFeatures({
  rowSortingFeature,
  columnVisibilityFeature,
  rowSelectionFeature,
  sortedRowModel: createSortedRowModel(),
});
type Features = typeof features;

const EMPTY_SELECTION: string[] = [];

function prefsKey(name: string) {
  return `trajecta.monitor.table.${name}`;
}

function readPrefs(name: string): TablePrefs {
  const fallback: TablePrefs = { visibility: {}, density: "comfortable" };
  try {
    const raw = window.localStorage.getItem(prefsKey(name));
    if (!raw) {
      return fallback;
    }
    const parsed = JSON.parse(raw) as Partial<TablePrefs> | null;
    return {
      visibility: parsed?.visibility && typeof parsed.visibility === "object" ? parsed.visibility : {},
      density: parsed?.density === "compact" ? "compact" : "comfortable",
    };
  } catch {
    // Private mode, a full quota or a corrupted value: the table works without
    // preferences rather than not at all.
    return fallback;
  }
}

function writePrefs(name: string, prefs: TablePrefs) {
  try {
    window.localStorage.setItem(prefsKey(name), JSON.stringify(prefs));
  } catch {
    // See readPrefs.
  }
}

type SortValue = string | number | null | undefined;

function compareSortValues(a: SortValue, b: SortValue): number {
  const missing = (value: SortValue) => value === null || value === undefined || value === "";
  // A row with no value for the column sorts last in ascending order, so the
  // rows that do have one are the first thing a reader sees.
  if (missing(a) && missing(b)) {
    return 0;
  }
  if (missing(a)) {
    return 1;
  }
  if (missing(b)) {
    return -1;
  }
  if (typeof a === "number" && typeof b === "number") {
    return a - b;
  }
  return String(a).localeCompare(String(b), undefined, { numeric: true, sensitivity: "base" });
}

// A click inside a control belongs to that control. Without this a row whose
// first cell is a link would navigate twice: once through the link and once
// through the row.
function isInteractiveTarget(target: EventTarget | null) {
  return (
    target instanceof Element &&
    target.closest(
      "a, button, input, select, textarea, [role='button'], [role='menuitem'], [role='checkbox'], [role='radio'], [role='switch']",
    ) !== null
  );
}

export function DataTable<T extends RowData>({
  name,
  rows,
  columns,
  getRowId,
  label,
  onRowClick,
  selection,
  bulkActions,
  toolbar,
  loading = false,
  error,
  onRetry,
  empty,
  renderMobileRow,
  pagination,
  framed = false,
  className,
}: DataTableProps<T>) {
  const { t } = useI18n();
  const [sorting, setSorting] = useState<SortingState>([]);
  const [prefs, setPrefs] = useState<TablePrefs>(() => readPrefs(name));
  const selectedIds = selection?.selected ?? EMPTY_SELECTION;

  useEffect(() => {
    writePrefs(name, prefs);
  }, [name, prefs]);

  const columnDefs = useMemo<ColumnDef<Features, T>[]>(
    () =>
      columns.map((column) => {
        const sortValue = column.sortValue;
        return {
          id: column.id,
          accessorFn: (row: T) => row,
          enableSorting: Boolean(sortValue),
          sortFn: sortValue ? (rowA, rowB) => compareSortValues(sortValue(rowA.original), sortValue(rowB.original)) : undefined,
        };
      }),
    [columns],
  );

  // A column the reader has never touched follows its `hidden` default; the
  // stored preferences only carry the columns they have an opinion about.
  const columnVisibility = useMemo<ColumnVisibilityState>(
    () => Object.fromEntries(columns.map((column) => [column.id, prefs.visibility[column.id] ?? !column.hidden])),
    [columns, prefs.visibility],
  );
  const rowSelection = useMemo<RowSelectionState>(() => Object.fromEntries(selectedIds.map((id) => [id, true])), [selectedIds]);

  const onColumnVisibilityChange = useCallback(
    (updater: Updater<ColumnVisibilityState>) => {
      setPrefs((current) => ({ ...current, visibility: functionalUpdate(updater, columnVisibility) }));
    },
    [columnVisibility],
  );
  const onRowSelectionChange = useCallback(
    (updater: Updater<RowSelectionState>) => {
      if (!selection) {
        return;
      }
      const next = functionalUpdate(updater, rowSelection);
      // Row order, not click order: the ids a bulk action receives match what
      // the reader sees from top to bottom.
      selection.onChange(rows.filter((row) => next[getRowId(row)]).map(getRowId));
    },
    [getRowId, rowSelection, rows, selection],
  );

  const table = useTable({
    features,
    columns: columnDefs,
    data: rows,
    getRowId,
    state: { sorting, columnVisibility, rowSelection },
    onSortingChange: setSorting,
    onColumnVisibilityChange,
    onRowSelectionChange,
  });

  const toggleSort = (columnId: string) => {
    setSorting((current) => {
      const active = current[0];
      if (!active || active.id !== columnId) {
        return [{ id: columnId, desc: false }];
      }
      return active.desc ? [] : [{ id: columnId, desc: true }];
    });
  };
  const sortDirection = (columnId: string) => {
    const active = sorting[0];
    return active?.id === columnId ? (active.desc ? "desc" : "asc") : false;
  };

  const onRowKeyDown = (event: KeyboardEvent<HTMLTableRowElement>, row: T) => {
    // A control inside the row handles its own keys; the row only reacts when
    // it is the element that has focus.
    if (event.target !== event.currentTarget) {
      return;
    }
    if (event.key === "Enter" || event.key === " ") {
      event.preventDefault();
      onRowClick?.(row);
      return;
    }
    if (event.key === "ArrowDown" || event.key === "ArrowUp") {
      event.preventDefault();
      const sibling = event.key === "ArrowDown" ? event.currentTarget.nextElementSibling : event.currentTarget.previousElementSibling;
      if (sibling instanceof HTMLElement) {
        sibling.focus();
      }
    }
  };
  const onRowClickHandler = (event: MouseEvent<HTMLTableRowElement>, row: T) => {
    if (!isInteractiveTarget(event.target)) {
      onRowClick?.(row);
    }
  };

  if (error && rows.length === 0) {
    return <ErrorState message={error} onRetry={onRetry} className={className} />;
  }
  if (loading && rows.length === 0) {
    return <SkeletonTable className={className} />;
  }
  if (rows.length === 0) {
    return <>{empty ?? <EmptyState title={t("common.empty")} className={className} />}</>;
  }

  const visibleColumns = columns.filter((column) => columnVisibility[column.id] !== false);
  const configurableColumns = columns.filter((column) => !column.fixed);
  const tableRows = table.getRowModel().rows;
  const selectedCount = selectedIds.length;
  const allSelected = table.getIsAllRowsSelected();
  const someSelected = table.getIsSomeRowsSelected();

  return (
    <div
      data-slot="data-table"
      className={cn("grid gap-0", framed && "overflow-hidden rounded-xl border border-border-subtle bg-card", className)}
    >
      {error ? <ErrorState message={error} onRetry={onRetry} className="m-3" /> : null}
      <div className={cn("flex flex-wrap items-center justify-end gap-2 px-3 py-2", framed && "border-b border-border-subtle")}>
        {selectedCount > 0 ? (
          <span className="mr-auto text-xs text-muted-foreground">{t("common.selectedCount", { count: selectedCount })}</span>
        ) : null}
        {selectedCount > 0 ? bulkActions?.(selectedIds) : null}
        {toolbar}
        <fieldset className="m-0 flex min-w-0 items-center rounded-md border border-border-subtle p-0.5">
          <legend className="sr-only">{t("common.density")}</legend>
          {(["comfortable", "compact"] as const).map((option) => (
            <Button
              key={option}
              variant="subtle"
              size="sm"
              aria-pressed={prefs.density === option}
              className={cn("h-7 px-2", prefs.density === option && "bg-accent text-foreground")}
              onClick={() => setPrefs((current) => ({ ...current, density: option }))}
            >
              {t(`common.density.${option}`)}
            </Button>
          ))}
        </fieldset>
        {configurableColumns.length > 0 ? (
          <DropdownMenu>
            <DropdownMenuTrigger asChild>
              <Button variant="default" size="sm">
                <Columns3 className="size-3.5" aria-hidden="true" />
                {t("common.columns")}
              </Button>
            </DropdownMenuTrigger>
            <DropdownMenuContent align="end">
              <DropdownMenuLabel>{t("common.columns")}</DropdownMenuLabel>
              <DropdownMenuSeparator />
              {configurableColumns.map((column) => (
                <DropdownMenuCheckboxItem
                  key={column.id}
                  checked={columnVisibility[column.id] !== false}
                  onCheckedChange={(checked) =>
                    setPrefs((current) => ({ ...current, visibility: { ...current.visibility, [column.id]: checked === true } }))
                  }
                >
                  {column.header}
                </DropdownMenuCheckboxItem>
              ))}
            </DropdownMenuContent>
          </DropdownMenu>
        ) : null}
      </div>
      {renderMobileRow ? (
        <div data-slot="data-table-mobile" className="grid gap-2 p-3 min-[901px]:hidden">
          {tableRows.map((row) => (
            <div key={row.id} data-slot="data-table-mobile-row">
              {renderMobileRow(row.original)}
            </div>
          ))}
        </div>
      ) : null}
      <Table
        aria-label={label}
        className={cn(prefs.density === "compact" && "[&_td]:py-1.5 [&_th]:h-8", renderMobileRow && "hidden min-[901px]:table")}
      >
        <TableHeader className="bg-secondary [&_tr]:hover:bg-transparent">
          <TableRow>
            {selection ? (
              <TableHead className="w-9">
                <Checkbox
                  checked={allSelected ? true : someSelected ? "indeterminate" : false}
                  onCheckedChange={(checked) => table.toggleAllRowsSelected(checked === true)}
                  aria-label={t("common.actions")}
                />
              </TableHead>
            ) : null}
            {visibleColumns.map((column) => {
              const direction = sortDirection(column.id);
              return (
                <TableHead
                  key={column.id}
                  aria-sort={
                    column.sortValue ? (direction === "asc" ? "ascending" : direction === "desc" ? "descending" : "none") : undefined
                  }
                  className={cn(column.align === "end" && "text-right", column.className)}
                >
                  {column.sortValue ? (
                    <button
                      type="button"
                      onClick={() => toggleSort(column.id)}
                      title={t("common.sortPageHint")}
                      className={cn(
                        "group -my-1 inline-flex cursor-pointer appearance-none items-center gap-1 rounded-sm border-0 bg-transparent p-1 font-sans text-inherit outline-none select-none hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring",
                        direction && "text-foreground",
                      )}
                    >
                      {column.header}
                      {direction === "asc" ? (
                        <ArrowUp className="size-3 text-brand-strong" aria-hidden="true" />
                      ) : direction === "desc" ? (
                        <ArrowDown className="size-3 text-brand-strong" aria-hidden="true" />
                      ) : (
                        <ArrowUpDown className="size-3 opacity-45 transition-opacity group-hover:opacity-100" aria-hidden="true" />
                      )}
                    </button>
                  ) : (
                    column.header
                  )}
                </TableHead>
              );
            })}
          </TableRow>
        </TableHeader>
        <TableBody>
          {tableRows.map((row) => (
            <TableRow
              key={row.id}
              data-state={row.getIsSelected() ? "selected" : undefined}
              tabIndex={onRowClick ? 0 : undefined}
              onClick={onRowClick ? (event) => onRowClickHandler(event, row.original) : undefined}
              onKeyDown={onRowClick ? (event) => onRowKeyDown(event, row.original) : undefined}
              className={cn(
                onRowClick && "cursor-pointer outline-none focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-inset",
              )}
            >
              {selection ? (
                <TableCell>
                  <Checkbox
                    checked={row.getIsSelected()}
                    onCheckedChange={(checked) => row.toggleSelected(checked === true)}
                    aria-label={getRowId(row.original)}
                  />
                </TableCell>
              ) : null}
              {visibleColumns.map((column) => (
                <TableCell key={column.id} className={cn(column.align === "end" && "text-right", column.className)}>
                  {column.cell(row.original)}
                </TableCell>
              ))}
            </TableRow>
          ))}
        </TableBody>
      </Table>
      {pagination ? (
        <div data-slot="data-table-pagination" className={cn(framed && "border-t border-border-subtle")}>
          {pagination}
        </div>
      ) : null}
    </div>
  );
}
