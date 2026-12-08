import React from "react";
import { useQueryClient } from "@tanstack/react-query";
import { CollapsibleCard, StatCard } from "../common/Display";
import { EmptyRegion, ErrorRegion } from "../ui/states";
import { Skeleton } from "../ui/skeleton";
import { useJSON } from "../../hooks/useJSON";
import { apiPaths } from "../../lib/api";
import { useI18n } from "../../lib/i18n";
import { formatDateTime, formatRawNumber } from "../../lib/monitor";
import { hotCounterEntries, detectorRuleRows } from "../../lib/detectorStats";

const TABLE_HEAD = "border-b border-border-subtle bg-secondary px-3 py-2 text-left text-label font-semibold tracking-[0.08em] text-faint uppercase";
const TABLE_CELL = "border-b border-border-subtle px-3 py-2 text-sm text-foreground";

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
    <CollapsibleCard
      title={t("plugins.detectionStats")}
      subtitle={t("plugins.detectionStatsHint")}
      defaultOpen={false}
    >
      <DetectorStatsBody />
    </CollapsibleCard>
  );
}

function DetectorStatsBody() {
  const { t } = useI18n();
  const queryClient = useQueryClient();
  const stats = useJSON(apiPaths.detectorPluginStats);

  if (stats.error) {
    return (
      <ErrorRegion
        title={t("plugins.detectionStatsError")}
        detail={stats.error}
        compact
        onRetry={() => queryClient.invalidateQueries({ queryKey: ["GET", apiPaths.detectorPluginStats] })}
        retryLabel={t("plugins.retry")}
      />
    );
  }
  if (stats.loading && !stats.data) {
    return (
      <div role="status" aria-busy="true" aria-label={t("plugins.detectionStatsLoading")} className="flex flex-col gap-3">
        <div className="grid grid-cols-2 gap-3 lg:grid-cols-4">
          {Array.from({ length: 4 }, (_, index) => (
            <Skeleton key={index} className="h-20 w-full" />
          ))}
        </div>
        <Skeleton className="h-32 w-full" />
      </div>
    );
  }
  if (!stats.data) {
    return null;
  }

  const counters = hotCounterEntries(stats.data.hot);
  const rules = detectorRuleRows(stats.data.rules);

  return (
    <div className="flex flex-col gap-4">
      <div className="grid grid-cols-2 gap-3 lg:grid-cols-4" aria-label={t("plugins.detectionStatsHot")}>
        {counters.map((entry) => (
          <StatCard
            key={entry.key}
            label={t(`plugins.detectionStats.hot.${entry.key}`, { defaultValue: entry.key })}
            value={formatRawNumber(entry.value)}
            accent={entry.key === "scanner_errors" && entry.value > 0 ? "accent-red" : ""}
            mono
          />
        ))}
        <StatCard label={t("plugins.detectionStatsSuppressions")} value={formatRawNumber(stats.data.suppressions)} mono />
        <StatCard label={t("plugins.detectionStatsMappings")} value={formatRawNumber(stats.data.mappings)} mono />
      </div>

      <h3 className="m-0 text-label font-semibold tracking-[0.08em] text-faint uppercase">{t("plugins.detectionStatsRules")}</h3>
      {rules.length ? (
        <div className="overflow-auto rounded-lg border border-border-subtle">
          <table className="w-full border-collapse">
            <thead>
              <tr>
                <th className={TABLE_HEAD}>{t("plugins.detectionStatsRule")}</th>
                <th className={TABLE_HEAD}>{t("plugins.detectionStatsKind")}</th>
                <th className={`${TABLE_HEAD} text-right`}>{t("plugins.detectionStatsHits")}</th>
                <th className={TABLE_HEAD}>{t("plugins.detectionStatsLastSeen")}</th>
              </tr>
            </thead>
            <tbody>
              {rules.map((row) => (
                <tr key={row.rule}>
                  <td className={`${TABLE_CELL} font-mono text-xs`}>{row.rule}</td>
                  <td className={`${TABLE_CELL} font-mono text-xs`}>{row.kind || "—"}</td>
                  <td className={`${TABLE_CELL} text-right font-mono text-xs tabular-nums`}>{formatRawNumber(row.hits)}</td>
                  <td className={TABLE_CELL}>{formatDateTime(row.lastSeen)}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      ) : (
        <EmptyRegion
          title={t("plugins.detectionStatsRulesEmpty")}
          detail={t("plugins.detectionStatsRulesEmptyDetail")}
          compact
        />
      )}
    </div>
  );
}
