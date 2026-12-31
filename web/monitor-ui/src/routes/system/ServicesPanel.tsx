import type { ReactNode } from "react";
import { Link } from "react-router-dom";
import { InlineTag, type InlineTagTone } from "@/components/patterns/badges";
import { EmptyState } from "@/components/patterns/empty-state";
import { Button } from "@/components/ui/button";
import { useJSON } from "@/hooks/useJSON";
import { apiPaths } from "@/lib/api";
import { useI18n } from "@/lib/i18n";
import { formatDateTime, formatRawNumber } from "@/lib/monitor";
import { formatBytes, formatCount, formatPercentPoints, formatUptime, SystemFact, SystemFacts, SystemPanel } from "./format";

/*
 * The System page's service-status tab.
 *
 * The new dashboard put the process/database/queue pills under every tab, so a
 * reader switching tabs carried a summary that did not belong to the panel
 * below it. The same reads now live in one tab of their own: the Trajecta
 * process, the application database and the NATS-backed analysis queue, each
 * with its status and the facts an operator checks before diving into the
 * corresponding detail tab.
 *
 * The status rules are the ones the old summary established: only a response
 * that actually proves the service is up is green, a failed or incomplete read
 * is unknown, a non-PostgreSQL store is "not applicable" for the PostgreSQL
 * statistics, and a queue with no worker in this process is "saved only".
 */

type HostSnapshot = {
  unsupported?: boolean;
  process?: {
    pid?: number;
    rss_bytes?: number;
    cpu_percent?: number;
    started_at?: string;
  };
};

type RuntimeSnapshot = {
  go_version?: string;
  goos?: string;
  goarch?: string;
  uptime_seconds?: number;
  db_pool?: {
    driver?: string;
    max_open?: number;
    in_use?: number;
  };
};

type DatabaseSnapshot = {
  unsupported?: boolean;
  supported?: boolean;
  driver?: string;
  server?: { version?: string };
  database?: { size_bytes?: number };
  activity?: { sessions?: number; total_sessions?: number };
};

type QueueSnapshot = {
  runtime_attached?: boolean;
  backfill_enabled?: boolean;
  queue?: {
    fresh_queued?: number;
    backfill_queued?: number;
    running?: number;
    failed?: number;
    attributed?: number;
  };
  backfill?: { project_through?: string; completed_at?: string | null };
};

function StatusTag({ tone, children }: { tone: InlineTagTone; children: ReactNode }) {
  return (
    <InlineTag tone={tone} className="service-status-tag">
      {children}
    </InlineTag>
  );
}

