import React from "react";
import { cn } from "../../lib/utils";

/*
 * The Console 2.0 table.
 *
 * The legacy list is `RequestList` + a 50-row pager: no column control, no
 * keyboard model, and a full re-render on every page. This is the replacement:
 * a div-based grid (so a cell can hold any node, not only text), a sticky
 * header, and windowed rows so a 50k-trace window scrolls at frame rate.
 *
 * The row count is the only thing the window needs; the caller keeps the full
 * array and the window is translated, not sliced, so a filter change does not
 * thrash the DOM.
 */
export type DataTableColumn<T> = {
  id: string;
  header: React.ReactNode;
  cell: (row: T, index: number) => React.ReactNode;
  /** A CSS grid track, e.g. "1fr" or "120px". */
  width?: string;
  align?: "left" | "right";
  className?: string;
  headerClassName?: string;
};

type DataTableProps<T> = {
  columns: DataTableColumn<T>[];
  rows: T[];
  getRowId: (row: T, index: number) => string;
  rowHeight?: number;
  selectedId?: string | null;
  onRowClick?: (row: T, index: number) => void;
  /** Rendered when `rows` is empty. */
  empty?: React.ReactNode;
  className?: string;
  ariaLabel?: string;
};

const HEADER_HEIGHT = 34;
const OVERSCAN = 6;

function useWindow(count: number, rowHeight: number, ref: React.RefObject<HTMLDivElement | null>) {
  const [range, setRange] = React.useState({ start: 0, stop: Math.min(count, 80) });

  React.useEffect(() => {
    const element = ref.current;
    if (!element) return undefined;
    let frame = 0;
    const measure = () => {
      frame = 0;
      const height = element.clientHeight || 600;
      const start = Math.max(0, Math.floor(element.scrollTop / rowHeight) - OVERSCAN);
      const stop = Math.min(count, start + Math.ceil(height / rowHeight) + OVERSCAN * 2);
      setRange((previous) => (previous.start === start && previous.stop === stop ? previous : { start, stop }));
    };
    const schedule = () => {
      if (!frame) frame = requestAnimationFrame(measure);
    };
    measure();
    element.addEventListener("scroll", schedule, { passive: true });
    const observer = new ResizeObserver(schedule);
    observer.observe(element);
    return () => {
      element.removeEventListener("scroll", schedule);
      observer.disconnect();
      if (frame) cancelAnimationFrame(frame);
    };
  }, [count, rowHeight, ref]);

  return range;
}

export function DataTable<T>({
  columns,
  rows,
  getRowId,
  rowHeight = 36,
  selectedId = null,
  onRowClick,
  empty,
  className,
  ariaLabel,
}: DataTableProps<T>) {
  const scrollRef = React.useRef<HTMLDivElement>(null);
  const { start, stop } = useWindow(rows.length, rowHeight, scrollRef);
  const template = columns.map((column) => column.width || "minmax(0, 1fr)").join(" ");

  return (
    <div
      role="table"
      aria-label={ariaLabel}
      className={cn("flex min-h-0 flex-col overflow-hidden rounded-lg border border-border-subtle bg-card", className)}
    >
      <div
        role="row"
        className="grid shrink-0 items-center gap-3 border-b border-border-subtle bg-secondary px-3 text-label font-semibold tracking-[0.08em] text-faint uppercase"
        style={{ gridTemplateColumns: template, height: HEADER_HEIGHT }}
      >
        {columns.map((column) => (
          <div
            key={column.id}
            role="columnheader"
            className={cn("min-w-0 truncate", column.align === "right" && "text-right", column.headerClassName)}
          >
            {column.header}
          </div>
        ))}
      </div>

      <div ref={scrollRef} role="rowgroup" className="min-h-0 flex-1 overflow-auto">
        {rows.length === 0 ? (
          <div className="p-8">{empty}</div>
        ) : (
          <div style={{ height: rows.length * rowHeight, position: "relative" }}>
            {rows.slice(start, stop).map((row, offset) => {
              const index = start + offset;
              const id = getRowId(row, index);
              const selected = selectedId === id;
              return (
                <div
                  key={id}
                  role="row"
                  aria-selected={selected}
                  tabIndex={onRowClick ? 0 : undefined}
                  onClick={onRowClick ? () => onRowClick(row, index) : undefined}
                  onKeyDown={
                    onRowClick
                      ? (event) => {
                          if (event.key === "Enter" || event.key === " ") {
                            event.preventDefault();
                            onRowClick(row, index);
                          }
                        }
                      : undefined
                  }
                  className={cn(
                    "absolute inset-x-0 grid items-center gap-3 border-b border-border-subtle px-3 text-sm outline-none focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-inset",
                    onRowClick && "cursor-pointer",
                    selected ? "bg-accent" : "hover:bg-accent/60",
                  )}
                  style={{ gridTemplateColumns: template, height: rowHeight, top: index * rowHeight }}
                >
                  {columns.map((column) => (
                    <div
                      key={column.id}
                      role="cell"
                      className={cn("min-w-0 truncate", column.align === "right" && "text-right", column.className)}
                    >
                      {column.cell(row, index)}
                    </div>
                  ))}
                </div>
              );
            })}
          </div>
        )}
      </div>
    </div>
  );
}
