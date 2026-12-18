import { TabbedPage } from "@/components/patterns/tabbed-page";
import { useI18n } from "@/lib/i18n";
import { RatesAlertsPanel, RouteInspectorPanel, RoutingSettingsPanel } from "@/routes/RoutingPage";

/*
 * The standalone Routing page: deployment-wide strategy, rate-alert limits and
 * the dry-run inspector. The three panels were previously collapsed cards at the
 * bottom of the channel page; they keep their own requests, writes and layout,
 * and this page only supplies the tab strip. /routing is a real destination
 * again instead of a redirect to /channels.
 */
export function RoutingPage() {
  const { t } = useI18n();
  return (
    <TabbedPage
      title={t("nav.routing")}
      tabs={[
        { id: "strategy", label: t("routing.strategy"), element: <RoutingSettingsPanel /> },
        { id: "limits", label: t("routing.limits"), element: <RatesAlertsPanel /> },
        { id: "inspector", label: t("routing.inspector"), element: <RouteInspectorPanel /> },
      ]}
    />
  );
}
