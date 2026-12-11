import { Link } from "react-router-dom";
import { DetailMetaPill, InlineTag } from "@/components/patterns/badges";
import { CodeBlock } from "@/components/patterns/display";
import { EmptyState } from "@/components/patterns/empty-state";
import { PANEL } from "@/components/patterns/surface";
import { Button } from "@/components/ui/button";
import { Card } from "@/components/ui/card";
import { useJSON } from "@/hooks/useJSON";
import { useRefresh } from "@/hooks/useRefresh";
import { apiPaths, apiURL, postJSON } from "@/lib/api";
import { type AnalysisJobList, type AnalysisList, analysisJobListSchema, analysisListSchema } from "@/lib/api/schemas";
import { type AnalysisBatchInput, analysisBatchInputSchema } from "@/lib/api/writeSchemas";
import { z } from "@/lib/api/zod";
import { useI18n } from "@/lib/i18n";
import { formatDateTime } from "@/lib/monitor";
import { useWriteMutation } from "@/lib/mutations";

const PANEL_HEAD = "mb-0 flex flex-wrap items-start justify-between gap-3 border-b border-border-subtle px-5 py-4";
const PANEL_BODY = "flex flex-col gap-4 p-5";
const SECTION_TITLE = "text-base font-semibold text-foreground";
const TAG_ROW = "flex flex-wrap items-center gap-1.5";
const ROW = "grid items-center gap-3 border-b border-border-subtle px-4 py-3 last:border-0 hover:bg-accent/40";
const FINDING_HEAD = "flex flex-wrap items-start justify-between gap-3";
const MUTED = "text-xs leading-relaxed text-muted-foreground";

