import React from "react";
import { TabbedPage } from "../components/TabbedPage";
import { HostPanel } from "./system/HostPanel";
import { ServerPanel } from "./system/ServerPanel";
import { NetworkProxyPanel } from "./system/NetworkProxyPanel";
import { DatabasePanel } from "./system/DatabasePanel";
import { SlowQueryPanel } from "./system/SlowQueryPanel";
import { ToolsPanel } from "./system/ToolsPanel";
import { AnalysisQueuePanel } from "./system/AnalysisQueuePanel";
import { TLSPanel } from "./system/TLSPanel";
import { SystemHealthStrip } from "./system/SystemHealthStrip";
import { useI18n } from "../lib/i18n";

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
export function SystemPage() {
  const { t } = useI18n();
  return (
    <TabbedPage
      title={t("system.title")}
      defaultTab="runtime"
      banner={<SystemHealthStrip />}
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
