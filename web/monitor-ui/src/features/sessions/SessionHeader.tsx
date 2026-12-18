import { ArrowLeft } from "lucide-react";
import { Link } from "react-router-dom";
import { InlineTag } from "@/components/patterns/badges";
import type { SessionListItem } from "@/lib/api/schemas";
import { useI18n } from "@/lib/i18n";
import { formatTokenCount } from "@/lib/monitor";

/*
 * The session health line (Task 3.10). Four cards became one row under the H1:
 * requests, success rate, failures, tokens. A panel of its own would repeat the
 * same four numbers one screen lower.
 */
export function SessionHeader({ summary, backLink }: { summary?: SessionListItem; backLink: string }) {
  const { t } = useI18n();
  if (!summary) {
    return null;
  }
  const success = summary.request_count > 0 ? Math.round((summary.success_request / summary.request_count) * 1000) / 10 : 0;
  return (
    <div data-slot="session-header" className="flex flex-wrap items-center gap-2 text-sm text-muted-foreground">
      <Link to={backLink} className="inline-flex items-center gap-1 text-xs text-brand-strong hover:underline">
        <ArrowLeft size={14} aria-hidden="true" />
        {t("sessionDetail.backToSessions")}
      </Link>
      <span className="text-faint">·</span>
      <span className="tabular-nums">
        {summary.request_count} {t("common.requests")}
      </span>
      <span className="text-faint">·</span>
      <span className="tabular-nums">{success}%</span>
      <span className="text-faint">·</span>
      <span className="tabular-nums">
        {summary.failed_request} {t("common.failed")}
      </span>
      <span className="text-faint">·</span>
      <span className="tabular-nums">{formatTokenCount(summary.total_tokens)} token</span>
      {summary.last_model ? <InlineTag tone="accent">{summary.last_model}</InlineTag> : null}
      {summary.providers?.length ? <InlineTag>{summary.providers.join(" · ")}</InlineTag> : null}
    </div>
  );
}
