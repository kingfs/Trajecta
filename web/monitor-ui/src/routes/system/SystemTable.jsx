import React from "react";
import { cn } from "../../lib/utils";

/*
 * The read-only table used by the system detail sheets.
 *
 * The panels are rendered inside an inspector sheet, so the width is bounded
 * and a wide table scrolls sideways rather than crushing its columns. A plain
 * semantic <table> is the right tool here: these are dense fixed rows of
 * numbers, they are never sorted or selected, and the data table's virtual
 * window would add a scroll container inside a scroll container.
 *
 * Columns are `{ key, label, align, mono, className, cell(row, index) }`. The
 * caller decides when there is nothing to render and shows an empty state
 * outside the table.
 */
export function SystemTable({ columns, rows, getRowId, ariaLabel, minWidth = "min-w-[560px]" }) {
  return (
    <div className="overflow-x-auto rounded-md border border-border-subtle">
      <table aria-label={ariaLabel} className={cn("w-full border-collapse text-sm", minWidth)}>
        <thead>
          <tr className="border-b border-border-subtle bg-secondary/50">
            {columns.map((column) => (
              <th
                key={column.key}
                scope="col"
                className={cn(
                  "h-9 px-3 text-left text-label font-semibold tracking-[0.08em] whitespace-nowrap text-faint uppercase",
                  column.align === "right" && "text-right",
                  column.className,
                )}
              >
                {column.label}
              </th>
            ))}
          </tr>
        </thead>
        <tbody>
          {rows.map((row, index) => (
            <tr key={getRowId ? getRowId(row, index) : index} className="h-9 border-b border-border-subtle last:border-b-0">
              {columns.map((column) => (
                <td
                  key={column.key}
                  className={cn(
                    "px-3 text-sm text-muted-foreground",
                    column.align === "right" && "text-right tabular-nums",
                    column.mono && "font-mono text-xs",
                    column.className,
                  )}
                >
                  {column.cell(row, index)}
                </td>
              ))}
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}
