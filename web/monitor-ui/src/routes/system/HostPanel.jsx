import React from "react";
import { MultiLineChart, UsageDonut } from "../../components/common/Charts";
import { EmptyState } from "../../components/common/EmptyState";
import { SheetSection, SheetSectionTitle } from "../../components/ui/sheet";
import { useI18n } from "../../lib/i18n";
import { formatTime } from "../../lib/monitor";
import { SystemFact, formatBytes, formatCount, formatNumber, formatPercentPoints, formatRate, formatUptime } from "./format";
import { hostReadings } from "./health";
import { SystemTable } from "./SystemTable";

/**
 * 主机 detail: what the machine is doing.
 *
 * This is the body of the 主机 card's sheet, not a tab. The dashboard card
 * already carries the two numbers that decide the state; this view is where a
 * spike is investigated - the full trend, the memory and disk composition, the
 * per-interface throughput - so it keeps every reading it had as a tab and
 * nothing it did not.
 */
export function HostPanel({ read }) {
  const { t } = useI18n();
  const live = read?.data;

  if (!live) {
    return (
      <SheetSection>
        <EmptyState tone="danger" title={t("system.runtimeUnavailable")} detail={read?.error || ""} compact />
      </SheetSection>
    );
  }
  if (live.unsupported) {
    return (
      <SheetSection>
        <EmptyState title={t("system.hostUnsupported")} detail={live.reason || ""} />
      </SheetSection>
    );
  }

  const readings = hostReadings(live);
  const history = readings.history;
  const warnings = Array.isArray(live.warnings) ? live.warnings : [];

  const trendItems = history.map((point) => ({
    time: point.at,
    series: {
      cpu: { value: point.cpu },
      memory: { value: point.memory },
    },
  }));
  const trendSeries = [
    { key: "cpu", name: t("system.cpuUsage") },
    { key: "memory", name: t("system.memory") },
  ];
  const networkItems = history.map((point) => ({
    time: point.at,
    series: {
      rx: { value: point.rx },
      tx: { value: point.tx },
    },
  }));
  const networkSeries = [
    { key: "rx", name: t("system.netRxRate") },
    { key: "tx", name: t("system.netTxRate") },
  ];
  // Bridges and veth pairs that have never carried a byte are noise on the
  // interface table; they stay in the payload, not in the list.
  const interfaces = (live.network?.interfaces || [])
    .filter((item) => Number(item.rx_bytes || 0) + Number(item.tx_bytes || 0) > 0)
    .sort((a, b) => Number(b.rx_bytes || 0) + Number(b.tx_bytes || 0) - (Number(a.rx_bytes || 0) + Number(a.tx_bytes || 0)));

  // Memory slices: used, the reclaimable page cache, and the rest. The cache is
  // part of MemAvailable, so drawing used/cached/available as three slices would
  // count it twice; these three sum to the total exactly.
  const memoryTotal = Number(live.memory?.total_bytes || 0);
  const memoryUsed = Number(live.memory?.used_bytes || 0);
  const memoryAvailable = Number(live.memory?.available_bytes || 0);
  const memoryCached = Math.min(Number(live.memory?.cached_bytes || 0), memoryAvailable);
  const memoryFree = Math.max(0, memoryAvailable - memoryCached);

  return (
    <>
      {warnings.length ? (
        <SheetSection>
          <SheetSectionTitle>{t("system.warnings")}</SheetSectionTitle>
          <ul className="flex flex-col gap-1">
            {warnings.map((warning, index) => (
              <li key={index} className="font-mono text-xs break-words text-warning">
                {warning}
              </li>
            ))}
          </ul>
        </SheetSection>
      ) : null}

      <SheetSection>
        <SheetSectionTitle>{t("system.trendTitle")}</SheetSectionTitle>
        {history.length > 1 ? (
          <MultiLineChart
            items={trendItems}
            series={trendSeries}
            metric="value"
            height={240}
            valueFormatter={formatPercentPoints}
            yTickFormatter={(value) => `${Math.round(Number(value) || 0)}%`}
            labelFormatter={formatTime}
          />
        ) : (
          <p className="text-xs text-muted-foreground">{t("system.trendWaiting")}</p>
        )}
        <p className="mt-1 text-xs text-faint">{t("system.trendNote")}</p>
      </SheetSection>

      <SheetSection>
        <SheetSectionTitle>{t("system.hostFacts")}</SheetSectionTitle>
        <dl className="grid gap-x-6 sm:grid-cols-2">
          <SystemFact label={t("system.hostHostname")} value={live.host?.hostname} mono />
          <SystemFact label={t("system.hostKernel")} value={live.host?.kernel} mono />
          <SystemFact label={t("system.hostUptime")} value={formatUptime(live.host?.uptime_seconds)} />
          <SystemFact label={t("system.cpuCoresShort")} value={formatCount(live.cpu?.cores)} />
          <SystemFact
            label={t("system.loadAverage")}
            value={`${formatNumber(live.cpu?.load1)} / ${formatNumber(live.cpu?.load5)} / ${formatNumber(live.cpu?.load15)}`}
          />
          <SystemFact label={t("system.cpuUser")} value={formatPercentPoints(live.cpu?.user_percent)} />
          <SystemFact label={t("system.cpuSystem")} value={formatPercentPoints(live.cpu?.system_percent)} />
          <SystemFact label={t("system.cpuIowait")} value={formatPercentPoints(live.cpu?.iowait_percent)} />
          <SystemFact label={t("system.cpuIdle")} value={formatPercentPoints(live.cpu?.idle_percent)} />
        </dl>
      </SheetSection>

      <SheetSection>
        <SheetSectionTitle>{`${t("system.memory")} · ${t("system.disk")}`}</SheetSectionTitle>
        <div className="grid gap-6 md:grid-cols-2">
          <div className="min-w-0">
            {memoryTotal > 0 ? (
              <UsageDonut
                height={200}
                formatValue={formatBytes}
                slices={[
                  { label: t("system.memUsed"), value: memoryUsed, color: "var(--accent)" },
                  { label: t("system.memCached"), value: memoryCached, color: "var(--violet)" },
                  { label: t("system.memFree"), value: memoryFree, color: "var(--surface-3)" },
                ]}
                centerValue={formatPercentPoints(live.memory?.used_percent)}
                centerDetail={`${formatBytes(memoryUsed)} / ${formatBytes(memoryTotal)}`}
              />
            ) : (
              <EmptyState title={t("system.memory")} compact />
            )}
            <dl className="mt-2">
              <SystemFact label={t("system.memUsed")} value={formatBytes(memoryUsed)} />
              <SystemFact label={t("system.memCached")} value={formatBytes(memoryCached)} />
              <SystemFact label={t("system.memAvailable")} value={formatBytes(memoryAvailable)} />
              <SystemFact
                label={t("system.swap")}
                value={
                  Number(live.memory?.swap_total_bytes || 0) > 0
                    ? `${formatBytes(live.memory?.swap_used_bytes)} / ${formatBytes(live.memory?.swap_total_bytes)}`
                    : "—"
                }
              />
            </dl>
          </div>
          <div className="min-w-0">
            {readings.diskTotalBytes > 0 ? (
              <UsageDonut
                height={200}
                formatValue={formatBytes}
                slices={[
                  { label: t("system.diskUsed"), value: readings.diskUsedBytes, color: "var(--accent)" },
                  {
                    label: t("system.diskAvailable"),
                    value: Math.max(0, readings.diskTotalBytes - readings.diskUsedBytes),
                    color: "var(--surface-3)",
                  },
                ]}
                centerValue={formatPercentPoints(readings.diskPercent)}
                centerDetail={`${formatBytes(readings.diskUsedBytes)} / ${formatBytes(readings.diskTotalBytes)}`}
              />
            ) : (
              <EmptyState title={t("system.disk")} compact />
            )}
            <dl className="mt-2">
              <SystemFact label={t("system.diskUsed")} value={formatBytes(readings.diskUsedBytes)} />
              <SystemFact label={t("system.diskAvailable")} value={formatBytes(Math.max(0, readings.diskTotalBytes - readings.diskUsedBytes))} />
              <SystemFact label={t("system.diskMount")} value={readings.disks.length ? readings.disks.map((item) => item.mount).join(" · ") : "—"} />
            </dl>
          </div>
        </div>
      </SheetSection>

      <SheetSection>
        <SheetSectionTitle>{t("system.network")}</SheetSectionTitle>
        <p className="mb-2 text-xs text-muted-foreground tabular-nums">
          {`${t("system.netRx")} ${formatRate(live.network?.rx_bytes_per_sec)} · ${t("system.netTx")} ${formatRate(live.network?.tx_bytes_per_sec)}`}
        </p>
        {networkItems.length > 1 ? (
          <MultiLineChart
            items={networkItems}
            series={networkSeries}
            metric="value"
            height={200}
            valueFormatter={formatRate}
            yTickFormatter={(value) => formatBytes(Number(value) || 0)}
            labelFormatter={formatTime}
          />
        ) : (
          <p className="text-xs text-muted-foreground">{t("system.trendWaiting")}</p>
        )}
        <div className="mt-3">
          {interfaces.length ? (
            <SystemTable
              ariaLabel={t("system.network")}
              getRowId={(item) => item.name}
              minWidth="min-w-[420px]"
              columns={[
                {
                  key: "iface",
                  label: t("system.netIface"),
                  mono: true,
                  cell: (item) => (
                    <span className="flex items-center gap-2" title={`${t("system.netRx")} ${formatBytes(item.rx_bytes)} · ${t("system.netTx")} ${formatBytes(item.tx_bytes)}`}>
                      {item.name}
                      {item.loopback ? <span className="text-xs text-faint">{t("system.netLoopback")}</span> : null}
                    </span>
                  ),
                },
                { key: "rx", label: t("system.netRxRate"), align: "right", mono: true, cell: (item) => formatRate(item.rx_bytes_per_sec) },
                { key: "tx", label: t("system.netTxRate"), align: "right", mono: true, cell: (item) => formatRate(item.tx_bytes_per_sec) },
              ]}
              rows={interfaces}
            />
          ) : (
            <p className="text-xs text-muted-foreground">{t("system.none")}</p>
          )}
        </div>
      </SheetSection>
    </>
  );
}
