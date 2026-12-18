import type { ReactNode } from "react";
import { formatCount } from "../../lib/monitor";
import { BREAKDOWN_COLUMNS, type BreakdownRow, breakdownMax, breakdownShare } from "./breakdownModel";

/*
 * A ranked list with a proportional bar. It renders the rows it is given and
 * nothing else: no fetch, no URL write, no search state. The pages that used to
 * each draw their own bar share this one.
 */
export function BreakdownTable({ rows, empty }: { rows: readonly BreakdownRow[]; empty?: ReactNode }) {
  if (rows.length === 0) {
    return <>{empty ?? null}</>;
  }
  const max = breakdownMax(rows);
  return (
    <div data-slot="breakdown-table" data-columns={BREAKDOWN_COLUMNS.length} className="grid gap-1.5">
      {rows.map((row) => {
        const percent = Math.round(breakdownShare(row.value, max) * 100);
        return (
          <div key={row.key} data-slot="breakdown-row" className="grid grid-cols-[minmax(0,1fr)_auto] items-center gap-x-3 gap-y-1">
            <span className="min-w-0 truncate text-sm text-foreground" title={row.label}>
              {row.label}
            </span>
            <span className="text-xs tabular-nums text-muted-foreground">{formatCount(row.value)}</span>
            <span aria-hidden="true" className="col-span-2 h-1.5 overflow-hidden rounded-pill bg-secondary" title={`${percent}%`}>
              <span className="block h-full rounded-pill bg-brand" style={{ width: `${percent}%` }} />
            </span>
            {row.detail ? <span className="col-span-2 truncate text-xs text-faint">{row.detail}</span> : null}
          </div>
        );
      })}
    </div>
  );
}
