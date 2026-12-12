/**
 * @deprecated The row is now `entities/session/SessionRow` (Task 2.14). Kept
 * as the legacy list until the page batch swaps it; deleted in Task 2.24.
 */
import { Layers } from "lucide-react";
import { Link } from "react-router-dom";
import type { SessionListItem } from "../../lib/api/schemas";
import { useI18n } from "../../lib/i18n";
import { formatDateTime, formatDuration, formatProviderTag, formatTokenCount, projectName } from "../../lib/monitor";
import { cn } from "../../lib/utils";
import { InlineTag } from "../patterns/badges";
import { EmptyState } from "../patterns/empty-state";
import { Button } from "../ui/button";

export type SessionListProps = {
  items: readonly SessionListItem[];
};

/*
 * The session table, written as utilities so it keeps its shape once the legacy
 * sheet is gone. The legacy tokens (`session-table`, `session-row`, ...) stay on
 * their elements: the smoke suite queries them.
 *
 * Below the container threshold a row reads as a small stack - identity across
 * the top, then the three readings and the action in a two-column grid - instead
 * of squeezing five columns into a phone. The breakpoint is a container query
 * because this list is embedded in the traffic panel's body but sized by its
 * own surface.
 */
const LIST = "session-table @container grid min-w-0 overflow-hidden rounded-xl border border-border-subtle bg-card";
const LIST_HEAD =
  "session-table-head hidden grid-cols-[minmax(0,1.9fr)_minmax(78px,0.5fr)_minmax(120px,0.8fr)_minmax(140px,0.9fr)_118px] items-center gap-2.5 border-b border-border-subtle bg-secondary px-4 py-3 text-label font-semibold tracking-[0.08em] uppercase text-faint @sm:grid";
const ROW =
  "session-row grid min-w-0 grid-cols-[minmax(0,1fr)_auto] items-start gap-x-3 gap-y-2 border-t-0 border-b border-border-subtle px-4 py-3 last:border-b-0 hover:bg-accent/40 @sm:grid-cols-[minmax(0,1.9fr)_minmax(78px,0.5fr)_minmax(120px,0.8fr)_minmax(140px,0.9fr)_118px] @sm:items-center @sm:gap-2.5";
const IDENTITY = "min-w-0 [grid-column:1/-1] @sm:[grid-column:auto]";
const TITLE_ROW = "trace-title-row flex min-w-0 flex-wrap items-center gap-2";
const MODEL_NAME = "trace-model-name block max-w-full min-w-0 truncate text-sm font-semibold text-foreground";
const TAG_ROW = "trace-tag-group flex flex-wrap items-center gap-1.5";
const SUBLINE_GROUP = "trace-subline-group flex flex-wrap items-center gap-2.5";
const SUBLINE = "trace-subline inline-block text-xs leading-relaxed text-muted-foreground";
const SUBLINE_MONO = `${SUBLINE} mono font-mono`;
const METRIC_STACK = "trace-metric-stack flex min-w-0 flex-col items-start gap-0.5 text-left";
const METRIC_VALUE = "text-sm font-semibold tabular-nums";
const METRIC_CAPTION = "text-xs text-faint";
const ACTIONS = "action-group flex flex-wrap items-center justify-end gap-2";

export function SessionList({ items }: SessionListProps) {
  const { t } = useI18n();
  if (!items.length) {
    return <EmptyState title={t("sessions.noFound")} detail={t("sessions.noFoundDetail")} icon={undefined} />;
  }

  return (
    <div className={LIST}>
      <div className={LIST_HEAD}>
        <span>{t("sessions.title")}</span>
        <span>{t("common.requests")}</span>
        <span>{t("sessions.health")}</span>
        <span>{t("common.tokens")}</span>
        <span>{t("common.actions")}</span>
      </div>
      {items.map((item) => (
        <article key={item.session_id} className={ROW}>
          <div className={IDENTITY}>
            <div className={TITLE_ROW}>
              <strong className={MODEL_NAME}>{item.last_model || item.session_id}</strong>
              <div className={TAG_ROW}>
                <InlineTag tone="accent" title={undefined}>
                  {item.session_source || "session"}
                </InlineTag>
                {item.project ? (
                  <InlineTag tone="default" title={item.project.root}>
                    {projectName(item.project.root)}
                  </InlineTag>
                ) : null}
                {(item.providers || []).map((provider) => (
                  <InlineTag key={provider} title={undefined}>
                    {formatProviderTag(provider)}
                  </InlineTag>
                ))}
              </div>
            </div>
            <div className={SUBLINE_GROUP}>
              <span className={SUBLINE_MONO}>{item.session_id}</span>
              <span className={SUBLINE}>
                {t("sessions.last")} {formatDateTime(item.last_seen)}
              </span>
            </div>
          </div>
          <div className={METRIC_STACK}>
            <strong className={METRIC_VALUE}>{item.request_count}</strong>
            <span className={METRIC_CAPTION}>
              {t("sessions.streams")} {item.stream_count || 0}
            </span>
          </div>
          <div className={METRIC_STACK}>
            <strong className={cn(METRIC_VALUE, item.failed_request > 0 ? "status-err text-danger" : "status-ok text-success")}>
              {Number(item.success_rate ?? 0).toFixed(1)}%
            </strong>
            <span className={METRIC_CAPTION}>ttft {formatDuration(item.avg_ttft ?? 0)}</span>
          </div>
          <div className={METRIC_STACK}>
            <strong className={METRIC_VALUE} title={String(item.total_tokens ?? 0)}>
              {formatTokenCount(item.total_tokens ?? 0)}
            </strong>
            <span className={METRIC_CAPTION}>
              {t("sessions.duration")} {formatDuration(item.total_duration_ms ?? 0)}
            </span>
          </div>
          <div className={ACTIONS}>
            <Button asChild variant="default" size="icon">
              <Link
                to={`/sessions/${encodeURIComponent(item.session_id)}`}
                title={t("requests.viewSession")}
                aria-label={t("requests.viewSession")}
              >
                <Layers size={16} aria-hidden="true" />
              </Link>
            </Button>
          </div>
        </article>
      ))}
    </div>
  );
}
