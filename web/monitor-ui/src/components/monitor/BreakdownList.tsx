import type { ReactNode } from "react";
import { Link } from "react-router-dom";
import { useI18n } from "../../lib/i18n";
import { EmptyState } from "../patterns/empty-state";

/** One `{ label, count }` row of a distribution (`countItemSchema` on the wire). */
export type BreakdownItem = {
  label: string;
  count: number;
};

export type BreakdownListProps = {
  title: string;
  items: readonly BreakdownItem[];
  /** Renders the row's label; the count is rendered by the list itself. */
  formatter: (item: BreakdownItem) => ReactNode;
  /** Optional destination: a falsy return renders the row unlinked. */
  linkFor?: (item: BreakdownItem) => string | undefined;
};

export function BreakdownList({ title, items, formatter, linkFor }: BreakdownListProps) {
  const { t } = useI18n();
  return (
    <section className="breakdown-card">
      <div className="breakdown-title">{title}</div>
      {items.length ? (
        <div className="breakdown-list">
          {items.map((item) => {
            const content = (
              <>
                <span className="breakdown-label">{formatter(item)}</span>
                <strong>{item.count}</strong>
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
        <EmptyState title={t("common.noDistribution")} detail={t("common.noDistributionDetail")} compact icon={undefined} />
      )}
    </section>
  );
}
