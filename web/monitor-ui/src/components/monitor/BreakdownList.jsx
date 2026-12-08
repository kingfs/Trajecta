import React from "react";
import { Link } from "react-router-dom";
import { EmptyState } from "../common/EmptyState";
import { useI18n } from "../../lib/i18n";
import { cn } from "../../lib/utils";

/*
 * A labelled count row with a proportional track.
 *
 * It is the shape the overview used for its six top-breakdown dimensions, and
 * the session and upstream pages still need it for their per-model and
 * per-endpoint distributions: a small table would lose the relative size, and a
 * chart would cost more than the four lines it draws. The public props are
 * unchanged (`title`, `items`, `formatter`, `linkFor`) because those detail
 * pages render it from another lane.
 *
 * The track is decorative; the label and the exact count are real text, so the
 * information survives a screen reader and the count is never only a length.
 */
export function BreakdownList({ title, items, formatter, linkFor }) {
  const { t } = useI18n();
  const largest = Math.max(0, ...items.map((item) => Number(item.count) || 0));

  return (
    <section className="flex min-w-0 flex-col gap-1.5">
      {title ? <h3 className="text-label font-semibold tracking-[0.08em] text-faint uppercase">{title}</h3> : null}
      {items.length ? (
        <ul className="flex min-w-0 flex-col">
          {items.map((item) => {
            const label = formatter(item);
            const link = linkFor ? linkFor(item) : "";
            const ratio = largest > 0 ? (Number(item.count) || 0) / largest : 0;
            const content = (
              <>
                <span className="min-w-0 truncate">{label}</span>
                <span aria-hidden="true" className="h-1.5 min-w-0 overflow-hidden rounded-pill bg-secondary">
                  <span className="block h-full rounded-pill bg-data-1" style={{ width: `${Math.max(ratio * 100, 2)}%` }} />
                </span>
                <span className="text-right tabular-nums text-foreground">{item.count}</span>
              </>
            );
            return (
              <li key={`${title}-${item.label}`}>
                {link ? (
                  <Link
                    to={link}
                    className={cn(
                      "grid grid-cols-[minmax(0,1.2fr)_minmax(0,1fr)_auto] items-center gap-3 rounded-md px-2 py-1.5 text-sm text-muted-foreground outline-none transition-colors hover:bg-accent hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring",
                    )}
                  >
                    {content}
                  </Link>
                ) : (
                  <div className="grid grid-cols-[minmax(0,1.2fr)_minmax(0,1fr)_auto] items-center gap-3 px-2 py-1.5 text-sm text-muted-foreground">
                    {content}
                  </div>
                )}
              </li>
            );
          })}
        </ul>
      ) : (
        <EmptyState title={t("common.noDistribution")} detail={t("common.noDistributionDetail")} compact />
      )}
    </section>
  );
}
