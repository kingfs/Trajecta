import React from "react";
import { Button } from "../ui/button";
import { Dialog, DialogContent, DialogFooter, DialogHeader, DialogTitle } from "../ui/dialog";
import { TriangleAlert } from "lucide-react";
import { useI18n } from "../../lib/i18n";
import { localizedName } from "../../lib/plugins";

/**
 * The 409 `plugin_in_use` confirmation shared by the plugin page and the XIR
 * structure map's rail. The server owns the check; this dialog only carries the
 * mapping count and the force decision.
 */
export function DetectorPluginConflictDialog({ conflict, busy = false, onCancel, onConfirm }) {
  const { t, language } = useI18n();
  if (!conflict) return null;
  return (
    <Dialog open onOpenChange={(next) => (next ? undefined : onCancel?.())}>
      <DialogContent>
        <DialogHeader>
          <div>
            <p className="eyebrow">{t("plugins.disableCheck")}</p>
            <DialogTitle>{t("plugins.disableConfirmTitle", { name: localizedName(conflict.plugin, language) })}</DialogTitle>
          </div>
        </DialogHeader>
        <div className="flex items-start gap-3 rounded-md border border-warning-border bg-warning-soft px-3 py-2.5">
          <TriangleAlert size={16} aria-hidden="true" className="mt-0.5 shrink-0 text-warning" />
          <div className="space-y-1">
            <p className="trace-subline">{t("plugins.detectionDisableWarning")}</p>
            <p className="font-mono text-xs tabular-nums text-warning-strong">{t("plugins.detectionMappingCount", { count: conflict.mappingCount })}</p>
          </div>
        </div>
        <DialogFooter>
          <Button className="h-8 font-mono text-xs" variant="ghost" type="button" onClick={onCancel}>{t("common.cancel")}</Button>
          <Button className="h-8 font-mono text-xs" variant="primary" type="button" disabled={busy} onClick={onConfirm}>
            {t("plugins.disableAnyway")}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
