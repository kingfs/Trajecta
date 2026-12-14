import { useRef } from "react";
import { useNavigate } from "react-router-dom";
import { DataPagination } from "@/components/patterns/data-pagination";
import { EmptyState } from "@/components/patterns/empty-state";
import { SessionRow } from "@/entities/session/SessionRow";
import type { SessionListItem } from "@/lib/api/schemas";
import { useI18n } from "@/lib/i18n";
import { useVirtualRows, VIRTUAL_ROW_THRESHOLD } from "./useVirtualRows";

/* Sessions use the same list chrome as requests: rows, pager, empty state. */
export function SessionsTable({
  items,
  page,
  pageSize,
  total,
  onPage,
}: {
  items: readonly SessionListItem[];
  page: number;
  pageSize: number;
  total: number;
  onPage: (page: number) => void;
}) {
  const { t } = useI18n();
  const navigate = useNavigate();
  const scrollRef = useRef<HTMLDivElement>(null);
  const virtual = items.length > VIRTUAL_ROW_THRESHOLD;
  const rowVirtualizer = useVirtualRows({ count: items.length, parentRef: scrollRef, estimateSize: 72, enabled: virtual });
  const open = (sessionID: string) => navigate(`/sessions/${encodeURIComponent(sessionID)}`);
  return (
    <div className="flex flex-col gap-2">
      <div
        ref={scrollRef}
        data-slot="sessions-table"
        className={
          virtual
            ? "max-h-[70vh] overflow-auto rounded-lg border border-border-subtle bg-card"
            : "overflow-hidden rounded-lg border border-border-subtle bg-card"
        }
      >
        {items.length === 0 ? (
          <div className="px-4 py-6">
            <EmptyState title={t("sessions.empty")} />
          </div>
        ) : (
          <div style={virtual ? { height: rowVirtualizer.getTotalSize(), position: "relative" } : undefined}>
            {(virtual ? rowVirtualizer.getVirtualItems() : items.map((item, index) => ({ index, start: 0 }))).map((virtualRow) => {
              const item = items[virtualRow.index];
              if (!item) return null;
              return (
                <div
                  key={item.session_id}
                  style={
                    virtual
                      ? { position: "absolute", top: 0, left: 0, width: "100%", transform: `translateY(${virtualRow.start}px)` }
                      : undefined
                  }
                >
                  <SessionRow
                    key={item.session_id}
                    item={{
                      session_id: item.session_id,
                      started_at: item.first_seen,
                      last_seen_at: item.last_seen,
                      request_count: item.request_count,
                      success_rate: item.success_rate / 100,
                      total_tokens: item.total_tokens,
                      harness: item.last_model,
                    }}
                    onOpen={() => open(item.session_id)}
                  />
                </div>
              );
            })}
          </div>
        )}
      </div>
      <DataPagination page={page} totalPages={Math.max(1, Math.ceil(total / Math.max(1, pageSize)))} total={total} onChange={onPage} />
    </div>
  );
}
