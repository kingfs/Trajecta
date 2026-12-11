import { CollapsibleCard } from "@/components/patterns/display";
import { EmptyState } from "@/components/patterns/empty-state";
import { Stat, StatStrip } from "@/components/patterns/stat-strip";
import { useJSON } from "@/hooks/useJSON";
import { apiPaths } from "@/lib/api";
import { detectorRuleRows, hotCounterEntries } from "@/lib/detectorStats";
import { useI18n } from "@/lib/i18n";
import { formatDateTime, formatRawNumber } from "@/lib/monitor";

/*
 * The tally table is the compact chrome the rule sandbox reuses: one hairline
 * under each row, a quiet header, and the numbers right-aligned so a column of
 * counts can be compared without reading every digit.
 */
const TH = "border-b border-border-subtle px-2.5 py-1.5 text-left font-medium whitespace-nowrap text-muted-foreground";
const TD = "border-b border-border-subtle px-2.5 py-1.5 align-top";

/*
 * GET /api/detector-plugins/stats. There is no zod contract for this endpoint
 * in lib/api/schemas.ts, so the payload is described here: the hot counters are
 * the detector.StatsSnapshot JSON fields, and each rule row is the server's
 * 30-day replacement tally. lib/detectorStats.ts normalizes both, so a missing
 * or malformed member degrades to an empty row instead of a crash.
 */
export type DetectorHotCounters = Record<string, number>;

export type DetectorRuleStat = {
  rule: string;
  kind?: string;
  hits?: number;
  last_seen?: string;
};

export type DetectorStatsPayload = {
  hot?: DetectorHotCounters;
  rules?: DetectorRuleStat[];
  suppressions?: number;
  mappings?: number;
};

/**
 * The detection tab's observability section: hot-path counters, the 30-day
 * per-rule replacement tally and the suppression/mapping sizes, all from
 * GET /api/detector-plugins/stats.
 *
 * The query lives in the collapsible body, not in this wrapper: Radix mounts
 * the content only while it is open, so a reader who never expands the section
 * never pays for the read (the rule tally is a database aggregate).
 */
export function DetectorStatsSection() {
  const { t } = useI18n();
  return (
    <div className="detector-stats-section mb-4">
      <CollapsibleCard title={t("plugins.detectionStats")} subtitle={t("plugins.detectionStatsHint")} defaultOpen={false}>
        <DetectorStatsBody />
      </CollapsibleCard>
    </div>
  );
}

function DetectorStatsBody() {
  const { t } = useI18n();
  const stats = useJSON<DetectorStatsPayload>(apiPaths.detectorPluginStats);

  if (stats.error) {
    return <EmptyState title={t("plugins.detectionStatsError")} detail={stats.error} tone="danger" compact />;
  }
  if (stats.loading && !stats.data) {
    return <EmptyState title={t("plugins.detectionStatsLoading")} detail={t("plugins.detectionStatsLoadingDetail")} compact />;
  }
  if (!stats.data) {
    return null;
  }

  const counters = hotCounterEntries(stats.data.hot);
  const rules = detectorRuleRows(stats.data.rules);

  return (
    <>
      {/* The counters are one readout strip: `StatStrip` renders the `<section>`
          that names the group, so the numbers line up with every other metric
          row in the console instead of being eight cards of their own. */}
      <StatStrip className="hero-grid-compact detector-stats-grid mb-4" role="group" aria-label={t("plugins.detectionStatsHot")}>
        {counters.map((entry) => (
          <Stat
            key={entry.key}
            label={t(`plugins.detectionStats.hot.${entry.key}`, { defaultValue: entry.key })}
            value={formatRawNumber(entry.value)}
            tone={entry.key === "scanner_errors" && entry.value > 0 ? "danger" : "default"}
          />
        ))}
        <Stat label={t("plugins.detectionStatsSuppressions")} value={formatRawNumber(stats.data.suppressions)} />
        <Stat label={t("plugins.detectionStatsMappings")} value={formatRawNumber(stats.data.mappings)} />
      </StatStrip>

      <h3 className="detector-stats-rules-title m-0 mb-2 text-sm font-semibold text-foreground">{t("plugins.detectionStatsRules")}</h3>
      {rules.length ? (
        <div className="detector-stats-table-wrap overflow-x-auto">
          <table className="detector-stats-table w-full border-collapse font-sans text-xs">
            <thead>
              <tr>
                <th className={TH}>{t("plugins.detectionStatsRule")}</th>
                <th className={TH}>{t("plugins.detectionStatsKind")}</th>
                <th className={`${TH} detector-stats-num text-right`}>{t("plugins.detectionStatsHits")}</th>
                <th className={TH}>{t("plugins.detectionStatsLastSeen")}</th>
              </tr>
            </thead>
            <tbody>
              {rules.map((row) => (
                <tr key={row.rule}>
                  <td className={`${TD} mono font-mono`}>{row.rule}</td>
                  <td className={`${TD} mono font-mono`}>{row.kind || "—"}</td>
                  <td className={`${TD} mono detector-stats-num text-right font-mono`}>{formatRawNumber(row.hits)}</td>
                  <td className={TD}>{formatDateTime(row.lastSeen)}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      ) : (
        <EmptyState title={t("plugins.detectionStatsRulesEmpty")} detail={t("plugins.detectionStatsRulesEmptyDetail")} compact />
      )}
    </>
  );
}
