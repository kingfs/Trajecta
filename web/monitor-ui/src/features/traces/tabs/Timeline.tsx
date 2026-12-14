import { InlineTag, type InlineTagTone } from "@/components/patterns/badges";
import { EmptyState } from "@/components/patterns/empty-state";
import { Panel } from "@/components/patterns/panel";
import type { RecordEvent } from "@/lib/api/schemas";
import { formatBytes, formatDateTime } from "@/lib/format";
import { useI18n } from "@/lib/i18n";
import type { TraceTabProps } from "../TraceDetailPage";

/*
 * The timeline tab (Task 3.1 skeleton; the session read model lands in Task
 * 3.4).
 *
 * What it renders today is the exchange's own event stream: when each side of
 * the request happened, over which URL, with which status, and how many bytes
 * it carried. That is the one timeline the trace detail already has in hand,
 * so the tab is useful before the aggregated session timeline exists, and it
 * costs no extra request.
 */

/** Status tones keep a failed exchange readable without re-reading the header. */
function statusTone(statusCode: number | undefined): InlineTagTone {
  if (!statusCode) {
    return "default";
  }
  return statusCode >= 200 && statusCode < 300 ? "green" : "danger";
}

export default function TimelineTab({ traceID, detail }: TraceTabProps) {
  const { t } = useI18n();
  const events: RecordEvent[] = detail?.events ?? [];

  return (
    <Panel title={t("requests.timeline")}>
      {events.length === 0 ? (
        <EmptyState title={t("traceDetail.noTimelineEvents")} detail={t("traceDetail.noTimelineEventsDetail")} />
      ) : (
        <ol className="m-0 flex list-none flex-col gap-2 p-0">
          {events.map((event, index) => (
            <li key={`${event.type || "event"}-${event.time || index}`}>
              <details open={index < 2} className="group border-l-2 border-border-subtle pl-4">
                <summary className="flex cursor-pointer list-none flex-wrap items-center gap-2 py-1 [&::-webkit-details-marker]:hidden">
                  <span className="text-xs text-faint transition-transform group-open:rotate-90">▸</span>
                  <InlineTag tone={event.type === "response" ? "accent" : "default"}>{event.type || "event"}</InlineTag>
                  {event.status_code ? <InlineTag tone={statusTone(event.status_code)}>{event.status_code}</InlineTag> : null}
                  {event.is_stream ? <InlineTag tone="gold">{t("routing.stream")}</InlineTag> : null}
                  <span className="font-sans text-xs tabular-nums text-muted-foreground">{formatDateTime(event.time)}</span>
                </summary>
                <div className="grid gap-1 pb-2">
                  {event.method || event.url ? (
                    <span className="break-all font-mono text-xs text-muted-foreground">
                      {[event.method, event.url].filter(Boolean).join(" ")}
                    </span>
                  ) : null}
                  {event.header_bytes || event.body_bytes ? (
                    <span className="font-sans text-xs tabular-nums text-faint">
                      {formatBytes(event.header_bytes ?? 0)} · {formatBytes(event.body_bytes ?? 0)}
                    </span>
                  ) : null}
                  {event.message ? (
                    <p className="m-0 min-w-0 text-sm leading-relaxed text-muted-foreground [overflow-wrap:anywhere]">{event.message}</p>
                  ) : null}
                </div>
              </details>
            </li>
          ))}
        </ol>
      )}
      {traceID && detail?.session?.session_id ? (
        <p className="m-0 mt-3 border-t border-border-subtle pt-3 text-xs text-faint">
          {t("traceDetail.metaSession")} · <span className="font-mono text-muted-foreground">{detail.session.session_id}</span>
        </p>
      ) : null}
    </Panel>
  );
}
