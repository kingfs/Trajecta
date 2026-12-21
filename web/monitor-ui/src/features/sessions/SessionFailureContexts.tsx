import { Eye } from "lucide-react";
import { Link } from "react-router-dom";
import { InlineTag } from "@/components/patterns/badges";
import { Panel } from "@/components/patterns/panel";
import { Button } from "@/components/ui/button";
import type { SessionTimelineItem } from "@/lib/api/schemas";
import { useI18n } from "@/lib/i18n";
import {
  buildFailureDelta,
  buildFailureDetail,
  buildFailureSummary,
  buildTraceLink,
  formatDateTime,
  formatDuration,
  formatEndpointTag,
  formatSignedMetric,
  formatTokenCount,
  formatTokenRate,
} from "@/lib/monitor";

export type FailureContext = {
  previous?: SessionTimelineItem;
  current: SessionTimelineItem;
  next?: SessionTimelineItem;
};

/*
 * For each failed request, the requests on either side of it.
 *
 * The blocks used to sit under the Timeline tab and are kept verbatim apart
 * from the panel frame: a failure is easier to read next to the request before
 * it and the one that followed, which is why the three-node strip is not
 * collapsed away into a "see details" link.
 */
export function SessionFailureContexts({ contexts, sessionID }: { contexts: readonly FailureContext[]; sessionID: string }) {
  const { t } = useI18n();
  return (
    <Panel
      className="failure-context-panel"
      title={<h2 className="m-0 text-base font-semibold text-foreground">{t("sessionDetail.requestsAroundFailure")}</h2>}
      flush
      bodyClassName="failure-context-list grid gap-4 p-4"
    >
      {contexts.map((context) => (
        <article key={context.current.trace_id} className="failure-context-card rounded-lg border border-border-subtle bg-secondary p-4">
          <div className="failure-context-head mb-3 flex flex-wrap items-center justify-between gap-3">
            <strong className="text-sm font-semibold break-words text-foreground">
              {context.current.model || t("sessionDetail.unknownModel")}
            </strong>
            <span className="text-xs text-muted-foreground">{formatDateTime(context.current.time)}</span>
          </div>
          <p className="failure-context-summary mb-3.5 text-sm leading-relaxed break-words text-foreground">
            {buildFailureSummary(context)}
          </p>
          <div className="failure-context-strip grid gap-3 sm:grid-cols-2 lg:grid-cols-3">
            {context.previous ? (
              <FailureContextNode label={t("sessionDetail.before")} item={context.previous} tone="default" sessionID={sessionID} />
            ) : null}
            <FailureContextNode
              label={t("common.failed")}
              item={context.current}
              tone="danger"
              sessionID={sessionID}
              delta={buildFailureDelta(context.previous, context.current)}
              detail={context.current.error || buildFailureDetail(context.current)}
            />
            {context.next ? (
              <FailureContextNode label={t("sessionDetail.after")} item={context.next} tone="accent" sessionID={sessionID} />
            ) : null}
          </div>
        </article>
      ))}
    </Panel>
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
      className={`failure-node failure-node-${tone} grid min-w-0 gap-2 rounded-lg border p-3.5 ${
        tone === "danger"
          ? "border-danger-border bg-danger-soft"
          : tone === "accent"
            ? "border-brand-border bg-brand-soft"
            : "border-border-subtle bg-secondary"
      }`}
    >
      <div className="failure-node-label text-label font-semibold tracking-[0.08em] text-faint uppercase">{label}</div>
      <div className="trace-tag-group flex flex-wrap items-center gap-1.5">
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
        <div className="failure-delta-row flex flex-wrap items-center gap-2.5 text-xs text-muted-foreground">
          <span>vs prev duration {formatSignedMetric(delta.duration_ms / 1000)}s</span>
          <span>tokens {formatSignedMetric(delta.total_tokens)}</span>
        </div>
      ) : null}
      {detail ? (
        <div className="failure-node-detail text-xs leading-relaxed break-words whitespace-pre-wrap text-muted-foreground">{detail}</div>
      ) : null}
      <div className="action-group action-group-start flex flex-wrap items-center gap-2">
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
