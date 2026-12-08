import React from "react";
import { EmptyState } from "../../components/common/EmptyState";
import { SheetSection, SheetSectionTitle } from "../../components/ui/sheet";
import { useI18n } from "../../lib/i18n";
import { formatDateTime } from "../../lib/monitor";
import { formatCount, formatMs } from "./format";
import { SystemTable } from "./SystemTable";

/**
 * 慢查询 detail: the statement collector's state and the statements it kept.
 *
 * The ring is in memory and stays empty until debug.slow_query_threshold is set
 * to a positive duration, so "not armed" is a normal state and not an error -
 * the dashboard card says the same thing with its own state word.
 */
export function SlowQueryPanel({ read }) {
  const { t } = useI18n();
  const slow = read?.data;

  if (!slow) {
    return (
      <SheetSection>
        <EmptyState tone="danger" title={t("system.slowUnavailable")} detail={read?.error || ""} compact />
      </SheetSection>
    );
  }

  if (!slow.enabled) {
    return (
      <SheetSection>
        <EmptyState title={t("system.slowDisabledTitle")} detail={t("system.slowDisabledDetail")} />
      </SheetSection>
    );
  }

  const items = slow.items || [];
  return (
    <>
      <SheetSection>
        <SheetSectionTitle>{t("system.slowQueries")}</SheetSectionTitle>
        <p className="text-xs text-muted-foreground">
          {t("system.slowEnabled", { threshold: formatMs(slow.threshold_ms), capacity: formatCount(slow.capacity) })}
        </p>
      </SheetSection>
      <SheetSection>
        {items.length === 0 ? (
          <EmptyState title={t("system.slowEmpty")} compact />
        ) : (
          <SystemTable
            ariaLabel={t("system.slowQueries")}
            getRowId={(item, index) => `${item.at}-${index}`}
            minWidth="min-w-[680px]"
            columns={[
              { key: "at", label: t("system.slowAt"), mono: true, cell: (item) => formatDateTime(item.at) },
              { key: "operation", label: t("system.slowOperation"), mono: true, cell: (item) => item.operation },
              { key: "duration", label: t("system.slowDuration"), align: "right", mono: true, cell: (item) => formatMs(item.duration_ms) },
              {
                key: "statement",
                label: t("system.slowStatement"),
                className: "max-w-[320px] truncate",
                mono: true,
                cell: (item) => (
                  <span title={item.statement} className="block max-w-[320px] truncate">
                    {item.statement}
                  </span>
                ),
              },
            ]}
            rows={items}
          />
        )}
      </SheetSection>
    </>
  );
}
