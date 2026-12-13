import { Link } from "react-router-dom";
import { EmptyState } from "@/components/patterns/empty-state";
import type { ProjectListItem } from "@/lib/api/schemas";
import { useI18n } from "@/lib/i18n";
import { formatTokenCount } from "@/lib/monitor";
import { RequestsPager } from "./RequestsPager";

/* Projects use the same list chrome as requests and sessions. */
export function ProjectsTable({
  items,
  page,
  pageSize,
  total,
  onPage,
}: {
  items: readonly ProjectListItem[];
  page: number;
  pageSize: number;
  total: number;
  onPage: (page: number) => void;
}) {
  const { t } = useI18n();
  return (
    <div className="flex flex-col gap-2">
      <div data-slot="projects-table" className="overflow-hidden rounded-lg border border-border-subtle bg-card">
        {items.length === 0 ? (
          <div className="px-4 py-6">
            <EmptyState title={t("projects.noFound")} detail={t("projects.noFoundDetail")} />
          </div>
        ) : (
          items.map((item) => (
            <div key={item.root_key} className="flex min-h-12 items-center gap-3 border-b border-border-subtle px-4 py-2 last:border-b-0">
              <Link
                className="min-w-0 flex-1 truncate font-mono text-xs text-brand-strong underline"
                to={`/traces?tab=sessions&project=${encodeURIComponent(item.root_key)}`}
              >
                {item.root}
              </Link>
              <span className="text-xs tabular-nums text-muted-foreground">{item.session_count ?? "—"}</span>
              <span className="text-xs tabular-nums text-muted-foreground">{formatTokenCount(item.total_tokens ?? 0)}</span>
            </div>
          ))
        )}
      </div>
      <RequestsPager page={page} pageSize={pageSize} total={total} onPage={onPage} />
    </div>
  );
}
