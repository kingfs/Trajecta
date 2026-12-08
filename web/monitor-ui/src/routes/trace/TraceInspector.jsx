import React from "react";
import { Download, RefreshCw, RotateCcw, Wrench } from "lucide-react";
import { Badge } from "../../components/ui/badge";
import { Button } from "../../components/ui/button";
import { FieldLabel, Surface } from "../../components/ui/surface";
import { useI18n } from "../../lib/i18n";
import { Link } from "react-router-dom";
import {
  buildProviderLink,
  buildRoutingDecisionSummary,
  buildUpstreamLink,
  buildTraceUpstreamHealthSummary,
  formatCacheRate,
  formatDuration,
  formatFailureReason,
  formatHealthLabel,
  formatRatio,
  formatRawCacheRate,
  formatRoutingScore,
  formatTokenCount,
  formatTokenRate,
  healthTone,
  metricThresholdTone,
  resolveThresholdState,
} from "../../lib/monitor";
import { formatRoutePlanValue } from "./routing.js";

/*
 * The right column: the evidence inspector.
 *
 * It is what the evidence Sheet used to be, made permanent. A sheet is a
 * modal: it covers the conversation, it takes the keyboard, and it has to be
 * dismissed before the reader can look at the thing it described. The facts it
 * held - which target the router chose, what the exchange cost, what left the
 * machine - are what a reader checks *while* reading the conversation, so they
 * belong beside it.
 *
 * The sections are the same seven questions for every tab; the first one
 * follows the active tab, because "the tool calls in this exchange" is a
 * different fact on the 工具 tab than on 审计. Nothing here is a card inside a
 * card: one surface, hairline separators, and a definition list per section.
 */

/*
 * The status helpers in `lib/monitor` still speak the legacy tone vocabulary
 * (`green`, `gold`), because every page that has not migrated passes it. The
 * kit's `Badge` speaks the semantic one, so the two are translated here rather
 * than by teaching one of them the other's names.
 */
const BADGE_TONES = {
  default: "default",
  accent: "accent",
  green: "success",
  gold: "warning",
  danger: "danger",
  blue: "info",
};

const ROW_TONES = {
  default: "text-foreground",
  accent: "text-brand",
  green: "text-success",
  gold: "text-warning",
  danger: "text-danger",
  blue: "text-info",
};

function Row({ label, value, mono = false, title = "", tone = "default" }) {
  return (
    <div className="flex min-w-0 items-baseline justify-between gap-3">
      <dt className="shrink-0 text-label text-faint">{label}</dt>
      <dd
        title={title || undefined}
        className={[
          "min-w-0 truncate text-right text-xs",
          mono ? "font-mono" : "",
          ROW_TONES[tone] || ROW_TONES.default,
        ]
          .filter(Boolean)
          .join(" ")}
      >
        {value}
      </dd>
    </div>
  );
}

function Section({ title, children }) {
  return (
    <section className="flex min-w-0 flex-col gap-2 border-b border-border-subtle px-4 py-3 last:border-b-0">
      <FieldLabel>{title}</FieldLabel>
      {children}
    </section>
  );
}

function stickyVerdict(routePlan, routingDecision, t) {
  const sticky = String(routePlan?.sticky || "").toLowerCase();
  if (sticky === "hit") {
    return { tone: "success", label: t("traceDetail.inspectorStickyHit") };
  }
  if (sticky === "miss") {
    return { tone: "warning", label: t("traceDetail.inspectorStickyMiss") };
  }
  if (sticky === "hold") {
    return { tone: "warning", label: t("traceDetail.inspectorStickyHold") };
  }
  if (sticky === "spill") {
    return { tone: "info", label: t("traceDetail.inspectorStickySpill") };
  }
  if (routingDecision?.stickyBreaks?.length) {
    return { tone: "danger", label: t("traceDetail.inspectorStickyBreak") };
  }
  return null;
}

