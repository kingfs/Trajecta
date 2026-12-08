import { InlineTag } from "@/components/patterns/badges";
import { EmptyState } from "@/components/patterns/empty-state";
import { Stat, StatStrip } from "@/components/patterns/stat-strip";
import { useJSON } from "@/hooks/useJSON";
import { apiPaths } from "@/lib/api";
import { useI18n } from "@/lib/i18n";
import {
  formatBytes,
  formatCount,
  formatMs,
  formatNumber,
  formatPercent,
  formatSettingBytes,
  SystemFact,
  SystemFacts,
  SystemPanel,
  SystemSubhead,
} from "./format";

/**
 * PostgreSQL statistics tab: the server and database counters, the key
 * settings this workload is sensitive to, connection/activity facts, the
 * longest running statement, the checkpointer, and the relation and index
 * tables. Everything here comes from /api/system/db; a non-Postgres store
 * answers with a structured unsupported payload, so the tab degrades to a note
 * instead of failing.
 *
 * The shell owns the page header, so this component renders only its own
 * panel body and keeps its own 60s refresh.
 */
type DbSetting = { name: string; value?: string; unit?: string };

type DbCount = { label: string; count: number };

type DbIndex = {
  name: string;
  table: string;
  idx_scan: number;
  idx_tup_read: number;
  size_bytes: number;
  fetch_ratio?: number;
  tup_read_per_scan?: number;
};

type DbRelation = { name: string; total_bytes: number; heap_bytes: number; est_rows: number };

type DbTable = {
  name: string;
  n_live_tup: number;
  n_tup_ins: number;
  n_tup_upd: number;
  n_tup_del: number;
  seq_scan: number;
  seq_tup_read: number;
  size_bytes: number;
};

type DatabasePayload = {
  unsupported?: boolean;
  supported?: boolean;
  reason?: string;
  driver?: string;
  warnings?: string[];
  server?: { version?: string };
  database?: {
    size_bytes?: number;
    cache_hit_ratio?: number;
    blks_hit?: number;
    blks_read?: number;
    temp_bytes?: number;
    temp_files?: number;
    deadlocks?: number;
    xact_commit?: number;
    xact_rollback?: number;
  };
  settings?: DbSetting[];
  activity?: {
    sessions?: number;
    total_sessions?: number;
    by_state?: DbCount[];
    by_wait_event_type?: DbCount[];
    longest_query?: {
      pid?: number;
      state?: string;
      duration_ms?: number;
      wait_event?: string;
      wait_event_type?: string;
      statement?: string;
    };
  };
  checkpointer?: {
    source?: string;
    num_timed?: number;
    num_requested?: number;
    write_time_ms?: number;
    sync_time_ms?: number;
    buffers_written?: number;
  };
  relations?: DbRelation[];
  indexes?: { unused?: DbIndex[]; worst_tup_read_per_scan?: DbIndex[] };
  tables?: DbTable[];
};

type Translate = (key: string, values?: Record<string, unknown>) => string;

// Each statistic table declares its own column template, and the header and the
// rows share it: a div table only lines up when both sides agree, and the
// `min-w` is what turns a narrow viewport into a horizontal scroll instead of
// eight unreadable slivers.
const RELATION_GRID = "grid min-w-[30rem] grid-cols-[minmax(0,1.6fr)_repeat(3,minmax(0,0.8fr))] items-center gap-3";
const INDEX_GRID = "grid min-w-[34rem] grid-cols-[minmax(0,1.6fr)_repeat(4,minmax(0,0.8fr))] items-center gap-3";
const TABLE_GRID = "grid min-w-[52rem] grid-cols-[minmax(0,1.8fr)_repeat(7,minmax(0,0.7fr))] items-center gap-3";

const TABLE_SHELL = "trace-table system-table overflow-x-auto rounded-xl border border-border-subtle bg-card";
const TABLE_HEAD =
  "trace-table-head system-table-head border-b border-border-subtle bg-secondary px-4 py-2.5 text-[11px] font-semibold tracking-[0.08em] text-faint uppercase";
const TABLE_ROW = "trace-row system-row border-t-0 border-b border-border-subtle px-4 py-3 last:border-0 hover:bg-accent/40";

