import { useSearchParams } from "react-router-dom";
import { TabbedPage } from "@/components/patterns/tabbed-page";
import { WindowToggle } from "@/components/patterns/window-toggle";
import { useI18n } from "@/lib/i18n";
import { normalizeAnalyticsWindow, setOrDeleteParam } from "@/lib/monitor";
import { ModelsUsagePanel } from "@/routes/models/ModelsUsagePanel";
import { ModelAliasesPanel } from "./ModelAliasesPanel";
import { ModelInventoryPanel } from "./ModelInventoryTable";

/*
 * One Models page, three tabs: Inventory (the aggregate square read rendered as
 * the new seven-column table, with the old square's search / scope / pagination
 * controls kept above it), Usage (the traffic list over a time window) and
 * Aliases (the alias table).
 *
 * The old tab id `square` still lands on Inventory: the page falls back to the
 * default tab for an unknown `?tab=`, so a shared `/models?tab=square` link keeps
 * working without a second alias.
 */
export function ModelsPage() {
  const { t } = useI18n();
  return (
    <TabbedPage
      title={t("nav.models")}
      defaultTab="inventory"
      tabs={[
        { id: "inventory", label: t("models.tabInventory"), element: <ModelInventoryPanel /> },
        { id: "usage", label: t("models.tabUsage"), element: <ModelsUsagePanel />, actions: <UsageWindowControl /> },
        { id: "aliases", label: t("routing.modelAliases"), element: <ModelAliasesPanel /> },
      ]}
    />
  );
}

function UsageWindowControl() {
  const { t } = useI18n();
  const [searchParams, setSearchParams] = useSearchParams();
  const windowValue = normalizeAnalyticsWindow(searchParams.get("window") ?? undefined);
  const setWindow = (nextWindow: string) => {
    const next = new URLSearchParams(searchParams);
    setOrDeleteParam(next, "window", nextWindow === "today" ? "" : nextWindow);
    next.delete("page");
    setSearchParams(next);
  };
  return <WindowToggle value={windowValue} onChange={setWindow} label={t("models.window")} />;
}
