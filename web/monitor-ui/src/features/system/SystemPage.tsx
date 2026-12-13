import { TabbedPage } from "@/components/patterns/tabbed-page";
import { useI18n } from "@/lib/i18n";
import { AnalysisQueuePanel } from "@/routes/system/AnalysisQueuePanel";
import { DatabasePanel } from "@/routes/system/DatabasePanel";
import { HostPanel } from "@/routes/system/HostPanel";
import { NetworkProxyPanel } from "@/routes/system/NetworkProxyPanel";
import { ServerPanel } from "@/routes/system/ServerPanel";
import { SlowQueryPanel } from "@/routes/system/SlowQueryPanel";
import { TLSPanel } from "@/routes/system/TLSPanel";
import { ToolsPanel } from "@/routes/system/ToolsPanel";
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
            element: (
              <div className="flex flex-col gap-4">
                <HostPanel />
                <ServerPanel />
              </div>
            ),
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
          { id: "queue", label: t("system.tabQueue"), element: <AnalysisQueuePanel /> },
          { id: "network", label: t("system.tabNetworkProxy"), element: <NetworkProxyPanel /> },
          { id: "tls", label: t("system.tabTLS"), element: <TLSPanel /> },
          { id: "tools", label: t("system.tabTools"), element: <ToolsPanel /> },
        ]}
      />
    </div>
  );
}
