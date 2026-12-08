import React, { useState } from "react";
import { useSearchParams } from "react-router-dom";
import { useQueryClient } from "@tanstack/react-query";
import { ChevronRight, FlaskConical, Search } from "lucide-react";
import { Badge } from "../../components/ui/badge";
import { Button } from "../../components/ui/button";
import { Input } from "../../components/ui/input";
import { Panel } from "../../components/ui/surface";
import { Skeleton } from "../../components/ui/skeleton";
import { EmptyRegion, ErrorRegion } from "../../components/ui/states";
import { DATA_TONE_TEXT } from "../../components/ui/chart-tone";
import { DetectorPluginDrawer } from "../../components/monitor/DetectorPluginDrawer";
import { DetectorPluginSwitch } from "../../components/monitor/DetectorPluginSwitch";
import { DetectorPluginConflictDialog } from "../../components/monitor/DetectorPluginConflictDialog";
import { DetectorStatsSection } from "../../components/monitor/DetectorStatsSection";
import { DetectorSandboxDialog } from "../../components/monitor/DetectorSandboxDialog";
import { useJSON } from "../../hooks/useJSON";
import { apiPaths, patchJSON } from "../../lib/api";
import { useI18n } from "../../lib/i18n";
import { useDetectorPluginToggle } from "../../hooks/useDetectorPluginToggle";
import { useWriteMutation } from "../../lib/mutations";
import {
  localizedName,
  localizedDescription,
  filterPlugins,
  orderedDetectorLanes,
  detectorPIISettings,
  pluginMonogram,
  pluginTone,
} from "../../lib/plugins";
import { cn } from "../../lib/utils";

