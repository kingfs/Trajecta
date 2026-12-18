import type { ReactNode } from "react";
import { formatCount } from "../../lib/monitor";
import { displayValue, MASK_COLUMNS, type MaskRow } from "./maskModel";

/*
 * The mask audit table. Masked is the default and the only unconditional
 * rendering; a reveal control is injected by the page when Task 3.34 wires the
 * audit trail, so this component cannot leak a value on its own.
 */
export function CredentialMaskTable({
  rows,
  revealed = false,
  onReveal,
  empty,
}: {
  rows: readonly MaskRow[];
  revealed?: boolean;
  onReveal?: () => void;
  empty?: ReactNode;
}) {
  if (rows.length === 0) {
    return <>{empty ?? null}</>;
  }
  return (
    <div data-slot="mask-table" data-columns={MASK_COLUMNS.length} className="grid">
      {rows.map((row) => (
        <article
          key={row.key}
          data-slot="mask-row"
          className="grid grid-cols-[minmax(0,1fr)_auto] gap-x-3 gap-y-1 border-b border-border-subtle px-3 py-2 last:border-b-0 md:grid-cols-[1fr_1.4fr_0.6fr_1fr]"
        >
          <span className="truncate text-xs text-muted-foreground">{row.rule}</span>
          <span className="min-w-0 truncate font-mono text-xs text-foreground" title="masked value">
            {displayValue(row, revealed)}
          </span>
          <span className="text-xs tabular-nums text-muted-foreground">{formatCount(row.count)}</span>
          <span className="hidden truncate text-xs text-muted-foreground md:block">{row.last_seen ?? "—"}</span>
        </article>
      ))}
      {onReveal && !revealed ? (
        <button type="button" className="justify-self-start px-3 py-2 text-xs font-medium text-brand-strong" onClick={onReveal}>
          reveal
        </button>
      ) : null}
    </div>
  );
}
