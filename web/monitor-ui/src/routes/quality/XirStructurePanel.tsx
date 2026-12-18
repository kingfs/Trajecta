import { ChevronRight, Lock, X } from "lucide-react";
import { useMemo, useState } from "react";
import { Link } from "react-router-dom";
import { DetectorPluginConflictDialog } from "@/components/monitor/DetectorPluginConflictDialog";
import { DetectorPluginSwitch } from "@/components/monitor/DetectorPluginSwitch";
import { XirStructureMap } from "@/components/monitor/XirStructureMap";
import { InlineTag } from "@/components/patterns/badges";
import { EmptyState } from "@/components/patterns/empty-state";
import { Stat, StatStrip } from "@/components/patterns/stat-strip";
import { Button } from "@/components/ui/button";
import { Card } from "@/components/ui/card";
import { useDetectorPluginToggle } from "@/hooks/useDetectorPluginToggle";
import { useJSON } from "@/hooks/useJSON";
import { apiPaths } from "@/lib/api";
import { useI18n } from "@/lib/i18n";
import { orderedDetectorLanes, localizedName as pluginName } from "@/lib/plugins";
import {
  buildPointPluginIndex,
  buildStructureIndex,
  localizedDescription,
  localizedName,
  pluginColor,
  pluginsForNode,
  structureStats,
} from "@/lib/xirStructure";
import type { PluginItem } from "../plugins/types";

// Same geometry the shared surface helper exported before the new-UI port.
const PANEL = "mb-0 rounded-xl border border-border-subtle bg-card p-0 shadow-[var(--shadow-xs)]";
const SUBHEAD = "text-sm font-semibold text-foreground";
const MUTED = "text-xs leading-relaxed text-muted-foreground";
const LABEL = "text-label font-semibold uppercase tracking-[0.08em] text-faint";
const XIR_LAYOUT = "xir-layout grid grid-cols-1 items-start gap-4 min-[1100px]:grid-cols-[minmax(0,1fr)_minmax(0,20rem)]";
const XIR_PLUGIN =
  "xir-plugin group grid cursor-pointer grid-cols-[10px_minmax(0,1fr)_auto] items-center gap-2.5 rounded-md border border-transparent px-2.5 py-2.5 transition-colors hover:bg-accent/40 focus-visible:outline-2 focus-visible:outline-brand";
const XIR_PLUGIN_FOCUSED =
  "is-focused border-[color-mix(in_srgb,var(--plugin-color)_45%,transparent)] bg-[color-mix(in_srgb,var(--plugin-color)_7%,transparent)] shadow-[0_0_0_1px_color-mix(in_srgb,var(--plugin-color)_22%,transparent)]";
const XIR_PLUGIN_DOT =
  "xir-plugin-dot size-[9px] rounded-full bg-[var(--plugin-color)] shadow-[0_0_0_3px_color-mix(in_srgb,var(--plugin-color)_16%,transparent)] group-[.is-off]:bg-border-strong group-[.is-off]:shadow-none";

/*
 * XirStructurePanel is 质量 → XIR 结构: a static, protocol-neutral picture of
 * the Exchange IR plus the detection-plugin hook overlay. It deliberately reads
 * no traffic: the structure comes from GET /api/xir/structure (metadata only)
 * and the plugin state from the existing /api/detector-plugins catalog, so the
 * switches here are the same writes the plugins page makes — enabling a plugin
 * lights up its hook points on the map immediately.
 *
 * A non-admin reader still gets the structure and the point vocabulary; the
 * plugin catalog is admin-only, and its absence degrades to a note rather than
 * an error page.
 */
type XirStructureData = Record<string, unknown>;

type XirPlugin = PluginItem & { points?: unknown[] };

type XirPluginList = {
  items: XirPlugin[] | null;
};

