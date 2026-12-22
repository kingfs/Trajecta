import { Layers } from "lucide-react";
import type { CSSProperties, Ref } from "react";
import { Link } from "react-router-dom";
import { InlineTag } from "@/components/patterns/badges";
import { Button } from "@/components/ui/button";
import { useI18n } from "@/lib/i18n";
import { formatDateTime, formatDuration, formatProviderTag, formatTokenCount, projectName } from "@/lib/monitor";
import { cn } from "@/lib/utils";
import { type SessionRowItem, sessionOpenPath } from "./sessionRowModel";

/*
 * One session row of the redesigned session table (PR #147) with every field
 * the legacy SessionList showed: the last model as the title, the session id
 * and last-seen time as the subline, the source / project / provider tags, the
 * request count and streaming count, success rate and TTFT, total tokens and
 * total duration, and the session jump in both the subline and the action.
 *
 * The legacy class tokens (`session-row`, `trace-model-name`,
 * `trace-tag-group`, `trace-metric-stack`, ...) stay on their elements: the
 * smoke suite queries them. The breakpoint is a container query, so the row
 * keeps its two-column compact reading inside any surface that embeds it.
 */
const SESSION_DESKTOP_COLUMNS = "@min-[760px]:grid-cols-[minmax(0,1.9fr)_minmax(78px,0.5fr)_minmax(120px,0.8fr)_minmax(140px,0.9fr)_118px]";

export const SESSION_TABLE_COLUMNS = SESSION_DESKTOP_COLUMNS;

const ROW = "session-row block min-w-0 border-t-0 border-b border-border-subtle px-4 py-3 last:border-b-0 hover:bg-accent/40";
const ROW_GRID =
  "session-row-grid grid min-w-0 grid-cols-2 items-start gap-x-3 gap-y-2 [grid-template-areas:'identity_identity'_'requests_health'_'tokens_actions'] @min-[760px]:items-center @min-[760px]:gap-2.5 @min-[760px]:[grid-template-areas:none] " +
  SESSION_DESKTOP_COLUMNS;
const IDENTITY = "min-w-0 [grid-area:identity] @min-[760px]:[grid-area:auto]";
const TITLE_ROW = "trace-title-row flex min-w-0 flex-wrap items-center gap-2";
const MODEL_NAME = "trace-model-name block max-w-full min-w-0 truncate text-sm font-semibold text-foreground";
const TAG_ROW = "trace-tag-group flex flex-wrap items-center gap-1.5";
const SUBLINE_GROUP = "trace-subline-group flex min-w-0 flex-wrap items-center gap-2.5";
const SUBLINE = "trace-subline inline-block text-xs leading-relaxed text-muted-foreground";
const SUBLINE_MONO = `${SUBLINE} mono font-mono`;
const METRIC_STACK = "trace-metric-stack flex min-w-0 flex-col items-start gap-0.5 text-left";
const METRIC_VALUE = "text-sm font-semibold tabular-nums";
const METRIC_CAPTION = "text-xs text-faint";
const REQUESTS_CELL = `${METRIC_STACK} [grid-area:requests] @min-[760px]:[grid-area:auto]`;
const HEALTH_CELL = `${METRIC_STACK} [grid-area:health] @min-[760px]:[grid-area:auto]`;
const TOKENS_CELL = `${METRIC_STACK} [grid-area:tokens] @min-[760px]:[grid-area:auto]`;
const ACTIONS = "action-group flex flex-wrap items-center justify-end gap-2 [grid-area:actions] @min-[760px]:[grid-area:auto]";

export type SessionRowProps = {
  item: SessionRowItem;
  /** Set by a virtualized table so the row can be measured and positioned. */
  articleRef?: Ref<HTMLElement>;
  style?: CSSProperties;
  dataIndex?: number;
};

export function SessionRow({ item, articleRef, style, dataIndex }: SessionRowProps) {
  const { t } = useI18n();
  const path = sessionOpenPath(item);
  const model = item.last_model || item.session_id;
  const failed = Number(item.failed_request || 0) > 0;
  return (
    <article
      ref={articleRef}
      style={style}
      data-index={dataIndex}
      data-slot="session-row"
      className={cn(ROW, failed && "session-row-failed")}
    >
      <div className={ROW_GRID}>
        <div className={IDENTITY}>
          <div className={TITLE_ROW}>
            <strong className={MODEL_NAME} title={model}>
              {model}
            </strong>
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
          <div className={cn(SUBLINE_GROUP, "mt-1.5")}>
            {path ? (
              <Link
                className="trace-session-link mono min-w-0 truncate font-mono text-xs text-brand-strong hover:underline"
                to={path}
                title={item.session_id}
              >
                {item.session_id}
              </Link>
            ) : (
              <span className={SUBLINE_MONO}>{item.session_id}</span>
            )}
            <span className={SUBLINE}>
              {t("sessions.last")} {formatDateTime(item.last_seen)}
            </span>
          </div>
        </div>

        <div className={REQUESTS_CELL}>
          <strong className={METRIC_VALUE}>{item.request_count}</strong>
          <span className={METRIC_CAPTION}>
            {t("sessions.streams")} {item.stream_count || 0}
          </span>
        </div>

        <div className={HEALTH_CELL}>
          <strong className={cn(METRIC_VALUE, failed ? "status-err text-danger" : "status-ok text-success")}>
            {Number(item.success_rate ?? 0).toFixed(1)}%
          </strong>
          <span className={METRIC_CAPTION}>ttft {formatDuration(item.avg_ttft ?? 0)}</span>
        </div>

        <div className={TOKENS_CELL}>
          <strong className={METRIC_VALUE} title={String(item.total_tokens ?? 0)}>
            {formatTokenCount(item.total_tokens ?? 0)}
          </strong>
          <span className={METRIC_CAPTION}>
            {t("sessions.duration")} {formatDuration(item.total_duration_ms ?? 0)}
          </span>
        </div>

        <div className={ACTIONS}>
          {path ? (
            <Button asChild variant="default" size="icon">
              <Link to={path} title={t("requests.viewSession")} aria-label={t("requests.viewSession")}>
                <Layers size={16} aria-hidden="true" />
              </Link>
            </Button>
          ) : null}
        </div>
      </div>
    </article>
  );
}
