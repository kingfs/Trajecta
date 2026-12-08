import React from "react";
import { Badge } from "../../components/ui/badge";
import { MetricTile } from "../../components/ui/metric-tile";
import { SheetSection, SheetSectionTitle } from "../../components/ui/sheet";
import { CodeBlock } from "../../components/common/Display";
import { EmptyState } from "../../components/common/EmptyState";
import { useI18n } from "../../lib/i18n";
import { SystemFact, formatBytes, formatCount, formatMs, formatNumber, formatPercent, formatSettingBytes } from "./format";
import { SystemTable } from "./SystemTable";

/**
 * 数据库 detail: the PostgreSQL statistics behind the database card.
 *
 * A non-Postgres store answers with a structured unsupported payload, so this
 * degrades to a note instead of failing - the dashboard card says 未知 for the
 * same reason.
 */
export function DatabasePanel({ read }) {
  const { t } = useI18n();
  const db = read?.data;

  if (!db) {
    return (
      <SheetSection>
        <EmptyState tone="danger" title={t("system.databaseUnavailable")} detail={read?.error || ""} compact />
      </SheetSection>
    );
  }
  if (db.unsupported || !db.supported) {
    return (
      <SheetSection>
        <EmptyState title={t("system.unsupportedTitle")} detail={db.reason || `driver: ${db.driver || "unknown"}`} />
      </SheetSection>
    );
  }
  return <DatabaseStatistics db={db} />;
}

