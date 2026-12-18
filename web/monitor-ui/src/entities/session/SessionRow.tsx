import { Link } from "react-router-dom";
import { formatCount } from "../../lib/monitor";
import { SESSION_COLUMNS, type SessionRowItem, sessionMobileLines, sessionOpenPath } from "./sessionRowModel";

/*
 * One session row: identity, request count, health, tokens, open. Pure; the
 * page passes the item and receives the navigation.
 */
export function SessionRow({ item, onOpen }: { item: SessionRowItem; onOpen?: (item: SessionRowItem) => void }) {
  const [firstLine, secondLine] = sessionMobileLines(item);
  const path = sessionOpenPath(item);
  return (
    <article
      data-slot="session-row"
      data-columns={SESSION_COLUMNS.length}
      role={onOpen ? "button" : undefined}
      tabIndex={onOpen ? 0 : undefined}
      onClick={onOpen ? () => onOpen(item) : undefined}
      onKeyDown={
        onOpen
          ? (event) => {
              if (event.key === "Enter" || event.key === " ") {
                event.preventDefault();
                onOpen(item);
              }
            }
          : undefined
      }
      className="grid grid-cols-2 gap-2 border-b border-border-subtle px-4 py-3 outline-none last:border-b-0 hover:bg-accent/40 focus-visible:ring-2 focus-visible:ring-ring md:grid-cols-[1.6fr_0.7fr_0.8fr_0.8fr_auto] md:items-center"
    >
      <span className="hidden min-w-0 truncate font-medium text-foreground md:block">{item.session_id ?? "—"}</span>
      <span className="hidden text-xs tabular-nums text-muted-foreground md:block">{formatCount(item.request_count)}</span>
      <span className="hidden text-xs tabular-nums text-muted-foreground md:block">
        {item.success_rate !== undefined ? `${Math.round(item.success_rate * 100)}%` : "—"}
      </span>
      <span className="hidden text-xs tabular-nums text-muted-foreground md:block">{formatCount(item.total_tokens)}</span>
      <div className="col-span-2 flex items-center justify-between gap-2 md:col-span-1 md:justify-end">
        <span className="truncate text-xs text-muted-foreground md:hidden">{firstLine}</span>
        <span className="text-xs tabular-nums text-muted-foreground md:hidden">{secondLine}</span>
        {path ? (
          <Link to={path} className="text-xs font-medium text-brand-strong hover:underline" onClick={(event) => event.stopPropagation()}>
            open
          </Link>
        ) : null}
      </div>
    </article>
  );
}
