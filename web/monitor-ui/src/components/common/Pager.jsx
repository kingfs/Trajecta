import React, { useEffect, useState } from "react";
import { Button } from "../ui/button";
import { cn } from "../../lib/utils";
import { useI18n } from "../../lib/i18n";

/*
 * One pager for every paged list, with a page-number field instead of only the
 * previous/next pair. The traffic list is routinely thousands of pages long
 * (314k traces at 50 a page is 6,288 pages), so walking it two pages at a time
 * is not a navigation control; the field lets the reader jump to the date range
 * they remember. Enter commits, the value is clamped to the served range, and
 * the component gives no state of its own to the page.
 *
 * On a phone the field gives way to the position itself: there is no room for a
 * number box and the range beside it, and the two arrows are still a complete
 * control at that width.
 */
export function Pager({ page, totalPages, onChange, className = "" }) {
  const { t } = useI18n();
  const [draft, setDraft] = useState(String(page));
  const pages = Math.max(1, totalPages);

  useEffect(() => {
    setDraft(String(page));
  }, [page]);

  const commit = (event) => {
    event.preventDefault();
    const next = Math.min(Math.max(1, Math.floor(Number(draft) || 1)), pages);
    setDraft(String(next));
    if (next !== page) {
      onChange(next);
    }
  };

  return (
    <div className={cn("flex flex-wrap items-center gap-2", className)} role="group" aria-label={t("common.pagination")}>
      <Button variant="ghost" size="sm" disabled={page <= 1} onClick={() => onChange(page - 1)}>
        {t("common.previous")}
      </Button>
      <form onSubmit={commit} className="hidden items-center gap-1 sm:flex">
        <input
          className="h-8 w-16 rounded-md border border-border bg-[var(--surface-inset)] px-2 text-center font-sans text-sm text-foreground tabular-nums outline-none focus-visible:ring-2 focus-visible:ring-ring"
          type="number"
          min="1"
          max={pages}
          value={draft}
          onChange={(event) => setDraft(event.target.value)}
          onBlur={commit}
          aria-label={t("common.pageNumber")}
        />
      </form>
      <span className="text-sm text-faint tabular-nums">
        <span className="hidden sm:inline">/ {pages}</span>
        {/* The jump field is hidden on a phone, so the narrow branch states the
            position in words instead of dropping it. */}
        <span className="sm:hidden">{t("common.pageXOfY", { page, pages })}</span>
      </span>
      <Button variant="ghost" size="sm" disabled={page >= pages} onClick={() => onChange(page + 1)}>
        {t("common.next")}
      </Button>
    </div>
  );
}
