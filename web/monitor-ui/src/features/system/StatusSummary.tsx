import { InlineTag } from "@/components/patterns/badges";
import { useJSON } from "@/hooks/useJSON";
import { apiPaths } from "@/lib/api";
import { useI18n } from "@/lib/i18n";

/*
 * Four status pills (Task 3.36): process, database, queue, TLS. Each read is
 * independent; a missing value is "unknown", never a green check.
 */
type LooseStatus = Record<string, unknown>;

function label(value: unknown, fallback: string): string {
  if (typeof value === "string" && value) return value;
  if (typeof value === "boolean") return value ? "ok" : "degraded";
  return fallback;
}

export function StatusSummary() {
  const { t } = useI18n();
  const runtime = useJSON<LooseStatus>(apiPaths.systemRuntime, []);
  const db = useJSON<LooseStatus>(apiPaths.systemDatabase, []);
  const items = [
    { key: "process", label: t("system.statusProcess"), value: label(runtime.data?.status ?? runtime.data?.state, "—") },
    { key: "database", label: t("system.statusDatabase"), value: label(db.data?.status ?? db.data?.state, "—") },
    { key: "queue", label: t("system.statusQueue"), value: "—" },
    { key: "tls", label: t("system.statusTLS"), value: "—" },
  ];
  return (
    <section data-slot="status-summary" className="flex flex-wrap gap-2" aria-label={t("system.statusSummary")}>
      {items.map((item) => (
        <InlineTag key={item.key}>
          {item.label}: {item.value}
        </InlineTag>
      ))}
    </section>
  );
}
