import { InlineTag, type InlineTagTone } from "@/components/patterns/badges";
import { useJSON } from "@/hooks/useJSON";
import { apiPaths } from "@/lib/api";
import { useI18n } from "@/lib/i18n";

/*
 * The new dashboard's three status pills, built from the reads the system page
 * already owns rather than from placeholder values: the Go runtime snapshot,
 * the database snapshot and the analysis-queue settings. A failed or missing
 * read is reported as unknown instead of a green checkmark.
 */
type RuntimeFacts = { go_version?: string };
type DatabaseFacts = { unsupported?: boolean; supported?: boolean; driver?: string };
type QueueView = { runtime_attached?: boolean };

export function StatusSummary() {
  const { t } = useI18n();
  const runtime = useJSON<RuntimeFacts>(apiPaths.systemRuntime, []);
  const database = useJSON<DatabaseFacts>(apiPaths.systemDatabase, []);
  const queue = useJSON<QueueView>(apiPaths.settingsAnalysisQueue, []);

  let process = "—";
  let processTone: InlineTagTone = "default";
  if (runtime.error) {
    process = t("system.stateUnknown");
    processTone = "gold";
  } else if (runtime.data) {
    if (runtime.data.go_version) {
      process = t("system.stateRunning");
      processTone = "green";
    } else {
      // A 200 without the runtime facts is not proof the process is healthy;
      // say unknown instead of painting a green check.
      process = t("system.stateUnknown");
      processTone = "gold";
    }
  }

  let databaseStatus = "—";
  let databaseTone: InlineTagTone = "default";
  if (database.error) {
    databaseStatus = t("system.stateUnknown");
    databaseTone = "gold";
  } else if (database.data) {
    if (database.data.unsupported === true || database.data.supported === false) {
      databaseStatus = t("system.unsupportedState");
    } else if (database.data.supported === true) {
      databaseStatus = t("system.stateRunning");
      databaseTone = "green";
    } else {
      databaseStatus = t("system.stateUnknown");
      databaseTone = "gold";
    }
  }

  let queueStatus = "—";
  let queueTone: InlineTagTone = "default";
  if (queue.error) {
    queueStatus = t("system.stateUnknown");
    queueTone = "gold";
  } else if (queue.data) {
    if (queue.data.runtime_attached === true) {
      queueStatus = t("system.stateRunning");
      queueTone = "green";
    } else if (queue.data.runtime_attached === false) {
      queueStatus = t("system.queueDetached");
      queueTone = "gold";
    } else {
      queueStatus = t("system.stateUnknown");
      queueTone = "gold";
    }
  }

  return (
    <section data-slot="status-summary" className="flex flex-wrap items-center gap-2" aria-label={t("system.statusSummary")}>
      <InlineTag tone={processTone}>
        {t("system.statusProcess")}: {process}
      </InlineTag>
      <InlineTag tone={databaseTone}>
        {t("system.statusDatabase")}: {databaseStatus}
      </InlineTag>
      <InlineTag tone={queueTone}>
        {t("system.statusQueue")}: {queueStatus}
      </InlineTag>
    </section>
  );
}
