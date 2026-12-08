import { Button } from "@/components/ui/button";
import { Dialog, DialogContent, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { useI18n } from "@/lib/i18n";
import { localizedName } from "@/lib/plugins";
import type { PluginItem } from "@/routes/plugins/types";

/*
 * The 409 payload's view: the catalog row that owns the confirmation plus the
 * mapping count the server reports. The count is absent when the caller only
 * carries the shared channel-conflict shape, so the copy falls back to
 * i18next's interpolation rather than a fabricated zero.
 */
export type DetectorPluginConflict = {
  plugin: PluginItem;
  mappingCount?: number;
};

export type DetectorPluginConflictDialogProps = {
  conflict: DetectorPluginConflict | null;
  busy?: boolean;
  onCancel?: () => void;
  onConfirm?: () => void;
};

/**
 * The 409 `plugin_in_use` confirmation shared by the plugin page and the XIR
 * structure map's rail. The server owns the check; this dialog only carries the
 * mapping count and the force decision.
 */
export function DetectorPluginConflictDialog({ conflict, busy = false, onCancel, onConfirm }: DetectorPluginConflictDialogProps) {
  const { t, language } = useI18n();
  if (!conflict) return null;
  return (
    <Dialog open onOpenChange={(next) => (next ? undefined : onCancel?.())}>
      <DialogContent className="w-[min(560px,calc(100vw_-_32px))] max-h-[86vh] overflow-y-auto rounded-xl border border-border bg-card p-5 shadow-[var(--shadow-lg)]">
        <DialogHeader className="flex flex-wrap items-start justify-between gap-3">
          <div>
            <p className="eyebrow m-0 mb-1 text-[11px] font-semibold tracking-[0.08em] uppercase text-faint">{t("plugins.disableCheck")}</p>
            <DialogTitle>{t("plugins.disableConfirmTitle", { name: localizedName(conflict.plugin, language) })}</DialogTitle>
          </div>
        </DialogHeader>
        <p className="trace-subline m-0 mt-2 text-xs leading-relaxed text-muted-foreground">{t("plugins.detectionDisableWarning")}</p>
        <p className="trace-subline m-0 mt-2 text-xs leading-relaxed text-muted-foreground">
          {t("plugins.detectionMappingCount", { count: conflict.mappingCount })}
        </p>
        <DialogFooter className="mt-4 flex flex-wrap justify-end gap-2">
          <Button variant="ghost" type="button" onClick={onCancel}>
            {t("common.cancel")}
          </Button>
          <Button variant="primary" type="button" disabled={busy} onClick={onConfirm}>
            {t("plugins.disableAnyway")}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
