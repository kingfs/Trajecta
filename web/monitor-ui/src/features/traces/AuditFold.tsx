import { InlineTag } from "@/components/patterns/badges";
import { EmptyState } from "@/components/patterns/empty-state";
import type { TraceDetail } from "@/lib/api/schemas";
import { useI18n } from "@/lib/i18n";

/*
 * The audit fold is "findings + mask events", not the XIR debug view (Task 3.6).
 * It reads the audit summary the shell already carries, so opening it costs no
 * request and the XIR endpoint stays API-only.
 */
export function AuditFold({ audit }: { audit: NonNullable<TraceDetail["audit"]> | undefined }) {
  const { t } = useI18n();
  if (!audit || audit.total === 0) {
    return <EmptyState compact title={t("audit.noFindings")} detail={t("audit.noFindingsDetail")} />;
  }
  return (
    <div className="flex flex-wrap items-center gap-2">
      <InlineTag tone="danger">{t("audit.totalFindings", { count: audit.total })}</InlineTag>
      <InlineTag>{t("requests.auditMasked", { count: audit.masked })}</InlineTag>
      {audit.credential > 0 ? <InlineTag tone="gold">credential {audit.credential}</InlineTag> : null}
      {audit.pii > 0 ? <InlineTag tone="gold">pii {audit.pii}</InlineTag> : null}
    </div>
  );
}