export function TraceInspector({
  tab,
  tabLabel,
  header,
  usage,
  routingDecision,
  routePlan,
  selectedUpstreamHealth,
  findingsCount = 0,
  maskCount = 0,
  resourceCount = 0,
  toolCount = 0,
  stepCount = 0,
  jobBusy = "",
  onAction,
  onDownload,
  className = "",
}) {
  const { t } = useI18n();
  const selectedRouteIdentity =
    routePlan?.selectedRouteTargetID || routePlan?.selectedUpstreamID || routingDecision?.selectedRouteTargetID || header?.selected_upstream_id || "";
  const selectedChannelID = routePlan?.selectedChannelID || routingDecision?.selectedChannelID || header?.selected_upstream_id || "";
  const routingPolicy = routePlan?.strategy || routingDecision?.policy || header?.routing_policy || "";
  const routingScore = Number(header?.routing_score || 0);
  const routingFailureReason = routePlan?.failureReason || routingDecision?.failureReason || header?.routing_failure_reason || "";
  const candidateCount = routePlan ? routePlan.candidateSummary.length : routingDecision?.candidates?.length || 0;
  const excludedCount = routePlan
    ? routePlan.candidateSummary.filter((candidate) => candidate.selectable === false || candidate.filter_reason).length
    : (routingDecision?.candidates || []).filter((candidate) => !candidate.selectable).length;
  const retryCount = routePlan ? routePlan.retryCount : 0;
  const sticky = stickyVerdict(routePlan, routingDecision, t);

  const tabFacts = {
    conversation: [[t("traceDetail.ledgerTitle"), formatTokenCount(stepCount)]],
    trajectory: [],
    stats: [
      [t("traceDetail.duration"), formatDuration(header?.duration_ms || 0, { precise: true })],
      ["ttft", formatDuration(header?.ttft_ms || 0, { precise: true })],
    ],
    tools: [[t("traceDetail.requestTools"), formatTokenCount(toolCount)]],
    audit: [
      [t("traceDetail.metaFindings"), formatTokenCount(findingsCount)],
      [t("traceDetail.metaMasks"), formatTokenCount(maskCount)],
    ],
    resources: [[t("resources.tab"), formatTokenCount(resourceCount)]],
    raw: [],
  }[tab] || [];

  return (
    <Surface
      data-trace-inspector=""
      className={`flex min-w-0 flex-col overflow-hidden ${className}`}
      as="section"
      aria-label={t("traceDetail.inspector")}
    >
      <Section title={tabLabel || t("traceDetail.inspectorTab")}>
        {tabFacts.length ? (
          <dl className="flex min-w-0 flex-col gap-1">
            {tabFacts.map(([label, value]) => (
              <Row key={`${label}-${value}`} label={label} value={value} />
            ))}
          </dl>
        ) : (
          <p className="text-xs leading-relaxed text-faint">{t("traceDetail.inspectorTabHint")}</p>
        )}
      </Section>

      <Section title={t("traceDetail.inspectorRouting")}>
        {selectedRouteIdentity || routingFailureReason || routingPolicy ? (
          <dl className="flex min-w-0 flex-col gap-1">
            <Row label={t("traceDetail.inspectorTarget")} value={selectedRouteIdentity || "-"} mono />
            {selectedChannelID ? <Row label={t("traceDetail.metaChannel")} value={selectedChannelID} mono /> : null}
            <Row label={t("traceDetail.inspectorPolicy")} value={formatRoutePlanValue(routingPolicy)} />
            <Row label={t("traceDetail.inspectorScore")} value={formatRoutingScore(routingScore)} />
            <Row
              label={t("traceDetail.inspectorCandidates")}
              value={t("traceDetail.inspectorCandidateCount", { count: candidateCount, excluded: excludedCount })}
            />
            {retryCount ? <Row label={t("traceDetail.inspectorRetries")} value={String(retryCount)} /> : null}
            {routingFailureReason ? (
              <Row label={t("traceDetail.inspectorFailure")} value={formatFailureReason(routingFailureReason)} tone="danger" />
            ) : null}
          </dl>
        ) : (
          <p className="text-xs leading-relaxed text-faint">{t("traceDetail.inspectorNoRouting")}</p>
        )}
        {selectedChannelID || selectedRouteIdentity ? (
          <div className="flex flex-wrap items-center gap-2">
            {selectedChannelID ? (
              <Link
                to={buildProviderLink(selectedChannelID, "today")}
                className="text-xs text-brand underline-offset-2 hover:underline focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-inset focus-visible:outline-none"
              >
                {t("traceDetail.openChannel")}
              </Link>
            ) : null}
            {selectedRouteIdentity ? (
              <Link
                to={buildUpstreamLink(selectedRouteIdentity, "today")}
                className="text-xs text-brand underline-offset-2 hover:underline focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-inset focus-visible:outline-none"
              >
                {t("traceDetail.openUpstream")}
              </Link>
            ) : null}
          </div>
        ) : null}
        {sticky ? (
          <div className="flex flex-wrap items-center gap-1.5">
            <Badge tone={sticky.tone}>{sticky.label}</Badge>
            {routingDecision?.stickyBreaks?.length ? (
              <Badge tone="danger">{t("traceDetail.stickyCredentialBreak")}</Badge>
            ) : null}
          </div>
        ) : null}
        {routingDecision?.events?.length ? (
          <p className="text-label leading-relaxed text-faint">
            {buildRoutingDecisionSummary({
              upstreamID: selectedRouteIdentity,
              policy: routingPolicy,
              score: routingScore,
              candidateCount,
              failureReason: routingFailureReason,
            })}
          </p>
        ) : null}
      </Section>

      <Section title={t("traceDetail.inspectorUsage")}>
        <dl className="flex min-w-0 flex-col gap-1">
          <Row label={t("metric.inputTokens")} value={formatTokenCount(usage?.prompt_tokens || 0)} />
          <Row label={t("metric.outputTokens")} value={formatTokenCount(usage?.completion_tokens || 0)} />
          <Row label={t("metric.totalTokens")} value={formatTokenCount(usage?.total_tokens || 0)} />
          <Row label={t("metric.cachedTokens")} value={formatTokenCount(usage?.prompt_tokens_details?.cached_tokens || 0)} />
          <Row
            label={t("metric.cacheRate")}
            value={formatCacheRate(usage?.prompt_tokens_details?.cached_tokens || 0, usage?.total_tokens || 0)}
            title={formatRawCacheRate(usage?.prompt_tokens_details?.cached_tokens || 0, usage?.total_tokens || 0)}
          />
          <Row label={t("traceDetail.metaRate")} value={formatTokenRate(usage?.total_tokens || 0, header?.duration_ms || 0)} />
        </dl>
      </Section>

      <Section title={t("traceDetail.inspectorIdentity")}>
        <dl className="flex min-w-0 flex-col gap-1">
          <Row label={t("traceDetail.metaRequestID")} value={header?.request_id || "-"} mono />
          <Row label={t("traceDetail.metaEndpoint")} value={header?.endpoint || header?.url || "-"} />
          <Row label={t("traceDetail.metaModel")} value={header?.model || "-"} />
          {routePlan?.clientEntrypoint ? <Row label={t("traceDetail.metaEntrypoint")} value={routePlan.clientEntrypoint} /> : null}
          <Row
            label={t("traceDetail.metaMode")}
            value={routePlan ? formatRoutePlanValue(routePlan.executionMode) : header?.exchange_kind || "proxy_pass"}
          />
        </dl>
      </Section>

      <Section title={t("traceDetail.inspectorHealth")}>
        {selectedUpstreamHealth ? (
          <dl className="flex min-w-0 flex-col gap-1">
            <div className="flex flex-wrap items-center gap-1.5">
              <Badge tone={BADGE_TONES[healthTone(selectedUpstreamHealth.health_state)] || "default"}>
                {formatHealthLabel(selectedUpstreamHealth.health_state)}
              </Badge>
              <Badge
                tone={
                  BADGE_TONES[
                    metricThresholdTone(
                      resolveThresholdState(
                        selectedUpstreamHealth.error_rate,
                        selectedUpstreamHealth.health_thresholds?.error_rate_degraded,
                        selectedUpstreamHealth.health_thresholds?.error_rate_open,
                      ),
                    )
                  ] || "default"
                }
              >
                {t("traceDetail.errorLabel")}
              </Badge>
              <Badge
                tone={
                  BADGE_TONES[
                    metricThresholdTone(
                      resolveThresholdState(
                        selectedUpstreamHealth.timeout_rate,
                        selectedUpstreamHealth.health_thresholds?.timeout_rate_degraded,
                        selectedUpstreamHealth.health_thresholds?.timeout_rate_open,
                      ),
                    )
                  ] || "default"
                }
              >
                {t("traceDetail.timeoutLabel")}
              </Badge>
            </div>
            <Row label={t("traceDetail.errorLabel")} value={formatRatio(selectedUpstreamHealth.error_rate)} />
            <Row label={t("traceDetail.timeoutLabel")} value={formatRatio(selectedUpstreamHealth.timeout_rate)} />
            <Row label="ttft" value={formatDuration(selectedUpstreamHealth.ttft_fast_ms || 0)} />
            <Row label={t("traceDetail.latencyLabel")} value={formatDuration(selectedUpstreamHealth.latency_fast_ms || 0)} />
            <p className="text-label leading-relaxed text-faint">{buildTraceUpstreamHealthSummary(selectedUpstreamHealth)}</p>
          </dl>
        ) : (
          <p className="text-xs leading-relaxed text-faint">{t("traceDetail.inspectorNoHealth")}</p>
        )}
      </Section>

      <Section title={t("traceDetail.inspectorMasking")}>
        <dl className="flex min-w-0 flex-col gap-1">
          <Row label={t("traceDetail.metaMasks")} value={formatTokenCount(maskCount)} />
          <Row label={t("traceDetail.metaFindings")} value={formatTokenCount(findingsCount)} />
          <Row label={t("resources.tab")} value={formatTokenCount(resourceCount)} />
        </dl>
      </Section>

      <Section title={t("traceDetail.inspectorActions")}>
        <div className="flex flex-wrap gap-1.5">
          <Button variant="ghost" size="sm" disabled={Boolean(jobBusy)} onClick={() => onAction?.("reparse")}>
            <RefreshCw size={12} aria-hidden="true" />
            {jobBusy === "reparse" ? t("resources.refreshing") : t("resources.reparse")}
          </Button>
          <Button variant="ghost" size="sm" disabled={Boolean(jobBusy)} onClick={() => onAction?.("repair")}>
            <Wrench size={12} aria-hidden="true" />
            {jobBusy === "repair" ? t("traceDetail.repairing") : t("traceDetail.repairStats")}
          </Button>
          <Button variant="ghost" size="sm" disabled={Boolean(jobBusy)} onClick={() => onAction?.("reanalyze")}>
            <RotateCcw size={12} aria-hidden="true" />
            {jobBusy === "reanalyze" ? t("traceDetail.reanalyzing") : t("traceDetail.reanalyze")}
          </Button>
          <Button variant="ghost" size="sm" onClick={onDownload}>
            <Download size={12} aria-hidden="true" />
            {t("traceDetail.downloadHttp")}
          </Button>
        </div>
      </Section>
    </Surface>
  );
}
