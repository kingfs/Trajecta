import { type FormEvent, useEffect, useState } from "react";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { useI18n } from "@/lib/i18n";
import { formatCount } from "@/lib/monitor";
import { cn } from "@/lib/utils";

/*
 * One pager for every paged list, with a page-number field instead of only the
 * previous/next pair. The traffic list is routinely thousands of pages long
 * (314k traces at 50 a page is 6,288 pages), so walking it two pages at a time
 * is not a navigation control; the field lets the reader jump to the page they
 * remember. Enter commits, the value is clamped to the served range, and the
 * component holds no state the page does not own.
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
  const [draft, setDraft] = useState(String(page));

  useEffect(() => {
    setDraft(String(page));
  }, [page]);

  const commit = (event?: FormEvent) => {
    event?.preventDefault();
    const next = Math.min(Math.max(1, Math.floor(Number(draft) || 1)), Math.max(1, totalPages));
    setDraft(String(next));
    if (next !== page) {
      onChange(next);
    }
  };

  return (
    <fieldset className={cn("m-0 flex min-w-0 flex-wrap items-center gap-2", className)}>
      <legend className="sr-only">{t("common.pagination")}</legend>
      {total === undefined ? null : <span className="text-xs text-muted-foreground">{`${t("common.total")} ${formatCount(total)}`}</span>}
      <Button variant="ghost" size="sm" disabled={page <= 1} onClick={() => onChange(page - 1)}>
        {t("common.previous")}
      </Button>
      <form onSubmit={commit}>
        <Input
          className="h-7 w-16 px-2 text-center tabular-nums"
          type="number"
          min={1}
          max={Math.max(1, totalPages)}
          value={draft}
          onChange={(event) => setDraft(event.target.value)}
          onBlur={() => commit()}
          aria-label={t("common.pageNumber")}
        />
      </form>
      <span className="text-xs text-muted-foreground">/ {Math.max(1, totalPages)}</span>
      <Button variant="ghost" size="sm" disabled={page >= totalPages} onClick={() => onChange(page + 1)}>
        {t("common.next")}
      </Button>
    </fieldset>
  );
}
