import { useState } from "react";
import { SegmentedControl, SegmentedControlItem } from "@/components/ui/segmented-control";
import { useI18n } from "@/lib/i18n";
import { SecretMappingsPanel } from "./SecretMappingsPanel";
import { SecretSuppressionsPanel } from "./SecretSuppressionsPanel";

/*
 * Security is two views of the same policy: the global stand-in map and the
 * operator's false-positive suppression list. Both panels keep their own reads
 * and writes; this wrapper only chooses which one is mounted, so a reader who
 * is here for a mapping does not pay for the suppression read and vice versa.
 *
 * The switch is a segmented control rather than a page-level tab strip: the
 * page already has its own tabs, and "which security view" is a single choice
 * within one of them. The old `?tab=mappings` and `?tab=suppressions` addresses
 * still land on the right half because QualityPage passes the selected half in
 * as the initial value.
 */
export type SecuritySubTab = "mappings" | "suppressions";

export function SecurityPanel({ initialTab = "mappings" }: { initialTab?: SecuritySubTab }) {
  const { t } = useI18n();
  const [tab, setTab] = useState<SecuritySubTab>(initialTab);

  return (
    <div className="flex flex-col gap-4">
      <SegmentedControl
        value={tab}
        onValueChange={(next) => setTab(next as SecuritySubTab)}
        aria-label={t("quality.securitySections")}
        className="view-toggle self-start"
      >
        <SegmentedControlItem value="mappings" active={tab === "mappings"}>
          {t("quality.tabMappings")}
        </SegmentedControlItem>
        <SegmentedControlItem value="suppressions" active={tab === "suppressions"}>
          {t("quality.tabSuppressions")}
        </SegmentedControlItem>
      </SegmentedControl>
      {tab === "mappings" ? <SecretMappingsPanel /> : <SecretSuppressionsPanel />}
    </div>
  );
}
