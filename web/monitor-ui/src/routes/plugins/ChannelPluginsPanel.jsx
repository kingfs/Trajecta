import React, { useState } from "react";
import { useSearchParams } from "react-router-dom";
import { useQueryClient } from "@tanstack/react-query";
import { ChevronRight, ExternalLink, Info, KeyRound, Search } from "lucide-react";
import { toast } from "sonner";
import { Badge } from "../../components/ui/badge";
import { Button } from "../../components/ui/button";
import { Input } from "../../components/ui/input";
import { Skeleton } from "../../components/ui/skeleton";
import { ErrorRegion, EmptyRegion } from "../../components/ui/states";
import { DATA_TONE_TEXT } from "../../components/ui/chart-tone";
import { Switch } from "../../components/common/Controls";
import { PluginDetailDrawer } from "../../components/monitor/PluginDetailDrawer";
import { PluginConflictSheet } from "./PluginConflictSheet";
import { useJSON } from "../../hooks/useJSON";
import { apiPaths, patchJSON } from "../../lib/api";
import { useI18n } from "../../lib/i18n";
import { useWriteMutation } from "../../lib/mutations";
import {
  localizedName,
  localizedDescription,
  localizedVendor,
  pluginMonogram,
  pluginTone,
  pluginDrawerFacts,
  filterPlugins,
} from "../../lib/plugins";
import { cn } from "../../lib/utils";

// ChannelPluginsPanel presents what each vendor plugin offers: name, vendor
// identity, description, docs/key links and the enable switch. Clicking a card
// opens the detail sheet (interfaces, API bases, plans). Channel-association
// facts are deliberately absent from the list read; only the disable check
// queries them, and the server's 409 payload drives the confirmation sheet.
export function ChannelPluginsPanel({ query, onQueryChange }) {
  const { t, language } = useI18n();
  const queryClient = useQueryClient();
  const [searchParams, setSearchParams] = useSearchParams();
  const plugins = useJSON(apiPaths.plugins, []);
  const [busyID, setBusyID] = useState("");
  // conflict holds the server's 409 payload: the enabled channels that must be
  // acknowledged before the plugin's catalog cards are hidden.
  const [conflict, setConflict] = useState(null);

  const invalidateCatalog = () => {
    queryClient.invalidateQueries({ queryKey: ["GET", apiPaths.plugins] });
    queryClient.invalidateQueries({ queryKey: ["GET", apiPaths.providerCatalog] });
  };

  const enable = useWriteMutation({
    mutationFn: (item) => patchJSON(apiPaths.plugin(item.id), { enabled: true }),
    success: "plugins.enabledToast",
    invalidate: [["GET", apiPaths.plugins], ["GET", apiPaths.providerCatalog]],
  });

  const requestDisable = async (item, force) => {
    setBusyID(item.id);
    try {
      await patchJSON(apiPaths.plugin(item.id), { enabled: false, force: Boolean(force) });
      toast.success(t("plugins.disabledToast"));
      setConflict(null);
      invalidateCatalog();
    } catch (err) {
      if (err?.status === 409 && err?.payload?.error === "plugin_in_use") {
        setConflict({
          plugin: item,
          channels: Array.isArray(err.payload.channels) ? err.payload.channels : [],
          enabledChannelCount: err.payload.enabled_channel_count || 0,
          enabledModelCount: err.payload.enabled_model_count || 0,
        });
      } else {
        toast.error(err?.message || t("common.actionFailed"));
      }
    } finally {
      setBusyID("");
    }
  };

  const onToggle = (item, next) => {
    if (next) {
      enable.mutate(item);
      return;
    }
    // The server owns the check; the non-force attempt returns the affected
    // channels when any are enabled, and succeeds directly otherwise.
    requestDisable(item, false);
  };

  const openDetail = (itemID) => {
    const next = new URLSearchParams(searchParams);
    next.set("plugin", itemID);
    setSearchParams(next);
  };
  const closeDetail = () => {
    const next = new URLSearchParams(searchParams);
    next.delete("plugin");
    setSearchParams(next);
  };

  const items = plugins.data?.items || [];
  const visibleItems = filterPlugins(items, query);
  const detailID = searchParams.get("plugin") || "";
  // Resolve the open sheet against the freshest data so a toggle made inside it
  // is reflected without closing it.
  const detailItem = detailID ? (items.find((item) => item.id === detailID) || null) : null;

  if (plugins.error) {
    return (
      <ErrorRegion
        title={t("plugins.loadError")}
        detail={plugins.error}
        onRetry={() => queryClient.invalidateQueries({ queryKey: ["GET", apiPaths.plugins] })}
        retryLabel={t("plugins.retry")}
      />
    );
  }
  if (plugins.loading && !plugins.data) {
    return (
      <div role="status" aria-busy="true" aria-label={t("plugins.loading")} className="grid grid-cols-1 gap-4 md:grid-cols-2 xl:grid-cols-3">
        {Array.from({ length: 6 }, (_, index) => (
          <div key={index} className="flex flex-col gap-3 rounded-lg border border-border-subtle bg-card p-4">
            <div className="flex items-center gap-3">
              <Skeleton className="size-10 shrink-0 rounded-md" />
              <div className="flex min-w-0 flex-1 flex-col gap-1.5">
                <Skeleton className="h-3 w-2/3" />
                <Skeleton className="h-2 w-1/3" />
              </div>
            </div>
            <Skeleton className="h-2 w-full" />
            <Skeleton className="h-2 w-4/5" />
          </div>
        ))}
      </div>
    );
  }

  return (
    <>
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div className="relative min-w-64 flex-1 sm:max-w-80">
          <Search aria-hidden="true" className="pointer-events-none absolute top-1/2 left-2.5 size-3.5 -translate-y-1/2 text-faint" />
          <Input
            type="search"
            value={query}
            onChange={(event) => onQueryChange(event.target.value)}
            placeholder={t("plugins.searchPlaceholder")}
            aria-label={t("plugins.searchPlaceholder")}
            className="w-full pl-8"
          />
        </div>
        <span className="text-xs text-muted-foreground tabular-nums">{t("plugins.count", { count: visibleItems.length })}</span>
      </div>

      {items.length ? (
        <div className="grid grid-cols-1 gap-4 md:grid-cols-2 xl:grid-cols-3">
          {visibleItems.map((item) => (
            <PluginCard
              key={item.id}
              item={item}
              language={language}
              busy={busyID === item.id || enable.isPending}
              onOpen={() => openDetail(item.id)}
              onToggle={(next) => onToggle(item, next)}
            />
          ))}
        </div>
      ) : (
        <EmptyRegion title={t("plugins.none")} detail={t("plugins.noneDetail")} />
      )}
      {items.length && !visibleItems.length ? (
        <EmptyRegion title={t("plugins.searchEmpty")} detail={t("plugins.searchEmptyDetail")} />
      ) : null}

      <PluginDetailDrawer
        facts={pluginDrawerFacts(detailItem)}
        open={Boolean(detailItem)}
        onClose={() => {
          if (conflict) setConflict(null);
          else closeDetail();
        }}
        enabled={Boolean(detailItem?.enabled)}
        onToggle={detailItem ? (next) => onToggle(detailItem, next) : undefined}
        toggleDisabled={busyID === detailID || enable.isPending}
      />

      <PluginConflictSheet
        open={Boolean(conflict)}
        plugin={conflict?.plugin || null}
        channels={conflict?.channels || []}
        enabledChannelCount={conflict?.enabledChannelCount || 0}
        enabledModelCount={conflict?.enabledModelCount || 0}
        busy={Boolean(conflict) && busyID === conflict.plugin.id}
        onCancel={() => setConflict(null)}
        onForce={() => requestDisable(conflict.plugin, true)}
      />
    </>
  );
}

