import { Link } from "react-router-dom";
import { InlineTag } from "@/components/patterns/badges";
import { Button } from "@/components/ui/button";
import { localizedFindingText } from "@/features/quality/findingText";
import type { Finding } from "@/lib/api/schemas";
import { formatEvidenceTarget } from "@/lib/conversation";
import { useI18n } from "@/lib/i18n";
import { buildTraceLink } from "@/lib/monitor";

/*
 * The cross-trace findings list, laid out as the new dashboard's table (PR
 * #147): one header row with severity, category, title, trace, detector, node
 * and actions in fixed columns. The finding column shows only the localized
 * title so rows stay compact; the localized description lives in the title
 * tooltip on that cell. Evidence links, detector version and both trace
 * destinations stay as a full-width second line and action links.
 *
 * The legacy `.finding-list` / `.finding-card` tokens stay on the root and
 * rows: the smoke suite addresses the rows through them.
 */
const ROW_GRID =
  "grid gap-2 md:grid-cols-[minmax(0,0.6fr)_minmax(0,0.8fr)_minmax(0,1.6fr)_minmax(0,1fr)_minmax(0,0.9fr)_minmax(0,0.9fr)_auto] md:items-start md:gap-3";
const LABEL = "text-label font-semibold tracking-[0.08em] uppercase text-faint";
const MUTED = "text-xs leading-relaxed text-muted-foreground";
const MOBILE_LABEL = `${LABEL} md:hidden`;

export function FindingsTable({ items }: { items: readonly Finding[] }) {
  const { t, language } = useI18n();
  return (
    <div data-slot="findings-table" className="finding-list grid overflow-hidden rounded-lg border border-border-subtle bg-card">
      <div className={`hidden border-b border-border-subtle bg-secondary px-4 py-2.5 ${ROW_GRID} md:grid`}>
        <span className={LABEL}>{t("common.severity")}</span>
        <span className={LABEL}>{t("audit.category")}</span>
        <span className={LABEL}>{t("audit.title")}</span>
        <span className={LABEL}>{t("common.trace")}</span>
        <span className={LABEL}>{t("common.detector")}</span>
        <span className={LABEL}>{t("common.node")}</span>
        <span className={`${LABEL} text-right`}>{t("common.actions")}</span>
      </div>
      {items.map((finding) => {
        const evidenceTarget = formatEvidenceTarget(finding.evidence_path || finding.node_id || "");
        const text = localizedFindingText(finding, language);
        return (
          <article
            key={`${finding.trace_id}-${finding.id}`}
            data-slot="finding-row"
            className="finding-card grid gap-2 border-b border-border-subtle px-4 py-3 last:border-0 hover:bg-accent/40"
          >
            <div className={ROW_GRID}>
              <div className="flex min-w-0 flex-wrap items-center gap-1.5">
                <InlineTag tone={finding.severity === "high" || finding.severity === "critical" ? "danger" : "gold"}>
                  {finding.severity}
                </InlineTag>
              </div>
              <div className="min-w-0">
                <span className={MOBILE_LABEL}>{t("audit.category")}</span>
                <span className="block truncate text-xs text-muted-foreground" title={finding.category}>
                  {finding.category || "—"}
                </span>
              </div>
              <div className="min-w-0" title={text.description || undefined}>
                <strong className={`block text-sm font-semibold wrap-anywhere text-foreground${text.description ? " cursor-help" : ""}`}>
                  {text.title || finding.category}
                </strong>
              </div>
              <div className="min-w-0">
                <span className={MOBILE_LABEL}>{t("common.trace")}</span>
                <Link
                  className="mono block truncate font-mono text-xs text-brand-strong hover:underline"
                  title={finding.trace_id}
                  to={`/traces/${encodeURIComponent(finding.trace_id)}`}
                >
                  {finding.trace_id}
                </Link>
              </div>
              <div className="min-w-0">
                <span className={MOBILE_LABEL}>{t("common.detector")}</span>
                <span
                  className="block truncate text-xs text-muted-foreground"
                  title={`${finding.detector || "-"} ${finding.detector_version || ""}`.trim()}
                >
                  {`${finding.detector || "-"} ${finding.detector_version || ""}`.trim()}
                </span>
              </div>
              <div className="min-w-0">
                <span className={MOBILE_LABEL}>{t("common.node")}</span>
                <span className="mono block truncate font-mono text-xs text-muted-foreground" title={finding.node_id}>
                  {finding.node_id || "—"}
                </span>
              </div>
              <div className="action-group flex flex-wrap items-center gap-2 md:justify-end">
                <Button asChild variant="ghost" size="sm">
                  <Link to={`/traces/${encodeURIComponent(finding.trace_id)}?tab=audit`}>{t("audit.openFinding")}</Link>
                </Button>
                <Button asChild variant="ghost" size="sm">
                  <Link to={`/traces/${encodeURIComponent(finding.trace_id)}?tab=protocol`}>{t("audit.protocol")}</Link>
                </Button>
              </div>
            </div>
            <div className="finding-card-where flex min-w-0 flex-wrap items-center gap-2">
              <Link
                className="mono inline-flex min-w-0 flex-wrap items-center gap-2 font-mono text-xs text-brand hover:underline"
                to={buildTraceLink(finding.trace_id, "quality", "", "conversation", "", finding.node_id || finding.evidence_path || "")}
                title={finding.evidence_path || finding.node_id}
              >
                {t("conversation.openStep")}
                <span className={`finding-card-where-label mono ${MUTED}`}>{evidenceTarget}</span>
              </Link>
            </div>
          </article>
        );
      })}
    </div>
  );
}
