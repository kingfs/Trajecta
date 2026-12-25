import type { ReactNode } from "react";
import { useSearchParams } from "react-router-dom";
import { TabbedPage } from "@/components/patterns/tabbed-page";
import { ProjectsHealthPanel } from "@/features/system/ProjectsHealthPanel";
import { StatusSummary } from "@/features/system/StatusSummary";
import { useI18n } from "../lib/i18n";
import { AnalysisQueuePanel } from "./system/AnalysisQueuePanel";
import { DatabasePanel } from "./system/DatabasePanel";
import { HostPanel } from "./system/HostPanel";
import { NetworkProxyPanel } from "./system/NetworkProxyPanel";
import { OperationAuditsPanel } from "./system/OperationAuditsPanel";
import { ServerPanel } from "./system/ServerPanel";
import { SlowQueryPanel } from "./system/SlowQueryPanel";
import { ToolsPanel } from "./system/ToolsPanel";

// The system page is admin-only and reads independent snapshots: host and process
// runtime, PostgreSQL statistics and slow statements, the parse queue, the
// outbound proxy policy, the server-side tool bindings and the append-only
// management operation audit log. It is grouped into six tabs so related reads
// share a view without losing any of the original panels:
//
//   runtime  = host resources + process runtime
//   network  = outbound proxy policy
//   database = PostgreSQL statistics + slow statements
//   queue    = parse/backfill and reanalysis queue policy
//   tools    = server-side tool bindings
//   operation-audits = read-only management operation audit log
//
// The host and process panels are stacked rather than merged into one summary:
// they have different failure modes (/proc can be missing, the Go runtime
// cannot), and each keeps its own request and refresh. The database and
// slow-query panels likewise stay independent reads inside one tab. The original
// tab ids still address the merged views through LEGACY_TABS so existing links
// land where they did.
//
// The new dashboard's status summary sits above every tab and the project
// detection health panel joins the queue tab, beside the parse/backfill policy
// it reports on. Both are additions: every old panel and tab keeps its place.
const LEGACY_TABS: Record<string, string> = {
  host: "runtime",
  server: "runtime",
  slow: "database",
};

export function SystemPage() {
  const { t } = useI18n();
  const [searchParams] = useSearchParams();
  const requested = searchParams.get("tab") || "";
  // `runtime` is the canonical default (the URL omits `?tab=` for it); legacy
  // tab names still resolve to their merged tab, but a valid `?tab=` is
  // handled by TabbedPage itself and never becomes the fallback.
  const fallbackTab = LEGACY_TABS[requested] || "runtime";
  // Every tab carries the same status line under the tab strip, so a reader
  // switching between database and queue never loses the process/database/queue
  // summary. Only the active tab mounts, so exactly one summary is live.
  const withStatus = (content: ReactNode) => (
    <div className="flex flex-col gap-4">
      <StatusSummary />
      {content}
    </div>
  );

  return (
    <TabbedPage
      title={t("system.title")}
      defaultTab="runtime"
      fallbackTab={fallbackTab}
      tabs={[
        {
          id: "runtime",
          label: t("system.tabRuntime"),
          element: withStatus(
            <>
              <HostPanel />
              <ServerPanel />
            </>,
          ),
        },
        { id: "network", label: t("system.tabNetworkProxy"), element: withStatus(<NetworkProxyPanel />) },
        {
          id: "database",
          label: t("system.tabDatabase"),
          element: withStatus(
            <>
              <DatabasePanel />
              <SlowQueryPanel />
            </>,
          ),
        },
        {
          id: "queue",
          label: t("system.tabQueue"),
          element: withStatus(
            <>
              <AnalysisQueuePanel />
              <ProjectsHealthPanel />
            </>,
          ),
        },
        { id: "tools", label: t("system.tabTools"), element: withStatus(<ToolsPanel />) },
        {
          id: "operation-audits",
          label: t("system.tabOperationAudits"),
          element: withStatus(<OperationAuditsPanel />),
        },
      ]}
    />
  );
}
