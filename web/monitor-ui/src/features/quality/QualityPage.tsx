import { useSearchParams } from "react-router-dom";
import { TabbedPage } from "@/components/patterns/tabbed-page";
import { useI18n } from "@/lib/i18n";
import { AnalysisPanel } from "@/routes/quality/AnalysisPanel";
import { DataHealthPanel } from "@/routes/quality/DataHealthPanel";
import { FindingsPanel } from "@/routes/quality/FindingsPanel";
import { LineagePanel } from "@/routes/quality/LineagePanel";
import { SecurityPanel } from "./SecurityPanel";

/*
 * Quality in three tabs (Task 3.32): Issues (findings + lineage), Security
 * (masks/mappings/suppressions as sub-tabs) and Analysis (jobs + queue health).
 * Old ?tab= values are mapped onto the new ones so bookmarks keep working; the
 * retired `xir` value lands on Issues (the structure page is API-only now).
 */
const LEGACY_TABS: Record<string, string> = {
  findings: "issues",
  xir: "issues",
  lineage: "issues",
  masks: "security",
  mappings: "security",
  suppressions: "security",
  analysis: "analysis",
  health: "analysis",
};

export function QualityPage() {
  const { t } = useI18n();
  const [searchParams] = useSearchParams();
  const requested = searchParams.get("tab") || "";
  const mapped = LEGACY_TABS[requested] || "issues";
  const migrated = requested === "xir";

  return (
    <TabbedPage
      title={t("nav.quality")}
      defaultTab={mapped}
      tabs={[
        {
          id: "issues",
          label: t("quality.tabIssues"),
          element: (
            <div className="flex flex-col gap-4">
              {migrated ? (
                <p className="m-0 rounded-md border border-warning-border bg-warning-soft px-3 py-2 text-xs text-warning-strong">
                  {t("quality.xirMigrated")}
                </p>
              ) : null}
              <FindingsPanel />
              {searchParams.has("response_id") || searchParams.has("request_audit_id") ? <LineagePanel /> : null}
            </div>
          ),
        },
        {
          id: "security",
          label: t("quality.tabSecurity"),
          element: <SecurityPanel />,
        },
        {
          id: "analysis",
          label: t("quality.tabAnalysis"),
          element: (
            <div className="flex flex-col gap-4">
              <AnalysisPanel />
              <DataHealthPanel />
            </div>
          ),
        },
      ]}
    />
  );
}
