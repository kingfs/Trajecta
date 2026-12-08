import { Eye, Home } from "lucide-react";
import { useState } from "react";
import { Link, useNavigate, useParams } from "react-router-dom";
import { toast } from "sonner";
import { BreakdownList } from "@/components/monitor/BreakdownList";
import { RequestList } from "@/components/monitor/RequestList";
import { SessionStepsPanel } from "@/components/monitor/SessionStepsPanel";
import { SessionTrajectory } from "@/components/monitor/SessionTrajectory";
import { DetailMetaPill, InlineTag, TokenBadge } from "@/components/patterns/badges";
import { EmptyState } from "@/components/patterns/empty-state";
import { Stat, StatStrip } from "@/components/patterns/stat-strip";
import { Button } from "@/components/ui/button";
import { Card } from "@/components/ui/card";
import { SegmentedControl, SegmentedControlItem } from "@/components/ui/segmented-control";
import { useJSON } from "@/hooks/useJSON";
import { apiPaths, downloadBlob, postJSON } from "@/lib/api";
import {
  type AnalysisRun,
  type CountItem,
  type Performance,
  type Project,
  type SessionDetail,
  type SessionTimelineItem,
  sessionDetailSchema,
  type TraceListItem,
} from "@/lib/api/schemas";
import { useI18n } from "@/lib/i18n";
import {
  buildFailureContexts,
  buildFailureDelta,
  buildFailureDetail,
  buildFailureSummary,
  buildTraceLink,
  formatDateTime,
  formatDuration,
  formatEndpointTag,
  formatProviderTag,
  formatSignedMetric,
  formatTokenCount,
  formatTokenRate,
  projectName,
} from "@/lib/monitor";
import { useWriteMutation } from "@/lib/mutations";

type Translate = (key: string, values?: Record<string, unknown>) => string;

type FailureContext = {
  previous?: SessionTimelineItem;
  current: SessionTimelineItem;
  next?: SessionTimelineItem;
};

type AtifExport = {
  extra?: {
    warnings?: unknown[];
    truncated?: boolean;
    included_traces?: number;
    trace_count?: number;
  };
};

/** The session list filtered to one project; the project tag links here. */
function projectHref(rootKey: string) {
  return `/traces?tab=sessions&project=${encodeURIComponent(rootKey || "")}`;
}

/** The full root, plus the switch a session made after it started. */
function projectTitle(project: Project, t: Translate) {
  const parts = [project.root];
  if (project.latest_root && project.latest_root !== project.root) {
    parts.push(t("projects.switchedTo", { root: project.latest_root }));
  }
  if (project.source) parts.push(project.source);
  return parts.join(" · ");
}

