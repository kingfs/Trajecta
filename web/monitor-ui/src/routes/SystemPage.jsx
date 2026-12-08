import React, { useCallback, useState } from "react";
import { useSearchParams } from "react-router-dom";
import { PageHeader } from "../components/common/PageHeader";
import { Sheet, SheetContent, SheetSection } from "../components/ui/sheet";
import { ErrorRegion, LoadingRegion } from "../components/ui/states";
import { useJSON } from "../hooks/useJSON";
import { apiPaths } from "../lib/api";
import { useI18n } from "../lib/i18n";
import { formatDateTime } from "../lib/monitor";
import { AnalysisQueuePanel } from "./system/AnalysisQueuePanel";
import { DatabasePanel } from "./system/DatabasePanel";
import { HostPanel } from "./system/HostPanel";
import { NetworkProxyPanel } from "./system/NetworkProxyPanel";
import { ServerPanel } from "./system/ServerPanel";
import { SlowQueryPanel } from "./system/SlowQueryPanel";
import { SystemCard } from "./system/SystemCard";
import { SystemHealthStrip } from "./system/SystemHealthStrip";
import { TLSPanel } from "./system/TLSPanel";
import { ToolsPanel } from "./system/ToolsPanel";
import {
  databaseCardState,
  deriveSystemHealth,
  hostCardState,
  hostHealth,
  hostReadings,
  proxyCardState,
  queueCardState,
  serverCardState,
  slowCardState,
  tlsCardState,
  tlsDaysLeft,
  toolsCardState,
} from "./system/health";
import { formatBytes, formatCount, formatMs, formatPercent, formatUptime } from "./system/format";

/*
 * 系统 — the health dashboard.
 *
 * The page used to be eight equal-weight form tabs. Each subsystem now has one
 * card that answers "is it all right?" in place: a truthful state, the numbers
 * that decide it, a mini trend only where a real series exists (`host.history`
 * for CPU and memory - nothing else has one), and one primary action. The form
 * or table behind a card opens in the sheet; nothing is rendered twice.
 *
 * `?tab=<id>` still selects a subsystem, but it now means "open that card's
 * sheet" instead of "render that tab". The ids are the tab ids the page has
 * always used, so an old bookmark lands on the subsystem it named; the
 * dashboard itself is the state with no `tab`.
 *
 * Health is derived by ./system/health.js, which is where the old lie was: an
 * unavailable reading used to be filled in with 0 and could therefore produce
 * 正常 next to 数据部分获取失败. There, an unavailable reading contributes
 * unknown, so 正常 needs every contributing reading to be real.
 *
 * Every card owns its own read, so a slow or failing endpoint cannot blank the
 * other seven; each card shows a skeleton while loading and an inline error with
 * a retry instead of a number.
 */
const CARD_ORDER = ["runtime", "server", "database", "slow", "queue", "tls", "network", "tools"];

// The card ids above are the URLs' ids; the sheet titles and actions are the
// subsystem names from the design.
const CARD_TITLE = {
  runtime: "system.cardHost",
  server: "system.cardServer",
  database: "system.cardDatabase",
  slow: "system.cardSlow",
  queue: "system.cardQueue",
  tls: "system.cardTLS",
  network: "system.cardProxy",
  tools: "system.cardTools",
};
const CARD_ACTION = {
  runtime: "system.actionHost",
  server: "system.actionServer",
  database: "system.actionDatabase",
  slow: "system.actionSlow",
  queue: "system.actionQueue",
  tls: "system.actionTLS",
  network: "system.actionProxy",
  tools: "system.actionTools",
};
const CARD_READ = {
  runtime: "host",
  server: "runtime",
  database: "database",
  slow: "slow",
  queue: "queue",
  tls: "tls",
  network: "proxy",
  tools: "tools",
};

const CARD_STATE = {
  ok: { tone: "success", label: "system.healthOk" },
  warn: { tone: "warning", label: "system.healthWarn" },
  bad: { tone: "danger", label: "system.healthBad" },
  partial: { tone: "info", label: "system.partialUnknown" },
  unknown: { tone: "default", label: "system.stateUnknown" },
  running: { tone: "success", label: "system.stateRunning" },
  unsupported: { tone: "default", label: "system.unsupportedState" },
  attached: { tone: "success", label: "system.queueAttached" },
  detached: { tone: "warning", label: "system.queueDetached" },
  failing: { tone: "warning", label: "system.stateFailing" },
  recording: { tone: "success", label: "system.stateRecording" },
  disabled: { tone: "default", label: "system.stateDisabled" },
  enabled: { tone: "success", label: "system.stateEnabled" },
  direct: { tone: "default", label: "system.stateDirect" },
  imported: { tone: "success", label: "tls.sourceImported" },
  builtin: { tone: "warning", label: "tls.sourceDefault" },
  absent: { tone: "danger", label: "tls.sourceMissing" },
  expiring: { tone: "warning", label: "system.stateExpiring" },
  expired: { tone: "danger", label: "system.stateExpired" },
  reload_failed: { tone: "warning", label: "system.stateReloadFailed" },
  degraded: { tone: "warning", label: "system.toolsDegraded" },
};