export function DatabasePanel() {
  const { t } = useI18n();

  const database = useJSON<DatabasePayload>(apiPaths.systemDatabase, []);
  const db = database.data;

  return (
    <SystemPanel title={t("system.databasePanel")}>
      {database.error ? <EmptyState tone="danger" title={t("system.databaseUnavailable")} detail={database.error} /> : null}
      {!database.error && !db ? <p className="system-note text-xs leading-relaxed text-muted-foreground">{t("system.loading")}</p> : null}
      {!database.error && db && (db.unsupported || !db.supported) ? (
        <EmptyState title={t("system.unsupportedTitle")} detail={db.reason || `driver: ${db.driver || "unknown"}`} />
      ) : null}
      {!database.error && db && db.supported ? <DatabaseStatistics db={db} t={t} /> : null}
    </SystemPanel>
  );
}

function DatabaseStatistics({ db, t }: { db: DatabasePayload; t: Translate }) {
  const cacheHit = Number(db.database?.cache_hit_ratio || 0);
  const cacheTone = cacheHit > 0 && cacheHit < 0.95 ? (cacheHit < 0.9 ? "danger" : "warning") : cacheHit > 0 ? "success" : "default";
  const unused = db.indexes?.unused ?? [];
  const worst = db.indexes?.worst_tup_read_per_scan ?? [];
  const relations = db.relations ?? [];
  const tables = db.tables ?? [];
  const settings = db.settings ?? [];
  const activity = db.activity;
  const query = activity?.longest_query;
  const wait = query?.wait_event || query?.wait_event_type || "";
  const unitOf = (setting: DbSetting) => (setting.unit === "B" || setting.unit === "8kB" ? formatSettingBytes(setting) : "");

  return (
    <>
      <StatStrip columns={4}>
        <Stat label={t("system.databaseSize")} value={formatBytes(db.database?.size_bytes)} />
        <Stat
          label={t("system.cacheHit")}
          value={cacheHit ? formatPercent(cacheHit) : "—"}
          tone={cacheTone}
          detail={`${formatCount(db.database?.blks_hit)} / ${formatCount((db.database?.blks_hit || 0) + (db.database?.blks_read || 0))}`}
        />
        <Stat
          label={t("system.tempBytes")}
          value={formatBytes(db.database?.temp_bytes)}
          tone={Number(db.database?.temp_bytes || 0) > 0 ? "warning" : "default"}
          detail={`${formatCount(db.database?.temp_files)} ${t("system.tempFiles")}`}
        />
        <Stat
          label={t("system.deadlocks")}
          value={formatCount(db.database?.deadlocks)}
          tone={Number(db.database?.deadlocks || 0) > 0 ? "danger" : "default"}
        />
      </StatStrip>

      {(db.warnings || []).length > 0 ? (
        <div className="system-warnings my-0 flex flex-col gap-1.5 rounded-lg border border-warning-border bg-warning-soft px-4 py-3 text-sm text-foreground">
          <strong>{t("system.warnings")}</strong>
          <ul className="list-disc pl-4">
            {(db.warnings ?? []).map((warning) => (
              <li key={warning} className="mono font-mono text-sm">
                {warning}
              </li>
            ))}
          </ul>
        </div>
      ) : null}

      <SystemSubhead title={t("system.server")} />
      <SystemFacts>
        <SystemFact label={t("system.serverVersion")} value={db.server?.version || "—"} />
        <SystemFact
          label={t("system.transactions")}
          value={`${formatCount(db.database?.xact_commit)} / ${formatCount(db.database?.xact_rollback)}`}
        />
      </SystemFacts>

      <SystemSubhead title={t("system.settings")} />
      <SystemFacts>
        {settings.map((setting) => (
          <SystemFact key={setting.name} label={setting.name} value={unitOf(setting) || setting.value || "—"} />
        ))}
      </SystemFacts>

      <SystemSubhead title={t("system.activity")} />
      <SystemFacts>
        <SystemFact label={t("system.sessions")} value={formatCount(activity?.sessions)} />
        <SystemFact label={t("system.totalSessions")} value={formatCount(activity?.total_sessions)} />
        <div className="system-fact flex min-w-0 items-baseline justify-between gap-3 border-b border-border-subtle py-[7px]">
          <span className="text-sm text-faint">{t("system.byState")}</span>
          <div className="system-tags flex flex-wrap items-center justify-end gap-1.5">
            {(activity?.by_state || []).length === 0 ? (
              <span className="system-note text-xs leading-relaxed text-muted-foreground">{t("system.none")}</span>
            ) : null}
            {(activity?.by_state || []).map((entry) => (
              <InlineTag
                key={entry.label}
                tone={entry.label === "active" ? "green" : "default"}
              >{`${entry.label} × ${formatCount(entry.count)}`}</InlineTag>
            ))}
          </div>
        </div>
        <div className="system-fact flex min-w-0 items-baseline justify-between gap-3 border-b border-border-subtle py-[7px]">
          <span className="text-sm text-faint">{t("system.byWaitEvent")}</span>
          <div className="system-tags flex flex-wrap items-center justify-end gap-1.5">
            {(activity?.by_wait_event_type || []).length === 0 ? (
              <span className="system-note text-xs leading-relaxed text-muted-foreground">{t("system.none")}</span>
            ) : null}
            {(activity?.by_wait_event_type || []).map((entry) => (
              <InlineTag
                key={entry.label}
                tone={entry.label === "none" ? "default" : "gold"}
              >{`${entry.label} × ${formatCount(entry.count)}`}</InlineTag>
            ))}
          </div>
        </div>
      </SystemFacts>

      <SystemSubhead title={t("system.longestQuery")} />
      {query ? (
        <div className="system-longest flex flex-col gap-1.5">
          <span className="system-note text-xs leading-relaxed text-muted-foreground">
            {t("system.longestQueryMeta", {
              pid: query.pid,
              state: query.state || "unknown",
              duration: formatMs(query.duration_ms),
              wait: wait ? t("system.waitSuffix", { wait }) : "",
            })}
          </span>
          <pre className="code-block system-statement max-h-[14rem] overflow-auto rounded-md border border-border-subtle bg-input p-3 font-mono text-xs leading-relaxed text-foreground">
            {query.statement}
          </pre>
        </div>
      ) : (
        <p className="system-note text-xs leading-relaxed text-muted-foreground">{t("system.longestQueryNone")}</p>
      )}

      {db.checkpointer ? (
        <>
          <SystemSubhead title={t("system.checkpointer")} note={db.checkpointer.source} />
          <SystemFacts>
            <SystemFact label={t("system.checkpointerTimed")} value={formatCount(db.checkpointer.num_timed)} />
            <SystemFact label={t("system.checkpointerRequested")} value={formatCount(db.checkpointer.num_requested)} />
            <SystemFact label={t("system.checkpointerWrite")} value={formatMs(db.checkpointer.write_time_ms)} />
            <SystemFact label={t("system.checkpointerSync")} value={formatMs(db.checkpointer.sync_time_ms)} />
            <SystemFact label={t("system.checkpointerBuffers")} value={formatCount(db.checkpointer.buffers_written)} />
          </SystemFacts>
        </>
      ) : null}

      <SystemSubhead title={t("system.relations")} note={formatCount(relations.length)} />
      {relations.length === 0 ? (
        <p className="system-note text-xs leading-relaxed text-muted-foreground">{t("system.none")}</p>
      ) : (
        <div className={`${TABLE_SHELL} system-table--relations`}>
          <div className={`${TABLE_HEAD} ${RELATION_GRID}`}>
            <span>{t("system.relationName")}</span>
            <span>{t("system.relationTotal")}</span>
            <span>{t("system.relationHeap")}</span>
            <span>{t("system.relationRows")}</span>
          </div>
          {relations.map((relation) => (
            <div className={`${TABLE_ROW} ${RELATION_GRID}`} key={relation.name}>
              <span className="mono font-mono text-sm">{relation.name}</span>
              <span className="mono font-mono text-sm" title={formatCount(relation.total_bytes)}>
                {formatBytes(relation.total_bytes)}
              </span>
              <span className="mono font-mono text-sm" title={formatCount(relation.heap_bytes)}>
                {formatBytes(relation.heap_bytes)}
              </span>
              <span className="mono font-mono text-sm">{formatCount(relation.est_rows)}</span>
            </div>
          ))}
        </div>
      )}

      <SystemSubhead title={t("system.unusedIndexes")} note={formatCount(unused.length)} />
      <p className="system-note text-xs leading-relaxed text-muted-foreground">{t("system.unusedIndexesHint")}</p>
      {unused.length === 0 ? (
        <p className="system-note text-xs leading-relaxed text-muted-foreground">{t("system.none")}</p>
      ) : (
        <div className={`${TABLE_SHELL} system-table--indexes`}>
          <div className={`${TABLE_HEAD} ${INDEX_GRID}`}>
            <span>{t("system.indexName")}</span>
            <span>{t("system.indexTable")}</span>
            <span>{t("system.indexScans")}</span>
            <span>{t("system.indexTuplesRead")}</span>
            <span>{t("system.indexSize")}</span>
          </div>
          {unused.map((index) => (
            <div
              className={`${TABLE_ROW} system-row-warn bg-warning-soft hover:bg-warning-soft ${INDEX_GRID}`}
              key={`${index.table}.${index.name}`}
            >
              <span className="mono font-mono text-sm">{index.name}</span>
              <span className="mono font-mono text-sm">{index.table}</span>
              <span className="mono font-mono text-sm">{formatCount(index.idx_scan)}</span>
              <span className="mono font-mono text-sm">{formatCount(index.idx_tup_read)}</span>
              <span className="mono font-mono text-sm" title={formatCount(index.size_bytes)}>
                {formatBytes(index.size_bytes)}
              </span>
            </div>
          ))}
        </div>
      )}

      <SystemSubhead title={t("system.worstIndexes")} note={formatCount(worst.length)} />
      {worst.length === 0 ? (
        <p className="system-note text-xs leading-relaxed text-muted-foreground">{t("system.none")}</p>
      ) : (
        <div className={`${TABLE_SHELL} system-table--indexes`}>
          <div className={`${TABLE_HEAD} ${INDEX_GRID}`}>
            <span>{t("system.indexName")}</span>
            <span>{t("system.indexTable")}</span>
            <span>{t("system.indexScans")}</span>
            <span>{t("system.indexTuplesRead")}</span>
            <span>{t("system.indexSize")}</span>
          </div>
          {worst.map((index) => (
            <div className={`${TABLE_ROW} ${INDEX_GRID}`} key={`${index.table}.${index.name}`}>
              <span className="mono font-mono text-sm">{index.name}</span>
              <span className="mono font-mono text-sm">{index.table}</span>
              <span className="mono font-mono text-sm">{formatCount(index.idx_scan)}</span>
              <span className="mono font-mono text-sm" title={`${t("system.indexFetchRatio")}: ${formatPercent(index.fetch_ratio)}`}>
                {formatCount(index.idx_tup_read)}{" "}
                <span className="system-note text-xs leading-relaxed text-muted-foreground">
                  {formatNumber(index.tup_read_per_scan, 1)}/scan
                </span>
              </span>
              <span className="mono font-mono text-sm" title={formatCount(index.size_bytes)}>
                {formatBytes(index.size_bytes)}
              </span>
            </div>
          ))}
        </div>
      )}

      <SystemSubhead title={t("system.hottestTables")} note={formatCount(tables.length)} />
      {tables.length === 0 ? (
        <p className="system-note text-xs leading-relaxed text-muted-foreground">{t("system.none")}</p>
      ) : (
        <div className={`${TABLE_SHELL} system-table--tables`}>
          <div className={`${TABLE_HEAD} ${TABLE_GRID}`}>
            <span>{t("system.tableName")}</span>
            <span>{t("system.tableLive")}</span>
            <span>{t("system.tableInserts")}</span>
            <span>{t("system.tableUpdates")}</span>
            <span>{t("system.tableDeletes")}</span>
            <span>{t("system.tableSeqScan")}</span>
            <span>{t("system.tableSeqTupRead")}</span>
            <span>{t("system.tableSize")}</span>
          </div>
          {tables.map((table) => (
            <div className={`${TABLE_ROW} ${TABLE_GRID}`} key={table.name}>
              <span className="mono font-mono text-sm">{table.name}</span>
              <span className="mono font-mono text-sm">{formatCount(table.n_live_tup)}</span>
              <span className="mono font-mono text-sm">{formatCount(table.n_tup_ins)}</span>
              <span className="mono font-mono text-sm">{formatCount(table.n_tup_upd)}</span>
              <span className="mono font-mono text-sm">{formatCount(table.n_tup_del)}</span>
              <span className="mono font-mono text-sm">{formatCount(table.seq_scan)}</span>
              <span className="mono font-mono text-sm">{formatCount(table.seq_tup_read)}</span>
              <span className="mono font-mono text-sm" title={formatCount(table.size_bytes)}>
                {formatBytes(table.size_bytes)}
              </span>
            </div>
          ))}
        </div>
      )}
    </>
  );
}
