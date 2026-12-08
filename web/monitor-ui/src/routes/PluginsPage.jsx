import React from "react";
import { useSearchParams } from "react-router-dom";
import { PageHeader } from "../components/common/PageHeader";
import { SegmentedControl, SegmentedControlItem } from "../components/ui/segmented-control";
import { useI18n } from "../lib/i18n";
import { PLUGIN_FAMILIES, pluginFamilyFromTab } from "../lib/plugins";
import { ChannelPluginsPanel } from "./plugins/ChannelPluginsPanel";
import { DetectorPluginsPanel } from "./plugins/DetectorPluginsPanel";

/*
 * 插件 is one marketplace with two catalogs, not two destinations.
 *
 * The family is a view switch over the same page: both catalogs are card grids
 * of vendor/detection plugins with an enable verdict and a detail sheet, so a
 * second navigation entry would have made the reader learn two places for one
 * idea. The switch is a segmented control rather than a tab strip because it
 * filters one catalog list rather than swapping sections, and `?tab=` keeps the
 * existing deep links (`/plugins?tab=detection` from the XIR structure rail)
 * working without a second query parameter.
 */
export function PluginsPage() {
  const { t } = useI18n();
  const [searchParams, setSearchParams] = useSearchParams();
  const family = pluginFamilyFromTab(searchParams.get("tab"));
  const query = searchParams.get("q") || "";

  const selectFamily = (nextFamily) => {
    const next = new URLSearchParams(searchParams);
    if (PLUGIN_FAMILIES.includes(nextFamily) && nextFamily !== PLUGIN_FAMILIES[0]) {
      next.set("tab", nextFamily);
    } else {
      next.delete("tab");
    }
    // The open detail sheet belongs to the family it was opened from; keeping
    // the id would point at a plugin the other catalog does not have.
    next.delete("plugin");
    setSearchParams(next);
  };

  const setQuery = (nextQuery) => {
    const next = new URLSearchParams(searchParams);
    if (nextQuery) {
      next.set("q", nextQuery);
    } else {
      next.delete("q");
    }
    setSearchParams(next, { replace: true });
  };

  return (
    <div className="flex min-w-0 flex-col gap-4 px-6 pb-10" style={{ "--page-pad-x": "1.5rem" }}>
      <PageHeader
        title={t("plugins.title")}
        actions={
          <SegmentedControl
            value={family}
            onValueChange={selectFamily}
            aria-label={t("plugins.familyLabel")}
          >
            <SegmentedControlItem value="channels" active={family === "channels"}>
              {t("plugins.tabChannels")}
            </SegmentedControlItem>
            <SegmentedControlItem value="detection" active={family === "detection"}>
              {t("plugins.tabDetection")}
            </SegmentedControlItem>
          </SegmentedControl>
        }
      />
      {family === "detection" ? (
        <DetectorPluginsPanel query={query} onQueryChange={setQuery} />
      ) : (
        <ChannelPluginsPanel query={query} onQueryChange={setQuery} />
      )}
    </div>
  );
}
