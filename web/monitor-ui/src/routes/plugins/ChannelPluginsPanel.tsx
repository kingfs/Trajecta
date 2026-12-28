import { useQueryClient } from "@tanstack/react-query";
import { ChevronRight, ExternalLink, KeyRound } from "lucide-react";
import { useState } from "react";
import { useNavigate } from "react-router-dom";
import { PluginDetailDrawer } from "@/components/monitor/PluginDetailDrawer";
import { InlineTag } from "@/components/patterns/badges";
import { EmptyState } from "@/components/patterns/empty-state";
import { Switch } from "@/components/patterns/switch-control";
import { Button } from "@/components/ui/button";
import { Card } from "@/components/ui/card";
import { Dialog, DialogContent, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { toast } from "@/components/ui/sonner";
import { useJSON } from "@/hooks/useJSON";
import { apiPaths, patchJSON } from "@/lib/api";
import { useI18n } from "@/lib/i18n";
import { useWriteMutation } from "@/lib/mutations";
import { filterPlugins, localizedDescription, localizedName, pluginDrawerFacts } from "@/lib/plugins";
import type { PluginConflict, PluginConflictChannel, PluginItem, PluginList } from "./types";

// ChannelPluginsPanel presents what each vendor plugin offers: name,
// description, docs/key links and the enable switch. Clicking a card opens the
// detail drawer (interfaces, API bases, plans). Channel-association facts are
// deliberately absent here; only the disable check queries them, and the
// server's 409 payload drives that confirmation.
type PluginApiError = {
  status?: number;
  message?: string;
  payload?: {
    error?: string;
    channels?: PluginConflictChannel[];
    enabled_channel_count?: number;
    enabled_model_count?: number;
  };
};

/*
 * The card grid, the catalogue card and the disable-check dialog, written as
 * utilities so the panel keeps its shape once the legacy sheet is gone. Every
 * legacy class token stays on its element - the smoke suite queries
 * `.plugin-card`, `.plugins-toolbar` and `.plugin-conflict-list`, and those
 * tokens are the only stable handles the page has.
 *
 * The grid is one column on a phone, two on a tablet and three on a wide
 * console; the legacy sheet used two at every width and collapsed at 900px.
 */
const MUTED = "m-0 text-xs leading-relaxed text-muted-foreground";
const UPPER_LABEL = "m-0 text-label font-semibold uppercase tracking-[0.08em] text-faint";
const TOOLBAR = "plugins-toolbar mb-0 flex flex-wrap items-center justify-end gap-2";
const SEARCH = "plugins-search w-full max-w-xs";
const PLUGIN_GRID = "provider-grid grid grid-cols-1 gap-4 md:grid-cols-2 xl:grid-cols-3";
const PLUGIN_CARD =
  "plugin-card group mb-0 grid min-w-0 cursor-pointer content-start gap-2.5 rounded-xl border border-border-subtle bg-card p-5 text-foreground shadow-[var(--shadow-xs)] transition-[border-color,box-shadow,transform] duration-150 hover:-translate-y-px hover:border-brand hover:shadow-sm focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-brand";
const CARD_HEAD = "plugin-card-head flex items-start justify-between gap-2.5";
const CARD_NAME = "plugin-card-name flex min-w-0 flex-wrap items-center gap-2";
const CARD_TITLE = "m-0 text-base font-semibold break-words text-foreground";
const CARD_DESC = "plugin-card-desc m-0 line-clamp-2 min-w-0 wrap-anywhere text-xs leading-relaxed text-muted-foreground";
const CARD_FOOT = "plugin-card-foot mt-0.5 flex flex-wrap items-center justify-between gap-2.5";
const LINK_ROW = "plugin-links flex flex-wrap items-center gap-3.5 text-label";
const LINK = "inline-flex min-h-7 items-center gap-1 text-muted-foreground transition-colors hover:text-brand";
const CARD_MORE =
  "plugin-card-more inline-flex min-h-7 items-center gap-0.5 text-label whitespace-nowrap text-muted-foreground group-hover:text-brand";
const DIALOG =
  "flex max-h-[86vh] w-[560px] max-w-[92vw] flex-col gap-4 overflow-y-auto rounded-xl border border-border-subtle bg-card p-5 text-foreground shadow-lg";
const DIALOG_HEAD = "mb-0 flex flex-wrap items-start justify-between gap-3";
const DIALOG_FOOT = "mt-0 flex flex-wrap items-center justify-end gap-2";
const CONFLICT_LIST = "plugin-conflict-list m-0 grid list-disc gap-1.5 pl-4";
const CONFLICT_ITEM = "flex flex-wrap items-baseline gap-2";

export function ChannelPluginsPanel() {
  const { t, language } = useI18n();
  const navigate = useNavigate();
  const queryClient = useQueryClient();
  const plugins = useJSON<PluginList>(apiPaths.plugins, []);
  const [busyID, setBusyID] = useState("");
  const [detailID, setDetailID] = useState("");
  const [query, setQuery] = useState("");
  // conflict holds the server's 409 payload: the enabled channels that must be
  // acknowledged before the plugin's catalog cards are hidden.
  const [conflict, setConflict] = useState<PluginConflict | null>(null);

  const invalidateCatalog = () => {
    queryClient.invalidateQueries({ queryKey: ["GET", apiPaths.plugins] });
    queryClient.invalidateQueries({ queryKey: ["GET", apiPaths.providerCatalog] });
  };

  const enable = useWriteMutation({
    mutationFn: (item: PluginItem) => patchJSON(apiPaths.plugin(item.id), { enabled: true }),
    success: "plugins.enabledToast",
    invalidate: [
      ["GET", apiPaths.plugins],
      ["GET", apiPaths.providerCatalog],
    ],
  });

  const requestDisable = async (item: PluginItem, force: boolean) => {
    setBusyID(item.id);
    try {
      await patchJSON(apiPaths.plugin(item.id), { enabled: false, force: Boolean(force) });
      toast.success(t("plugins.disabledToast"));
      setConflict(null);
      invalidateCatalog();
    } catch (err) {
      const error = err as PluginApiError;
      if (error.status === 409 && error.payload?.error === "plugin_in_use") {
        setConflict({
          plugin: item,
          channels: Array.isArray(error.payload.channels) ? error.payload.channels : [],
          enabledChannelCount: error.payload.enabled_channel_count || 0,
          enabledModelCount: error.payload.enabled_model_count || 0,
        });
      } else {
        toast.error(error.message || t("common.actionFailed"));
      }
    } finally {
      setBusyID("");
    }
  };

  const onToggle = (item: PluginItem, next: boolean) => {
    if (next) {
      enable.mutate(item);
      return;
    }
    // The server owns the check; the non-force attempt returns the affected
    // channels when any are enabled, and succeeds directly otherwise.
    void requestDisable(item, false);
  };

  const items = plugins.data?.items ?? [];
  const visibleItems = filterPlugins(items, query) as PluginItem[];
  // Resolve the open drawer against the freshest data so a toggle made inside
  // it is reflected without closing it.
  const detailItem = detailID ? (items.find((item) => item.id === detailID) ?? null) : null;

  if (plugins.error) {
    return <EmptyState title={t("plugins.loadError")} detail={plugins.error} tone="danger" />;
  }
  if (plugins.loading && !plugins.data) {
    return <EmptyState title={t("plugins.loading")} detail={t("plugins.loadingDetail")} />;
  }

  return (
    <>
      <div className={TOOLBAR}>
        <Input
          type="search"
          value={query}
          onChange={(event) => setQuery(event.target.value)}
          placeholder={t("plugins.searchPlaceholder")}
          aria-label={t("plugins.searchPlaceholder")}
          className={SEARCH}
        />
      </div>
      <div className={PLUGIN_GRID}>
        {visibleItems.map((item) => (
          <Card
            key={item.id}
            className={PLUGIN_CARD}
            role="button"
            tabIndex={0}
            aria-label={t("plugins.viewDetails", { name: localizedName(item, language) })}
            onClick={() => setDetailID(item.id)}
            onKeyDown={(event) => {
              if (event.target !== event.currentTarget) return;
              if (event.key === "Enter" || event.key === " ") {
                event.preventDefault();
                setDetailID(item.id);
              }
            }}
          >
            <div className={CARD_HEAD}>
              <div className={CARD_NAME}>
                <h2 className={CARD_TITLE}>{localizedName(item, language)}</h2>
                {item.region ? <InlineTag tone="default">{t(`plugins.region.${item.region}`)}</InlineTag> : null}
              </div>
              <Switch
                checked={Boolean(item.enabled)}
                disabled={busyID === item.id || enable.isPending}
                onChange={(next) => onToggle(item, next)}
                label={t("plugins.enableSwitch")}
              />
            </div>
            <p className={CARD_DESC} title={localizedDescription(item, language)}>
              {localizedDescription(item, language)}
            </p>
            <div className={CARD_FOOT}>
              {/* biome-ignore lint/a11y/noStaticElementInteractions: the row only keeps a link click from opening the drawer. */}
              {/* biome-ignore lint/a11y/useKeyWithClickEvents: the links inside are the controls and keep their own keyboard behaviour. */}
              <div className={LINK_ROW} onClick={(event) => event.stopPropagation()}>
                {item.docs_url ? (
                  <a className={LINK} href={item.docs_url} target="_blank" rel="noreferrer">
                    <ExternalLink size={12} aria-hidden="true" />
                    <span>{t("plugins.docs")}</span>
                  </a>
                ) : null}
                {item.keys_url ? (
                  <a className={LINK} href={item.keys_url} target="_blank" rel="noreferrer">
                    <KeyRound size={12} aria-hidden="true" />
                    <span>{t("plugins.keys")}</span>
                  </a>
                ) : null}
              </div>
              <span className={CARD_MORE} aria-hidden="true">
                {t("plugins.details")}
                <ChevronRight size={13} />
              </span>
            </div>
          </Card>
        ))}
        {!items.length ? (
          <EmptyState className="md:col-span-2 xl:col-span-3" title={t("plugins.none")} detail={t("plugins.noneDetail")} />
        ) : null}
        {items.length && !visibleItems.length ? (
          <EmptyState className="md:col-span-2 xl:col-span-3" title={t("plugins.searchEmpty")} detail={t("plugins.searchEmptyDetail")} />
        ) : null}
      </div>

      <PluginDetailDrawer
        facts={pluginDrawerFacts(detailItem)}
        open={Boolean(detailItem)}
        onClose={() => {
          if (conflict) setConflict(null);
          else setDetailID("");
        }}
        enabled={Boolean(detailItem?.enabled)}
        onToggle={detailItem ? (next: boolean) => onToggle(detailItem, next) : undefined}
        toggleDisabled={busyID === detailID || enable.isPending}
      />

      {conflict ? (
        <Dialog open onOpenChange={(next) => (next ? undefined : setConflict(null))}>
          <DialogContent className={DIALOG}>
            <DialogHeader className={DIALOG_HEAD}>
              <div>
                <p className={`${UPPER_LABEL} eyebrow`}>{t("plugins.disableCheck")}</p>
                <DialogTitle>{t("plugins.disableConfirmTitle", { name: localizedName(conflict.plugin, language) })}</DialogTitle>
              </div>
            </DialogHeader>
            <p className={`${MUTED} trace-subline`}>{t("plugins.disableWarning")}</p>
            <p className={`${MUTED} trace-subline`}>
              {t("plugins.disableStats", {
                channels: conflict.enabledChannelCount,
                models: conflict.enabledModelCount,
              })}
            </p>
            <ul className={CONFLICT_LIST}>
              {conflict.channels.map((channel) => (
                <li className={CONFLICT_ITEM} key={channel.id}>
                  <strong className="text-sm font-semibold text-foreground">{channel.name || channel.id}</strong>
                  <span className={`${MUTED} trace-subline`}>
                    {t("plugins.conflictModels", { models: channel.enabled_model_count || 0 })}
                  </span>
                </li>
              ))}
            </ul>
            <DialogFooter className={DIALOG_FOOT}>
              <Button variant="ghost" type="button" onClick={() => setConflict(null)}>
                {t("common.cancel")}
              </Button>
              <Button variant="ghost" type="button" onClick={() => navigate("/channels")}>
                {t("plugins.goChannels")}
              </Button>
              <Button
                variant="primary"
                type="button"
                disabled={busyID === conflict.plugin.id}
                onClick={() => void requestDisable(conflict.plugin, true)}
              >
                {t("plugins.disableAnyway")}
              </Button>
            </DialogFooter>
          </DialogContent>
        </Dialog>
      ) : null}
    </>
  );
}
