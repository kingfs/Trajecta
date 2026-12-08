import { ChevronRight, FlaskConical } from "lucide-react";
import { useState } from "react";
import { DetectorPluginConflictDialog } from "@/components/monitor/DetectorPluginConflictDialog";
import { DetectorPluginDrawer } from "@/components/monitor/DetectorPluginDrawer";
import { DetectorPluginSwitch } from "@/components/monitor/DetectorPluginSwitch";
import { DetectorSandboxDialog } from "@/components/monitor/DetectorSandboxDialog";
import { DetectorStatsSection } from "@/components/monitor/DetectorStatsSection";
import { InlineTag } from "@/components/patterns/badges";
import { EmptyState } from "@/components/patterns/empty-state";
import { Button } from "@/components/ui/button";
import { Card } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { useDetectorPluginToggle } from "@/hooks/useDetectorPluginToggle";
import { useJSON } from "@/hooks/useJSON";
import { apiPaths, patchJSON } from "@/lib/api";
import { useI18n } from "@/lib/i18n";
import { useWriteMutation } from "@/lib/mutations";
import { detectorPIISettings, filterPlugins, localizedDescription, localizedName, orderedDetectorLanes } from "@/lib/plugins";
import type { DetectorPluginList, PluginConflict, PluginItem } from "./types";

/*
 * The same card grid and catalogue card as the channel panel, plus the
 * capability summary card. Every legacy class token stays on its element - the
 * smoke suite queries `.plugin-card`, `.detector-capability` and
 * `.detector-plugin-tags` - and the utilities are what draw them once the
 * legacy sheet is gone.
 */
const MUTED = "m-0 text-xs leading-relaxed text-muted-foreground";
const TOOLBAR = "plugins-toolbar mb-0 flex flex-wrap items-center justify-end gap-2";
const SEARCH = "plugins-search w-full max-w-xs";
const PANEL = "mb-0 rounded-xl border border-border-subtle bg-card p-0 shadow-[0_1px_2px_rgba(0,0,0,0.04)]";
const PANEL_HEAD = "mb-0 flex flex-wrap items-start justify-between gap-3 border-b border-border-subtle px-5 py-4";
const PANEL_BODY = "flex flex-col gap-4 p-5";
const SECTION_TITLE = "m-0 text-base font-semibold text-foreground";
const CAP_GRID = "detector-capability-grid grid grid-cols-1 gap-3 sm:grid-cols-2 xl:grid-cols-3";
const CAP_CARD = "detector-capability flex min-w-0 flex-col gap-1.5 rounded-lg border border-border-subtle bg-secondary p-3";
const CAP_HEAD = "detector-capability-head flex flex-wrap items-center justify-between gap-2";
const CAP_TITLE = "text-sm font-semibold break-words text-foreground";
const CAP_COUNT = "detector-capability-count text-xs text-muted-foreground";
const PLUGIN_GRID = "provider-grid grid grid-cols-1 gap-4 md:grid-cols-2 xl:grid-cols-3";
const PLUGIN_CARD =
  "plugin-card group mb-0 grid cursor-pointer content-start gap-2.5 rounded-xl border border-border-subtle bg-card p-5 text-foreground shadow-[0_1px_2px_rgba(0,0,0,0.04)] transition-[border-color,box-shadow,transform] duration-150 hover:-translate-y-px hover:border-brand hover:shadow-sm focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-brand";
const CARD_HEAD = "plugin-card-head flex items-start justify-between gap-2.5";
const CARD_NAME = "plugin-card-name flex min-w-0 flex-wrap items-center gap-2";
const CARD_TITLE = "m-0 text-base font-semibold break-words text-foreground";
const CARD_DESC = "plugin-card-desc m-0 line-clamp-2 text-xs leading-relaxed text-muted-foreground";
const CARD_FOOT = "plugin-card-foot mt-0.5 flex flex-wrap items-center justify-between gap-2.5";
const TAG_ROW_PLUGIN = "detector-plugin-tags flex min-w-0 flex-wrap items-center gap-1.5";
const CARD_MORE =
  "plugin-card-more inline-flex items-center gap-0.5 text-[11px] whitespace-nowrap text-muted-foreground group-hover:text-brand";

