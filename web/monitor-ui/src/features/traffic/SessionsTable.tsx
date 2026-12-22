import type { CSSProperties, ReactNode } from "react";
import { useMemo, useRef } from "react";
import { EmptyState } from "@/components/patterns/empty-state";
import { SESSION_TABLE_COLUMNS, SessionRow } from "@/entities/session/SessionRow";
import { SESSION_COLUMN_LABEL_KEYS, SESSION_COLUMNS, type SessionRowItem } from "@/entities/session/sessionRowModel";
import { useI18n } from "@/lib/i18n";
import { cn } from "@/lib/utils";
import { useVirtualRows, VIRTUAL_ROW_THRESHOLD } from "./useVirtualRows";

/*
 * The session list as the new console's table (PR #147): one header row, one
 * responsive row per session and the same windowed rendering as the request
 * table above `VIRTUAL_ROW_THRESHOLD` lines.
 *
 * The legacy `session-table` / `session-table-head` / `session-row` hooks stay
 * on their elements because the smoke suite queries them. Pagination stays in
 * the panel header (with the page-number field the old list had) so the URL
 * page parameter keeps behaving exactly as before.
 */
const LIST = "session-table @container grid grid-cols-1 min-w-0 gap-0 overflow-hidden rounded-xl border border-border-subtle bg-card";
const HEAD =
  "session-table-head hidden items-center gap-2.5 border-b border-border-subtle bg-secondary px-4 py-2.5 text-label font-semibold tracking-[0.08em] uppercase text-faint @min-[760px]:grid";

export type SessionsTableProps = {
  items: readonly SessionRowItem[];
  loading?: boolean;
  emptyAction?: ReactNode;
};

export function SessionsTable({ items, loading = false, emptyAction }: SessionsTableProps) {
  const { t } = useI18n();
  const scrollRef = useRef<HTMLDivElement>(null);
  const rowKeys = useMemo(() => items.map((item) => item.session_id), [items]);
  const virtual = items.length > VIRTUAL_ROW_THRESHOLD;
  const rowVirtualizer = useVirtualRows({
    count: items.length,
    parentRef: scrollRef,
    estimateSize: 76,
    enabled: virtual,
    keys: rowKeys,
  });

  if (!items.length) {
    if (loading) {
      return null;
    }
    return <EmptyState title={t("sessions.noFound")} detail={t("sessions.noFoundDetail")} icon={undefined} action={emptyAction} />;
  }

  const virtualStyle = (start: number): CSSProperties => ({
    position: "absolute",
    top: 0,
    left: 0,
    width: "100%",
    transform: `translateY(${start}px)`,
  });

  return (
    <div className={LIST} data-slot="sessions-table">
      <div ref={scrollRef} className={virtual ? "session-list-scroll min-w-0 max-h-[70vh] overflow-auto" : "min-w-0"}>
        <div data-slot="sessions-table-head" className={cn(HEAD, SESSION_TABLE_COLUMNS, virtual && "sticky top-0 z-10")} aria-hidden="true">
          {SESSION_COLUMNS.map((column) => (
            <span key={column}>{t(SESSION_COLUMN_LABEL_KEYS[column])}</span>
          ))}
        </div>
        {virtual ? (
          <div className="relative min-w-0" style={{ height: rowVirtualizer.getTotalSize() }}>
            {rowVirtualizer.getVirtualItems().map((virtualRow) => {
              const item = items[virtualRow.index];
              if (!item) {
                return null;
              }
              return (
                <SessionRow
                  key={item.session_id}
                  item={item}
                  articleRef={rowVirtualizer.measureElement}
                  style={virtualStyle(virtualRow.start)}
                  dataIndex={virtualRow.index}
                />
              );
            })}
          </div>
        ) : (
          <div className="min-w-0">
            {items.map((item) => (
              <SessionRow key={item.session_id} item={item} />
            ))}
          </div>
        )}
      </div>
    </div>
  );
}
