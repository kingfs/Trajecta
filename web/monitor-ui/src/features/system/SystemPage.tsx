import { TabbedPage } from "@/components/patterns/tabbed-page";
import { useI18n } from "@/lib/i18n";
import { AnalysisQueuePanel } from "@/routes/system/AnalysisQueuePanel";
import { DatabasePanel } from "@/routes/system/DatabasePanel";
import { NetworkProxyPanel } from "@/routes/system/NetworkProxyPanel";
import { SlowQueryPanel } from "@/routes/system/SlowQueryPanel";
import { TLSPanel } from "@/routes/system/TLSPanel";
import { ToolsPanel } from "@/routes/system/ToolsPanel";
import { ProjectsHealthPanel } from "./ProjectsHealthPanel";
import { RuntimePanel } from "./RuntimePanel";
import { StatusSummary } from "./StatusSummary";

/* System in six tabs (Task 3.36): runtime, database, queue, network, TLS, tools. */
export function SystemPage() {
  const { t } = useI18n();
  return (
    <div className="flex flex-col gap-4 pt-2">
      <StatusSummary />
      <TabbedPage
        title={t("nav.system")}
        tabs={[
          {
            id: "runtime",
            label: t("system.tabRuntime"),
            element: <RuntimePanel />,
          },
          {
            id: "database",
            label: t("system.tabDatabase"),
            element: (
              <div className="flex flex-col gap-4">
                <DatabasePanel />
                <SlowQueryPanel />
              </div>
            ),
          },
          {
            id: "queue",
            label: t("system.tabQueue"),
            element: (
              <div className="flex flex-col gap-4">
                <AnalysisQueuePanel />
                <ProjectsHealthPanel />
              </div>
            ),
          },
          { id: "network", label: t("system.tabNetworkProxy"), element: <NetworkProxyPanel /> },
          { id: "tls", label: t("system.tabTLS"), element: <TLSPanel /> },
          { id: "tools", label: t("system.tabTools"), element: <ToolsPanel /> },
        ]}
      />
    </div>
  );
}