// A number is coloured by the reading's own verdict, but the badge beside it
// still says the verdict in words - colour never carries the meaning alone.
const NUMBER_TONE = { ok: "default", warn: "warning", bad: "danger", unknown: "default" };
// How the sheet renders the eight detail bodies; the primary read is what gates
// it, and the panels handle secondary degradation themselves.
const DETAILS = {
  runtime: (reads) => <HostPanel read={reads.host} />,
  server: (reads) => <ServerPanel host={reads.host} runtime={reads.runtime} />,
  database: (reads) => <DatabasePanel read={reads.database} />,
  slow: (reads) => <SlowQueryPanel read={reads.slow} />,
  queue: (reads) => <AnalysisQueuePanel read={reads.queue} />,
  tls: (reads) => <TLSPanel read={reads.tls} />,
  network: (reads) => <NetworkProxyPanel read={reads.proxy} />,
  tools: (reads) => <ToolsPanel read={reads.tools} />,
};

// One read plus its own retry counter. A retry is a new query key, which is
// what refetches it; `useJSON` deliberately owns no refetch API.
function useDashboardRead(url, options) {
  const [nonce, setNonce] = useState(0);
  const read = useJSON(url, [nonce], options);
  const retry = useCallback(() => setNonce((value) => value + 1), []);
  return { ...read, retry };
}

function proxyHost(value) {
  if (!value) {
    return "—";
  }
  try {
    return new URL(value).host;
  } catch {
    return value;
  }
}

