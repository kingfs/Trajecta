import React from "react";
import { Link } from "react-router-dom";
import { EmptyState } from "../common/EmptyState";
import { useI18n } from "../../lib/i18n";

export function BreakdownList({ title, items, formatter, linkFor }) {
  const { t } = useI18n();
  const max = items.reduce((peak, item) => Math.max(peak, Number(item.count || 0)), 0);
  return (
    <section className="breakdown-card">
      <div className="breakdown-title">{title}</div>
      {items.length ? (
        <div className="breakdown-list">
          {items.map((item) => {
            const share = max > 0 ? Math.round((Number(item.count || 0) / max) * 100) : 0;
            const content = (
              <>
                <span className="breakdown-label min-w-0 flex-1 truncate">{formatter(item)}</span>
                <span className="h-1.5 min-w-16 flex-1 overflow-hidden rounded-full bg-muted" aria-hidden="true">
                  <span className="block h-full rounded-full bg-brand/70" style={{ width: `${share}%` }} />
                </span>
                <strong className="font-mono tabular-nums">{item.count}</strong>
              </>
            );
            const link = linkFor ? linkFor(item) : "";
            return link ? (
              <Link key={`${title}-${item.label}`} className="breakdown-row breakdown-row-link" to={link}>
                {content}
              </Link>
            ) : (
              <div key={`${title}-${item.label}`} className="breakdown-row">
                {content}
              </div>
            );
          })}
        </div>
      ) : (
        <EmptyState title={t("common.noDistribution")} detail={t("common.noDistributionDetail")} compact />
      )}
    </section>
  );
}
