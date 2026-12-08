import React, { useMemo, useState } from "react";
import { Link } from "react-router-dom";
import { ChevronRight, Lock, X } from "lucide-react";
import { Badge } from "../../components/ui/badge";
import { Button } from "../../components/ui/button";
import { MetricTile } from "../../components/ui/metric-tile";
import { Panel } from "../../components/ui/surface";
import { LoadingRegion, ErrorRegion } from "../../components/ui/states";
import { EmptyState } from "../../components/common/EmptyState";
import { XirStructureMap } from "../../components/monitor/XirStructureMap";
import { DetectorPluginSwitch } from "../../components/monitor/DetectorPluginSwitch";
import { DetectorPluginConflictDialog } from "../../components/monitor/DetectorPluginConflictDialog";
import { useJSON } from "../../hooks/useJSON";
import { useRefresh } from "../../hooks/useRefresh";
import { apiPaths } from "../../lib/api";
import { useI18n } from "../../lib/i18n";
import { useDetectorPluginToggle } from "../../hooks/useDetectorPluginToggle";
import { localizedName as pluginName, orderedDetectorLanes } from "../../lib/plugins";
import {
  buildPointPluginIndex, buildStructureIndex,
  localizedName, localizedDescription, pluginColor, pluginsForNode, structureStats,
} from "../../lib/xirStructure";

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
export function XirStructurePanel() {
  const { t, language } = useI18n();
  const refresh = useRefresh();
  const structure = useJSON(apiPaths.xirStructure);
  const pluginsQuery = useJSON(apiPaths.detectorPlugins);
  const { busyID, conflict, setConflict, enable, requestDisable, onToggle } = useDetectorPluginToggle();

  const index = useMemo(() => buildStructureIndex(structure.data), [structure.data]);
  const items = pluginsQuery.data?.items || [];
  const pluginIndex = useMemo(() => buildPointPluginIndex(items), [items]);
  const stats = useMemo(() => structureStats(index, pluginIndex), [index, pluginIndex]);
  const enabledCount = items.filter((item) => item.enabled).length;

  const [focusId, setFocusId] = useState("");
  const [selectedId, setSelectedId] = useState("");

  const focusPlugin = items.find((item) => item.id === focusId) || null;
  const selectedNode = selectedId ? index.byId.get(selectedId) || null : null;
  const pointInfo = selectedNode?.point
    ? index.points.find((info) => info.point === selectedNode.point)
    : null;
  const selectedActing = selectedNode ? pluginsForNode(selectedNode, pluginIndex) : [];

  if (structure.error) {
    return (
      <ErrorRegion
        title={t("xir.loadError")}
        detail={structure.error}
        onRetry={() => refresh()}
        retryLabel={t("quality.retry")}
      />
    );
  }
  if (structure.loading && !structure.data) {
    return <LoadingRegion label={t("xir.loading")} rows={10} columns={4} />;
  }

  const pluginsUnavailable = Boolean(pluginsQuery.error) && !pluginsQuery.data;

  return (
    <div className="flex flex-col gap-4">
      <div className="grid gap-3 sm:grid-cols-2 xl:grid-cols-4">
        <MetricTile label={t("xir.statNodes")} value={stats.nodeCount} detail={t("xir.statNodesDetail")} />
        <MetricTile label={t("xir.statPoints")} value={stats.pointCount} detail={t("xir.statPointsDetail")} />
        <MetricTile
          label={t("xir.statPlugins")}
          value={pluginsUnavailable ? "—" : `${enabledCount}/${items.length}`}
          detail={t("xir.statPluginsDetail")}
          tone={enabledCount ? "success" : "default"}
        />
        <MetricTile
          label={t("xir.statCoverage")}
          value={`${stats.hookedNodeCount}/${stats.pointNodeCount}`}
          detail={t("xir.statCoverageDetail")}
          tone="accent"
        />
      </div>

      <div className="grid items-start gap-4 xl:grid-cols-[minmax(0,1fr)_19rem]">
        <div className="flex min-w-0 flex-col gap-2">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <h2 className="text-label font-semibold tracking-[0.08em] text-faint uppercase">{t("xir.brand")}</h2>
            <span className="text-xs text-faint tabular-nums">
              {stats.hookedNodeCount}/{stats.pointNodeCount}
            </span>
          </div>
          <XirStructureMap
            index={index}
            pluginIndex={pluginIndex}
            focusPlugin={focusPlugin}
            selectedId={selectedId}
            onSelect={(id) => setSelectedId((prev) => (prev === id ? "" : id))}
          />
        </div>

        <aside className="flex min-w-0 flex-col gap-4" aria-label={t("xir.railAria")}>
          {selectedNode ? (
            <Panel
              header={t("xir.nodeDetail")}
              actions={
                <Button
                  variant="subtle"
                  size="icon-sm"
                  onClick={() => setSelectedId("")}
                  aria-label={t("common.close")}
                  title={t("common.close")}
                >
                  <X size={14} aria-hidden="true" />
                </Button>
              }
            >
              <h3 className="m-0 truncate text-sm font-semibold text-foreground">{localizedName(selectedNode, language)}</h3>
              <code className="mt-1 block font-mono text-xs text-faint">{selectedNode.type}</code>
              <p className="mt-2 text-xs text-muted-foreground">{localizedDescription(selectedNode, language)}</p>
              {selectedNode.point ? (
                <div className="mt-3 flex flex-col gap-1.5">
                  <div className="flex flex-wrap items-center gap-1.5">
                    <code className="rounded border border-border-subtle bg-[var(--surface-inset)] px-1.5 py-0.5 font-mono text-xs text-foreground">
                      {selectedNode.point}
                    </code>
                    {pointInfo?.reserved ? <Badge tone="warning">{t("xir.pointReserved")}</Badge> : null}
                  </div>
                  {pointInfo ? (
                    <p className="text-xs text-muted-foreground">
                      {language === "en" ? pointInfo.description : pointInfo.description_zh || pointInfo.description}
                    </p>
                  ) : null}
                  {pointInfo?.reserved ? <p className="text-xs text-faint">{t("xir.pointReservedNote")}</p> : null}
                </div>
              ) : (
                <p className="mt-3 flex items-start gap-1 text-xs text-faint">
                  {selectedNode.flags?.includes("sealed") ? <Lock size={12} aria-hidden="true" className="mt-0.5 shrink-0" /> : null}
                  <span>{selectedNode.flags?.includes("sealed") ? t("xir.sealedNote") : t("xir.noPointNote")}</span>
                </p>
              )}
              {selectedNode.flags?.includes("media") ? <p className="mt-1 text-xs text-faint">{t("xir.mediaNote")}</p> : null}
              {selectedNode.flags?.includes("recursive") ? <p className="mt-1 text-xs text-faint">{t("xir.recursiveNote")}</p> : null}
              <div className="mt-3 flex flex-col gap-1.5 border-t border-border-subtle pt-3">
                <h4 className="m-0 text-label font-semibold tracking-[0.08em] text-faint uppercase">{t("xir.pluginsOnNode")}</h4>
                {selectedActing.length ? (
                  <ul className="m-0 flex list-none flex-col gap-1 p-0">
                    {selectedActing.map((plugin) => (
                      <li key={plugin.id} className="flex min-w-0 items-center gap-1.5">
                        <i className="size-1.5 shrink-0 rounded-pill" style={{ backgroundColor: pluginColor(plugin.id) }} aria-hidden="true" />
                        <span className="truncate text-xs text-muted-foreground">{pluginName(plugin, language)}</span>
                        <Badge tone={plugin.enabled ? "success" : "default"} className="ml-auto">
                          {plugin.enabled ? t("xir.pluginOn") : t("xir.pluginOff")}
                        </Badge>
                      </li>
                    ))}
                  </ul>
                ) : (
                  <p className="text-xs text-faint">{t("xir.noPluginOnNode")}</p>
                )}
              </div>
            </Panel>
          ) : null}

          <Panel
            header={t("xir.pluginRail")}
            actions={
              !pluginsUnavailable ? (
                <Badge tone="accent">{t("xir.enabledCount", { enabled: enabledCount, total: items.length })}</Badge>
              ) : null
            }
          >
            <p className="text-xs text-muted-foreground">{t("xir.pluginRailHint")}</p>
            {pluginsUnavailable ? (
              <EmptyState compact title={t("xir.pluginsAdminOnly")} detail={pluginsQuery.error} />
            ) : (
              <ul className="mt-2 flex list-none flex-col divide-y divide-border-subtle p-0">
                {items.map((item, ordinal) => {
                  const focused = focusId === item.id;
                  const color = pluginColor(item.id, ordinal);
                  return (
                    <li key={item.id}>
                      <div
                        className={[
                          "flex min-w-0 cursor-pointer items-center gap-2 py-2 outline-none focus-visible:ring-2 focus-visible:ring-ring",
                          focused ? "rounded-md bg-accent px-1" : "px-1",
                          item.enabled ? "" : "opacity-70",
                        ]
                          .filter(Boolean)
                          .join(" ")}
                        role="button"
                        tabIndex={0}
                        aria-pressed={focused}
                        aria-label={t("xir.focusPluginAria", { name: pluginName(item, language) })}
                        onClick={() => setFocusId(focused ? "" : item.id)}
                        style={focused ? { boxShadow: `inset 2px 0 0 ${color}` } : undefined}
                        onKeyDown={(event) => {
                          if (event.target !== event.currentTarget) return;
                          if (event.key === "Enter" || event.key === " ") {
                            event.preventDefault();
                            setFocusId(focused ? "" : item.id);
                          }
                        }}
                      >
                        <span className="size-2 shrink-0 rounded-pill" style={{ backgroundColor: color }} aria-hidden="true" />
                        <span className="flex min-w-0 flex-col">
                          <span className="truncate text-xs font-medium text-foreground">{pluginName(item, language)}</span>
                          <span className="flex min-w-0 flex-wrap items-center gap-1">
                            {item.contract ? <Badge>{t(`plugins.contract.${item.contract}`)}</Badge> : null}
                            {orderedDetectorLanes(item.lanes).map((lane) => (
                              <Badge key={lane} tone={lane === "hot" ? "warning" : "default"}>
                                {t(`plugins.lane.${lane}`)}
                              </Badge>
                            ))}
                            <span className="text-label text-faint tabular-nums">{t("xir.pointCount", { count: (item.points || []).length })}</span>
                          </span>
                        </span>
                        <span className="ml-auto shrink-0">
                          <DetectorPluginSwitch
                            item={item}
                            disabled={busyID === item.id || enable.isPending}
                            onChange={(next) => onToggle(item, next)}
                          />
                        </span>
                      </div>
                    </li>
                  );
                })}
              </ul>
            )}
            {focusPlugin ? (
              <Button variant="ghost" size="sm" className="mt-2" onClick={() => setFocusId("")}>
                {t("xir.clearFocus")}
              </Button>
            ) : null}
            <p className="mt-2 text-xs text-faint">{t("xir.scopeNote")}</p>
            <div className="mt-2 border-t border-border-subtle pt-2">
              <Button asChild variant="link" size="sm">
                <Link to="/plugins?tab=detection">
                  {t("xir.managePlugins")}
                  <ChevronRight size={13} aria-hidden="true" />
                </Link>
              </Button>
            </div>
          </Panel>
        </aside>
      </div>

      <DetectorPluginConflictDialog
        conflict={conflict}
        busy={conflict ? busyID === conflict.plugin.id : false}
        onCancel={() => setConflict(null)}
        onConfirm={() => requestDisable(conflict.plugin, true)}
      />
    </div>
  );
}
