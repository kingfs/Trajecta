import { Layers } from "lucide-react";
import { Link } from "react-router-dom";
import type { SessionListItem } from "../../lib/api/schemas";
import { useI18n } from "../../lib/i18n";
import { formatDateTime, formatDuration, formatProviderTag, formatTokenCount, projectName } from "../../lib/monitor";
import { InlineTag } from "../patterns/badges";
import { EmptyState } from "../patterns/empty-state";
import { Button } from "../ui/button";

export type SessionListProps = {
  items: readonly SessionListItem[];
};

export function SessionList({ items }: SessionListProps) {
  const { t } = useI18n();
  if (!items.length) {
    return <EmptyState title={t("sessions.noFound")} detail={t("sessions.noFoundDetail")} icon={undefined} />;
  }

  return (
    <div className="session-table">
      <div className="session-table-head">
        <span>{t("sessions.title")}</span>
        <span>{t("common.requests")}</span>
        <span>{t("sessions.health")}</span>
        <span>{t("common.tokens")}</span>
        <span>{t("common.actions")}</span>
      </div>
      {items.map((item) => (
        <article key={item.session_id} className="session-row">
          <div>
            <div className="trace-title-row">
              <strong className="trace-model-name">{item.last_model || item.session_id}</strong>
              <div className="trace-tag-group">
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
            <div className="trace-subline-group">
              <span className="trace-subline mono">{item.session_id}</span>
              <span className="trace-subline">
                {t("sessions.last")} {formatDateTime(item.last_seen)}
              </span>
            </div>
          </div>
          <div className="trace-metric-stack">
            <strong>{item.request_count}</strong>
            <span>
              {t("sessions.streams")} {item.stream_count || 0}
            </span>
          </div>
          <div className="trace-metric-stack">
            <strong className={item.failed_request > 0 ? "status-err" : "status-ok"}>{Number(item.success_rate ?? 0).toFixed(1)}%</strong>
            <span>ttft {formatDuration(item.avg_ttft ?? 0)}</span>
          </div>
          <div className="trace-metric-stack">
            <strong title={String(item.total_tokens ?? 0)}>{formatTokenCount(item.total_tokens ?? 0)}</strong>
            <span>
              {t("sessions.duration")} {formatDuration(item.total_duration_ms ?? 0)}
            </span>
          </div>
          <div className="action-group">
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
