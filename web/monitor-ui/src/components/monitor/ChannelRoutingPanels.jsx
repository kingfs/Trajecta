import React from "react";
import { Gauge, Route, SlidersHorizontal } from "lucide-react";
import { Panel } from "../ui/surface";
import { useI18n } from "../../lib/i18n";
import { RatesAlertsPanel, RouteInspectorPanel, RoutingSettingsPanel } from "../../routes/RoutingPage";

/*
 * The deployment-wide routing controls, as three regions of the channel detail
 * page's routing tab.
 *
 * They used to be collapsed disclosures at the bottom of the channel *list*,
 * which put the one diagnostic a routing problem needs - the dry run - behind a
 * disclosure on the page where the reader is browsing cards. They moved to the
 * detail page when the list became a card grid; the tab is the advanced view of
 * one channel, which is exactly where "what would the router do" belongs.
 *
 * The caller (the routing tab) owns the tab frame; this component owns the three
 * surfaces. Each panel's hint line states what the control is for, because
 * "p2c", "compat" and "plan engine" are not self-describing.
 */
export function ChannelRoutingPanels() {
  const { t } = useI18n();
  return (
    <div className="grid gap-4">
      <Panel
        header={
          <span className="flex items-center gap-2">
            <SlidersHorizontal size={14} aria-hidden="true" className="text-faint" />
            {t("routing.settings")}
          </span>
        }
      >
        <div className="flex flex-col gap-3">
          <p className="text-xs text-faint">{t("routing.systemPolicy")}</p>
          <RoutingSettingsPanel />
        </div>
      </Panel>

      <Panel
        header={
          <span className="flex items-center gap-2">
            <Gauge size={14} aria-hidden="true" className="text-faint" />
            {t("routing.ratesAlerts")}
          </span>
        }
      >
        <RatesAlertsPanel />
      </Panel>

      <Panel
        header={
          <span className="flex items-center gap-2">
            <Route size={14} aria-hidden="true" className="text-faint" />
            {t("routing.routeInspector")}
          </span>
        }
      >
        <div className="flex flex-col gap-3">
          <p className="text-xs text-faint">{t("routing.dryRunDetail")}</p>
          <RouteInspectorPanel />
        </div>
      </Panel>
    </div>
  );
}