// DetectorPluginsPanel presents the detection-algorithm catalog: name,
// description, kind/contract/lane tags and the enable switch. Clicking a card
// opens the detail drawer (rules, secretmask's PII setting). It mirrors the
// channel panel: the server owns the disable check, and its 409 payload —
// here the stand-in mapping count — drives the force confirmation.
//
// Two observability surfaces sit alongside the catalog: the collapsible stats
// section (hot-path counters, 30-day per-rule replacements, suppression and
// mapping sizes) and the read-only secretmask rule sandbox dialog.
export function DetectorPluginsPanel() {
  const { t, language } = useI18n();
  const plugins = useJSON<DetectorPluginList>(apiPaths.detectorPlugins, []);
  const [detailID, setDetailID] = useState("");
  const [query, setQuery] = useState("");
  const [sandboxOpen, setSandboxOpen] = useState(false);
  const { busyID, conflict: hookConflict, setConflict, enable, requestDisable, onToggle } = useDetectorPluginToggle();
  const conflict = hookConflict as PluginConflict | null;

  // The settings write replaces the plugin's opaque settings object, so the
  // caller merges over the current value (detectorPIISettings) to keep the
  // keys it does not own, such as disabled_rules.
  const saveSettings = useWriteMutation({
    mutationFn: ({ item, settings }: { item: PluginItem; settings: Record<string, unknown> }) =>
      patchJSON(apiPaths.detectorPlugin(item.id), { settings }),
    success: "plugins.detectionPiiSaved",
    invalidate: [["GET", apiPaths.detectorPlugins]],
  });

  const items = plugins.data?.items ?? [];
  const capabilities = plugins.data?.capabilities ?? [];
  const visibleItems = filterPlugins(items, query) as PluginItem[];
  // Resolve the open drawer against the freshest data so a toggle made inside
  // it is reflected without closing it.
  const detailItem = detailID ? (items.find((item) => item.id === detailID) ?? null) : null;

  if (plugins.error) {
    return <EmptyState title={t("plugins.loadError")} detail={plugins.error} tone="danger" />;
  }
  if (plugins.loading && !plugins.data) {
    return <EmptyState title={t("plugins.loading")} detail={t("plugins.detectionLoadingDetail")} />;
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
        <Button variant="ghost" type="button" onClick={() => setSandboxOpen(true)}>
          <FlaskConical size={13} aria-hidden="true" />
          <span>{t("plugins.sandbox.button")}</span>
        </Button>
      </div>
      {capabilities.length ? (
        <Card as="section" className={`${PANEL} detector-capabilities`}>
          <div className={`${PANEL_HEAD} panel-head`}>
            <div className="min-w-0">
              <h2 className={SECTION_TITLE}>{t("plugins.detectionCapabilities")}</h2>
              <p className={`${MUTED} system-note mt-1`}>{t("plugins.detectionCapabilitiesHint")}</p>
            </div>
          </div>
          <div className={PANEL_BODY}>
            <div className={CAP_GRID}>
              {capabilities.map((cap) => (
                <div className={CAP_CARD} key={cap.id}>
                  <div className={CAP_HEAD}>
                    <strong className={CAP_TITLE}>{language === "en" ? cap.name : cap.name_zh || cap.name}</strong>
                    {cap.report_only ? <InlineTag tone="gold">{t("plugins.detectionReportOnly")}</InlineTag> : null}
                  </div>
                  <p className={`${MUTED} trace-subline`}>{language === "en" ? cap.description : cap.description_zh || cap.description}</p>
                  <span className={CAP_COUNT}>{t("plugins.detectionRulesCount", { count: (cap.rules || []).length })}</span>
                </div>
              ))}
            </div>
          </div>
        </Card>
      ) : null}
      <DetectorStatsSection />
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
                {item.kind ? <InlineTag tone="accent">{t(`plugins.kind.${item.kind}`)}</InlineTag> : null}
              </div>
              <DetectorPluginSwitch
                item={item}
                disabled={busyID === item.id || enable.isPending}
                label={t("plugins.enableSwitch")}
                onChange={(next: boolean) => onToggle(item, next)}
              />
            </div>
            <p className={CARD_DESC}>{localizedDescription(item, language)}</p>
            <div className={CARD_FOOT}>
              {/* biome-ignore lint/a11y/noStaticElementInteractions: the row only keeps a tag click from opening the drawer. */}
              {/* biome-ignore lint/a11y/useKeyWithClickEvents: the tags are read-only and have no keyboard action. */}
              <div className={TAG_ROW_PLUGIN} onClick={(event) => event.stopPropagation()}>
                {item.contract ? <InlineTag tone="default">{t(`plugins.contract.${item.contract}`)}</InlineTag> : null}
                {orderedDetectorLanes(item.lanes).map((lane) => (
                  <InlineTag key={lane} tone={lane === "hot" ? "gold" : "default"}>
                    {t(`plugins.lane.${lane}`)}
                  </InlineTag>
                ))}
              </div>
              <span className={CARD_MORE} aria-hidden="true">
                {t("plugins.details")}
                <ChevronRight size={13} />
              </span>
            </div>
          </Card>
        ))}
        {!items.length ? (
          <EmptyState
            className="md:col-span-2 xl:col-span-3"
            title={t("plugins.detectionNone")}
            detail={t("plugins.detectionNoneDetail")}
          />
        ) : null}
        {items.length && !visibleItems.length ? (
          <EmptyState className="md:col-span-2 xl:col-span-3" title={t("plugins.searchEmpty")} detail={t("plugins.searchEmptyDetail")} />
        ) : null}
      </div>

      <DetectorPluginDrawer
        item={detailItem}
        open={Boolean(detailItem)}
        onClose={() => {
          if (conflict) setConflict(null);
          else setDetailID("");
        }}
        enabled={Boolean(detailItem?.enabled)}
        onToggle={detailItem ? (next: boolean) => onToggle(detailItem, next) : undefined}
        toggleDisabled={busyID === detailID || enable.isPending}
        onPIIToggle={
          detailItem
            ? (next: boolean) => saveSettings.mutate({ item: detailItem, settings: detectorPIISettings(detailItem, next) })
            : undefined
        }
        piiToggleDisabled={busyID === detailID || saveSettings.isPending}
      />

      <DetectorPluginConflictDialog
        conflict={conflict}
        busy={conflict ? busyID === conflict.plugin.id : false}
        onCancel={() => setConflict(null)}
        onConfirm={() => {
          if (conflict) void requestDisable(conflict.plugin, true);
        }}
      />

      <DetectorSandboxDialog open={sandboxOpen} onOpenChange={setSandboxOpen} />
    </>
  );
}