export function SessionDetailPage() {
  const { sessionID = "" } = useParams();
  const { t } = useI18n();
  const navigate = useNavigate();
  const [traceFilter, setTraceFilter] = useState("all");
  const [tab, setTab] = useState("timeline");
  const [atfOpen, setAtfOpen] = useState(false);
  const detail = useJSON<SessionDetail>(apiPaths.session(sessionID), [sessionID], { schema: sessionDetailSchema });
  // The ATIF preview is the export artifact, not the page: it re-parses every
  // cassette of the session (2.4 MB and ~24 s on a 500-request session in
  // production), so it is read only when the collapsed block is opened.
  const trajectory = useJSON(atfOpen ? apiPaths.sessionTrajectory(sessionID) : null, [sessionID, atfOpen]);
  const detailData = detail.data;
  const summary = detailData?.summary;
  const breakdown = detailData?.breakdown;
  const timeline = detail.data?.timeline ?? [];
  const traces = detail.data?.traces ?? [];
  const performance = detail.data?.performance;
  const analysis = detail.data?.analysis ?? [];
  const visibleTraces = traceFilter === "failed" ? traces.filter((trace) => trace.status_code < 200 || trace.status_code >= 300) : traces;
  const failureContexts = buildFailureContexts(timeline) as FailureContext[];

  const downloadSessionExport = async (path: string, extension: string) => {
    const blob = await downloadBlob(path);
    const url = URL.createObjectURL(blob);
    const link = document.createElement("a");
    link.href = url;
    link.download = `session-${sessionID.replace(/[^a-zA-Z0-9_-]/g, "_")}${extension}`;
    document.body.appendChild(link);
    link.click();
    link.remove();
    window.setTimeout(() => URL.revokeObjectURL(url), 1000);
    return blob;
  };

  // An export has three outcomes rather than two - the file can arrive complete,
  // with warnings, or truncated - so it picks its own toast from the result.
  const exportTrajectory = useWriteMutation({
    mutationFn: async () => {
      const blob = await downloadSessionExport(apiPaths.sessionTrajectory(sessionID), ".atif.jsonl");
      return JSON.parse(await blob.text());
    },
    error: "sessionDetail.exportError",
    onSuccess: (trajectory: AtifExport) => {
      const warnings = trajectory.extra?.warnings?.length || 0;
      if (trajectory.extra?.truncated) {
        toast.warning(
          t("sessionDetail.exportTruncated", {
            included: trajectory.extra?.included_traces ?? 0,
            total: trajectory.extra?.trace_count ?? 0,
          }),
        );
        return;
      }
      if (warnings) {
        toast.error(t("sessionDetail.exportWarnings", { count: warnings }));
        return;
      }
      toast.success(t("sessionDetail.exportDone"));
    },
  });

  const exportFullTrajectory = useWriteMutation({
    mutationFn: () => downloadSessionExport(apiPaths.sessionTrajectory(sessionID, { full: true, stream: true }), ".atif.ndjson"),
    success: "sessionDetail.exportFullDone",
    error: "sessionDetail.exportError",
  });

  const reanalyzeSession = useWriteMutation({
    mutationFn: () => postJSON(apiPaths.sessionReanalyze(sessionID), { mode: "async", reparse: true, scan: true }),
    success: (response: { job?: { id?: string | number; status?: string } } | null) =>
      t("sessionDetail.refreshJobNotice", { id: response?.job?.id || "-", status: response?.job?.status || "queued" }),
    error: "sessionDetail.requestFailed",
    onSuccess: () => setTab("analysis"),
  });

  return (
    <div className="mx-auto flex w-full max-w-[1440px] flex-col gap-4 px-6 pb-12 pt-2 shell shell-detail">
      <header className="sticky top-[var(--sticky-top,0px)] z-20 -mx-6 mb-0 flex flex-wrap items-start justify-between gap-4 border-b border-border-subtle bg-background px-6 py-4 supports-[backdrop-filter]:bg-background/80 supports-[backdrop-filter]:backdrop-blur-[14px] topbar detail-topbar">
        <div className="flex min-w-0 flex-col gap-3.5 detail-title-block">
          <div className="flex flex-wrap items-end gap-4 detail-heading-row">
            <h1 className="m-0 min-w-0 text-xl font-semibold leading-tight tracking-[-0.02em] break-words text-foreground">
              {summary?.last_model || t("sessionDetail.sessionFallback")}
            </h1>
            <div className="flex flex-wrap items-center gap-1.5 pb-2 trace-tag-group detail-tag-group">
              <InlineTag tone="accent">{summary?.session_source || "session"}</InlineTag>
              {(summary?.providers || []).map((provider) => (
                <InlineTag key={provider}>{formatProviderTag(provider)}</InlineTag>
              ))}
              {detailData?.project?.root ? (
                <Link to={projectHref(detailData.project.root_key)} title={projectTitle(detailData.project, t)}>
                  <InlineTag tone="green">{projectName(detailData.project.root)}</InlineTag>
                </Link>
              ) : null}
            </div>
          </div>
          <div className="flex flex-wrap items-center gap-2 detail-meta-strip">
            <DetailMetaPill label={t("sessionDetail.metaSession")} value={summary?.session_id || sessionID} mono />
            <DetailMetaPill label={t("sessionDetail.firstSeen")} value={formatDateTime(summary?.first_seen)} />
            <DetailMetaPill label={t("sessionDetail.lastSeen")} value={formatDateTime(summary?.last_seen)} />
            <DetailMetaPill label={t("common.requests")} value={summary?.request_count ?? 0} />
            <DetailMetaPill label={t("common.success")} value={`${Number(summary?.success_rate ?? 0).toFixed(1)}%`} />
          </div>
        </div>
        <div className="flex flex-wrap items-center justify-end gap-2 topbar-meta detail-toolbar">
          <div className="flex flex-wrap items-center gap-2 detail-toolbar-actions">
            <Button asChild variant="default" size="icon">
              <Link to="/traces?tab=sessions" title={t("sessionDetail.backToSessions")} aria-label={t("sessionDetail.backToSessions")}>
                <Home size={16} aria-hidden="true" />
              </Link>
            </Button>
            <Button
              variant="ghost"
              type="button"
              disabled={exportTrajectory.isPending || exportFullTrajectory.isPending || !detail.data}
              onClick={() => exportTrajectory.mutate()}
            >
              {exportTrajectory.isPending ? t("sessionDetail.exporting") : t("sessionDetail.exportTrajectory")}
            </Button>
            <Button
              variant="ghost"
              type="button"
              disabled={exportTrajectory.isPending || exportFullTrajectory.isPending || !detail.data}
              onClick={() => exportFullTrajectory.mutate()}
            >
              {exportFullTrajectory.isPending ? t("sessionDetail.exporting") : t("sessionDetail.exportTrajectoryFull")}
            </Button>
            <Button variant="primary" type="button" disabled={reanalyzeSession.isPending} onClick={() => reanalyzeSession.mutate()}>
              {reanalyzeSession.isPending ? t("analysis.queueing") : t("sessionDetail.refreshAnalysis")}
            </Button>
          </div>
          <div className="flex flex-wrap items-center justify-end gap-2 detail-toolbar-tokens">
            <TokenBadge label={t("metric.ttft")} value={summary?.avg_ttft ?? 0} icon="duration" format="duration" />
            <TokenBadge label={t("metric.totalTokens")} value={summary?.total_tokens ?? 0} icon="total" accent="token-badge-strong" />
            <TokenBadge label={t("common.failed")} value={summary?.failed_request ?? 0} icon="failed" />
          </div>
        </div>
      </header>

      {detail.error ? <EmptyState title={t("sessionDetail.loadError")} detail={detail.error} tone="danger" /> : null}
      {detail.loading && !detail.data ? <EmptyState title={t("sessionDetail.loading")} detail={t("sessionDetail.loadingDetail")} /> : null}

      {detailData ? (
        <>
          <SessionTabs tab={tab} setTab={setTab} analysisCount={analysis.length} failedCount={breakdown?.failed_traces ?? 0} />
          <div className="mb-0 grid grid-cols-1 items-start gap-4.5 detail-grid detail-grid-compact">
            <Card as="section" className="mb-0 overflow-hidden rounded-xl p-0 shadow-[0_1px_2px_rgba(0,0,0,0.04)]">
              <div className="mb-0 flex flex-wrap items-start justify-between gap-3 border-b border-border-subtle px-5 py-4 panel-head">
                <div className="min-w-0">
                  <h2 className="m-0 text-base font-semibold text-foreground">{t("sessionDetail.sessionHealth")}</h2>
                </div>
              </div>
              <div className="flex flex-col gap-4 p-5">
                <StatStrip>
                  <Stat
                    label={t("common.failed")}
                    value={breakdown?.failed_traces ?? 0}
                    tone={(breakdown?.failed_traces ?? 0) > 0 ? "danger" : "default"}
                  />
                  <Stat label={t("common.success")} value={summary?.success_request ?? 0} />
                  <Stat label={t("sessionDetail.streams")} value={summary?.stream_count ?? 0} />
                  <Stat
                    label={t("sessionDetail.duration")}
                    value={formatDuration(summary?.total_duration_ms ?? 0)}
                    detail={`${formatDuration(summary?.total_duration_ms ?? 0)} total`}
                    title={`${summary?.total_duration_ms ?? 0} ms`}
                  />
                </StatStrip>
              </div>
            </Card>
            <Card as="section" className="mb-0 overflow-hidden rounded-xl p-0 shadow-[0_1px_2px_rgba(0,0,0,0.04)]">
              <div className="mb-0 flex flex-wrap items-start justify-between gap-3 border-b border-border-subtle px-5 py-4 panel-head">
                <div className="min-w-0">
                  <h2 className="m-0 text-base font-semibold text-foreground">{t("sessionDetail.modelsAndEndpoints")}</h2>
                </div>
              </div>
              <div className="grid grid-cols-1 gap-4 p-5 sm:grid-cols-2 session-breakdown-grid">
                <BreakdownList
                  title={t("sessionDetail.models")}
                  items={breakdown?.models ?? []}
                  linkFor={undefined as never}
                  formatter={(item: CountItem) => item.label}
                />
                <BreakdownList
                  title={t("sessionDetail.endpoints")}
                  items={breakdown?.endpoints ?? []}
                  linkFor={undefined as never}
                  formatter={(item: CountItem) => formatEndpointTag(item.label)}
                />
              </div>
            </Card>
          </div>
        </>
      ) : null}

      {/*
        The session's story, built from the same on-demand step model the trace
        page uses. The ATIF preview stays as a collapsed block underneath: it is
        the export artifact and only covers Responses sessions, while the ledger
        above it covers every protocol.
      */}
      {detailData && tab === "trajectory" ? (
        <>
          <SessionStepsPanel
            mode="trajectory"
            traceID=""
            activeTraceID=""
            sessionID={summary?.session_id || sessionID}
            onOpenTrace={(traceID: string) => navigate(buildTraceLink(traceID, "", summary?.session_id || sessionID, "trajectory"))}
          />
          {/* An error is why the preview exists: if the export read failed, the
              block opens itself instead of hiding the reason behind a summary. */}
          <details
            className="overflow-hidden rounded-xl border border-border-subtle bg-card shadow-[0_1px_2px_rgba(0,0,0,0.04)] session-atf-block"
            open={atfOpen || Boolean(trajectory.error)}
            onToggle={(event) => setAtfOpen(event.currentTarget.open)}
          >
            <summary className="cursor-pointer px-5 py-4 text-sm font-semibold text-foreground hover:bg-accent/40">
              {t("sessionDetail.atfPreview")}
            </summary>
            <div className="border-t border-border-subtle p-5">
              <SessionTrajectory trajectory={trajectory.data} loading={trajectory.loading} error={trajectory.error} />
            </div>
          </details>
        </>
      ) : null}

      {detailData && tab === "stats" ? (
        <SessionStepsPanel
          mode="stats"
          traceID=""
          activeTraceID=""
          sessionID={summary?.session_id || sessionID}
          onOpenTrace={(traceID: string) => navigate(buildTraceLink(traceID, "", summary?.session_id || sessionID, "stats"))}
        />
      ) : null}

      {detailData && tab === "timeline" && timeline.length ? (
        <Card as="section" className="mb-0 overflow-hidden rounded-xl p-0 shadow-[0_1px_2px_rgba(0,0,0,0.04)] timeline-panel">
          <div className="mb-0 flex flex-wrap items-start justify-between gap-3 border-b border-border-subtle px-5 py-4 panel-head">
            <div className="min-w-0">
              <h2 className="m-0 text-base font-semibold text-foreground">{t("sessionDetail.requestSequence")}</h2>
            </div>
          </div>
          <div className="flex flex-col timeline-list">
            {timeline.map((item) => (
              <article
                key={item.trace_id}
                className="grid grid-cols-[26px_minmax(0,1fr)] items-start gap-3.5 border-b border-border-subtle px-5 py-3 last:border-b-0 hover:bg-accent/40 timeline-item"
              >
                <div className="flex justify-center pt-2.5 timeline-rail">
                  <span
                    className={
                      item.status_code >= 200 && item.status_code < 300
                        ? "size-[11px] rounded-pill bg-border-strong shadow-[0_0_0_6px_var(--border-subtle)] timeline-dot"
                        : "size-[11px] rounded-pill bg-danger-solid shadow-[0_0_0_6px_var(--danger-soft)] timeline-dot timeline-dot-danger"
                    }
                  />
                </div>
                <div className="flex min-w-0 flex-col border-0 p-0 shadow-none timeline-card">
                  <div className="mb-2.5 flex flex-wrap items-start justify-between gap-3.5 timeline-head">
                    <div className="flex min-w-0 flex-col gap-0.5">
                      <strong className="text-sm leading-snug font-semibold break-words text-foreground">
                        {item.model || t("sessionDetail.unknownModel")}
                      </strong>
                      <span className="text-xs text-muted-foreground">{formatDateTime(item.time)}</span>
                    </div>
                    <span className="text-[11px] font-semibold tracking-[0.08em] text-faint uppercase timeline-badge">
                      {item.is_stream ? "stream" : "request"}
                    </span>
                  </div>
                  <div className="flex flex-wrap items-center gap-1.5 trace-tag-group">
                    <InlineTag tone="accent">{formatEndpointTag(item.endpoint)}</InlineTag>
                    <InlineTag>{formatProviderTag(item.provider)}</InlineTag>
                    <InlineTag tone={item.status_code >= 200 && item.status_code < 300 ? "green" : "danger"}>{item.status_code}</InlineTag>
                  </div>
                  <div className="mt-2.5 mb-3 flex flex-wrap items-center gap-3 text-xs text-muted-foreground session-timeline-meta">
                    <span>duration {formatDuration(item.duration_ms)}</span>
                    <span>ttft {formatDuration(item.ttft_ms)}</span>
                    <span>tokens {formatTokenCount(item.total_tokens)}</span>
                    <span>rate {formatTokenRate(item.total_tokens, item.duration_ms)}</span>
                  </div>
                  {item.error ? (
                    <div className="mb-3 font-mono text-xs leading-relaxed break-words whitespace-pre-wrap text-danger timeline-message">
                      {item.error}
                    </div>
                  ) : null}
                  <div className="flex flex-wrap items-center gap-2 action-group action-group-start">
                    <Button asChild variant="ghost">
                      <Link
                        to={buildTraceLink(
                          item.trace_id,
                          "",
                          summary?.session_id || sessionID,
                          "request",
                          item.status_code >= 200 && item.status_code < 300 ? "timeline" : "timeline_error",
                        )}
                      >
                        {t("requests.timeline")}
                      </Link>
                    </Button>
                    <Button asChild variant="ghost">
                      <Link
                        to={buildTraceLink(
                          item.trace_id,
                          "",
                          summary?.session_id || sessionID,
                          "raw",
                          item.status_code >= 200 && item.status_code < 300 ? "" : "response",
                        )}
                      >
                        {t("requests.raw")}
                      </Link>
                    </Button>
                    <Button asChild variant="default" size="icon">
                      <Link
                        to={buildTraceLink(
                          item.trace_id,
                          "",
                          summary?.session_id || sessionID,
                          "",
                          item.status_code >= 200 && item.status_code < 300 ? "" : "failure",
                        )}
                        title={t("requests.viewTrace")}
                        aria-label={t("requests.viewTrace")}
                      >
                        <Eye size={16} aria-hidden="true" />
                      </Link>
                    </Button>
                  </div>
                </div>
              </article>
            ))}
          </div>
        </Card>
      ) : detail.data && tab === "timeline" ? (
        <EmptyState title={t("sessionDetail.noTimeline")} detail={t("sessionDetail.noTimelineDetail")} />
      ) : null}

      {detailData && tab === "timeline" && failureContexts.length ? (
        <Card as="section" className="mb-0 overflow-hidden rounded-xl p-0 shadow-[0_1px_2px_rgba(0,0,0,0.04)]">
          <div className="mb-0 flex flex-wrap items-start justify-between gap-3 border-b border-border-subtle px-5 py-4 panel-head">
            <div className="min-w-0">
              <h2 className="m-0 text-base font-semibold text-foreground">{t("sessionDetail.requestsAroundFailure")}</h2>
            </div>
          </div>
          <div className="grid gap-4 p-5 failure-context-list">
            {failureContexts.map((context) => (
              <article
                key={context.current.trace_id}
                className="rounded-xl border border-border-subtle bg-secondary p-4 failure-context-card"
              >
                <div className="mb-3 flex flex-wrap items-center justify-between gap-3 failure-context-head">
                  <strong className="text-sm font-semibold break-words text-foreground">
                    {context.current.model || t("sessionDetail.unknownModel")}
                  </strong>
                  <span className="text-xs text-muted-foreground">{formatDateTime(context.current.time)}</span>
                </div>
                <p className="mb-3.5 text-sm leading-relaxed break-words text-foreground failure-context-summary">
                  {buildFailureSummary(context)}
                </p>
                <div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-3 failure-context-strip">
                  {context.previous ? (
                    <FailureContextNode
                      label={t("sessionDetail.before")}
                      item={context.previous}
                      tone="default"
                      sessionID={summary?.session_id || sessionID}
                    />
                  ) : null}
                  <FailureContextNode
                    label={t("common.failed")}
                    item={context.current}
                    tone="danger"
                    sessionID={summary?.session_id || sessionID}
                    delta={buildFailureDelta(context.previous, context.current)}
                    detail={context.current.error || buildFailureDetail(context.current)}
                  />
                  {context.next ? (
                    <FailureContextNode
                      label={t("sessionDetail.after")}
                      item={context.next}
                      tone="accent"
                      sessionID={summary?.session_id || sessionID}
                    />
                  ) : null}
                </div>
              </article>
            ))}
          </div>
        </Card>
      ) : detail.data && tab === "timeline" ? (
        <EmptyState title={t("sessionDetail.noFailureContext")} detail={t("sessionDetail.noFailureContextDetail")} />
      ) : null}

      {detailData && tab === "traces" ? (
        <Card as="section" className="mb-0 overflow-hidden rounded-xl p-0 shadow-[0_1px_2px_rgba(0,0,0,0.04)]">
          <div className="mb-0 flex flex-wrap items-start justify-between gap-3 border-b border-border-subtle px-5 py-4 panel-head">
            <div className="min-w-0">
              <h2 className="m-0 text-base font-semibold text-foreground">
                {traceFilter === "failed" ? t("sessionDetail.failedRequestList") : t("sessionDetail.groupedRequestList")}
              </h2>
            </div>
            <div className="flex flex-wrap items-center gap-2 panel-head-actions">
              <SegmentedControl value={traceFilter} onValueChange={setTraceFilter} aria-label={t("sessionDetail.traceFilterLabel")}>
                <SegmentedControlItem value="all" active={traceFilter === "all"}>
                  {t("sessionDetail.all")}
                </SegmentedControlItem>
                <SegmentedControlItem value="failed" active={traceFilter === "failed"}>
                  {t("sessionDetail.failedOnly")}
                </SegmentedControlItem>
              </SegmentedControl>
              <span className="text-xs text-muted-foreground session-filter-count">
                {t("sessionDetail.traceCount", { visible: visibleTraces.length, total: traces.length })}
              </span>
            </div>
          </div>
          <div className="p-5">
            {traceFilter === "failed" && visibleTraces.length === 0 ? (
              <EmptyState title={t("sessionDetail.noFailedTraces")} detail={t("sessionDetail.noFailedTracesDetail")} />
            ) : (
              <RequestList items={visibleTraces} fromSessionID={summary?.session_id || sessionID} focusFailures groupSessionFailures />
            )}
          </div>
        </Card>
      ) : null}

      {detailData && tab === "audit" ? (
        <SessionAuditPanel failedCount={breakdown?.failed_traces ?? 0} traces={traces} sessionID={summary?.session_id || sessionID} />
      ) : null}
      {detailData && tab === "performance" ? <SessionPerformancePanel performance={performance} /> : null}
      {detailData && tab === "analysis" ? <SessionAnalysisPanel analysis={analysis} /> : null}
    </div>
  );
}

