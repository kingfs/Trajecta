import React from "react";
import { Button } from "../ui/button";
import { Sheet, SheetContent, SheetSection } from "../ui/sheet";
import { useI18n } from "../../lib/i18n";
import { localizedName } from "../../lib/plugins";

/**
 * The 409 `plugin_in_use` confirmation shared by the plugin page and the XIR
 * structure map's rail. The server owns the check; this sheet only carries the
 * mapping count and the force decision.
 *
 * It is a drawer rather than a dialog because it is the same disable-check
 * affordance as the channel plugin's conflict sheet: the reader acknowledges a
 * consequence they can read, not a yes/no question. The props are the contract
 * the quality lane imports, so the shape (`conflict`, `busy`, `onCancel`,
 * `onConfirm`) and the `{plugin, mappingCount}` conflict payload are unchanged.
 */
export function DetectorPluginConflictDialog({ conflict, busy = false, onCancel, onConfirm }) {
  const { t, language } = useI18n();
  if (!conflict) return null;
  return (
    <Sheet open onOpenChange={(next) => (next ? undefined : onCancel?.())}>
      <SheetContent
        title={t("plugins.disableConfirmTitle", { name: localizedName(conflict.plugin, language) })}
        closeLabel={t("common.close")}
      >
        <SheetSection>
          <p className="m-0 text-sm leading-relaxed text-muted-foreground">{t("plugins.detectionDisableWarning")}</p>
          <p className="m-0 mt-3 text-sm text-foreground">
            {t("plugins.detectionMappingCount", { count: conflict.mappingCount })}
          </p>
        </SheetSection>
        <div className="sticky bottom-0 flex flex-wrap items-center justify-end gap-2 border-t border-border-subtle bg-card px-4 py-3">
          <Button variant="ghost" type="button" onClick={onCancel}>
            {t("common.cancel")}
          </Button>
          <Button variant="primary" type="button" disabled={busy} onClick={onConfirm}>
            {t("plugins.disableAnyway")}
          </Button>
        </div>
      </SheetContent>
    </Sheet>
  );
}
