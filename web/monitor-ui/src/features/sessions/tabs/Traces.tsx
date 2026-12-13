import { Link } from "react-router-dom";
import { EmptyState } from "@/components/patterns/empty-state";
import { Panel } from "@/components/patterns/panel";
import type { SessionDetail } from "@/lib/api/schemas";
import { formatDateTime } from "@/lib/format";
import { useI18n } from "@/lib/i18n";

export default function TracesTab({ detail }: { detail: SessionDetail | null }) {
  const { t } = useI18n();
  const traces = detail?.traces ?? [];
  return (
    <Panel title={t("nav.traces")}>
      {traces.length === 0 ? (
        <EmptyState title={t("traceList.empty")} />
      ) : (
        <ul className="m-0 flex list-none flex-col gap-1.5 p-0">
          {traces.map((trace) => (
            <li key={trace.id} className="flex min-w-0 items-center gap-2">
              <Link className="truncate font-mono text-xs text-brand-strong underline" to={`/traces/${encodeURIComponent(trace.id)}`}>
                {trace.id.slice(0, 12)}
              </Link>
              <span className="text-xs text-muted-foreground">{trace.model || "—"}</span>
              <span className="text-xs tabular-nums text-faint">{formatDateTime(trace.recorded_at)}</span>
            </li>
          ))}
        </ul>
      )}
    </Panel>
  );
}
