import { useState } from "react";
import { useNavigate } from "react-router-dom";
import { DataPagination } from "@/components/patterns/data-pagination";
import { TraceRow } from "@/entities/trace/TraceRow";
import type { TraceRowItem } from "@/entities/trace/traceRowModel";
import type { TraceListItem } from "@/lib/api/schemas";

const PAGE_SIZE = 20;

/*
 * The request sequence with pagination (Task 3.10). It renders the shared
 * TraceRow entity, so a session row and a trace row cannot drift apart; the
 * page slice keeps a long session from mounting every row at once.
 */
export function SessionTraces({ traces }: { traces: readonly TraceListItem[] }) {
  const navigate = useNavigate();
  const [page, setPage] = useState(0);
  const pages = Math.max(1, Math.ceil(traces.length / PAGE_SIZE));
  const current = Math.min(page, pages - 1);
  const start = current * PAGE_SIZE;
  const items = traces.slice(start, start + PAGE_SIZE);

  const open = (item: TraceRowItem) => {
    if (item.trace_id) {
      navigate(`/traces/${encodeURIComponent(item.trace_id)}`);
    }
  };

  return (
    <div data-slot="session-traces" className="flex flex-col gap-2">
      <div className="overflow-hidden rounded-lg border border-border-subtle bg-card">
        {items.map((trace) => (
          <TraceRow
            key={trace.id}
            item={{
              trace_id: trace.id,
              recorded_at: trace.recorded_at,
              model: trace.model,
              status_code: trace.status_code,
              session_id: trace.session_id,
              duration_ms: trace.duration_ms,
              total_tokens: trace.total_tokens,
              selected_upstream_id: trace.selected_upstream_id,
            }}
            onOpen={open}
          />
        ))}
      </div>
      {pages > 1 ? (
        <DataPagination page={current + 1} totalPages={pages} total={traces.length} onChange={(next) => setPage(next - 1)} />
      ) : null}
    </div>
  );
}