function PluginCard({ item, language, busy, onOpen, onToggle }) {
  const { t } = useI18n();
  const name = localizedName(item, language);
  const vendor = localizedVendor(item, language);
  return (
    <article className="group relative flex min-w-0 flex-col gap-3 rounded-lg border border-border-subtle bg-card p-4">
      <div className="flex min-w-0 items-start gap-3">
        <span
          aria-hidden="true"
          className={cn(
            "grid size-10 shrink-0 place-items-center rounded-md border border-border-subtle bg-secondary text-base font-semibold",
            DATA_TONE_TEXT[pluginTone(item)],
          )}
        >
          {pluginMonogram(item)}
        </span>
        <div className="min-w-0 flex-1">
          <button
            type="button"
            onClick={onOpen}
            className="block w-full cursor-pointer rounded-xs border-0 bg-transparent p-0 text-left outline-none focus-visible:ring-2 focus-visible:ring-ring"
            aria-label={t("plugins.viewDetails", { name })}
          >
            <h2 className="m-0 truncate text-sm font-semibold text-foreground">{name}</h2>
            {vendor ? <p className="m-0 truncate text-xs text-faint">{vendor}</p> : null}
          </button>
          <div className="mt-1 flex flex-wrap items-center gap-1.5">
            {item.region ? <Badge>{t(`plugins.region.${item.region}`)}</Badge> : null}
          </div>
        </div>
        <Switch checked={Boolean(item.enabled)} disabled={busy} onChange={onToggle} label={t("plugins.enableSwitch")} />
      </div>

      <p className="m-0 line-clamp-3 min-h-[3.75em] text-xs leading-relaxed text-muted-foreground">
        {localizedDescription(item, language)}
      </p>

      <div className="mt-auto flex flex-wrap items-center justify-between gap-2">
        <div className="flex min-w-0 items-center gap-1">
          {item.docs_url ? (
            <Button asChild variant="subtle" size="sm">
              <a href={item.docs_url} target="_blank" rel="noreferrer">
                <ExternalLink size={12} aria-hidden="true" />
                <span>{t("plugins.docs")}</span>
              </a>
            </Button>
          ) : null}
          {item.keys_url ? (
            <Button asChild variant="subtle" size="sm">
              <a href={item.keys_url} target="_blank" rel="noreferrer">
                <KeyRound size={12} aria-hidden="true" />
                <span>{t("plugins.keys")}</span>
              </a>
            </Button>
          ) : null}
        </div>
        <Button variant="subtle" size="sm" type="button" onClick={onOpen}>
          {t("plugins.details")}
          <ChevronRight size={13} aria-hidden="true" />
        </Button>
      </div>
      {item.enabled ? (
        <p className="m-0 flex items-start gap-1.5 text-xs text-faint">
          <Info size={13} aria-hidden="true" className="mt-0.5 shrink-0" />
          <span>{t("plugins.inUseHint")}</span>
        </p>
      ) : null}
    </article>
  );
}