function SessionTabs({
  tab,
  setTab,
  analysisCount = 0,
  failedCount = 0,
}: {
  tab: string;
  setTab: (next: string) => void;
  analysisCount?: number;
  failedCount?: number;
}) {
  const { t } = useI18n();
  const tabs = [
    { id: "timeline", label: t("requests.timeline"), detail: t("sessionDetail.requestSequence") },
    { id: "trajectory", label: t("traceDetail.tabTrajectory"), detail: t("sessionDetail.trajectoryTabDetail") },
    { id: "stats", label: t("traceDetail.tabStats"), detail: t("sessionDetail.statsTabDetail") },
    { id: "traces", label: t("nav.traces"), detail: t("sessionDetail.httpExchanges") },
    { id: "audit", label: t("nav.audit"), detail: t("sessionDetail.failedCount", { count: failedCount }) },
    { id: "performance", label: t("sessionDetail.tabPerformance"), detail: t("sessionDetail.latencyAndTokens") },
    {
      id: "analysis",
      label: t("nav.analysis"),
      detail: t(analysisCount === 1 ? "sessionDetail.runCountOne" : "sessionDetail.runCount", { count: analysisCount }),
    },
  ];
  return (
    <section
      className="mb-0 grid grid-cols-2 gap-2 sm:grid-cols-3 lg:grid-cols-4 xl:grid-cols-7 session-tab-strip"
      aria-label={t("sessionDetail.sessionViews")}
    >
      {tabs.map((item) => (
        <button
          key={item.id}
          type="button"
          className={
            tab === item.id
              ? "flex min-h-0 min-w-0 flex-col gap-2 rounded-xl border border-brand-border bg-brand-soft p-3 text-left text-foreground transition-colors trace-reading-card trace-reading-card-active"
              : "flex min-h-0 min-w-0 flex-col gap-2 rounded-xl border border-border-subtle bg-card p-3 text-left text-muted-foreground transition-colors hover:bg-accent/40 trace-reading-card"
          }
          onClick={() => setTab(item.id)}
        >
          <strong className="text-sm leading-snug font-semibold">{item.label}</strong>
          <span
            className={
              tab === item.id
                ? "mt-0 text-[11px] font-semibold tracking-[0.08em] text-brand-strong uppercase"
                : "mt-0 text-[11px] font-semibold tracking-[0.08em] text-faint uppercase"
            }
          >
            {item.detail}
          </span>
        </button>
      ))}
    </section>
  );
}

