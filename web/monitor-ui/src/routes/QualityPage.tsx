import { lazy, Suspense } from "react";
import { useSearchParams } from "react-router-dom";
import { EmptyState } from "@/components/patterns/empty-state";
import { TabbedPage } from "@/components/patterns/tabbed-page";
import { useI18n } from "../lib/i18n";
import { AnalysisPanel } from "./quality/AnalysisPanel";
import { DataHealthPanel } from "./quality/DataHealthPanel";
import { FindingsPanel } from "./quality/FindingsPanel";
import { LineagePanel } from "./quality/LineagePanel";
import { SecurityPanel, type SecuritySubTab } from "./quality/SecurityPanel";

// The structure map is the heaviest quality panel (SVG canvas, pan/zoom, the
// plugin overlay); it loads on demand like the About and Plugins routes so the
// findings list every reader opens first stays in the main chunk.
const XirStructurePanel = lazy(() => import("./quality/XirStructurePanel").then((module) => ({ default: module.XirStructurePanel })));

// Quality is grouped into five tabs: Issues (findings), Security (the global
// masking map and its false-positive suppression list), Lineage (the Responses
// request lookup), Analysis (the analysis queue plus derived-data health) and
// the XIR structure map. Every panel the page had before is still mounted in
// one of them; only the top-level strip changed.
//
// The configuration form that used to share this page moved to 系统 → 服务端工具.
// Old `?tab=` values are mapped onto the merged tabs, and a lineage deep link
// still opens the lineage tab instead of the findings list.
const LEGACY_TABS: Record<string, string> = {
  findings: "issues",
  mappings: "security",
  suppressions: "security",
  health: "analysis",
};

export function QualityPage() {
  const { t } = useI18n();
  const [searchParams, setSearchParams] = useSearchParams();
  // Deep links that carry a lineage selector have to land on the lineage tab,
  // otherwise opening a finding from the trace detail view would silently show
  // the findings list instead of the trace it linked to.
  const lineageRequested = searchParams.has("response_id") || searchParams.has("request_audit_id");
  const requested = searchParams.get("tab") || "";
  // `issues` is the canonical default (the URL omits `?tab=` for it). The
  // fallback for an unrecognised/legacy tab may instead be the lineage deep
  // link; it must not be derived from the current `?tab=` value, or clicking
  // the active tab would delete `?tab=` and jump back to Issues.
  const fallbackTab = lineageRequested ? "lineage" : LEGACY_TABS[requested] || "issues";
  // The old mappings/suppressions tabs are both halves of Security; keep the
  // deep link pointing at the half it named.
  const securityInitialTab = requested === "suppressions" ? "suppressions" : "mappings";
  // Each half is still addressable: switching keeps the legacy ?tab= address
  // current so a refresh or a shared link lands on the half being read.
  const selectSecurityTab = (next: SecuritySubTab) => {
    const nextParams = new URLSearchParams(searchParams);
    nextParams.set("tab", next === "suppressions" ? "suppressions" : "mappings");
    setSearchParams(nextParams, { replace: true });
  };

  return (
    <TabbedPage
      title={t("nav.quality")}
      defaultTab="issues"
      fallbackTab={fallbackTab}
      tabs={[
        { id: "issues", label: t("quality.tabIssues"), element: <FindingsPanel /> },
        // The mapping table and suppression list are the two halves of the
        // masking policy. Both lived as separate top-level tabs; Security keeps
        // them one click apart without dropping either.
        {
          id: "security",
          label: t("quality.tabSecurity"),
          element: <SecurityPanel tab={securityInitialTab} onTabChange={selectSecurityTab} />,
        },
        { id: "lineage", label: t("quality.tabLineage"), element: <LineagePanel /> },
        // Data health is pipeline state, not a traffic window, so it carries no
        // range control; see DataHealthPanel. It sits under Analysis with the
        // job queue because both describe the parse pipeline.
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
        // The XIR structure map is static metadata, not a traffic window: the
        // logical shape of the Exchange IR plus the detection-plugin hook
        // overlay. It reads no trace data; see XirStructurePanel.
        {
          id: "xir",
          label: t("quality.tabXir"),
          element: (
            <Suspense fallback={<EmptyState title={t("xir.loading")} detail={t("xir.loadingDetail")} />}>
              <XirStructurePanel />
            </Suspense>
          ),
        },
      ]}
    />
  );
}
