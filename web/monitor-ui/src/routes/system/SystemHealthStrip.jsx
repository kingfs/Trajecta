import React from "react";
import { Badge } from "../../components/ui/badge";
import { MetricTile } from "../../components/ui/metric-tile";
import { Panel } from "../../components/ui/surface";
import { useJSON } from "../../hooks/useJSON";
import { apiPaths } from "../../lib/api";
import { useI18n } from "../../lib/i18n";
import { formatCount } from "../../lib/monitor";
import { formatBytes, formatUptime } from "./format";

/*
 * The health strip.
 *
 * The system page is eight tabs, and every tab answers one question well. What
 * was missing is the answer to "is the machine all right?" without opening a
 * tab at all. The strip is that answer: the host readings, the process uptime
 * and the two parse lanes, each with the threshold that decides its tone, plus
 * one overall badge.
 *
 * It is additive on purpose - the tabs stay the source of detail, and the reads
 * are the same URLs the tabs use, so TanStack serves both from one request.
 */
const TONE_ORDER = { default: 0, success: 1, warning: 2, danger: 3 };

function worst(tones) {
  return tones.reduce((current, tone) => (TONE_ORDER[tone] > TONE_ORDER[current] ? tone : current), "success");
}

function thresholdTone(value, warning, danger) {
  if (!Number.isFinite(value)) return "default";
  if (value >= danger) return "danger";
  if (value >= warning) return "warning";
  return "success";
}

export function SystemHealthStrip() {
  const { t } = useI18n();
  const host = useJSON(apiPaths.systemHost, []);
  const runtime = useJSON(apiPaths.systemRuntime, []);
  const queue = useJSON(apiPaths.settingsAnalysisQueue, []);

  const live = host.data;
  const cpu = Number(live?.cpu?.user_percent ?? 0) + Number(live?.cpu?.system_percent ?? 0);
  const memory = Number(live?.memory?.used_percent ?? 0);
  const disks = live?.disk || [];
  const diskTotal = disks.reduce((sum, item) => sum + Number(item.total_bytes || 0), 0);
  const diskUsed = disks.reduce((sum, item) => sum + Number(item.used_bytes || 0), 0);
  const disk = diskTotal > 0 ? (diskUsed / diskTotal) * 100 : 0;

  const depth = queue.data?.queue || {};
  const fresh = Number(depth.fresh_queued || 0);
  const backfill = Number(depth.backfill_queued || 0);
  const history = live?.history || [];

  const overall = worst([
    thresholdTone(cpu, 65, 85),
    thresholdTone(memory, 70, 85),
    thresholdTone(disk, 75, 90),
    fresh > 0 ? "warning" : "success",
  ]);
  const overallLabel =
    overall === "danger" ? t("system.healthBad") : overall === "warning" ? t("system.healthWarn") : t("system.healthOk");

  return (
    <Panel
      className="mb-4"
      header={
        <span className="flex items-center gap-2">
          {t("system.health")}
          <Badge tone={overall} dot>
            {overallLabel}
          </Badge>
        </span>
      }
      actions={
        host.error || runtime.error || queue.error ? (
          <span className="text-xs text-danger">{t("system.healthPartial")}</span>
        ) : null
      }
    >
      <div className="grid grid-cols-2 gap-3 md:grid-cols-3 xl:grid-cols-6">
        <MetricTile
          label={t("system.cpuUsage")}
          value={`${cpu.toFixed(0)}%`}
          detail={t("system.cores", { count: formatCount(live?.cpu?.cores ?? 0) })}
          spark={history.map((point) => Number(point.cpu_percent || 0))}
          tone={thresholdTone(cpu, 65, 85)}
        />
        <MetricTile
          label={t("system.memory")}
          value={`${memory.toFixed(0)}%`}
          detail={formatBytes(live?.memory?.used_bytes)}
          spark={history.map((point) => Number(point.memory_percent || 0))}
          tone={thresholdTone(memory, 70, 85)}
        />
        <MetricTile
          label={t("system.disk")}
          value={`${disk.toFixed(0)}%`}
          detail={formatBytes(diskTotal)}
          tone={thresholdTone(disk, 75, 90)}
        />
        <MetricTile
          label={t("system.uptime")}
          value={formatUptime(runtime.data?.uptime_seconds)}
          detail={t("system.goroutines", { count: formatCount(runtime.data?.goroutines ?? 0) })}
        />
        <MetricTile
          label={t("system.freshQueue")}
          value={formatCount(fresh)}
          detail={t("system.queueRunningDetail", { count: formatCount(depth.fresh_running || 0) })}
          tone={fresh > 0 ? "warning" : "success"}
        />
        <MetricTile
          label={t("system.backfillQueue")}
          value={formatCount(backfill)}
          detail={t("system.queueRunningDetail", { count: formatCount(depth.backfill_running || 0) })}
          tone={backfill > 0 ? "warning" : "success"}
        />
      </div>
    </Panel>
  );
}