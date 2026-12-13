import { Link } from "react-router-dom";
import { EmptyState } from "@/components/patterns/empty-state";
import { Button } from "@/components/ui/button";
import type { SessionDetail } from "@/lib/api/schemas";
import { useI18n } from "@/lib/i18n";
import { SessionTraces } from "../SessionTraces";

export default function TracesTab({ detail }: { detail: SessionDetail | null }) {
  const { t } = useI18n();
  const traces = detail?.traces ?? [];
  if (traces.length === 0) {
    return (
      <EmptyState
        title={t("traceList.empty")}
        action={
          <Button asChild variant="primary" className="min-h-11">
            <Link to="/traces">{t("nav.traces")}</Link>
          </Button>
        }
      />
    );
  }
  return <SessionTraces traces={traces} />;
}
