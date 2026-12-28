import type { CSSProperties, ReactNode } from "react";
import { useMemo, useRef, useState } from "react";
import { EmptyState } from "@/components/patterns/empty-state";
import { FailureGroupRow, TRACE_TABLE_COLUMNS, TraceRow } from "@/entities/trace/TraceRow";
import {
  buildRequestRows,
  type FlatRequestRow,
  flattenRequestRows,
  TRACE_COLUMN_LABEL_KEYS,
  TRACE_COLUMNS,
  type TraceRowItem,
} from "@/entities/trace/traceRowModel";
import { useI18n } from "@/lib/i18n";
import { cn } from "@/lib/utils";
import { useVirtualRows, VIRTUAL_ROW_THRESHOLD } from "./useVirtualRows";

/*
 * The request list as the new console's table (PR #147): one header row in
 * seven columns and one responsive row per trace, with failure groups and
 * upstream child exchanges expanded into their own lines.
 *
 * Everything the old RequestList did stays: the all/failed filtering and
 * grouping, the expanded group children, upstream child rows, harness / audit /
 * premiew / metrics / route / session / trace / download entry points and the
 * `trace-table`, `trace-table-head` and `trace-row` hooks other pages style
 * against. Above `VIRTUAL_ROW_THRESHOLD` rendered lines the rows are windowed
 * so a long page cannot put thousands of nodes in the DOM; below it the table
 * renders every line exactly as before.
 *
 * The legacy class tokens (`trace-table`, `request-list`) stay on the root and
 * the header keeps `trace-table-head` because the overview's attention panels
 * and upstream detail strip the frame through those names.
 */
const LIST =
  "trace-table request-list @container grid grid-cols-1 min-w-0 gap-0 overflow-hidden rounded-xl border border-border-subtle bg-card";
const HEAD =
  "trace-table-head hidden items-center gap-x-2.5 gap-y-2.5 border-b border-border-subtle bg-secondary px-4 py-2.5 text-label font-semibold tracking-[0.08em] uppercase text-faint @min-[860px]:grid";

export type RequestsTableProps = {
  items: readonly TraceRowItem[];
  fromView?: string;
  fromSessionID?: string;
  focusFailures?: boolean;
  groupSessionFailures?: boolean;
  loading?: boolean;
  emptyAction?: ReactNode;
};

export function RequestsTable({
  items,
  fromView = "",
  fromSessionID = "",
  focusFailures = false,
  groupSessionFailures = false,
  loading = false,
  emptyAction,
}: RequestsTableProps) {
  const { t } = useI18n();
  const [expandedGroups, setExpandedGroups] = useState<Set<string>>(() => new Set());
  const rows = useMemo(() => buildRequestRows(items, groupSessionFailures), [items, groupSessionFailures]);
  const flat = useMemo(() => flattenRequestRows(rows, expandedGroups, fromView), [rows, expandedGroups, fromView]);
  const rowKeys = useMemo(() => flat.map((entry) => entry.key), [flat]);
  const scrollRef = useRef<HTMLDivElement>(null);
  const virtual = flat.length > VIRTUAL_ROW_THRESHOLD;
  const rowVirtualizer = useVirtualRows({
    count: flat.length,
    parentRef: scrollRef,
    estimateSize: 76,
    enabled: virtual,
    keys: rowKeys,
  });

  if (!items.length) {
    if (loading) {
      return null;
    }
    return <EmptyState title={t("requests.noFound")} detail={t("requests.noFoundDetail")} icon={undefined} action={emptyAction} />;
  }

  const toggleGroup = (key: string) => {
    setExpandedGroups((current) => {
      const next = new Set(current);
      if (next.has(key)) {
        next.delete(key);
      } else {
        next.add(key);
      }
      return next;
    });
  };

  const renderRow = (entry: FlatRequestRow) => {
    if (entry.kind === "group") {
      return <FailureGroupRow key={entry.key} group={entry.group} isOpen={entry.isOpen} onToggle={() => toggleGroup(entry.key)} />;
    }
    return (
      <TraceRow
        key={entry.key}
        item={entry.item}
        fromView={fromView}
        fromSessionID={fromSessionID}
        focusFailures={focusFailures}
        groupedChild={entry.groupedChild}
        childRole={entry.childRole}
      />
    );
  };

  const virtualStyle = (start: number): CSSProperties => ({
    position: "absolute",
    top: 0,
    left: 0,
    width: "100%",
    transform: `translateY(${start}px)`,
  });

  return (
    // The action column needs a fixed width, set as a CSS variable on the
    // table, so the header and every row share the same grid tracks. With an
    // `auto` track the header measured its text while rows measured their
    // buttons, which shifted every upstream cell by 24-36px.
    <div className={cn(LIST, fromSessionID ? "[--trace-actions-w:120px]" : "[--trace-actions-w:80px]")} data-slot="requests-table">
      <div ref={scrollRef} className={virtual ? "request-list-scroll min-w-0 max-h-[70vh] overflow-auto" : "min-w-0"}>
        <div data-slot="requests-table-head" className={cn(HEAD, TRACE_TABLE_COLUMNS, virtual && "sticky top-0 z-10")} aria-hidden="true">
          {TRACE_COLUMNS.map((column) => (
            // The action buttons are centered in their track, so their label is
            // centered too; every other label starts at the track edge.
            <span key={column} className={column === "actions" ? "text-center" : undefined}>
              {t(TRACE_COLUMN_LABEL_KEYS[column])}
            </span>
          ))}
        </div>
        {virtual ? (
          <div className="relative min-w-0" style={{ height: rowVirtualizer.getTotalSize() }}>
            {rowVirtualizer.getVirtualItems().map((virtualRow) => {
              const entry = flat[virtualRow.index];
              if (!entry) {
                return null;
              }
              const position = virtualStyle(virtualRow.start);
              if (entry.kind === "group") {
                return (
                  <FailureGroupRow
                    key={entry.key}
                    group={entry.group}
                    isOpen={entry.isOpen}
                    onToggle={() => toggleGroup(entry.key)}
                    articleRef={rowVirtualizer.measureElement}
                    style={position}
                    dataIndex={virtualRow.index}
                  />
                );
              }
              return (
                <TraceRow
                  key={entry.key}
                  item={entry.item}
                  fromView={fromView}
                  fromSessionID={fromSessionID}
                  focusFailures={focusFailures}
                  groupedChild={entry.groupedChild}
                  childRole={entry.childRole}
                  articleRef={rowVirtualizer.measureElement}
                  style={position}
                  dataIndex={virtualRow.index}
                />
              );
            })}
          </div>
        ) : (
          <div className="min-w-0">{flat.map((entry) => renderRow(entry))}</div>
        )}
      </div>
    </div>
  );
}