export function XirStructurePanel() {
  const { t, language } = useI18n();
  const structure = useJSON<XirStructureData>(apiPaths.xirStructure);
  const pluginsQuery = useJSON<XirPluginList>(apiPaths.detectorPlugins);
  const { busyID, conflict: hookConflict, setConflict, enable, requestDisable, onToggle } = useDetectorPluginToggle();
  const conflict = hookConflict as { plugin: PluginItem; mappingCount?: number } | null;

  const index = useMemo(() => buildStructureIndex(structure.data), [structure.data]);
  const items = pluginsQuery.data?.items ?? [];
  const pluginIndex = useMemo(() => buildPointPluginIndex(items), [items]);
  const stats = useMemo(() => structureStats(index, pluginIndex), [index, pluginIndex]);
  const enabledCount = items.filter((item) => item.enabled).length;

  const [focusId, setFocusId] = useState("");
  const [selectedId, setSelectedId] = useState("");

  const focusPlugin = items.find((item) => item.id === focusId) ?? null;
  const selectedNode = selectedId ? index.byId.get(selectedId) || null : null;
  const pointInfo = selectedNode?.point
    ? index.points.find(
        (info: { point?: string; reserved?: boolean; description?: string; description_zh?: string }) => info.point === selectedNode.point,
      )
    : null;
  const selectedActing = selectedNode ? pluginsForNode(selectedNode, pluginIndex) : [];

  if (structure.error) {
    return <EmptyState title={t("xir.loadError")} detail={structure.error} tone="danger" />;
  }
  if (structure.loading && !structure.data) {
    return <EmptyState title={t("xir.loading")} detail={t("xir.loadingDetail")} />;
  }

  const pluginsUnavailable = Boolean(pluginsQuery.error) && !pluginsQuery.data;

  return (
    <>
      <StatStrip className="hero-grid-compact xir-stats mb-0">
        <Stat label={t("xir.statNodes")} value={stats.nodeCount} detail={t("xir.statNodesDetail")} />
        <Stat label={t("xir.statPoints")} value={stats.pointCount} detail={t("xir.statPointsDetail")} />
        <Stat
          label={t("xir.statPlugins")}
          value={pluginsUnavailable ? "—" : `${enabledCount}/${items.length}`}
          detail={t("xir.statPluginsDetail")}
          tone={enabledCount ? "success" : "default"}
        />
        <Stat
          label={t("xir.statCoverage")}
          value={`${stats.hookedNodeCount}/${stats.pointNodeCount}`}
          detail={t("xir.statCoverageDetail")}
          tone="warning"
        />
      </StatStrip>

      <div className={XIR_LAYOUT}>
        <Card as="section" className={`${PANEL} xir-map-card min-w-0 overflow-hidden`}>
          <XirStructureMap
            index={index}
            pluginIndex={pluginIndex}
            focusPlugin={focusPlugin as never}
            selectedId={selectedId}
            onSelect={(id: string) => setSelectedId((prev) => (prev === id ? "" : id))}
          />
        </Card>

        <aside className="xir-rail flex min-w-0 flex-col gap-4" aria-label={t("xir.railAria")}>
          {selectedNode ? (
            <Card className="xir-detail rounded-xl border border-border-subtle bg-card p-4 shadow-[var(--shadow-xs)]">
              <div className="xir-detail-head flex items-center justify-between gap-2">
                <p className={`${LABEL} eyebrow m-0`}>{t("xir.nodeDetail")}</p>
                <Button
                  variant="subtle"
                  size="icon-sm"
                  onClick={() => setSelectedId("")}
                  aria-label={t("common.close")}
                  title={t("common.close")}
                >
                  <X size={14} aria-hidden="true" />
                </Button>
              </div>
              <h3 className="xir-detail-name mt-1.5 mb-0.5 text-sm font-semibold text-foreground">
                {localizedName(selectedNode, language)}
              </h3>
              <code className="xir-detail-type font-mono text-label text-faint">{selectedNode.type}</code>
              <p className={`xir-detail-desc my-2 ${MUTED}`}>{localizedDescription(selectedNode, language)}</p>
              {selectedNode.point ? (
                <div className="xir-detail-point flex flex-col items-start gap-1.5">
                  <code className="xir-point rounded-pill border border-border-subtle bg-secondary px-2 py-0.5 font-mono text-label text-brand">
                    {selectedNode.point}
                  </code>
                  {pointInfo?.reserved ? <InlineTag tone="gold">{t("xir.pointReserved")}</InlineTag> : null}
                  {pointInfo ? (
                    <p className="m-0 text-xs leading-relaxed text-muted-foreground">
                      {language === "en" ? pointInfo.description : pointInfo.description_zh || pointInfo.description}
                    </p>
                  ) : null}
                  {pointInfo?.reserved ? <p className={`xir-detail-nopoint ${MUTED}`}>{t("xir.pointReservedNote")}</p> : null}
                </div>
              ) : (
                <p className={`xir-detail-nopoint flex items-center gap-1.5 ${MUTED}`}>
                  {selectedNode.flags?.includes("sealed") ? <Lock size={12} aria-hidden="true" /> : null}
                  {selectedNode.flags?.includes("sealed") ? t("xir.sealedNote") : t("xir.noPointNote")}
                </p>
              )}
              {selectedNode.flags?.includes("media") ? <p className={`xir-detail-nopoint ${MUTED}`}>{t("xir.mediaNote")}</p> : null}
              {selectedNode.flags?.includes("recursive") ? <p className={`xir-detail-nopoint ${MUTED}`}>{t("xir.recursiveNote")}</p> : null}
              <div className="xir-detail-plugins">
                <h4 className="mt-3 mb-1.5 text-xs font-semibold text-foreground">{t("xir.pluginsOnNode")}</h4>
                {selectedActing.length ? (
                  <ul className="m-0 flex list-none flex-col gap-1.5 p-0">
                    {selectedActing.map((plugin) => (
                      <li key={plugin.id} className="flex items-center gap-2 text-xs">
                        <i className="size-2 shrink-0 rounded-full" style={{ background: pluginColor(plugin.id) }} aria-hidden="true" />
                        <span className="min-w-0 flex-1 truncate">{pluginName(plugin, language)}</span>
                        <InlineTag tone={plugin.enabled ? "green" : "default"}>
                          {plugin.enabled ? t("xir.pluginOn") : t("xir.pluginOff")}
                        </InlineTag>
                      </li>
                    ))}
                  </ul>
                ) : (
                  <p className={`xir-detail-nopoint ${MUTED}`}>{t("xir.noPluginOnNode")}</p>
                )}
              </div>
            </Card>
          ) : null}

          <Card className="xir-plugin-rail rounded-xl border border-border-subtle bg-card p-4 shadow-[var(--shadow-xs)]">
            <div className="xir-rail-head flex items-center justify-between gap-2">
              <h2 className={SUBHEAD}>{t("xir.pluginRail")}</h2>
              {!pluginsUnavailable ? (
                <InlineTag tone="accent">{t("xir.enabledCount", { enabled: enabledCount, total: items.length })}</InlineTag>
              ) : null}
            </div>
            <p className={`xir-rail-hint mt-1.5 mb-2.5 ${MUTED}`}>{t("xir.pluginRailHint")}</p>
            {pluginsUnavailable ? (
              <EmptyState compact title={t("xir.pluginsAdminOnly")} detail={pluginsQuery.error} />
            ) : (
              <div className="xir-plugin-list flex flex-col gap-1.5">
                {items.map((item, ordinal) => {
                  const focused = focusId === item.id;
                  const color = pluginColor(item.id, ordinal);
                  return (
                    // biome-ignore lint/a11y/useSemanticElements: the row contains the enable switch, so it cannot be a button element
                    <div
                      key={item.id}
                      className={`${XIR_PLUGIN} ${focused ? XIR_PLUGIN_FOCUSED : ""} ${item.enabled ? "" : "is-off opacity-60"}`}
                      style={{ ["--plugin-color" as string]: color }}
                      role="button"
                      tabIndex={0}
                      aria-pressed={focused}
                      aria-label={t("xir.focusPluginAria", { name: pluginName(item, language) })}
                      onClick={() => setFocusId(focused ? "" : item.id)}
                      onKeyDown={(event) => {
                        if (event.target !== event.currentTarget) return;
                        if (event.key === "Enter" || event.key === " ") {
                          event.preventDefault();
                          setFocusId(focused ? "" : item.id);
                        }
                      }}
                    >
                      <span className={XIR_PLUGIN_DOT} aria-hidden="true" />
                      <span className="xir-plugin-text flex min-w-0 flex-col gap-0.5">
                        <span className="xir-plugin-name truncate text-xs font-medium text-foreground">{pluginName(item, language)}</span>
                        <span className="xir-plugin-meta flex flex-wrap items-center gap-1">
                          {item.contract ? <InlineTag tone="default">{t(`plugins.contract.${item.contract}`)}</InlineTag> : null}
                          {orderedDetectorLanes(item.lanes).map((lane) => (
                            <InlineTag key={lane} tone={lane === "hot" ? "gold" : "default"}>
                              {t(`plugins.lane.${lane}`)}
                            </InlineTag>
                          ))}
                          <em className="text-label not-italic text-faint">{t("xir.pointCount", { count: (item.points || []).length })}</em>
                        </span>
                      </span>
                      <DetectorPluginSwitch
                        item={item}
                        label={t("plugins.enableSwitch")}
                        disabled={busyID === item.id || enable.isPending}
                        onChange={(next: boolean) => onToggle(item, next)}
                      />
                    </div>
                  );
                })}
              </div>
            )}
            {focusPlugin ? (
              <Button variant="ghost" size="sm" className="xir-focus-clear mt-2 w-full" onClick={() => setFocusId("")}>
                {t("xir.clearFocus")}
              </Button>
            ) : null}
            <p className={`xir-scope-note mt-2.5 text-label leading-relaxed text-faint`}>{t("xir.scopeNote")}</p>
            <div className="xir-rail-foot mt-2.5 border-t border-border-subtle pt-2.5">
              <Button asChild variant="link" size="sm">
                <Link to="/plugins?tab=detection">
                  {t("xir.managePlugins")}
                  <ChevronRight size={13} aria-hidden="true" />
                </Link>
              </Button>
            </div>
          </Card>
        </aside>
      </div>

      <DetectorPluginConflictDialog
        conflict={conflict}
        busy={conflict ? busyID === conflict.plugin.id : false}
        onCancel={() => setConflict(null)}
        onConfirm={() => {
          if (conflict) void requestDisable(conflict.plugin, true);
        }}
      />
    </>
  );
}
