import { EmptyState } from "@/components/patterns/empty-state";
import type { SessionDetail } from "@/lib/api/schemas";
import { useI18n } from "@/lib/i18n";
import { SessionTraces } from "../SessionTraces";

export default function TracesTab({ detail }: { detail: SessionDetail | null }) {
  const { t } = useI18n();
  const traces = detail?.traces ?? [];
  if (traces.length === 0) {
    return <EmptyState title={t("traceList.empty")} />;
  }
  return <SessionTraces traces={traces} />;
}