export function ServicesPanel() {
  const { t } = useI18n();
  const host = useJSON<HostSnapshot>(apiPaths.systemHost, []);
  const runtime = useJSON<RuntimeSnapshot>(apiPaths.systemRuntime, []);
  const database = useJSON<DatabaseSnapshot>(apiPaths.systemDatabase, []);
  const queue = useJSON<QueueSnapshot>(apiPaths.settingsAnalysisQueue, []);

  const live = host.data;
  const facts = runtime.data;
  const db = database.data;
  const view = queue.data;
  const dbDriver = db?.driver || facts?.db_pool?.driver;

  let processStatus = "—";
  let processTone: InlineTagTone = "default";
  if (runtime.error) {
    processStatus = t("system.stateUnknown");
    processTone = "gold";
  } else if (facts) {
    if (facts.go_version) {
      processStatus = t("system.stateRunning");
      processTone = "green";
    } else {
      // A 200 without the runtime facts is not proof the process is healthy;
      // say unknown instead of painting a green check.
      processStatus = t("system.stateUnknown");
      processTone = "gold";
    }
  }

  let databaseStatus = "—";
  let databaseTone: InlineTagTone = "default";
  if (database.error) {
    databaseStatus = t("system.stateUnknown");
    databaseTone = "gold";
  } else if (db) {
    if (db.unsupported === true || db.supported === false) {
      databaseStatus = t("system.unsupportedState");
    } else if (db.supported === true) {
      databaseStatus = t("system.stateRunning");
      databaseTone = "green";
    } else {
      databaseStatus = t("system.stateUnknown");
      databaseTone = "gold";
    }
  }

  let queueStatus = "—";
  let queueTone: InlineTagTone = "default";
  if (queue.error) {
    queueStatus = t("system.stateUnknown");
    queueTone = "gold";
  } else if (view) {
    if (view.runtime_attached === true) {
      queueStatus = t("system.stateRunning");
      queueTone = "green";
    } else if (view.runtime_attached === false) {
      queueStatus = t("system.queueDetached");
      queueTone = "gold";
    } else {
      queueStatus = t("system.stateUnknown");
      queueTone = "gold";
    }
  }

  const depth = view?.queue || {};
  const backfill = view?.backfill || {};
  const backfillComplete = Boolean(backfill.completed_at);
  const cursorAt = backfill.project_through || backfill.completed_at;
  const backfillEnabled =
    view?.backfill_enabled === true ? t("system.stateEnabled") : view?.backfill_enabled === false ? t("system.stateDisabled") : undefined;

  return (
    <section data-slot="service-status" className="flex flex-col gap-4" aria-label={t("system.tabServices")}>
      <SystemPanel
        title={t("system.statusProcess")}
        description={t("system.serviceProcessIntro")}
        actions={
          <>
            <StatusTag tone={processTone}>{processStatus}</StatusTag>
            <Button asChild variant="ghost">
              <Link to="/system?tab=runtime">{t("system.actionServer")}</Link>
            </Button>
          </>
        }
      >
        {runtime.error ? <EmptyState tone="danger" title={t("system.runtimeUnavailable")} detail={runtime.error} /> : null}
        {!runtime.error && !facts ? (
          <p className="system-note text-xs leading-relaxed text-muted-foreground">{t("system.loading")}</p>
        ) : null}
        {!runtime.error && facts ? (
          <>
            <SystemFacts>
              <SystemFact label={t("system.procPid")} value={formatCount(live?.process?.pid)} />
              <SystemFact
                label={t("system.procStarted")}
                value={live?.process?.started_at ? formatDateTime(live.process.started_at) : undefined}
              />
              <SystemFact label={t("system.uptime")} value={formatUptime(facts.uptime_seconds)} />
              <SystemFact label={t("system.procRss")} value={formatBytes(live?.process?.rss_bytes)} />
              <SystemFact label={t("system.procCpu")} value={formatPercentPoints(live?.process?.cpu_percent)} />
              <SystemFact label={t("system.goVersion")} value={facts.go_version} />
              <SystemFact label={t("system.platform")} value={facts.goos && facts.goarch ? `${facts.goos}/${facts.goarch}` : undefined} />
            </SystemFacts>
            {host.error || live?.unsupported ? (
              <p className="system-note text-xs leading-relaxed text-muted-foreground">{t("system.serviceHostMetricsUnavailable")}</p>
            ) : null}
          </>
        ) : null}
      </SystemPanel>

      <SystemPanel
        title={t("system.statusDatabase")}
        description={t("system.serviceDatabaseIntro")}
        actions={
          <>
            <StatusTag tone={databaseTone}>{databaseStatus}</StatusTag>
            <Button asChild variant="ghost">
              <Link to="/system?tab=database">{t("system.actionDatabase")}</Link>
            </Button>
          </>
        }
      >
        {database.error ? <EmptyState tone="danger" title={t("system.databaseUnavailable")} detail={database.error} /> : null}
        {!database.error && !db ? <p className="system-note text-xs leading-relaxed text-muted-foreground">{t("system.loading")}</p> : null}
        {!database.error && db ? (
          <>
            <SystemFacts>
              <SystemFact label={t("system.poolDriver")} value={dbDriver} />
              <SystemFact label={t("system.serverVersion")} value={db.server?.version} />
              <SystemFact label={t("system.databaseSize")} value={formatBytes(db.database?.size_bytes)} />
              <SystemFact label={t("system.sessions")} value={formatCount(db.activity?.sessions)} />
              <SystemFact label={t("system.totalSessions")} value={formatCount(db.activity?.total_sessions)} />
              <SystemFact label={t("system.poolInUse")} value={formatCount(facts?.db_pool?.in_use)} />
              <SystemFact label={t("system.poolMaxOpen")} value={formatCount(facts?.db_pool?.max_open)} />
            </SystemFacts>
            {db.unsupported === true || db.supported === false ? (
              <p className="system-note text-xs leading-relaxed text-muted-foreground">
                {t("system.serviceDatabaseUnsupported", { driver: dbDriver || t("system.stateUnknown") })}
              </p>
            ) : null}
          </>
        ) : null}
      </SystemPanel>

      <SystemPanel
        title={t("system.statusQueue")}
        description={t("system.serviceQueueIntro")}
        actions={
          <>
            <StatusTag tone={queueTone}>{queueStatus}</StatusTag>
            <Button asChild variant="ghost">
              <Link to="/system?tab=queue">{t("system.actionQueue")}</Link>
            </Button>
          </>
        }
      >
        {queue.error ? <EmptyState tone="danger" title={t("system.queueUnavailable")} detail={queue.error} /> : null}
        {!queue.error && !view ? <p className="system-note text-xs leading-relaxed text-muted-foreground">{t("system.loading")}</p> : null}
        {!queue.error && view ? (
          <>
            <SystemFacts>
              <SystemFact label={t("system.queueFreshQueued")} value={formatRawNumber(depth.fresh_queued)} />
              <SystemFact label={t("system.queueBackfillQueued")} value={formatRawNumber(depth.backfill_queued)} />
              <SystemFact label={t("system.queueRunning")} value={formatRawNumber(depth.running)} />
              <SystemFact
                label={t("system.queueFailed")}
                value={formatRawNumber(depth.failed)}
                accent={Number(depth.failed || 0) > 0 ? "system-fact-warn" : ""}
              />
              <SystemFact label={t("system.queueAttributed")} value={formatRawNumber(depth.attributed)} />
              <SystemFact label={t("system.queueBackfillEnabled")} value={backfillEnabled} />
            </SystemFacts>
            <p className="system-note text-xs leading-relaxed text-muted-foreground">
              {cursorAt
                ? t(backfillComplete ? "system.queueCursorComplete" : "system.queueCursor", { time: formatDateTime(cursorAt) })
                : t("system.queueCursorIdle")}
            </p>
          </>
        ) : null}
      </SystemPanel>
    </section>
  );
}
