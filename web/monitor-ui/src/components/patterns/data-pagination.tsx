import { ChevronLeft, ChevronRight, ChevronsLeft, ChevronsRight } from "lucide-react";
import { type FormEvent, useEffect, useState } from "react";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { useI18n } from "@/lib/i18n";
import { formatCount } from "@/lib/monitor";
import { cn } from "@/lib/utils";
import { clampPage, pageCount, pageFromDraft } from "./data-pagination-model";

/*
 * One pager for every paged list, with a page-number field instead of only the
 * previous/next pair. The traffic list is routinely thousands of pages long
 * (314k traces at 50 a page is 6,288 pages), so walking it two pages at a time
 * is not a navigation control; the field lets the reader jump to the page they
 * remember. Enter commits, the value is clamped to the served range, and the
 * component holds no state the page does not own.
 *
 * A `<nav>` rather than the old form-group wrapper: this is a navigation
 * landmark, and the wrapper's default border and padding (there is no CSS
 * preflight to reset them) framed the pager in a box it never wanted.
 * First/last join previous/next as icon-only buttons, labelled for assistive
 * tech, so the whole pager stays as compact as the filter row beside it.
 *
 * This replaces the retired components/common/Pager.jsx; `total` is the one
 * addition, and only when a caller has the row count to show.
 */
export type DataPaginationProps = {
  page: number;
  totalPages: number;
  /** Row count across all pages. Omit when the list does not have one. */
  total?: number;
  onChange: (page: number) => void;
  className?: string;
};

export function DataPagination({ page, totalPages, total, onChange, className }: DataPaginationProps) {
  const { t } = useI18n();
  const pages = pageCount(totalPages);
  const current = clampPage(page, pages);
  const [draft, setDraft] = useState(String(current));

  useEffect(() => {
    setDraft(String(current));
  }, [current]);

  const commit = (event?: FormEvent) => {
    event?.preventDefault();
    const next = pageFromDraft(draft, pages);
    setDraft(String(next));
    if (next !== page) {
      onChange(next);
    }
  };

  const goTo = (target: number) => {
    const next = clampPage(target, pages);
    if (next !== page) {
      onChange(next);
    }
  };

  return (
    <nav
      data-slot="data-pagination"
      aria-label={t("common.pagination")}
      className={cn("flex min-w-0 flex-wrap items-center gap-2 text-xs text-muted-foreground", className)}
    >
      {total === undefined ? null : (
        <span className="tabular-nums">
          {t("common.total")} <span className="font-medium text-foreground">{formatCount(total)}</span>
        </span>
      )}
      <div className="flex items-center gap-1">
        <Button
          variant="default"
          size="icon-sm"
          aria-label={t("common.firstPage")}
          title={t("common.firstPage")}
          disabled={current <= 1}
          onClick={() => goTo(1)}
        >
          <ChevronsLeft className="size-3.5" aria-hidden="true" />
        </Button>
        <Button
          variant="default"
          size="icon-sm"
          aria-label={t("common.previous")}
          title={t("common.previous")}
          disabled={current <= 1}
          onClick={() => goTo(current - 1)}
        >
          <ChevronLeft className="size-3.5" aria-hidden="true" />
        </Button>
        <form onSubmit={commit} className="flex items-center gap-1">
          <Input
            className="h-7 w-14 px-2 text-center text-xs tabular-nums"
            type="number"
            inputMode="numeric"
            min={1}
            max={pages}
            value={draft}
            onChange={(event) => setDraft(event.target.value)}
            onBlur={() => commit()}
            aria-label={t("common.pageNumber")}
          />
          <span className="tabular-nums">/ {pages}</span>
        </form>
        <Button
          variant="default"
          size="icon-sm"
          aria-label={t("common.next")}
          title={t("common.next")}
          disabled={current >= pages}
          onClick={() => goTo(current + 1)}
        >
          <ChevronRight className="size-3.5" aria-hidden="true" />
        </Button>
        <Button
          variant="default"
          size="icon-sm"
          aria-label={t("common.lastPage")}
          title={t("common.lastPage")}
          disabled={current >= pages}
          onClick={() => goTo(pages)}
        >
          <ChevronsRight className="size-3.5" aria-hidden="true" />
        </Button>
      </div>
    </nav>
  );
}
