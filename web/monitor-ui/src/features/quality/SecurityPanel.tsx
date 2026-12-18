import { useState } from "react";
import { Button } from "@/components/ui/button";
import { useI18n } from "@/lib/i18n";
import { Mappings } from "./Mappings";
import { MaskEvents } from "./MaskEvents";
import { Suppressions } from "./Suppressions";

/*
 * Security is three views of the same policy (Task 3.34): the masked events,
 * the global stand-in map and the suppression list. Every list is masked by
 * default; the reveal endpoint this release would need does not exist (D69), so
 * no screen here can expand a real value.
 */
export function SecurityPanel() {
  const { t } = useI18n();
  const [tab, setTab] = useState<"masks" | "mappings" | "suppressions">("masks");
  return (
    <div className="flex flex-col gap-3">
      <div className="flex flex-wrap gap-1">
        <Button variant={tab === "masks" ? "primary" : "ghost"} size="sm" onClick={() => setTab("masks")}>
          {t("quality.masks")}
        </Button>
        <Button variant={tab === "mappings" ? "primary" : "ghost"} size="sm" onClick={() => setTab("mappings")}>
          {t("quality.tabMappings")}
        </Button>
        <Button variant={tab === "suppressions" ? "primary" : "ghost"} size="sm" onClick={() => setTab("suppressions")}>
          {t("quality.tabSuppressions")}
        </Button>
      </div>
      {tab === "masks" ? <MaskEvents /> : null}
      {tab === "mappings" ? <Mappings /> : null}
      {tab === "suppressions" ? <Suppressions /> : null}
    </div>
  );
}
