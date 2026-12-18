import { useSearchParams } from "react-router-dom";
import { TabbedPage } from "@/components/patterns/tabbed-page";
import { useI18n } from "@/lib/i18n";
import { FindingsPanel } from "@/routes/quality/FindingsPanel";
import { XirStructurePanel } from "@/routes/quality/XirStructurePanel";
import { AnalysisPanel } from "./AnalysisPanel";
import { SecurityPanel } from "./SecurityPanel";

/*
 * Quality in four tabs: Issues (findings), Security (masks/mappings/
 * suppressions as sub-tabs), Analysis (jobs + queue health) and the interactive
 * XIR structure map (retained from the pre-redesign UI as a hard requirement;
 * it reads only static structure metadata and the detection-plugin catalog).
 * Old ?tab= values are mapped onto the new ones so bookmarks keep working.
 */
const LEGACY_TABS: Record<string, string> = {
  findings: "issues",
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
  const mapped = requested === "xir" ? "xir" : LEGACY_TABS[requested] || "issues";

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
              <FindingsPanel />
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
          element: <AnalysisPanel />,
        },
        {
          id: "xir",
          label: t("quality.tabXir"),
          element: <XirStructurePanel />,
        },
      ]}
    />
  );
}
