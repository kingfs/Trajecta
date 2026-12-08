import React from "react";
import { ChevronRight, ListChecks } from "lucide-react";
import { Badge } from "../ui/badge";
import { EmptyRegion } from "../ui/states";
import { CodeBlock } from "../common/Display";
import { useI18n } from "../../lib/i18n";
import { cn } from "../../lib/utils";
import { deriveFunnel, healthBadgeTone } from "../../lib/channelPages";
import { formatCount } from "../../lib/monitor";

/*
 * The routing dry run, drawn as a funnel instead of a JSON key dump.
 *
 * The old inspector printed a dozen plan fields and a candidate list, so the
 * one question it exists to answer - "why did the router not pick this
 * candidate" - had to be reconstructed from `filter_reason` and `selectable`
 * by the reader. The funnel states the request, then every candidate including
 * the ones the router ruled out, marks the single selected target once, and
 * closes with the two facts the plan cannot state for itself: a dry run never
 * reads or writes the sticky binding, and it never retried.
 *
 * The raw payload stays behind a disclosure. It is not a second rendering of
 * the same idea: it is the evidence fallback, for when the funnel's projection
 * is the thing under suspicion.
 */
export function ExplainFunnel({ result, className }) {
  const { t } = useI18n();
  const funnel = deriveFunnel(result);
  const hasPayload = Boolean(result);

  return (
    <div className={cn("flex min-w-0 flex-col gap-4", className)}>
      <FunnelRequest request={funnel.request} />
      {funnel.error ? (
        <p role="alert" className="rounded-md border border-danger-border bg-danger-soft px-3 py-2 text-sm text-danger">
          {funnel.error}
        </p>
      ) : null}
      <FunnelCandidates funnel={funnel} />
      {hasPayload && !funnel.error ? <FunnelFooter funnel={funnel} /> : null}
      {hasPayload ? (
        <details className="group">
          <summary className="flex cursor-pointer items-center gap-1.5 text-xs text-muted-foreground outline-none select-none focus-visible:ring-2 focus-visible:ring-ring">
            <ChevronRight size={12} aria-hidden="true" />
            {t("channels.funnel.raw")}
          </summary>
          <div className="mt-2">
            <CodeBlock value={JSON.stringify(result, null, 2)} />
          </div>
        </details>
      ) : null}
    </div>
  );
}

/* The three fields the router decision actually reads, stated once at the top. */
function FunnelRequest({ request }) {
  const { t } = useI18n();
  return (
    <div className="flex flex-wrap items-center gap-x-4 gap-y-2 rounded-md border border-border-subtle bg-secondary px-3 py-2">
      <span className="text-label font-semibold tracking-[0.08em] text-faint uppercase">{t("channels.funnel.request")}</span>
      <span className="font-mono text-sm text-foreground">{request.model || "-"}</span>
      <Badge>{request.endpoint || "-"}</Badge>
      <Badge tone={request.stream ? "info" : "default"}>{t("channels.funnel.stream")}: {request.stream ? t("common.yes") : t("common.no")}</Badge>
      <Badge tone={request.tools ? "info" : "default"}>{t("channels.funnel.tools")}: {request.tools ? t("common.yes") : t("common.no")}</Badge>
    </div>
  );
}

function FunnelCandidates({ funnel }) {
  const { t } = useI18n();
  if (!funnel.candidates.length) {
    return (
      <EmptyRegion
        compact
        icon={<ListChecks size={18} />}
        title={t("channels.funnel.noCandidates")}
        detail={t("channels.funnel.noCandidatesDetail")}
      />
    );
  }
  return (
    <div className="flex min-w-0 flex-col gap-2">
      <div className="flex items-center justify-between gap-3">
        <span className="text-label font-semibold tracking-[0.08em] text-faint uppercase">{t("channels.funnel.candidates")}</span>
        <span className="text-xs text-muted-foreground tabular-nums">
          {t("channels.funnel.candidateCounts", {
            total: formatCount(funnel.counts.total),
            selectable: formatCount(funnel.counts.selectable),
            excluded: formatCount(funnel.counts.excluded),
          })}
        </span>
      </div>
      <ul className="flex min-w-0 flex-col gap-1.5" aria-label={t("channels.funnel.candidates")}>
        {funnel.candidates.map((candidate) => (
          <FunnelCandidate key={candidate.id} candidate={candidate} />
        ))}
      </ul>
    </div>
  );
}

