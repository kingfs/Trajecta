import { useRef } from "react";
import { useNavigate } from "react-router-dom";
import { EmptyState } from "@/components/patterns/empty-state";
import { TraceRow } from "@/entities/trace/TraceRow";
import { TRACE_COLUMNS, type TraceRowItem } from "@/entities/trace/traceRowModel";
import type { TraceListItem } from "@/lib/api/schemas";
import { useI18n } from "@/lib/i18n";
import { previewText } from "./preview";
import { useVirtualRows, VIRTUAL_ROW_THRESHOLD } from "./useVirtualRows";

/*
 * Requests as a table (Task 3.13): the seven columns are the shared
 * entities/trace/TraceRow desktop branch, so the list and the session request
 * sequence cannot drift. Every row is clickable; the action cell is the row's
 * own link to the session.
 */
const columnLabels: Record<(typeof TRACE_COLUMNS)[number], string> = {
  time: "common.time",
  model_status: "common.model",
  session: "common.session",
  latency: "common.latency",
  tokens: "common.tokens",
  route: "common.route",
  actions: "common.actions",
};

export function RequestsTable({
  items,
  loading,
  emptyAction,
}: {
  items: readonly TraceListItem[];
  loading?: boolean;
  emptyAction?: React.ReactNode;
}) {
  const { t } = useI18n();
  const navigate = useNavigate();
  const scrollRef = useRef<HTMLDivElement>(null);
  const virtual = items.length > VIRTUAL_ROW_THRESHOLD;
  const rowVirtualizer = useVirtualRows({ count: items.length, parentRef: scrollRef, estimateSize: 64, enabled: virtual });
  const open = (item: TraceRowItem) => {
    if (item.trace_id) {
      navigate(`/traces/${encodeURIComponent(item.trace_id)}`);
    }
  };
  return (
    <div data-slot="requests-table" className="overflow-hidden rounded-lg border border-border-subtle bg-card">
      <div
        data-slot="requests-table-head"
        aria-hidden="true"
        className="sticky top-0 z-(--z-sticky) hidden grid-cols-[1.1fr_1.3fr_1fr_1fr_0.8fr_1fr_auto] gap-2 border-b border-border-subtle bg-secondary px-4 py-2 text-label font-medium tracking-[0.04em] text-faint uppercase md:grid"
      >
        {TRACE_COLUMNS.map((column) => (
          <span key={column}>{t(columnLabels[column])}</span>
        ))}
      </div>
      <div ref={scrollRef} className={virtual ? "max-h-[70vh] overflow-auto" : ""}>
        <div
          className="[&>[data-slot=trace-row]]:min-h-12"
          style={virtual ? { height: rowVirtualizer.getTotalSize(), position: "relative" } : undefined}
        >
          {(virtual ? rowVirtualizer.getVirtualItems() : items.map((item, index) => ({ index, key: item.id, start: 0 }))).map(
            (virtualRow) => {
              const item = items[virtualRow.index];
              if (!item) return null;
              return (
                <div
                  key={item.id}
                  data-row-index={virtualRow.index}
                  className="border-b border-border-subtle last:border-b-0"
                  style={
                    virtual
                      ? { position: "absolute", top: 0, left: 0, width: "100%", transform: `translateY(${virtualRow.start}px)` }
                      : undefined
                  }
                >
                  <TraceRow
                    item={{
                      trace_id: item.id,
                      recorded_at: item.recorded_at,
                      model: item.model,
                      status_code: item.status_code,
                      session_id: item.session_id,
                      duration_ms: item.duration_ms,
                      ttft_ms: item.ttft_ms,
                      total_tokens: item.total_tokens,
                      selected_upstream_id: item.selected_upstream_id,
                    }}
                    onOpen={open}
                  />
                  {previewText(item) ? (
                    <p className="m-0 line-clamp-1 px-4 pb-2 text-xs text-faint" title={previewText(item, 400)}>
                      {previewText(item)}
                    </p>
                  ) : null}
                </div>
              );
            },
          )}
        </div>
      </div>
      {!loading && items.length === 0 ? (
        <p className="m-0 px-4 py-6 text-center text-sm text-muted-foreground">{t("traceList.empty")}</p>
      ) : null}
    </div>
  );
}
