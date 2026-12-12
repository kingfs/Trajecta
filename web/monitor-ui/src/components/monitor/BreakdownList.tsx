/**
 * @deprecated The presentational part is now `entities/breakdown/BreakdownTable` (Task 2.15). This file
 * keeps the legacy wiring until the page batch adopts the entity; it is
 * deleted in Task 2.24.
 */
import type { ReactNode } from "react";
import { Link } from "react-router-dom";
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

export function BreakdownList({ title, items, formatter, linkFor }: BreakdownListProps) {
  const { t } = useI18n();
  return (
    <section className={CARD}>
      <div className={TITLE}>{title}</div>
      {items.length ? (
        <div className={LIST}>
          {items.map((item) => {
            const content = (
              <>
                <span className={LABEL}>{formatter(item)}</span>
                <strong className={COUNT}>{item.count}</strong>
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
