import { InlineTag } from "@/components/patterns/badges";
import { EmptyState } from "@/components/patterns/empty-state";
import { useJSON } from "@/hooks/useJSON";
import { apiPaths } from "@/lib/api";
import { useI18n } from "@/lib/i18n";
import { formatDateTime } from "@/lib/monitor";
import { formatCount, formatMs, SystemPanel } from "./format";

/**
 * Slow-query tab: the statement collector's armed/not-armed state and the
 * statements it recorded. The ring is in memory and is empty until
 * debug.slow_query_threshold is set to a positive duration, so "not armed" is
 * a normal state and not an error.
 *
 * The shell owns the page header, so this component renders only its own panel
 * body and keeps its own 60s refresh.
 */
type SlowQueryItem = {
  at: string;
  operation: string;
  duration_ms: number;
  statement: string;
};

type SlowQueries = {
  enabled: boolean;
  threshold_ms: number;
  capacity: number;
  items: SlowQueryItem[] | null;
};

// The statement column takes the leftover width; the three facts before it are
// fixed fractions of the row. `min-w` keeps the header labels on one line and
// lets the card scroll instead of the page.
const SLOW_GRID = "grid min-w-[34rem] grid-cols-[minmax(0,0.9fr)_minmax(0,0.7fr)_minmax(0,0.6fr)_minmax(0,2fr)] items-center gap-3";

export function SlowQueryPanel() {
  const { t } = useI18n();

  const slowQueries = useJSON<SlowQueries>(apiPaths.systemSlowQueries, []);
  const slow = slowQueries.data;

  return (
    <SystemPanel
      title={t("system.slowQueries")}
      actions={slow ? <InlineTag className="badge">{slow.enabled ? formatMs(slow.threshold_ms) : t("system.off")}</InlineTag> : null}
    >
      {slowQueries.error ? <EmptyState tone="danger" title={t("system.slowUnavailable")} detail={slowQueries.error} /> : null}
      {!slowQueries.error && !slow ? (
        <p className="system-note text-xs leading-relaxed text-muted-foreground">{t("system.loading")}</p>
      ) : null}
      {!slowQueries.error && slow && !slow.enabled ? (
        <EmptyState title={t("system.slowDisabledTitle")} detail={t("system.slowDisabledDetail")} />
      ) : null}
      {!slowQueries.error && slow && slow.enabled ? (
        <>
          <p className="system-note text-xs leading-relaxed text-muted-foreground">
            {t("system.slowEnabled", { threshold: formatMs(slow.threshold_ms), capacity: formatCount(slow.capacity) })}
          </p>
          {(slow.items || []).length === 0 ? (
            <EmptyState title={t("system.slowEmpty")} />
          ) : (
            <div className="trace-table system-table system-table--slow overflow-x-auto rounded-xl border border-border-subtle bg-card">
              <div
                className={`trace-table-head system-table-head ${SLOW_GRID} border-b border-border-subtle bg-secondary px-4 py-2.5 text-[11px] font-semibold tracking-[0.08em] text-faint uppercase`}
              >
                <span>{t("system.slowAt")}</span>
                <span>{t("system.slowOperation")}</span>
                <span>{t("system.slowDuration")}</span>
                <span>{t("system.slowStatement")}</span>
              </div>
              {(slow.items ?? []).map((item, index) => {
                // Two statements can share an instant and a text, so the offset
                // is what makes the key unique.
                const rowKey = `${item.at}-${index}`;
                return (
                  <div
                    className={`trace-row system-row ${SLOW_GRID} border-t-0 border-b border-border-subtle px-4 py-3 last:border-0 hover:bg-accent/40`}
                    key={rowKey}
                  >
                    <span className="mono font-mono text-sm">{formatDateTime(item.at)}</span>
                    <span className="mono font-mono text-sm">{item.operation}</span>
                    <span className="mono font-mono text-sm">{formatMs(item.duration_ms)}</span>
                    <span className="mono system-statement max-h-[14rem] overflow-auto font-mono text-sm" title={item.statement}>
                      {item.statement}
                    </span>
                  </div>
                );
              })}
            </div>
          )}
        </>
      ) : null}
    </SystemPanel>
  );
}