function DatabaseStatistics({ db }) {
  const { t } = useI18n();
  const cacheHit = Number(db.database?.cache_hit_ratio || 0);
  const cacheTone = cacheHit > 0 && cacheHit < 0.9 ? "danger" : cacheHit > 0 && cacheHit < 0.95 ? "warning" : "default";
  const unused = db.indexes?.unused || [];
  const worst = db.indexes?.worst_tup_read_per_scan || [];
  const relations = db.relations || [];
  const tables = db.tables || [];
  const settings = db.settings || [];
  const activity = db.activity;
  const query = activity?.longest_query;
  const wait = query?.wait_event || query?.wait_event_type || "";
  const unitOf = (setting) => (setting.unit === "B" || setting.unit === "8kB" ? formatSettingBytes(setting) : "");

  return (
    <>
      <SheetSection>
        <div className="grid grid-cols-2 gap-3 xl:grid-cols-4">
          <MetricTile label={t("system.databaseSize")} value={formatBytes(db.database?.size_bytes)} />
          <MetricTile
            label={t("system.cacheHit")}
            value={cacheHit ? formatPercent(cacheHit) : "—"}
            tone={cacheTone === "default" ? "default" : cacheTone}
            detail={`${formatCount(db.database?.blks_hit)} / ${formatCount((db.database?.blks_hit || 0) + (db.database?.blks_read || 0))}`}
          />
          <MetricTile
            label={t("system.tempBytes")}
            value={formatBytes(db.database?.temp_bytes)}
            tone={Number(db.database?.temp_bytes || 0) > 0 ? "warning" : "default"}
            detail={`${formatCount(db.database?.temp_files)} ${t("system.tempFiles")}`}
          />
          <MetricTile
            label={t("system.deadlocks")}
            value={formatCount(db.database?.deadlocks)}
            tone={Number(db.database?.deadlocks || 0) > 0 ? "danger" : "default"}
          />
        </div>
      </SheetSection>

      {(db.warnings || []).length > 0 ? (
        <SheetSection>
          <SheetSectionTitle>{t("system.warnings")}</SheetSectionTitle>
          <ul className="flex flex-col gap-1">
            {db.warnings.map((warning) => (
              <li key={warning} className="font-mono text-xs break-words text-warning">
                {warning}
              </li>
            ))}
          </ul>
        </SheetSection>
      ) : null}

      <SheetSection>
        <SheetSectionTitle>{t("system.server")}</SheetSectionTitle>
        <dl className="grid gap-x-6 sm:grid-cols-2">
          <SystemFact label={t("system.serverVersion")} value={db.server?.version || "—"} mono />
          <SystemFact
            label={t("system.transactions")}
            value={`${formatCount(db.database?.xact_commit)} / ${formatCount(db.database?.xact_rollback)}`}
          />
        </dl>
      </SheetSection>

      <SheetSection>
        <SheetSectionTitle>{t("system.settings")}</SheetSectionTitle>
        <dl className="grid gap-x-6 sm:grid-cols-2">
          {settings.map((setting) => (
            <SystemFact key={setting.name} label={setting.name} value={unitOf(setting) || setting.value || "—"} mono />
          ))}
        </dl>
      </SheetSection>

      <SheetSection>
        <SheetSectionTitle>{t("system.activity")}</SheetSectionTitle>
        <dl className="grid gap-x-6 sm:grid-cols-2">
          <SystemFact label={t("system.sessions")} value={formatCount(activity?.sessions)} />
          <SystemFact label={t("system.totalSessions")} value={formatCount(activity?.total_sessions)} />
        </dl>
        <div className="mt-3 flex flex-col gap-2">
          <div className="flex flex-wrap items-center gap-2">
            <span className="text-xs text-faint">{t("system.byState")}</span>
            {(activity?.by_state || []).length === 0 ? <span className="text-xs text-muted-foreground">{t("system.none")}</span> : null}
            {(activity?.by_state || []).map((entry) => (
              <Badge key={entry.label} tone={entry.label === "active" ? "success" : "default"}>
                {`${entry.label} × ${formatCount(entry.count)}`}
              </Badge>
            ))}
          </div>
          <div className="flex flex-wrap items-center gap-2">
            <span className="text-xs text-faint">{t("system.byWaitEvent")}</span>
            {(activity?.by_wait_event_type || []).length === 0 ? <span className="text-xs text-muted-foreground">{t("system.none")}</span> : null}
            {(activity?.by_wait_event_type || []).map((entry) => (
              <Badge key={entry.label} tone={entry.label === "none" ? "default" : "warning"}>
                {`${entry.label} × ${formatCount(entry.count)}`}
              </Badge>
            ))}
          </div>
        </div>
      </SheetSection>

      <SheetSection>
        <SheetSectionTitle>{t("system.longestQuery")}</SheetSectionTitle>
        {query ? (
          <div className="flex flex-col gap-2">
            <span className="text-xs text-muted-foreground">
              {t("system.longestQueryMeta", {
                pid: query.pid,
                state: query.state || "unknown",
                duration: formatMs(query.duration_ms),
                wait: wait ? t("system.waitSuffix", { wait }) : "",
              })}
            </span>
            <CodeBlock value={query.statement} />
          </div>
        ) : (
          <p className="text-xs text-muted-foreground">{t("system.longestQueryNone")}</p>
        )}
      </SheetSection>

      {db.checkpointer ? (
        <SheetSection>
          <SheetSectionTitle>{t("system.checkpointer")}</SheetSectionTitle>
          <dl className="grid gap-x-6 sm:grid-cols-2">
            <SystemFact label={t("system.checkpointerTimed")} value={formatCount(db.checkpointer.num_timed)} />
            <SystemFact label={t("system.checkpointerRequested")} value={formatCount(db.checkpointer.num_requested)} />
            <SystemFact label={t("system.checkpointerWrite")} value={formatMs(db.checkpointer.write_time_ms)} />
            <SystemFact label={t("system.checkpointerSync")} value={formatMs(db.checkpointer.sync_time_ms)} />
            <SystemFact label={t("system.checkpointerBuffers")} value={formatCount(db.checkpointer.buffers_written)} />
          </dl>
        </SheetSection>
      ) : null}

      <SheetSection>
        <SectionTitleCount title={t("system.relations")} count={relations.length} />
        {relations.length === 0 ? (
          <p className="text-xs text-muted-foreground">{t("system.none")}</p>
        ) : (
          <SystemTable
            ariaLabel={t("system.relations")}
            getRowId={(relation) => relation.name}
            minWidth="min-w-[520px]"
            columns={[
              { key: "name", label: t("system.relationName"), mono: true, cell: (relation) => relation.name },
              { key: "total", label: t("system.relationTotal"), align: "right", mono: true, cell: (relation) => formatBytes(relation.total_bytes) },
              { key: "heap", label: t("system.relationHeap"), align: "right", mono: true, cell: (relation) => formatBytes(relation.heap_bytes) },
              { key: "rows", label: t("system.relationRows"), align: "right", mono: true, cell: (relation) => formatCount(relation.est_rows) },
            ]}
            rows={relations}
          />
        )}
      </SheetSection>

      <SheetSection>
        <SectionTitleCount title={t("system.unusedIndexes")} count={unused.length} />
        <p className="mb-2 text-xs text-muted-foreground">{t("system.unusedIndexesHint")}</p>
        {unused.length === 0 ? (
          <p className="text-xs text-muted-foreground">{t("system.none")}</p>
        ) : (
          <SystemTable
            ariaLabel={t("system.unusedIndexes")}
            getRowId={(index) => `${index.table}.${index.name}`}
            minWidth="min-w-[520px]"
            columns={[
              { key: "name", label: t("system.indexName"), mono: true, cell: (index) => index.name },
              { key: "table", label: t("system.indexTable"), mono: true, cell: (index) => index.table },
              { key: "scans", label: t("system.indexScans"), align: "right", mono: true, cell: (index) => formatCount(index.idx_scan) },
              { key: "size", label: t("system.indexSize"), align: "right", mono: true, cell: (index) => formatBytes(index.size_bytes) },
            ]}
            rows={unused}
          />
        )}
      </SheetSection>

      <SheetSection>
        <SectionTitleCount title={t("system.worstIndexes")} count={worst.length} />
        {worst.length === 0 ? (
          <p className="text-xs text-muted-foreground">{t("system.none")}</p>
        ) : (
          <SystemTable
            ariaLabel={t("system.worstIndexes")}
            getRowId={(index) => `${index.table}.${index.name}`}
            minWidth="min-w-[620px]"
            columns={[
              { key: "name", label: t("system.indexName"), mono: true, cell: (index) => index.name },
              { key: "table", label: t("system.indexTable"), mono: true, cell: (index) => index.table },
              { key: "scans", label: t("system.indexScans"), align: "right", mono: true, cell: (index) => formatCount(index.idx_scan) },
              {
                key: "reads",
                label: t("system.indexTuplesRead"),
                align: "right",
                mono: true,
                cell: (index) => (
                  <span title={`${t("system.indexFetchRatio")}: ${formatPercent(index.fetch_ratio)}`}>
                    {formatCount(index.idx_tup_read)}
                    <span className="ml-1 text-faint">{formatNumber(index.tup_read_per_scan, 1)}/scan</span>
                  </span>
                ),
              },
              { key: "size", label: t("system.indexSize"), align: "right", mono: true, cell: (index) => formatBytes(index.size_bytes) },
            ]}
            rows={worst}
          />
        )}
      </SheetSection>

      <SheetSection>
        <SectionTitleCount title={t("system.hottestTables")} count={tables.length} />
        {tables.length === 0 ? (
          <p className="text-xs text-muted-foreground">{t("system.none")}</p>
        ) : (
          <SystemTable
            ariaLabel={t("system.hottestTables")}
            getRowId={(table) => table.name}
            minWidth="min-w-[720px]"
            columns={[
              { key: "name", label: t("system.tableName"), mono: true, cell: (table) => table.name },
              { key: "live", label: t("system.tableLive"), align: "right", mono: true, cell: (table) => formatCount(table.n_live_tup) },
              { key: "ins", label: t("system.tableInserts"), align: "right", mono: true, cell: (table) => formatCount(table.n_tup_ins) },
              { key: "upd", label: t("system.tableUpdates"), align: "right", mono: true, cell: (table) => formatCount(table.n_tup_upd) },
              { key: "del", label: t("system.tableDeletes"), align: "right", mono: true, cell: (table) => formatCount(table.n_tup_del) },
              { key: "seq", label: t("system.tableSeqScan"), align: "right", mono: true, cell: (table) => formatCount(table.seq_scan) },
              { key: "size", label: t("system.tableSize"), align: "right", mono: true, cell: (table) => formatBytes(table.size_bytes) },
            ]}
            rows={tables}
          />
        )}
      </SheetSection>
    </>
  );
}

function SectionTitleCount({ title, count }) {
  return (
    <div className="mb-2 flex items-baseline justify-between gap-2">
      <SheetSectionTitle className="mb-0">{title}</SheetSectionTitle>
      <span className="text-xs text-faint tabular-nums">{formatCount(count)}</span>
    </div>
  );
}
