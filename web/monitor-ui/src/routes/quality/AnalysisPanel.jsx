import React from "react";
import { Link } from "react-router-dom";
import { Button } from "../../components/ui/button";
import { Badge } from "../../components/ui/badge";
import { Panel } from "../../components/ui/surface";
import { ErrorRegion, LoadingRegion } from "../../components/ui/states";
import { EmptyState } from "../../components/common/EmptyState";
import { CodeBlock } from "../../components/common/Display";
import { DetailMetaPill } from "../../components/common/Badges";
import { useJSON } from "../../hooks/useJSON";
import { useRefresh } from "../../hooks/useRefresh";
import { apiPaths, apiURL, postJSON } from "../../lib/api";
import { useI18n } from "../../lib/i18n";
import { useWriteMutation } from "../../lib/mutations";
import { formatDateTime } from "../../lib/monitor";

// The two job states that are not a failure and not yet done; the badge tone is
// the only place they are distinguished, the text stays the server's value.
function statusTone(status) {
  if (status === "completed") return "success";
  if (status === "failed") return "danger";
  return "warning";
}

/**
 * 质量 → 分析任务.
 *
 * The queue is the work that is about to run (reanalysis/reparse jobs, plus the
 * two bulk repairs) and the list below it is what has already been persisted.
 * Both used to be strips of `.finding-card`; they are rows of one region now,
 * because a job is a line of facts, not a card to compare against its
 * neighbours.
 */
export function AnalysisPanel() {
  const refresh = useRefresh();
  const { t } = useI18n();
  const analysis = useJSON(apiURL(apiPaths.analysis, { limit: "50" }), []);
  const jobs = useJSON(apiURL(apiPaths.analysisJobs, { limit: "50" }), []);
  const items = analysis.data?.items || [];
  const jobItems = jobs.data?.items || [];

  const runMissingUsageBatch = useWriteMutation({
    mutationFn: () => postJSON(apiPaths.analysisBatchReanalyze, { mode: "async", missing_usage: true, limit: 1000, repair_usage: true }),
    success: (response) => t("analysis.queuedJob", { id: response?.job?.id || "-" }),
    error: "sessionDetail.requestFailed",
    onSuccess: () => refresh(),
  });

  const runAnalysisRepairBatch = useWriteMutation({
    mutationFn: () => Promise.all([
      postJSON(apiPaths.analysisBatchReanalyze, { mode: "async", observation: "failed", limit: 1000, reparse: true, scan: true }),
      postJSON(apiPaths.analysisBatchReanalyze, { mode: "async", observation: "unparsed", limit: 1000, reparse: true, scan: true }),
    ]),
    success: (responses) => t("analysis.queuedJobs", { count: responses.length }),
    error: "sessionDetail.requestFailed",
    onSuccess: () => refresh(),
  });
  const batchBusy = runMissingUsageBatch.isPending || runAnalysisRepairBatch.isPending;

  return (
    <div className="flex flex-col gap-4">
      <Panel
        header={
          <span className="flex min-w-0 flex-col">
            <span>{t("analysis.jobQueue")}</span>
            <span className="text-xs font-normal text-faint">{t("analysis.jobsHint")}</span>
          </span>
        }
        actions={
          <>
            <Badge tone={jobItems.length ? "warning" : "default"}>
              {t("analysis.jobs", { count: jobs.data?.total ?? 0 })}
            </Badge>
            <Button variant="primary" size="sm" disabled={batchBusy} onClick={() => runAnalysisRepairBatch.mutate()}>
              {batchBusy ? t("analysis.queueing") : t("analysis.refreshProblemData")}
            </Button>
            <Button variant="ghost" size="sm" disabled={batchBusy} onClick={() => runMissingUsageBatch.mutate()}>
              {batchBusy ? t("analysis.queueing") : t("analysis.repairMissingUsage")}
            </Button>
          </>
        }
      >
        {jobs.error ? (
          <ErrorRegion
            title={t("analysis.loadJobsError")}
            detail={jobs.error}
            onRetry={() => refresh()}
            retryLabel={t("quality.retry")}
          />
        ) : null}
        {jobs.loading && !jobs.data ? (
          <LoadingRegion label={t("analysis.loadingJobs")} rows={4} columns={4} />
        ) : null}
        {jobItems.length ? (
          <ul className="divide-y divide-border-subtle">
            {jobItems.map((job) => (
              <li key={job.id} className="flex flex-col gap-2 py-3 first:pt-0 last:pb-0">
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <div className="flex min-w-0 items-baseline gap-2">
                    <strong className="truncate text-sm font-medium text-foreground">{job.job_type}</strong>
                    <span className="truncate text-xs text-faint">
                      {job.target_type} / {job.target_id}
                    </span>
                  </div>
                  <Badge tone={statusTone(job.status)}>{job.status}</Badge>
                </div>
                <div className="flex flex-wrap gap-1.5">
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
              </li>
            ))}
          </ul>
        ) : jobs.data ? (
          <EmptyState title={t("analysis.noJobs")} detail={t("analysis.noJobsDetail")} />
        ) : null}
      </Panel>

      <Panel
        header={t("analysis.latest")}
        actions={<Badge>{t("analysis.totalRuns", { count: analysis.data?.total ?? 0 })}</Badge>}
      >
        {analysis.error ? (
          <ErrorRegion
            title={t("analysis.loadError")}
            detail={analysis.error}
            onRetry={() => refresh()}
            retryLabel={t("quality.retry")}
          />
        ) : null}
        {analysis.loading && !analysis.data ? (
          <LoadingRegion label={t("analysis.loading")} rows={4} columns={4} />
        ) : null}
        {items.length ? (
          <ul className="divide-y divide-border-subtle">
            {items.map((run) => (
              <li key={run.id} className="flex flex-col gap-2 py-3 first:pt-0 last:pb-0">
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <div className="flex min-w-0 items-baseline gap-2">
                    <strong className="truncate text-sm font-medium text-foreground">{run.kind}</strong>
                    <span className="truncate text-xs text-faint">
                      {run.analyzer} {run.analyzer_version}
                    </span>
                  </div>
                  <Badge tone={run.status === "completed" ? "success" : "warning"}>{run.status}</Badge>
                </div>
                <div className="flex flex-wrap gap-1.5">
                  <DetailMetaPill label={t("analysis.metaSession")} value={run.session_id || "-"} mono />
                  <DetailMetaPill label={t("analysis.metaTrace")} value={run.trace_id || "-"} mono />
                  <DetailMetaPill label={t("analysis.metaInput")} value={run.input_ref || "-"} mono />
                  <DetailMetaPill label={t("analysis.metaCreated")} value={formatDateTime(run.created_at)} />
                </div>
                {run.session_id || run.trace_id ? (
                  <div className="flex flex-wrap items-center gap-2">
                    {run.session_id ? (
                      <Button asChild variant="ghost" size="sm">
                        <Link to={`/sessions/${encodeURIComponent(run.session_id)}`}>{t("analysis.openSession")}</Link>
                      </Button>
                    ) : null}
                    {run.trace_id ? (
                      <Button asChild variant="ghost" size="sm">
                        <Link to={`/traces/${encodeURIComponent(run.trace_id)}`}>{t("analysis.openTrace")}</Link>
                      </Button>
                    ) : null}
                  </div>
                ) : null}
              </li>
            ))}
          </ul>
        ) : analysis.data ? (
          <EmptyState title={t("analysis.noRuns")} detail={t("analysis.noRunsDetail")} />
        ) : null}
      </Panel>
    </div>
  );
}