// DetectorPluginsPanel presents the detection-algorithm catalog: name,
// description, kind/contract/lane tags and the enable switch. Clicking a card
// opens the detail sheet (rules, secretmask's PII setting). It mirrors the
// channel panel: the server owns the disable check, and its 409 payload —
// here the stand-in mapping count — drives the force confirmation.
//
// Two observability surfaces sit alongside the catalog: the collapsible stats
// section (hot-path counters, 30-day per-rule replacements, suppression and
// mapping sizes) and the read-only secretmask rule sandbox dialog.
export function DetectorPluginsPanel({ query, onQueryChange }) {
  const { t, language } = useI18n();
  const queryClient = useQueryClient();
  const [searchParams, setSearchParams] = useSearchParams();
  const plugins = useJSON(apiPaths.detectorPlugins, []);
  const [sandboxOpen, setSandboxOpen] = useState(false);
  const { busyID, conflict, setConflict, enable, requestDisable, onToggle } = useDetectorPluginToggle();

  // The settings write replaces the plugin's opaque settings object, so the
  // caller merges over the current value (detectorPIISettings) to keep the
  // keys it does not own, such as disabled_rules.
  const saveSettings = useWriteMutation({
    mutationFn: ({ item, settings }) => patchJSON(apiPaths.detectorPlugin(item.id), { settings }),
    success: "plugins.detectionPiiSaved",
    invalidate: [["GET", apiPaths.detectorPlugins]],
  });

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
  const capabilities = plugins.data?.capabilities || [];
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
        onRetry={() => queryClient.invalidateQueries({ queryKey: ["GET", apiPaths.detectorPlugins] })}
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
        <div className="flex items-center gap-2">
          <span className="text-xs text-muted-foreground tabular-nums">{t("plugins.count", { count: visibleItems.length })}</span>
          <Button variant="ghost" type="button" onClick={() => setSandboxOpen(true)}>
            <FlaskConical size={13} aria-hidden="true" />
            <span>{t("plugins.sandbox.button")}</span>
          </Button>
        </div>
      </div>

      {capabilities.length ? <CapabilitiesPanel capabilities={capabilities} language={language} /> : null}
      <DetectorStatsSection />

      {items.length ? (
        <div className="grid grid-cols-1 gap-4 md:grid-cols-2 xl:grid-cols-3">
          {visibleItems.map((item) => (
            <DetectorCard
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
        <EmptyRegion title={t("plugins.detectionNone")} detail={t("plugins.detectionNoneDetail")} />
      )}
      {items.length && !visibleItems.length ? (
        <EmptyRegion title={t("plugins.searchEmpty")} detail={t("plugins.searchEmptyDetail")} />
      ) : null}

      <DetectorPluginDrawer
        item={detailItem}
        open={Boolean(detailItem)}
        onClose={() => {
          if (conflict) setConflict(null);
          else closeDetail();
        }}
        enabled={Boolean(detailItem?.enabled)}
        onToggle={detailItem ? (next) => onToggle(detailItem, next) : undefined}
        toggleDisabled={busyID === detailID || enable.isPending}
        onPIIToggle={detailItem ? (next) => saveSettings.mutate({ item: detailItem, settings: detectorPIISettings(detailItem, next) }) : undefined}
        piiToggleDisabled={busyID === detailID || saveSettings.isPending}
      />

      <DetectorPluginConflictDialog
        conflict={conflict}
        busy={conflict ? busyID === conflict.plugin.id : false}
        onCancel={() => setConflict(null)}
        onConfirm={() => requestDisable(conflict.plugin, true)}
      />

      <DetectorSandboxDialog open={sandboxOpen} onOpenChange={setSandboxOpen} />
    </>
  );
}

function CapabilitiesPanel({ capabilities, language }) {
  const { t } = useI18n();
  return (
    <Panel header={t("plugins.detectionCapabilities")}>
      <p className="m-0 mb-3 text-xs leading-relaxed text-muted-foreground">{t("plugins.detectionCapabilitiesHint")}</p>
      <div className="grid grid-cols-1 gap-3 md:grid-cols-2 xl:grid-cols-3">
        {capabilities.map((capability) => (
          <div key={capability.id} className="flex min-w-0 flex-col gap-1 rounded-md border border-border-subtle p-3">
            <div className="flex min-w-0 flex-wrap items-center gap-1.5">
              <strong className="text-sm font-medium text-foreground">
                {language === "en" ? capability.name : capability.name_zh || capability.name}
              </strong>
              {capability.report_only ? <Badge tone="warning">{t("plugins.detectionReportOnly")}</Badge> : null}
            </div>
            <p className="m-0 text-xs leading-relaxed text-muted-foreground">
              {language === "en" ? capability.description : capability.description_zh || capability.description}
            </p>
            <span className="mt-1 text-xs text-faint tabular-nums">
              {t("plugins.detectionRulesCount", { count: (capability.rules || []).length })}
            </span>
          </div>
        ))}
      </div>
    </Panel>
  );
}

function DetectorCard({ item, language, busy, onOpen, onToggle }) {
  const { t } = useI18n();
  const name = localizedName(item, language);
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
            {item.kind ? <p className="m-0 truncate text-xs text-faint">{t(`plugins.kind.${item.kind}`)}</p> : null}
          </button>
          <div className="mt-1 flex flex-wrap items-center gap-1.5">
            {item.kind ? <Badge>{t(`plugins.kind.${item.kind}`)}</Badge> : null}
          </div>
        </div>
        <DetectorPluginSwitch item={item} disabled={busy} onChange={onToggle} />
      </div>

      <p className="m-0 line-clamp-3 min-h-[3.75em] text-xs leading-relaxed text-muted-foreground">
        {localizedDescription(item, language)}
      </p>

      <div className="mt-auto flex flex-wrap items-center justify-between gap-2">
        <div className="flex min-w-0 flex-wrap items-center gap-1.5">
          {item.contract ? <Badge>{t(`plugins.contract.${item.contract}`)}</Badge> : null}
          {orderedDetectorLanes(item.lanes).map((lane) => (
            <Badge key={lane} tone={lane === "hot" ? "warning" : "default"}>{t(`plugins.lane.${lane}`)}</Badge>
          ))}
        </div>
        <Button variant="subtle" size="sm" type="button" onClick={onOpen}>
          {t("plugins.details")}
          <ChevronRight size={13} aria-hidden="true" />
        </Button>
      </div>
    </article>
  );
}
