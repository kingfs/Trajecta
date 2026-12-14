import { TabbedPage } from "@/components/patterns/tabbed-page";
import { useI18n } from "@/lib/i18n";
import { RatesAlertsPanel, RoutingSettingsPanel } from "@/routes/RoutingPage";
import { ChannelRoutingPanels } from "./ChannelRoutingPanels";
import { RoutingInspector } from "./RoutingInspector";

/* The standalone Routing page (Task 3.30/3.31): strategy, limits and inspector. */
export function RoutingPage() {
  const { t } = useI18n();
  return (
    <TabbedPage
      title={t("nav.routing")}
      tabs={[
        { id: "strategy", label: t("routing.strategy"), element: <RoutingSettingsPanel /> },
        { id: "limits", label: t("routing.limits"), element: <RatesAlertsPanel /> },
        { id: "inspector", label: t("routing.inspector"), element: <RoutingInspector /> },
      ]}
    />
  );
}
