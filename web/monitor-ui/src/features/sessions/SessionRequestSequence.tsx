import { Eye } from "lucide-react";
import { Link } from "react-router-dom";
import { InlineTag } from "@/components/patterns/badges";
import { Panel } from "@/components/patterns/panel";
import { Button } from "@/components/ui/button";
import type { SessionTimelineItem } from "@/lib/api/schemas";
import { useI18n } from "@/lib/i18n";
import {
  buildTraceLink,
  formatDateTime,
  formatDuration,
  formatEndpointTag,
  formatProviderTag,
  formatTokenCount,
  formatTokenRate,
} from "@/lib/monitor";

/*
 * The session's request sequence: one row per recorded exchange, in order.
 *
 * It is the landing view of the Timeline tab on the redesigned page. Each row
 * keeps its status dot, tags, timing readings and the three trace links
 * (timeline, raw, detail); the panel frame is the shared `Panel` so the
 * header geometry matches the other panels on the page.
 */
export function SessionRequestSequence({ timeline, sessionID }: { timeline: readonly SessionTimelineItem[]; sessionID: string }) {
  const { t } = useI18n();
  return (
    <Panel
      className="timeline-panel"
      title={<h2 className="m-0 text-base font-semibold text-foreground">{t("sessionDetail.requestSequence")}</h2>}
      flush
      bodyClassName="p-0"
    >
      <div className="timeline-list flex flex-col">
        {timeline.map((item) => {
          const ok = item.status_code >= 200 && item.status_code < 300;
          return (
            <article
              key={item.trace_id}
              className="timeline-item grid grid-cols-[26px_minmax(0,1fr)] items-start gap-3.5 border-b border-border-subtle px-4 py-3 last:border-b-0 hover:bg-accent/40"
            >
              <div className="timeline-rail flex justify-center pt-2.5">
                <span
                  className={
                    ok
                      ? "timeline-dot size-[11px] rounded-pill bg-border-strong shadow-[0_0_0_6px_var(--border-subtle)]"
                      : "timeline-dot timeline-dot-danger size-[11px] rounded-pill bg-danger-solid shadow-[0_0_0_6px_var(--danger-soft)]"
                  }
                />
              </div>
              <div className="timeline-card flex min-w-0 flex-col border-0 p-0 shadow-none">
                <div className="timeline-head mb-2.5 flex flex-wrap items-start justify-between gap-3.5">
                  <div className="flex min-w-0 flex-col gap-0.5">
                    <strong className="text-sm leading-snug font-semibold break-words text-foreground">
                      {item.model || t("sessionDetail.unknownModel")}
                    </strong>
                    <span className="text-xs text-muted-foreground">{formatDateTime(item.time)}</span>
                  </div>
                  <span className="timeline-badge text-label font-semibold tracking-[0.08em] text-faint uppercase">
                    {item.is_stream ? "stream" : "request"}
                  </span>
                </div>
                <div className="trace-tag-group flex flex-wrap items-center gap-1.5">
                  <InlineTag tone="accent">{formatEndpointTag(item.endpoint)}</InlineTag>
                  <InlineTag>{formatProviderTag(item.provider)}</InlineTag>
                  <InlineTag tone={ok ? "green" : "danger"}>{item.status_code}</InlineTag>
                </div>
                <div className="session-timeline-meta mt-2.5 mb-3 flex flex-wrap items-center gap-3 text-xs text-muted-foreground">
                  <span>duration {formatDuration(item.duration_ms)}</span>
                  <span>ttft {formatDuration(item.ttft_ms)}</span>
                  <span>tokens {formatTokenCount(item.total_tokens)}</span>
                  <span>rate {formatTokenRate(item.total_tokens, item.duration_ms)}</span>
                </div>
                {item.error ? (
                  <div className="timeline-message mb-3 font-mono text-xs leading-relaxed break-words whitespace-pre-wrap text-danger">
                    {item.error}
                  </div>
                ) : null}
                <div className="action-group action-group-start flex flex-wrap items-center gap-2">
                  <Button asChild variant="ghost">
                    <Link to={buildTraceLink(item.trace_id, "", sessionID, "request", ok ? "timeline" : "timeline_error")}>
                      {t("requests.timeline")}
                    </Link>
                  </Button>
                  <Button asChild variant="ghost">
                    <Link to={buildTraceLink(item.trace_id, "", sessionID, "raw", ok ? "" : "response")}>{t("requests.raw")}</Link>
                  </Button>
                  <Button asChild variant="default" size="icon">
                    <Link
                      to={buildTraceLink(item.trace_id, "", sessionID, "", ok ? "" : "failure")}
                      title={t("requests.viewTrace")}
                      aria-label={t("requests.viewTrace")}
                    >
                      <Eye size={16} aria-hidden="true" />
                    </Link>
                  </Button>
                </div>
              </div>
            </article>
          );
        })}
      </div>
    </Panel>
  );
}
