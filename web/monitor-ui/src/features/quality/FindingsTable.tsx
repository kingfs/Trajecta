import { Link } from "react-router-dom";
import { InlineTag } from "@/components/patterns/badges";
import type { Finding } from "@/lib/api/schemas";
import { useI18n } from "@/lib/i18n";

/* Findings as 64px rows (Task 3.33): level / category / title / trace / model / time / open. */
export function FindingsTable({ items }: { items: readonly Finding[] }) {
  const { t } = useI18n();
  return (
    <div data-slot="findings-table" className="grid overflow-hidden rounded-lg border border-border-subtle bg-card">
      <div className="hidden grid-cols-[0.6fr_0.8fr_1.6fr_1fr_0.9fr_0.9fr_auto] gap-2 border-b border-border-subtle bg-secondary px-4 py-2 text-label font-medium tracking-[0.04em] text-faint uppercase md:grid">
        <span>{t("audit.severity")}</span>
        <span>{t("audit.category")}</span>
        <span>{t("audit.title")}</span>
        <span>{t("common.trace")}</span>
        <span>{t("common.detector")}</span>
        <span>{t("common.node")}</span>
        <span>{t("common.actions")}</span>
      </div>
      {items.map((finding) => (
        <div
          key={`${finding.trace_id}-${finding.id}`}
          data-slot="finding-row"
          className="grid min-h-12 grid-cols-2 items-center gap-2 border-b border-border-subtle px-4 py-2 last:border-b-0 md:min-h-16 md:grid-cols-[0.6fr_0.8fr_1.6fr_1fr_0.9fr_0.9fr_auto]"
        >
          <InlineTag tone={finding.severity === "high" || finding.severity === "critical" ? "danger" : "gold"}>
            {finding.severity}
          </InlineTag>
          <span className="truncate text-xs text-muted-foreground">{finding.category}</span>
          <span className="min-w-0 truncate text-sm text-foreground" title={finding.title}>
            {finding.title || finding.category}
          </span>
          <Link
            className="hidden truncate font-mono text-xs text-brand-strong hover:underline md:block"
            to={`/traces/${encodeURIComponent(finding.trace_id)}`}
          >
            {finding.trace_id.slice(0, 12)}
          </Link>
          <span className="hidden truncate text-xs text-muted-foreground md:block">{finding.detector || "—"}</span>
          <span className="hidden truncate font-mono text-xs text-muted-foreground md:block">{finding.node_id || "—"}</span>
          <Link
            className="justify-self-end text-xs font-medium text-brand-strong hover:underline"
            to={`/traces/${encodeURIComponent(finding.trace_id)}?tab=audit`}
          >
            {t("audit.openFinding")}
          </Link>
        </div>
      ))}
    </div>
  );
}
