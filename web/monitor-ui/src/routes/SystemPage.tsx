import { useSearchParams } from "react-router-dom";
import { TabbedPage } from "@/components/patterns/tabbed-page";
import { useI18n } from "../lib/i18n";
import { AnalysisQueuePanel } from "./system/AnalysisQueuePanel";
import { DatabasePanel } from "./system/DatabasePanel";
import { HostPanel } from "./system/HostPanel";
import { NetworkProxyPanel } from "./system/NetworkProxyPanel";
import { ServerPanel } from "./system/ServerPanel";
import { SlowQueryPanel } from "./system/SlowQueryPanel";
import { ToolsPanel } from "./system/ToolsPanel";

// The system page is admin-only and reads independent snapshots: host and process
// runtime, PostgreSQL statistics and slow statements, the parse queue, the
// outbound proxy policy and the server-side tool bindings. It is grouped into
// five tabs so related reads share a view without losing any of the original
// panels:
//
//   runtime  = host resources + process runtime
//   network  = outbound proxy policy
//   database = PostgreSQL statistics + slow statements
//   queue    = parse/backfill and reanalysis queue policy
//   tools    = server-side tool bindings
//
// The host and process panels are stacked rather than merged into one summary:
// they have different failure modes (/proc can be missing, the Go runtime
// cannot), and each keeps its own request and refresh. The database and
// slow-query panels likewise stay independent reads inside one tab. The original
// tab ids still address the merged views through LEGACY_TABS so existing links
// land where they did.
const TAB_IDS = new Set(["runtime", "network", "database", "queue", "tools"]);
const LEGACY_TABS: Record<string, string> = {
  host: "runtime",
  server: "runtime",
  slow: "database",
};

export function SystemPage() {
  const { t } = useI18n();
  const [searchParams] = useSearchParams();
  const requested = searchParams.get("tab") || "";
  const initialTab = TAB_IDS.has(requested) ? requested : LEGACY_TABS[requested] || "runtime";

  return (
    <TabbedPage
      title={t("system.title")}
      defaultTab={initialTab}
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
        { id: "network", label: t("system.tabNetworkProxy"), element: <NetworkProxyPanel /> },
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
        { id: "tools", label: t("system.tabTools"), element: <ToolsPanel /> },
      ]}
    />
  );
}
