import { Link } from "react-router-dom";
import { Badge } from "../../components/ui/badge";
import { formatDuration, formatTokenCount } from "../../lib/monitor";
import { mobileLines, sessionsPath, TRACE_COLUMNS, type TraceRowItem } from "./traceRowModel";

/*
 * One trace row. It renders data and reports a click; it never fetches, never
 * writes the URL and never decides freshness. Pages pass the row and an
 * `onOpen`; the row is the same seven columns on every list that shows traces.
 */
export function TraceRow({ item, onOpen }: { item: TraceRowItem; onOpen?: (item: TraceRowItem) => void }) {
  const [firstLine, secondLine] = mobileLines(item);
  const failed = Boolean(item.failure_reason) || (item.status_code ?? 0) >= 400;
  const tokens = item.total_tokens === undefined ? "—" : formatTokenCount(item.total_tokens);
  return (
    <article
      data-slot="trace-row"
      data-columns={TRACE_COLUMNS.length}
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
      className="grid cursor-pointer grid-cols-2 gap-2 border-b border-border-subtle px-4 py-3 outline-none last:border-b-0 hover:bg-accent/40 focus-visible:ring-2 focus-visible:ring-ring md:grid-cols-[1.2fr_1.4fr_1fr_1fr_0.8fr_1.2fr_auto] md:items-center"
    >
      {/* The desktop columns and the two mobile lines share one tree: the
          mobile-only line is a separate element so the desktop grid stays 7. */}
      <div className="min-w-0 md:contents">
        <span className="truncate text-xs text-muted-foreground tabular-nums" title={item.recorded_at}>
          {item.recorded_at ?? "—"}
        </span>
        <span className="flex min-w-0 items-center gap-2">
          <span className="truncate font-medium text-foreground">{item.model ?? "—"}</span>
          {failed ? <Badge variant="danger">{item.status_code ? `HTTP ${item.status_code}` : "failed"}</Badge> : null}
        </span>
        <span className="hidden truncate text-xs text-muted-foreground md:block">{item.session_id ?? "—"}</span>
        <span className="text-xs tabular-nums text-muted-foreground">
          {formatDuration(item.duration_ms)} · TTFT {formatDuration(item.ttft_ms)}
        </span>
        <span className="text-xs tabular-nums text-muted-foreground">{tokens}</span>
        <span className="hidden truncate text-xs text-muted-foreground md:block">
          {item.upstream_name || item.selected_upstream_id || "—"}
        </span>
      </div>
      <div className="col-span-2 flex items-center justify-between gap-2 md:col-span-1 md:justify-end">
        <span className="truncate text-xs text-muted-foreground md:hidden">{firstLine}</span>
        <span className="text-xs tabular-nums text-muted-foreground md:hidden">{secondLine}</span>
        {sessionsPath(item) ? (
          <Link
            to={sessionsPath(item)}
            className="text-xs font-medium text-brand-strong hover:underline"
            onClick={(event) => event.stopPropagation()}
          >
            session
          </Link>
        ) : null}
        <span className="text-xs text-muted-foreground tabular-nums">{tokens} tok</span>
      </div>
    </article>
  );
}
