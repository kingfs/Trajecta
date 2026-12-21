import { ArrowLeft } from "lucide-react";
import { Link } from "react-router-dom";
import { DetailMetaPill, InlineTag } from "@/components/patterns/badges";
import type { Project, SessionListItem } from "@/lib/api/schemas";
import { useI18n } from "@/lib/i18n";
import { formatDateTime, formatProviderTag, formatTokenCount, projectName } from "@/lib/monitor";

type Translate = (key: string, values?: Record<string, unknown>) => string;

/** The session list filtered to one project; the project tag links here. */
function projectHref(rootKey: string) {
  return `/traces?tab=sessions&project=${encodeURIComponent(rootKey || "")}`;
}

/** The full root, plus the switch a session made after it started. */
function projectTitle(project: Project, t: Translate) {
  const parts = [project.root];
  if (project.latest_root && project.latest_root !== project.root) {
    parts.push(t("projects.switchedTo", { root: project.latest_root }));
  }
  if (project.source) parts.push(project.source);
  return parts.join(" · ");
}

function successRateOf(summary: SessionListItem, fallback: number) {
  if (summary.request_count <= 0) {
    return fallback;
  }
  return Math.round((summary.success_request / summary.request_count) * 1000) / 10;
}

/*
 * The session health line under the H1.
 *
 * The redesigned session page replaced the old summary cards with one line of
 * readings under the title: the back link, the four counts, the model and
 * provider tags and the project the session declared. First-seen and last-seen
 * stay as a second line of metadata pills because the old header carried them
 * and nothing else on the page does.
 */
export function SessionHeader({ summary, project, backLink }: { summary?: SessionListItem; project?: Project; backLink: string }) {
  const { t } = useI18n();
  if (!summary) {
    return null;
  }
  const successRate = successRateOf(summary, Number(summary.success_rate || 0));
  const providers = summary.providers || [];
  return (
    <section data-slot="session-header" aria-label={t("sessionDetail.sessionHealth")} className="flex flex-col gap-2">
      <div className="flex flex-wrap items-center gap-x-2 gap-y-1.5 text-sm text-muted-foreground">
        <Link to={backLink} className="inline-flex items-center gap-1 text-xs text-brand-strong hover:underline">
          <ArrowLeft size={14} aria-hidden="true" />
          {t("sessionDetail.backToSessions")}
        </Link>
        <span className="text-faint" aria-hidden="true">
          ·
        </span>
        <span className="tabular-nums">
          {summary.request_count} {t("common.requests")}
        </span>
        <span className="text-faint" aria-hidden="true">
          ·
        </span>
        <span className="tabular-nums">{successRate}%</span>
        <span className="text-faint" aria-hidden="true">
          ·
        </span>
        <span className="tabular-nums">
          {summary.failed_request} {t("common.failed")}
        </span>
        <span className="text-faint" aria-hidden="true">
          ·
        </span>
        <span className="tabular-nums">
          {formatTokenCount(summary.total_tokens)} {t("metric.totalTokens")}
        </span>
        {summary.last_model ? <InlineTag tone="accent">{summary.last_model}</InlineTag> : null}
        {summary.session_source ? <InlineTag>{summary.session_source}</InlineTag> : null}
        {providers.map((provider) => (
          <InlineTag key={provider}>{formatProviderTag(provider)}</InlineTag>
        ))}
        {project?.root ? (
          <Link to={projectHref(project.root_key)} title={projectTitle(project, t)}>
            <InlineTag tone="green">{projectName(project.root)}</InlineTag>
          </Link>
        ) : null}
      </div>
      <div className="flex min-w-0 max-w-full flex-wrap items-center gap-2 detail-meta-strip">
        <DetailMetaPill label={t("sessionDetail.firstSeen")} value={formatDateTime(summary.first_seen)} />
        <DetailMetaPill label={t("sessionDetail.lastSeen")} value={formatDateTime(summary.last_seen)} />
      </div>
    </section>
  );
}