export function AnalysisPanel() {
  const refresh = useRefresh();
  const { t } = useI18n();
  const analysis = useJSON<AnalysisList>(apiURL(apiPaths.analysis, { limit: "50" }), [], { schema: analysisListSchema });
  const jobs = useJSON<AnalysisJobList>(apiURL(apiPaths.analysisJobs, { limit: "50" }), [], { schema: analysisJobListSchema });
  const items = analysis.data?.items ?? [];
  const jobItems = jobs.data?.items ?? [];

  // The two batches share one busy flag because they disable both buttons while
  // either is in flight; each mutation owns its own pending state now.
  const runMissingUsageBatch = useWriteMutation({
    mutationFn: (payload: AnalysisBatchInput) => postJSON(apiPaths.analysisBatchReanalyze, payload),
    inputSchema: analysisBatchInputSchema,
    success: (response: { job?: { id?: number | string } } | null) => t("analysis.queuedJob", { id: response?.job?.id || "-" }),
    error: "sessionDetail.requestFailed",
    onSuccess: () => refresh(),
  });

  const runAnalysisRepairBatch = useWriteMutation({
    mutationFn: ([failed, unparsed]: [AnalysisBatchInput, AnalysisBatchInput]) =>
      Promise.all([postJSON(apiPaths.analysisBatchReanalyze, failed), postJSON(apiPaths.analysisBatchReanalyze, unparsed)]),
    inputSchema: z.tuple([analysisBatchInputSchema, analysisBatchInputSchema]),
    success: (responses: unknown[]) => t("analysis.queuedJobs", { count: responses.length }),
    error: "sessionDetail.requestFailed",
    onSuccess: () => refresh(),
  });
  const batchBusy = runMissingUsageBatch.isPending || runAnalysisRepairBatch.isPending;

  return (
    <>
      <Card as="section" className={PANEL}>
        <div className={`${PANEL_HEAD} panel-head`}>
          <div className="min-w-0">
            <h2 className={SECTION_TITLE}>{t("analysis.jobQueue")}</h2>
            <p className={`${MUTED} trace-subline`}>{t("analysis.jobsHint")}</p>
          </div>
          <div className={`${TAG_ROW} panel-head-actions`} role="toolbar" aria-label={t("analysis.batchRepair")}>
            <InlineTag>{t("analysis.jobs", { count: jobs.data?.total ?? 0 })}</InlineTag>
            <Button
              variant="primary"
              type="button"
              disabled={batchBusy}
              onClick={() =>
                runAnalysisRepairBatch.mutate([
                  { mode: "async", observation: "failed", limit: 1000, reparse: true, scan: true },
                  { mode: "async", observation: "unparsed", limit: 1000, reparse: true, scan: true },
                ])
              }
            >
              {batchBusy ? t("analysis.queueing") : t("analysis.refreshProblemData")}
            </Button>
            <Button
              variant="primary"
              type="button"
              disabled={batchBusy}
              onClick={() => runMissingUsageBatch.mutate({ mode: "async", missing_usage: true, limit: 1000, repair_usage: true })}
            >
              {batchBusy ? t("analysis.queueing") : t("analysis.repairMissingUsage")}
            </Button>
          </div>
        </div>
        <div className={PANEL_BODY}>
          {jobs.error ? <EmptyState title={t("analysis.loadJobsError")} detail={jobs.error} tone="danger" /> : null}
          {jobs.loading && !jobs.data ? <EmptyState title={t("analysis.loadingJobs")} detail={t("analysis.loadingJobsDetail")} /> : null}
          {jobItems.length ? (
            <div className="finding-list grid">
              {jobItems.map((job) => (
                <article key={job.id} className={`${ROW} finding-card`}>
                  <div className={`${FINDING_HEAD} finding-card-head`}>
                    <div className="min-w-0">
                      <strong className="block text-sm font-semibold text-foreground">{job.job_type}</strong>
                      <span className={`block ${MUTED}`}>
                        {job.target_type} / {job.target_id}
                      </span>
                    </div>
                    <InlineTag tone={job.status === "completed" ? "green" : job.status === "failed" ? "danger" : "gold"}>
                      {job.status}
                    </InlineTag>
                  </div>
                  <div className={`${TAG_ROW} detail-meta-strip`}>
                    <DetailMetaPill label={t("analysis.metaJob")} value={job.id} />
                    <DetailMetaPill label={t("analysis.metaAttempts")} value={job.attempts ?? 0} />
                    <DetailMetaPill label={t("analysis.metaCreated")} value={formatDateTime(job.created_at)} />
                    <DetailMetaPill label={t("analysis.metaUpdated")} value={formatDateTime(job.updated_at)} />
                  </div>
                  <CodeBlock
                    value={JSON.stringify(
                      { steps: job.steps || [], request: job.request || {}, result: job.result || {}, error: job.last_error || "" },
                      null,
                      2,
                    )}
                  />
                </article>
              ))}
            </div>
          ) : jobs.data ? (
            <EmptyState title={t("analysis.noJobs")} detail={t("analysis.noJobsDetail")} />
          ) : null}
        </div>
      </Card>
      <Card as="section" className={PANEL}>
        <div className={`${PANEL_HEAD} panel-head`}>
          <div className="min-w-0">
            <h2 className={SECTION_TITLE}>{t("analysis.latest")}</h2>
          </div>
          <InlineTag>{t("analysis.totalRuns", { count: analysis.data?.total ?? 0 })}</InlineTag>
        </div>
        <div className={PANEL_BODY}>
          {analysis.error ? <EmptyState title={t("analysis.loadError")} detail={analysis.error} tone="danger" /> : null}
          {analysis.loading && !analysis.data ? <EmptyState title={t("analysis.loading")} detail={t("analysis.loadingDetail")} /> : null}
          {items.length ? (
            <div className="finding-list grid">
              {items.map((run) => (
                <article key={run.id} className={`${ROW} finding-card`}>
                  <div className={`${FINDING_HEAD} finding-card-head`}>
                    <div className="min-w-0">
                      <strong className="block text-sm font-semibold text-foreground">{run.kind}</strong>
                      <span className={`block ${MUTED}`}>
                        {run.analyzer} {run.analyzer_version}
                      </span>
                    </div>
                    <InlineTag tone={run.status === "completed" ? "green" : "gold"}>{run.status}</InlineTag>
                  </div>
                  <div className={`${TAG_ROW} detail-meta-strip`}>
                    <DetailMetaPill label={t("analysis.metaSession")} value={run.session_id || "-"} mono />
                    <DetailMetaPill label={t("analysis.metaTrace")} value={run.trace_id || "-"} mono />
                    <DetailMetaPill label={t("analysis.metaInput")} value={run.input_ref || "-"} mono />
                    <DetailMetaPill label={t("analysis.metaCreated")} value={formatDateTime(run.created_at)} />
                  </div>
                  <div className={`${TAG_ROW} action-group action-group-start`}>
                    {run.session_id ? (
                      <Button asChild variant="ghost">
                        <Link to={`/sessions/${encodeURIComponent(run.session_id)}`}>{t("analysis.openSession")}</Link>
                      </Button>
                    ) : null}
                    {run.trace_id ? (
                      <Button asChild variant="ghost">
                        <Link to={`/traces/${encodeURIComponent(run.trace_id)}`}>{t("analysis.openTrace")}</Link>
                      </Button>
                    ) : null}
                  </div>
                </article>
              ))}
            </div>
          ) : analysis.data ? (
            <EmptyState title={t("analysis.noRuns")} detail={t("analysis.noRunsDetail")} />
          ) : null}
        </div>
      </Card>
    </>
  );
}
