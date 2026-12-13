import { InlineTag } from "@/components/patterns/badges";
import { EmptyState } from "@/components/patterns/empty-state";
import { Panel } from "@/components/patterns/panel";
import type { SessionDetail } from "@/lib/api/schemas";
import { formatDateTime } from "@/lib/format";
import { useI18n } from "@/lib/i18n";

/* The session timeline: the request sequence and its failure marks. */
export default function TimelineTab({ detail }: { detail: SessionDetail | null }) {
  const { t } = useI18n();
  const items = detail?.timeline ?? [];
  return (
    <Panel title={t("sessionDetail.timeline")}>
      {items.length === 0 ? (
        <EmptyState title={t("sessionDetail.noTimeline")} />
      ) : (
        <ol className="m-0 flex list-none flex-col gap-2 p-0">
          {items.map((item) => (
            <li
              key={`${item.trace_id ?? "trace"}-${item.time}`}
              className="flex flex-wrap items-center gap-2 border-l-2 border-border-subtle pl-4"
            >
              <InlineTag tone={item.status_code && item.status_code >= 400 ? "danger" : "default"}>{item.status_code || "—"}</InlineTag>
              <span className="font-mono text-xs text-muted-foreground">{item.model || "—"}</span>
              <span className="text-xs tabular-nums text-muted-foreground">{formatDateTime(item.time)}</span>
              {item.trace_id ? (
                <a className="text-xs text-brand-strong underline" href={`/traces/${encodeURIComponent(item.trace_id)}`}>
                  {item.trace_id.slice(0, 12)}
                </a>
              ) : null}
            </li>
          ))}
        </ol>
      )}
    </Panel>
  );
}
