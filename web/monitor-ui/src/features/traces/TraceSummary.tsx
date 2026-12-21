import { Link } from "react-router-dom";
import { DetailMetaPill, InlineTag, type InlineTagTone, TokenBadge } from "@/components/patterns/badges";
import type { TraceDetail } from "@/lib/api/schemas";
import { harnessBadgeLabel, harnessTagLabel, harnessTooltip, visibleHarnessTags } from "@/lib/harness";
import { useI18n } from "@/lib/i18n";
import {
  formatCacheRate,
  formatDateTime,
  formatDuration,
  formatEndpointTag,
  formatProviderTag,
  formatRawCacheRate,
  formatTokenRate,
  projectName,
} from "@/lib/monitor";

/*
 * The trace summary, adopted from the rewritten trace page: two lines, no more.
 *
 * Line 1 is the exchange in time and identity: status, endpoint, provider, the
 * project the harness declared, the client harness it was classified as, and
 * the same exchange facts the old header carried.
 *
 * Line 2 is the token budget: input, output, cached, total and the derived
 * cache-hit rate. The exact figures stay in the chip tooltips; the chips keep
 * the `.detail-toolbar-tokens` hook the smoke suite already queries.
 *
 * A trace recorded before classification existed has no harness and no project;
 * both are omitted rather than rendered as an empty chip.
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
  const harnessLabel = harnessBadgeLabel(header);
  const harnessTags: string[] = visibleHarnessTags(header?.client_harness_tags);
  const cachedTokens = usage?.prompt_tokens_details?.cached_tokens ?? 0;
  const totalTokens = usage?.total_tokens ?? 0;

  return (
    <section data-slot="trace-summary" aria-label={t("traceDetail.traceFallback")} className="flex min-w-0 flex-col gap-2">
      <div className="flex min-w-0 max-w-full flex-wrap items-center gap-2 trace-tag-group">
        <InlineTag tone={statusTone}>{statusCode || "—"}</InlineTag>
        <InlineTag tone="accent">{formatEndpointTag(header?.endpoint || header?.operation)}</InlineTag>
        <InlineTag>{formatProviderTag(header?.provider)}</InlineTag>
        {project?.root ? (
          <Link
            to={`/traces?tab=sessions&project=${encodeURIComponent(project.root_key || "")}`}
            title={[project.root, project.multiple_roots ? t("traceDetail.projectMultiple") : "", project.source || ""]
              .filter(Boolean)
              .join(" · ")}
          >
            <InlineTag tone="green">{projectName(project.root)}</InlineTag>
          </Link>
        ) : null}
        {harnessLabel ? (
          <span title={`${t("traceDetail.harness")} · ${harnessTooltip(header, t)}`}>
            <InlineTag tone="accent">{harnessLabel}</InlineTag>
          </span>
        ) : null}
        {harnessTags.map((tag) => (
          <InlineTag key={tag}>{harnessTagLabel(tag, t)}</InlineTag>
        ))}
        {detail.header?.layout?.is_stream ? <InlineTag tone="gold">{t("routing.stream")}</InlineTag> : null}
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
        {header?.request_id ? <DetailMetaPill label={t("traceDetail.metaRequestID")} value={header.request_id} mono /> : null}
      </div>
      <div className="flex min-w-0 max-w-full flex-wrap items-center gap-2 detail-toolbar-tokens">
        <TokenBadge label={t("metric.inputTokens")} value={usage?.prompt_tokens ?? 0} icon="input" />
        <TokenBadge label={t("metric.outputTokens")} value={usage?.completion_tokens ?? 0} icon="output" />
        <TokenBadge label={t("metric.cachedTokens")} value={cachedTokens} icon="cached" />
        <TokenBadge label={t("metric.totalTokens")} value={totalTokens} icon="total" accent="token-badge-strong" />
        <TokenBadge
          label={t("metric.cacheRate")}
          value={formatCacheRate(cachedTokens, totalTokens)}
          raw={formatRawCacheRate(cachedTokens, totalTokens)}
          icon="percent"
          format="text"
        />
        <span className="text-xs tabular-nums text-muted-foreground" title={formatTokenRate(totalTokens, header?.duration_ms ?? 0)}>
          {formatTokenRate(totalTokens, header?.duration_ms ?? 0)}
        </span>
      </div>
    </section>
  );
}