export function SystemPage() {
  const { t } = useI18n();
  const [searchParams, setSearchParams] = useSearchParams();

  // The host read polls while the page is open. That is what fills host.history
  // so the CPU/memory sparklines have something to draw, and it is also how the
  // delta-derived CPU percentage becomes a real reading a moment after opening.
  const reads = {
    host: useDashboardRead(apiPaths.systemHost, { refetchInterval: 5000 }),
    runtime: useDashboardRead(apiPaths.systemRuntime),
    database: useDashboardRead(apiPaths.systemDatabase),
    slow: useDashboardRead(apiPaths.systemSlowQueries),
    queue: useDashboardRead(apiPaths.settingsAnalysisQueue),
    tls: useDashboardRead(apiPaths.tlsCertificate),
    proxy: useDashboardRead(apiPaths.networkProxySettings),
    tools: useDashboardRead(apiPaths.responsesFunctionExecutors),
  };

  const requested = searchParams.get("tab");
  const activeCard = CARD_ORDER.includes(requested) ? requested : null;
  const setActiveCard = useCallback(
    (id, options) => {
      const next = new URLSearchParams(searchParams);
      if (id) {
        next.set("tab", id);
      } else {
        next.delete("tab");
      }
      setSearchParams(next, options);
    },
    [searchParams, setSearchParams],
  );

  const health = deriveSystemHealth({ host: reads.host, runtime: reads.runtime, queue: reads.queue });
  const hostState = hostCardState(reads.host);
  const hostMetrics = hostHealth(reads.host);
  const readings = hostReadings(reads.host.data);
  const runtimeData = reads.runtime.data;
  const databaseData = reads.database.data;
  const slowData = reads.slow.data;
  const queueData = reads.queue.data;
  const tlsData = reads.tls.data;
  const proxyData = reads.proxy.data;
  const toolsData = reads.tools.data;

  const databaseState = databaseCardState(reads.database);
  const slowState = slowCardState(reads.slow);
  const queueState = queueCardState(reads.queue);
  const tlsState = tlsCardState(reads.tls);
  const proxyState = proxyCardState(reads.proxy);
  const toolsState = toolsCardState(reads.tools);
  const serverState = serverCardState(reads.runtime);

  const cacheHit = Number(databaseData?.database?.cache_hit_ratio || 0);
  const tlsDays = tlsDaysLeft(tlsData?.info);
  const proxyExceptions = (proxyData?.no_proxy || "").split(",").filter((entry) => entry.trim() !== "").length;
  const executors = toolsData?.executors || [];

  const cards = {
    runtime: {
      state: hostState,
      detail: hostState.detail || "",
      numbers: [
        {
          label: t("system.cpuUsage"),
          value: readings.cpuPercent === null ? "—" : `${Math.round(readings.cpuPercent)}%`,
          tone: NUMBER_TONE[hostMetrics.cpu],
          spark: readings.history.map((point) => point.cpu).filter((value) => Number.isFinite(value)),
        },
        {
          label: t("system.memory"),
          value: readings.memoryPercent === null ? "—" : `${Math.round(readings.memoryPercent)}%`,
          tone: NUMBER_TONE[hostMetrics.memory],
          detail: `${formatBytes(readings.memoryUsedBytes)} / ${formatBytes(readings.memoryTotalBytes)}`,
          spark: readings.history.map((point) => point.memory).filter((value) => Number.isFinite(value)),
        },
      ],
    },
    server: {
      state: serverState,
      numbers: [
        { label: t("system.uptime"), value: formatUptime(runtimeData?.uptime_seconds) },
        { label: t("system.goroutines"), value: formatCount(runtimeData?.goroutines) },
      ],
    },
    database: {
      state: databaseState,
      numbers: [
        { label: t("system.databaseSize"), value: formatBytes(databaseData?.database?.size_bytes) },
        {
          label: t("system.cacheHit"),
          value: cacheHit ? formatPercent(cacheHit) : "—",
          tone: databaseState.state === "warn" ? "warning" : "default",
          detail: databaseData?.driver || "",
        },
      ],
    },
    slow: {
      state: slowState,
      numbers: [
        { label: t("system.slowDuration"), value: slowData?.enabled ? formatMs(slowData.threshold_ms) : t("system.off") },
        { label: t("system.slowQueries"), value: formatCount((slowData?.items || []).length) },
      ],
    },
    queue: {
      state: queueState,
      numbers: [
        {
          label: t("system.queueFreshQueued"),
          value: formatCount(queueData?.queue?.fresh_queued),
          detail: t("system.queueRunningDetail", { count: formatCount(queueData?.queue?.fresh_running) }),
        },
        {
          label: t("system.queueBackfillQueued"),
          value: formatCount(queueData?.queue?.backfill_queued),
          detail: t("system.queueRunningDetail", { count: formatCount(queueData?.queue?.backfill_running) }),
        },
      ],
      detail: Number(queueData?.queue?.failed || 0) > 0 ? t("system.queueFailedDetail", { count: formatCount(queueData.queue.failed) }) : "",
    },
    tls: {
      state: tlsState,
      numbers: [
        {
          label: t("system.tlsDaysLeft"),
          value:
            tlsDays === null
              ? "—"
              : tlsDays < 0
                ? t("system.stateExpired")
                : t("system.daysValue", { count: formatCount(tlsDays) }),
          tone: tlsState.state === "expired" ? "danger" : tlsState.state === "expiring" ? "warning" : "default",
        },
        { label: t("system.tlsValidUntil"), value: tlsData?.info?.not_after ? formatDateTime(tlsData.info.not_after) : "—" },
      ],
      detail: tlsData?.info?.issuer || tlsState.detail || "",
    },
    network: {
      state: proxyState,
      numbers: [
        {
          label: t("system.proxyEffectiveShort"),
          value: proxyData?.enabled ? proxyHost(proxyData?.effective_https_proxy || proxyData?.http_proxy) : "—",
          detail: proxyData?.enabled ? "" : t("system.stateDirect"),
        },
        { label: t("system.proxyExceptions"), value: formatCount(proxyExceptions) },
      ],
      detail: proxyData?.enabled ? proxyData?.effective_https_proxy || proxyData?.http_proxy || "" : t("system.proxyScopeShort"),
    },
    tools: {
      state: toolsState,
      numbers: [
        { label: t("system.toolsExecutors"), value: formatCount(executors.length) },
        { label: t("system.toolsAvailable"), value: formatCount(executors.filter((executor) => executor.available).length) },
      ],
      detail: toolsState.detail || "",
    },
  };

  const primaryRead = activeCard ? reads[CARD_READ[activeCard]] : null;

  return (
    <div className="w-full px-[var(--page-pad-x)] pb-10">
      <PageHeader title={t("system.title")} />
      <SystemHealthStrip health={health} reads={reads} />
      <div className="grid grid-cols-1 gap-4 sm:grid-cols-2 xl:grid-cols-4">
        {CARD_ORDER.map((id) => {
          const card = cards[id];
          const state = CARD_STATE[card.state.state] || CARD_STATE.unknown;
          return (
            <SystemCard
              key={id}
              title={t(CARD_TITLE[id])}
              stateLabel={t(state.label)}
              tone={state.tone}
              numbers={card.numbers}
              detail={card.state.state === "expiring" ? t("system.tlsExpiringDetail", { count: formatCount(tlsDays) }) : card.detail}
              read={reads[CARD_READ[id]]}
              actionLabel={t(CARD_ACTION[id])}
              onOpen={() => setActiveCard(id)}
            />
          );
        })}
      </div>

      <Sheet
        open={Boolean(activeCard)}
        onOpenChange={(open) => {
          if (!open) {
            setActiveCard(null, { replace: true });
          }
        }}
      >
        <SheetContent title={activeCard ? t(CARD_TITLE[activeCard]) : t("system.title")} className="w-[min(920px,94vw)]" closeLabel={t("common.close")}>
          {primaryRead?.error ? (
            <SheetSection>
              <ErrorRegion
                title={t("system.regionFailed")}
                detail={primaryRead.error}
                retryLabel={t("system.retry")}
                onRetry={primaryRead.retry}
              />
            </SheetSection>
          ) : primaryRead?.loading && !primaryRead?.data ? (
            <LoadingRegion label={activeCard ? t(CARD_TITLE[activeCard]) : t("system.title")} rows={8} columns={3} />
          ) : activeCard ? (
            DETAILS[activeCard](reads)
          ) : null}
        </SheetContent>
      </Sheet>
    </div>
  );
}
