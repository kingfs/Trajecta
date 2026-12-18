import type { ReactNode } from "react";
import { Link } from "react-router-dom";
import { breakdownMax, breakdownShare } from "../../entities/breakdown/breakdownModel";
import { useI18n } from "../../lib/i18n";
import { cn } from "../../lib/utils";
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

/*
 * One titled distribution, as a sub-section of the panel that owns it.
 *
 * The legacy sheet drew it as its own surface. It stays a framed sub-section
 * here: the pages that place two of them side by side (the session and upstream
 * "models and endpoints" regions) want each one bounded, and the overview
 * flattens it with a parent variant where the panel itself is the only card.
 * The legacy tokens
 * (`breakdown-card`, `breakdown-title`, `breakdown-row`, `breakdown-label`)
 * stay on their elements: the smoke suite queries them.
 */
const CARD = "breakdown-card flex min-w-0 flex-col gap-3 rounded-lg border border-border-subtle bg-card p-4";
const TITLE = "breakdown-title text-label font-semibold tracking-[0.08em] uppercase text-faint";
const LIST = "breakdown-list flex min-w-0 flex-col";
const ROW =
  "breakdown-row grid min-w-0 grid-cols-[minmax(0,1fr)_auto] items-center gap-3 border-t-0 border-b border-border-subtle py-2 text-sm text-muted-foreground last:border-b-0";
const ROW_LINK = "breakdown-row-link rounded-md transition-colors hover:bg-accent/40 hover:text-foreground";
const LABEL = "breakdown-label min-w-0 truncate";
const COUNT = "shrink-0 text-sm font-semibold tabular-nums text-foreground";
const BAR_TRACK = "breakdown-bar-track col-span-2 h-1.5 overflow-hidden rounded-pill bg-secondary";
const BAR_FILL = "breakdown-bar block h-full rounded-pill bg-brand";

export function BreakdownList({ title, items, formatter, linkFor }: BreakdownListProps) {
  const { t } = useI18n();
  // The bar scales against the largest count in this list, so the widest row is
  // always full width. The row keeps its label, count, link and formatter; the
  // proportional bar is the one addition from entities/breakdown.
  const max = breakdownMax(items.map((item, index) => ({ key: String(index), label: item.label, value: item.count })));
  return (
    <section className={CARD}>
      <div className={TITLE}>{title}</div>
      {items.length ? (
        <div className={LIST}>
          {items.map((item) => {
            const percent = Math.round(breakdownShare(item.count, max) * 100);
            const content = (
              <>
                <span className={LABEL}>{formatter(item)}</span>
                <strong className={COUNT}>{item.count}</strong>
                <span aria-hidden="true" className={BAR_TRACK} title={`${percent}%`}>
                  <span className={BAR_FILL} style={{ width: `${percent}%` }} />
                </span>
              </>
            );
            const link = linkFor ? linkFor(item) : "";
            return link ? (
              <Link key={`${title}-${item.label}`} className={cn(ROW, ROW_LINK, "-mx-2 px-2")} to={link}>
                {content}
              </Link>
            ) : (
              <div key={`${title}-${item.label}`} className={ROW}>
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
