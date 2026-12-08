import React from "react";
import { Link } from "react-router-dom";
import { ChevronRight } from "lucide-react";
import { Button } from "../../components/ui/button";
import { Sheet, SheetContent, SheetSection, SheetSectionTitle } from "../../components/ui/sheet";
import { useI18n } from "../../lib/i18n";
import { localizedName } from "../../lib/plugins";

/**
 * The channel-plugin disable check.
 *
 * The server owns the rule: a PATCH that would hide the catalog cards of a
 * plugin that still has enabled channels answers 409 `plugin_in_use` with the
 * affected channels and their enabled model counts, and only a `force: true`
 * PATCH goes through. This sheet is the place the operator sees that evidence
 * before acknowledging it - a drawer rather than a confirm dialog because the
 * list can be longer than a dialog can honestly show, and because the reader
 * keeps the plugin grid behind it.
 *
 * It never decides anything on its own: `onForce` re-issues the same PATCH with
 * `force: true`, so the 409 semantics stay in one place (the server).
 */
export function PluginConflictSheet({
  open,
  plugin,
  channels = [],
  enabledChannelCount = 0,
  enabledModelCount = 0,
  busy = false,
  onCancel,
  onForce,
}) {
  const { t, language } = useI18n();
  if (!plugin) return null;
  const name = localizedName(plugin, language);
  return (
    <Sheet open={open} onOpenChange={(next) => (next ? undefined : onCancel?.())}>
      <SheetContent title={t("plugins.disableConfirmTitle", { name })} closeLabel={t("common.close")}>
        <SheetSection>
          <p className="m-0 text-sm leading-relaxed text-muted-foreground">{t("plugins.disableWarning")}</p>
          <p className="m-0 mt-3 text-sm text-foreground">
            {t("plugins.disableStats", { channels: enabledChannelCount, models: enabledModelCount })}
          </p>
        </SheetSection>

        <SheetSection>
          <SheetSectionTitle>{t("plugins.affectedChannels")}</SheetSectionTitle>
          {channels.length ? (
            <ul className="m-0 flex list-none flex-col gap-1.5 p-0">
              {channels.map((channel) => (
                <li key={channel.id}>
                  <Link
                    to={`/channels/${encodeURIComponent(channel.id)}`}
                    className="flex min-w-0 items-center justify-between gap-3 rounded-md border border-border-subtle px-3 py-2 text-foreground no-underline outline-none hover:bg-accent focus-visible:ring-2 focus-visible:ring-ring"
                  >
                    <span className="min-w-0 truncate text-sm">{channel.name || channel.id}</span>
                    <span className="flex shrink-0 items-center gap-1 text-xs text-muted-foreground tabular-nums">
                      {t("plugins.conflictModels", { models: channel.enabled_model_count || 0 })}
                      <ChevronRight size={13} aria-hidden="true" />
                    </span>
                  </Link>
                </li>
              ))}
            </ul>
          ) : (
            <p className="m-0 text-xs text-muted-foreground">{t("plugins.noAffectedChannels")}</p>
          )}
        </SheetSection>

        <div className="sticky bottom-0 flex flex-wrap items-center justify-end gap-2 border-t border-border-subtle bg-card px-4 py-3">
          <Button variant="ghost" type="button" onClick={onCancel}>
            {t("common.cancel")}
          </Button>
          <Button asChild variant="ghost">
            <Link to="/channels">{t("plugins.goChannels")}</Link>
          </Button>
          <Button variant="primary" type="button" disabled={busy} onClick={onForce}>
            {t("plugins.disableAnyway")}
          </Button>
        </div>
      </SheetContent>
    </Sheet>
  );
}
