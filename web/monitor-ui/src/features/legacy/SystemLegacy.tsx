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

// The system page is admin-only and reads three independent snapshots - host and
// process runtime, PostgreSQL statistics, slow statements - plus the server-side
// tool bindings and the outbound proxy policy. Each is its own request and its
// own tab, so a slow statement collector that was never armed cannot hold up the
// database view, and the database view cannot hold up the process view.
//
// 运行时 was one tab holding both halves of the runtime picture. That is why it
// was twice the length of every other tab and why the page read as though it said
// the same thing several times. Host resources and the server process are two
// questions with two different failure modes - /proc can be missing, the Go
// runtime cannot - so they are two tabs. The host tab keeps the id `runtime` so
// existing links land where they did.
export function SystemLegacy() {
  const { t } = useI18n();
  return (
    <TabbedPage
      title={t("system.title")}
      defaultTab="runtime"
      tabs={[
        { id: "runtime", label: t("system.tabHost"), element: <HostPanel /> },
        { id: "server", label: t("system.tabServer"), element: <ServerPanel /> },
        { id: "network", label: t("system.tabNetworkProxy"), element: <NetworkProxyPanel /> },
        { id: "database", label: t("system.tabDatabase"), element: <DatabasePanel /> },
        { id: "slow", label: t("system.tabSlowQueries"), element: <SlowQueryPanel /> },
        { id: "queue", label: t("system.tabQueue"), element: <AnalysisQueuePanel /> },
        { id: "tools", label: t("system.tabTools"), element: <ToolsPanel /> },
        { id: "tls", label: t("system.tabTLS"), element: <TLSPanel /> },
      ]}
    />
  );
}