function FunnelCandidate({ candidate }) {
  const { t } = useI18n();
  const excluded = !candidate.selectable;
  return (
    <li
      className={cn(
        "relative flex min-w-0 items-start gap-3 rounded-md border px-3 py-2",
        candidate.selected
          ? "border-brand-border bg-brand-soft/50"
          : excluded
            ? "border-border-subtle bg-secondary/40"
            : "border-border-subtle bg-secondary",
      )}
    >
      {candidate.selected ? <span aria-hidden="true" className="absolute inset-y-0 left-0 w-0.5 rounded-l-md bg-brand-solid" /> : null}
      <span
        aria-hidden="true"
        className={cn(
          "mt-0.5 inline-grid size-5 shrink-0 place-items-center rounded-pill border text-label font-semibold",
          candidate.selected
            ? "border-success-border bg-success-soft text-success-strong"
            : excluded
              ? "border-danger-border bg-danger-soft text-danger-strong"
              : "border-border-subtle bg-card text-muted-foreground",
        )}
      >
        {candidate.selected ? "●" : excluded ? "✗" : "✓"}
      </span>
      <div className="flex min-w-0 flex-1 flex-col gap-1.5">
        <div className="flex flex-wrap items-center gap-x-2 gap-y-1">
          <strong className="truncate font-mono text-sm text-foreground">{candidate.target || t("routing.unknownTarget")}</strong>
          {candidate.channelID ? <Badge tone="accent">{candidate.channelID}</Badge> : null}
          {candidate.selected ? <Badge tone="success">{t("channels.funnel.selected")}</Badge> : null}
          {excluded && candidate.filterReason ? (
            <Badge tone="danger">
              {candidate.filterReasonKey ? t(candidate.filterReasonKey) : candidate.filterReason}
            </Badge>
          ) : null}
          {!excluded && !candidate.selected && candidate.reasonKey ? <Badge tone="default">{t(candidate.reasonKey)}</Badge> : null}
        </div>
        <div className="flex flex-wrap items-center gap-x-3 gap-y-1 text-xs text-muted-foreground">
          {candidate.model ? <span className="font-mono">{candidate.model}</span> : null}
          {candidate.executionModeKey ? <span>{t(candidate.executionModeKey)}</span> : null}
          {candidate.upstreamEndpointKey ? <span>{t(candidate.upstreamEndpointKey)}</span> : null}
          {candidate.healthLabelKey ? (
            <span className="inline-flex items-center gap-1">
              {t("channels.funnel.health")}
              <Badge tone={healthBadgeTone(candidate.healthState)} dot>{t(candidate.healthLabelKey)}</Badge>
            </span>
          ) : null}
          {candidate.modelHealthLabelKey && candidate.modelHealthState !== candidate.healthState ? (
            <span className="inline-flex items-center gap-1">
              {t("channels.funnel.modelHealth")}
              <Badge tone={healthBadgeTone(candidate.modelHealthState)} dot>{t(candidate.modelHealthLabelKey)}</Badge>
            </span>
          ) : null}
          {candidate.circuitOpen ? <Badge tone="danger">{t("channels.funnel.circuitOpen")}</Badge> : null}
          {candidate.availableInSeconds !== null ? (
            <span className="tabular-nums">{t("channels.funnel.availableIn", { seconds: formatCount(candidate.availableInSeconds) })}</span>
          ) : null}
        </div>
      </div>
      <div className="flex shrink-0 flex-col items-end gap-1">
        <span className="text-xs text-muted-foreground tabular-nums">
          {t("channels.funnel.score")}{" "}
          {candidate.selectable ? (
            <strong className="font-mono text-sm text-foreground">{candidate.score.toFixed(2)}</strong>
          ) : (
            <strong className="font-mono text-sm text-faint" title={t("channels.funnel.noScore")}>-</strong>
          )}
        </span>
        {candidate.rank > 0 ? (
          <span className="text-label text-faint tabular-nums">{t("routing.rank")} {formatCount(candidate.rank)}</span>
        ) : null}
      </div>
    </li>
  );
}

function FunnelFooter({ funnel }) {
  const { t } = useI18n();
  const plan = funnel.plan;
  return (
    <div className="flex min-w-0 flex-col gap-2 rounded-md border border-border-subtle px-3 py-2.5">
      {funnel.selectedCandidate ? (
        <div className="flex flex-wrap items-center gap-x-3 gap-y-1 text-sm">
          <span className="text-label font-semibold tracking-[0.08em] text-faint uppercase">{t("channels.funnel.selected")}</span>
          <strong className="font-mono text-foreground">{funnel.selectedCandidate.target || plan.selectedTarget || "-"}</strong>
          {funnel.selectedCandidate.channelID || plan.selectedChannelID ? (
            <Badge tone="accent">{funnel.selectedCandidate.channelID || plan.selectedChannelID}</Badge>
          ) : null}
          {plan.upstreamModel ? <span className="font-mono text-xs text-muted-foreground">{plan.upstreamModel}</span> : null}
          {plan.executionModeKey ? <span className="text-xs text-muted-foreground">{t(plan.executionModeKey)}</span> : null}
          {plan.protocolConversion?.client_protocol && plan.protocolConversion?.upstream_protocol ? (
            <span className="text-xs text-warning">
              {t("channels.funnel.protocolConversion", {
                from: plan.protocolConversion.client_protocol,
                to: plan.protocolConversion.upstream_protocol,
              })}
            </span>
          ) : null}
        </div>
      ) : (
        <p className="text-sm text-muted-foreground">
          {plan.reasonKey ? t(plan.reasonKey) : t("channels.funnel.noSelection")}
        </p>
      )}
      <div className="flex flex-wrap items-center gap-x-4 gap-y-1 border-t border-border-subtle pt-2 text-xs text-muted-foreground">
        {plan.strategy ? <span>{t("channels.funnel.strategy")}: <span className="font-mono">{plan.strategy}</span></span> : null}
        {plan.priorityMode ? <span>{t("routing.priorityMode")}: <span className="font-mono">{plan.priorityMode}</span></span> : null}
        <span className="tabular-nums">{t("channels.funnel.retryBudget", { seconds: formatCount(funnel.retryBudgetSeconds) })}</span>
        <span>{t("channels.funnel.retries")}</span>
      </div>
      <p className="text-xs text-faint">
        {funnel.stickyDryRun ? t("channels.funnel.stickyNote") : t("channels.funnel.stickyUnknown")}
      </p>
    </div>
  );
}
