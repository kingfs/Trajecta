import { DetailMetaPill, InlineTag } from "@/components/patterns/badges";
import { EmptyState } from "@/components/patterns/empty-state";
import { Panel } from "@/components/patterns/panel";
import type { AnalysisRun } from "@/lib/api/schemas";
import { useI18n } from "@/lib/i18n";
import { formatDateTime } from "@/lib/monitor";

/*
 * The stored analysis runs for this session, the legacy Analysis tab.
 *
 * On the redesigned page it is the "Analysis" sub-view of Usage and the place
 * the overflow menu's Refresh analysis lands on. The heading stays "Analysis
 * runs" because the export/reanalyze flow reports a queued job there; the run
 * count moved to the panel's action tag.
 */
export function SessionAnalysisPanel({ analysis }: { analysis: AnalysisRun[] }) {
  const { t } = useI18n();
  return (
    <Panel
      className="analysis-panel"
      title={<h2 className="m-0 text-base font-semibold text-foreground">{t("sessionDetail.analysisRuns")}</h2>}
      actions={
        <InlineTag>
          {t(analysis.length === 1 ? "sessionDetail.runCountOne" : "sessionDetail.runCount", { count: analysis.length })}
        </InlineTag>
      }
      flush
      bodyClassName={analysis.length ? "flex flex-col" : "p-4"}
    >
      {analysis.length ? (
        <div className="finding-list flex flex-col">
          {analysis.map((run) => (
            <article
              key={run.id}
              className="finding-card grid gap-3 border-b border-border-subtle px-4 py-3 last:border-b-0 hover:bg-accent/40"
            >
              <div className="finding-card-head flex flex-wrap items-start justify-between gap-3.5">
                <div className="min-w-0">
                  <strong className="block text-sm leading-snug font-semibold break-words text-foreground">{run.kind}</strong>
                  <span className="block text-xs text-muted-foreground">
                    {run.analyzer} {run.analyzer_version}
                  </span>
                </div>
                <div className="trace-tag-group flex flex-wrap items-center gap-1.5">
                  <InlineTag tone={run.status === "completed" ? "green" : "gold"}>{run.status}</InlineTag>
                </div>
              </div>
              <div className="detail-meta-strip flex flex-wrap items-center gap-2">
                <DetailMetaPill label={t("sessionDetail.input")} value={run.input_ref || "-"} mono />
                <DetailMetaPill label={t("common.created")} value={formatDateTime(run.created_at)} />
              </div>
              <pre className="code-block m-0 max-h-96 overflow-auto rounded-md border border-border-subtle bg-input p-3 font-mono text-xs leading-relaxed break-words whitespace-pre-wrap text-muted-foreground">
                {JSON.stringify(run.output || {}, null, 2)}
              </pre>
            </article>
          ))}
        </div>
      ) : (
        <EmptyState title={t("analysis.noRuns")} detail={t("sessionDetail.noAnalysisRunsDetail")} compact />
      )}
    </Panel>
  );
}
