import { Link } from "react-router-dom";
import { InlineTag } from "@/components/patterns/badges";
import { EmptyState } from "@/components/patterns/empty-state";
import { Panel } from "@/components/patterns/panel";
import { Button } from "@/components/ui/button";
import type { TraceListItem } from "@/lib/api/schemas";
import { useI18n } from "@/lib/i18n";
import { buildTraceLink, formatDateTime, formatEndpointTag } from "@/lib/monitor";

/*
 * Failed trace entry points, the legacy Audit tab.
 *
 * On the redesigned page it is the "Audit" sub-view of Traces, beside the full
 * HTTP exchange list: both are views of the same `traces` array, one filtered
 * to the failures worth opening the auditor for.
 */
export function SessionAuditPanel({ failedCount, traces, sessionID }: { failedCount: number; traces: TraceListItem[]; sessionID: string }) {
  const { t } = useI18n();
  const failed = traces.filter((trace) => trace.status_code < 200 || trace.status_code >= 300);
  return (
    <Panel
      className="audit-panel"
      title={<h2 className="m-0 text-base font-semibold text-foreground">{t("sessionDetail.riskEntryPoints")}</h2>}
      actions={<InlineTag tone={failedCount ? "danger" : "green"}>{t("sessionDetail.failedCount", { count: failedCount })}</InlineTag>}
      flush
      bodyClassName={failed.length ? "flex flex-col" : "p-4"}
    >
      {failed.length ? (
        <div className="finding-list flex flex-col">
          {failed.map((trace) => (
            <article
              key={trace.id}
              className="finding-card grid gap-3 border-b border-border-subtle px-4 py-3 last:border-b-0 hover:bg-accent/40"
            >
              <div className="finding-card-head flex flex-wrap items-start justify-between gap-3.5">
                <div className="min-w-0">
                  <strong className="block text-sm leading-snug font-semibold break-words text-foreground">
                    {trace.model || t("sessionDetail.unknownModel")}
                  </strong>
                  <span className="block text-xs text-muted-foreground">{formatDateTime(trace.recorded_at)}</span>
                </div>
                <div className="trace-tag-group flex flex-wrap items-center gap-1.5">
                  <InlineTag tone="danger">{trace.status_code}</InlineTag>
                  <InlineTag>{formatEndpointTag(trace.endpoint)}</InlineTag>
                </div>
              </div>
              <div className="action-group action-group-start flex flex-wrap items-center gap-2">
                <Button asChild variant="ghost">
                  <Link to={buildTraceLink(trace.id, "", sessionID, "audit", "failure")}>{t("nav.audit")}</Link>
                </Button>
                <Button asChild variant="ghost">
                  <Link to={buildTraceLink(trace.id, "", sessionID, "raw", "response")}>{t("requests.raw")}</Link>
                </Button>
              </div>
            </article>
          ))}
        </div>
      ) : (
        <EmptyState title={t("sessionDetail.noFailedTraces")} detail={t("sessionDetail.noAuditFailuresDetail")} compact />
      )}
    </Panel>
  );
}