function SessionAuditPanel({ failedCount, traces, sessionID }: { failedCount: number; traces: TraceListItem[]; sessionID: string }) {
  const { t } = useI18n();
  const failed = traces.filter((trace) => trace.status_code < 200 || trace.status_code >= 300);
  return (
    <Card as="section" className="mb-0 block rounded-xl p-0 shadow-[0_1px_2px_rgba(0,0,0,0.04)] audit-panel">
      <div className="mb-0 flex flex-wrap items-start justify-between gap-3 border-b border-border-subtle px-5 py-4 panel-head">
        <div className="min-w-0">
          <h2 className="m-0 text-base font-semibold text-foreground">{t("sessionDetail.riskEntryPoints")}</h2>
        </div>
        <InlineTag tone={failedCount ? "danger" : "green"}>{t("sessionDetail.failedCount", { count: failedCount })}</InlineTag>
      </div>
      {failed.length ? (
        <div className="flex flex-col finding-list">
          {failed.map((trace) => (
            <article
              key={trace.id}
              className="grid gap-3 border-t-0 border-b border-border-subtle px-5 py-3 last:border-b-0 hover:bg-accent/40 finding-card"
            >
              <div className="flex flex-wrap items-start justify-between gap-3.5 finding-card-head">
                <div className="min-w-0">
                  <strong className="block text-sm leading-snug font-semibold break-words text-foreground">
                    {trace.model || t("sessionDetail.unknownModel")}
                  </strong>
                  <span className="block text-xs text-muted-foreground">{formatDateTime(trace.recorded_at)}</span>
                </div>
                <div className="flex flex-wrap items-center gap-1.5 trace-tag-group">
                  <InlineTag tone="danger">{trace.status_code}</InlineTag>
                  <InlineTag>{formatEndpointTag(trace.endpoint)}</InlineTag>
                </div>
              </div>
              <div className="flex flex-wrap items-center gap-2 action-group action-group-start">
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
        <div className="p-5">
          <EmptyState title={t("sessionDetail.noFailedTraces")} detail={t("sessionDetail.noAuditFailuresDetail")} compact />
        </div>
      )}
    </Card>
  );
}

function SessionPerformancePanel({ performance }: { performance?: Performance }) {
  const { t } = useI18n();
  if (!performance) {
    return <EmptyState title={t("sessionDetail.noPerformanceData")} detail={t("sessionDetail.noPerformanceDataDetail")} />;
  }
  return (
    <Card as="section" className="mb-0 block rounded-xl p-0 shadow-[0_1px_2px_rgba(0,0,0,0.04)] performance-panel">
      <div className="mb-0 flex flex-wrap items-start justify-between gap-3 border-b border-border-subtle px-5 py-4 panel-head">
        <div className="min-w-0">
          <h2 className="m-0 text-base font-semibold text-foreground">{t("sessionDetail.latencyAndTokens")}</h2>
        </div>
      </div>
      <div className="flex flex-col gap-4 p-5">
        <StatStrip>
          <Stat label={t("common.requests")} value={performance.request_count || 0} />
          <Stat label={t("common.success")} value={`${Number(performance.success_rate || 0).toFixed(1)}%`} tone="success" />
          <Stat label={t("sessionDetail.duration")} value={formatDuration(performance.duration_ms || 0, { precise: true })} />
          <Stat label="TTFT" value={formatDuration(performance.ttft_ms || 0, { precise: true })} />
          <Stat label={t("sessionDetail.tokensPerSec")} value={Number(performance.tokens_per_sec || 0).toFixed(2)} tone="warning" />
          <Stat label={t("sessionDetail.cache")} value={`${Number(performance.cache_ratio || 0).toFixed(1)}%`} />
        </StatStrip>
        <div className="flex flex-wrap items-center gap-2 detail-meta-strip">
          <DetailMetaPill label={t("sessionDetail.totalTokens")} value={formatTokenCount(performance.total_tokens || 0)} />
          <DetailMetaPill label={t("sessionDetail.input")} value={formatTokenCount(performance.prompt_tokens || 0)} />
          <DetailMetaPill label={t("sessionDetail.output")} value={formatTokenCount(performance.completion_tokens || 0)} />
          <DetailMetaPill label={t("sessionDetail.cached")} value={formatTokenCount(performance.cached_tokens || 0)} />
        </div>
      </div>
    </Card>
  );
}

function SessionAnalysisPanel({ analysis }: { analysis: AnalysisRun[] }) {
  const { t } = useI18n();
  return (
    <Card as="section" className="mb-0 block rounded-xl p-0 shadow-[0_1px_2px_rgba(0,0,0,0.04)] analysis-panel">
      <div className="mb-0 flex flex-wrap items-start justify-between gap-3 border-b border-border-subtle px-5 py-4 panel-head">
        <div className="min-w-0">
          <h2 className="m-0 text-base font-semibold text-foreground">{t("sessionDetail.analysisRuns")}</h2>
        </div>
      </div>
      {analysis.length ? (
        <div className="flex flex-col finding-list">
          {analysis.map((run) => (
            <article
              key={run.id}
              className="grid gap-3 border-t-0 border-b border-border-subtle px-5 py-3 last:border-b-0 hover:bg-accent/40 finding-card"
            >
              <div className="flex flex-wrap items-start justify-between gap-3.5 finding-card-head">
                <div className="min-w-0">
                  <strong className="block text-sm leading-snug font-semibold break-words text-foreground">{run.kind}</strong>
                  <span className="block text-xs text-muted-foreground">
                    {run.analyzer} {run.analyzer_version}
                  </span>
                </div>
                <div className="flex flex-wrap items-center gap-1.5 trace-tag-group">
                  <InlineTag tone={run.status === "completed" ? "green" : "gold"}>{run.status}</InlineTag>
                </div>
              </div>
              <div className="flex flex-wrap items-center gap-2 detail-meta-strip">
                <DetailMetaPill label={t("sessionDetail.input")} value={run.input_ref || "-"} mono />
                <DetailMetaPill label={t("common.created")} value={formatDateTime(run.created_at)} />
              </div>
              <pre className="m-0 max-h-96 overflow-auto rounded-md border border-border-subtle bg-input p-3 font-mono text-xs leading-relaxed break-words whitespace-pre-wrap text-muted-foreground code-block">
                {JSON.stringify(run.output || {}, null, 2)}
              </pre>
            </article>
          ))}
        </div>
      ) : (
        <div className="p-5">
          <EmptyState title={t("analysis.noRuns")} detail={t("sessionDetail.noAnalysisRunsDetail")} compact />
        </div>
      )}
    </Card>
  );
}

function FailureContextNode({
  label,
  item,
  tone = "default",
  sessionID = "",
  delta = null,
  detail = "",
}: {
  label: string;
  item: SessionTimelineItem;
  tone?: "default" | "danger" | "accent";
  sessionID?: string;
  delta?: { duration_ms: number; total_tokens: number } | null;
  detail?: string;
}) {
  const { t } = useI18n();
  const focus = tone === "danger" ? "failure" : "";
  const traceLink = buildTraceLink(item.trace_id, "", sessionID, "", focus);
  const timelineLink = buildTraceLink(item.trace_id, "", sessionID, "request", tone === "danger" ? "timeline_error" : "timeline");
  const rawLink = buildTraceLink(item.trace_id, "", sessionID, "raw", focus === "failure" ? "response" : focus);

  return (
    <div
      className={`grid min-w-0 gap-2 rounded-xl border p-3.5 ${
        tone === "danger"
          ? "border-danger-border bg-danger-soft"
          : tone === "accent"
            ? "border-brand-border bg-brand-soft"
            : "border-border-subtle bg-secondary"
      } failure-node failure-node-${tone}`}
    >
      <div className="text-[11px] font-semibold tracking-[0.08em] text-faint uppercase failure-node-label">{label}</div>
      <div className="flex flex-wrap items-center gap-1.5 trace-tag-group">
        <InlineTag tone={tone === "danger" ? "danger" : tone === "accent" ? "accent" : "default"}>
          {formatEndpointTag(item.endpoint)}
        </InlineTag>
        <InlineTag>{item.status_code}</InlineTag>
      </div>
      <strong className="text-sm font-semibold break-words text-foreground">{item.model || t("sessionDetail.unknownModel")}</strong>
      <span className="text-xs text-muted-foreground">{formatDateTime(item.time)}</span>
      <span className="text-xs text-muted-foreground">duration {formatDuration(item.duration_ms)}</span>
      <span className="text-xs text-muted-foreground">tokens {formatTokenCount(item.total_tokens)}</span>
      <span className="text-xs text-muted-foreground">rate {formatTokenRate(item.total_tokens, item.duration_ms)}</span>
      {delta ? (
        <div className="flex flex-wrap items-center gap-2.5 text-xs text-muted-foreground failure-delta-row">
          <span>vs prev duration {formatSignedMetric(delta.duration_ms / 1000)}s</span>
          <span>tokens {formatSignedMetric(delta.total_tokens)}</span>
        </div>
      ) : null}
      {detail ? (
        <div className="text-xs leading-relaxed break-words whitespace-pre-wrap text-muted-foreground failure-node-detail">{detail}</div>
      ) : null}
      <div className="flex flex-wrap items-center gap-2 action-group action-group-start">
        <Button asChild variant="ghost">
          <Link to={timelineLink}>{t("requests.timeline")}</Link>
        </Button>
        <Button asChild variant="ghost">
          <Link to={rawLink}>{t("requests.raw")}</Link>
        </Button>
        <Button asChild variant="default" size="icon">
          <Link to={traceLink} title={t("requests.viewTrace")} aria-label={t("requests.viewTrace")}>
            <Eye size={16} aria-hidden="true" />
          </Link>
        </Button>
      </div>
    </div>
  );
}
