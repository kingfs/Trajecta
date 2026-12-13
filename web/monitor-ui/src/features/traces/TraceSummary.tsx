import { Link } from "react-router-dom";
import { DetailMetaPill, InlineTag, type InlineTagTone, TokenBadge } from "@/components/patterns/badges";
import type { TraceDetail } from "@/lib/api/schemas";
import { useI18n } from "@/lib/i18n";
import { formatDateTime, formatDuration, formatEndpointTag, formatProviderTag, formatTokenRate, projectName } from "@/lib/monitor";

/*
 * Two lines, no more (Task 3.2).
 *
 * Line 1 is the exchange in time: when, which session, how long, TTFT, route.
 * Line 2 is the token budget: input, output, cached, total. A derived cache-hit
 * percentage is gone from the strip; the raw numbers are what the reader
 * compares, and the percentage is one hover away in the cached token tooltip.
 *
 * A truncated cassette (0.45) is a summary, not an error: the hint names the
 * budget and links to the raw download.
 */
export function TraceSummary({ detail }: { detail: TraceDetail }) {
  const { t } = useI18n();
  const header = detail.header?.meta;
  const usage = detail.header?.usage;
  const sessionID = detail.session?.session_id || "";
  const project = detail.project;
  const statusCode = header?.status_code ?? 0;
  const statusTone: InlineTagTone = statusCode === 0 ? "default" : statusCode >= 200 && statusCode < 300 ? "green" : "danger";
  const routeLabel = header?.selected_upstream_provider_preset || header?.selected_upstream_id || header?.routing_policy || "";

  return (
    <section data-slot="trace-summary" aria-label={t("traceDetail.traceFallback")} className="flex flex-col gap-2">
      <div className="flex min-w-0 max-w-full flex-wrap items-center gap-2">
        <InlineTag tone={statusTone}>{statusCode || "—"}</InlineTag>
        <InlineTag tone="accent">{formatEndpointTag(header?.endpoint || header?.operation)}</InlineTag>
        <InlineTag>{formatProviderTag(header?.provider)}</InlineTag>
        {project?.root ? (
          <Link to={`/traces?tab=sessions&project=${encodeURIComponent(project.root_key || "")}`} title={project.root}>
            <InlineTag tone="green">{projectName(project.root)}</InlineTag>
          </Link>
        ) : null}
      </div>
      <div className="flex min-w-0 max-w-full flex-wrap items-center gap-2 detail-meta-strip">
        <DetailMetaPill label={t("traceDetail.metaTime")} value={formatDateTime(header?.time)} />
        {sessionID ? (
          <DetailMetaPill
            label={t("traceDetail.metaSession")}
            value={<Link to={`/sessions/${encodeURIComponent(sessionID)}`}>{sessionID}</Link>}
            mono
          />
        ) : null}
        <DetailMetaPill label={t("sessions.duration")} value={formatDuration(header?.duration_ms ?? 0, { precise: true })} />
        <DetailMetaPill label="ttft" value={formatDuration(header?.ttft_ms ?? 0, { precise: true })} />
        {routeLabel ? <DetailMetaPill label={t("traceDetail.metaRouteTarget")} value={routeLabel} mono /> : null}
      </div>
      <div className="flex flex-wrap items-center gap-2">
        <TokenBadge label={t("metric.inputTokens")} value={usage?.prompt_tokens ?? 0} icon="input" />
        <TokenBadge label={t("metric.outputTokens")} value={usage?.completion_tokens ?? 0} icon="output" />
        <TokenBadge label={t("metric.cachedTokens")} value={usage?.prompt_tokens_details?.cached_tokens ?? 0} icon="cached" />
        <TokenBadge label={t("metric.totalTokens")} value={usage?.total_tokens ?? 0} icon="total" accent="token-badge-strong" />
        <span
          className="text-xs text-muted-foreground tabular-nums"
          title={formatTokenRate(usage?.total_tokens ?? 0, header?.duration_ms ?? 0)}
        >
          {formatTokenRate(usage?.total_tokens ?? 0, header?.duration_ms ?? 0)}
        </span>
      </div>
      {detail.truncated ? (
        <p className="text-xs text-warning-strong">
          {t("traceDetail.truncatedHint")}{" "}
          <a className="underline" href={detail.download_url || `/api/traces/${detail.id}/download`}>
            {t("traceDetail.downloadHttp")}
          </a>
        </p>
      ) : null}
    </section>
  );
}
