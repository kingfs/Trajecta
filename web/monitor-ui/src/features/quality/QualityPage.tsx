import { useState } from "react";
import { useSearchParams } from "react-router-dom";
import { TabbedPage } from "@/components/patterns/tabbed-page";
import { Button } from "@/components/ui/button";
import { useI18n } from "@/lib/i18n";
import { AnalysisPanel } from "@/routes/quality/AnalysisPanel";
import { DataHealthPanel } from "@/routes/quality/DataHealthPanel";
import { FindingsPanel } from "@/routes/quality/FindingsPanel";
import { LineagePanel } from "@/routes/quality/LineagePanel";
import { SecretMappingsPanel } from "@/routes/quality/SecretMappingsPanel";
import { SecretSuppressionsPanel } from "@/routes/quality/SecretSuppressionsPanel";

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
  const [securityTab, setSecurityTab] = useState<"masks" | "mappings" | "suppressions">("masks");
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
          element: (
            <div className="flex flex-col gap-3">
              <div className="flex flex-wrap gap-1">
                <Button variant={securityTab === "masks" ? "primary" : "ghost"} size="sm" onClick={() => setSecurityTab("masks")}>
                  {t("quality.masks")}
                </Button>
                <Button variant={securityTab === "mappings" ? "primary" : "ghost"} size="sm" onClick={() => setSecurityTab("mappings")}>
                  {t("quality.tabMappings")}
                </Button>
                <Button
                  variant={securityTab === "suppressions" ? "primary" : "ghost"}
                  size="sm"
                  onClick={() => setSecurityTab("suppressions")}
                >
                  {t("quality.tabSuppressions")}
                </Button>
              </div>
              {securityTab === "masks" ? <FindingsPanel /> : null}
              {securityTab === "mappings" ? <SecretMappingsPanel /> : null}
              {securityTab === "suppressions" ? <SecretSuppressionsPanel /> : null}
            </div>
          ),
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
