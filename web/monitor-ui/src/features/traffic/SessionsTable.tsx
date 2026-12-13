import { useNavigate } from "react-router-dom";
import { EmptyState } from "@/components/patterns/empty-state";
import { SessionRow } from "@/entities/session/SessionRow";
import type { SessionListItem } from "@/lib/api/schemas";
import { useI18n } from "@/lib/i18n";
import { RequestsPager } from "./RequestsPager";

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
  return (
    <div className="flex flex-col gap-2">
      <div data-slot="sessions-table" className="overflow-hidden rounded-lg border border-border-subtle bg-card">
        {items.length === 0 ? (
          <div className="px-4 py-6">
            <EmptyState title={t("sessions.empty")} />
          </div>
        ) : (
          items.map((item) => (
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
              onOpen={() => navigate(`/sessions/${encodeURIComponent(item.session_id)}`)}
            />
          ))
        )}
      </div>
      <RequestsPager page={page} pageSize={pageSize} total={total} onPage={onPage} />
    </div>
  );
}
