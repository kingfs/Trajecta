import { ChevronLeft, ChevronRight } from "lucide-react";
import { Button } from "@/components/ui/button";
import { useI18n } from "@/lib/i18n";

/*
 * One pager, rendered twice (top and bottom) so a long list never forces a
 * scroll back to the head. It shows the range and the total, not just arrows.
 */
export function RequestsPager({
  page,
  pageSize,
  total,
  onPage,
}: {
  page: number;
  pageSize: number;
  total: number;
  onPage: (page: number) => void;
}) {
  const { t } = useI18n();
  const pages = Math.max(1, Math.ceil(total / pageSize));
  const current = Math.min(Math.max(1, page), pages);
  const from = total === 0 ? 0 : (current - 1) * pageSize + 1;
  const to = Math.min(total, current * pageSize);
  return (
    <div data-slot="requests-pager" className="flex flex-wrap items-center justify-between gap-2 px-1">
      <span className="text-xs tabular-nums text-muted-foreground">
        {from}–{to} / {total}
      </span>
      <div className="flex items-center gap-2">
        <Button variant="default" size="sm" className="min-h-11" disabled={current <= 1} onClick={() => onPage(current - 1)}>
          <ChevronLeft size={14} aria-hidden="true" />
          {t("common.previous")}
        </Button>
        <span className="text-xs tabular-nums text-muted-foreground">
          {current} / {pages}
        </span>
        <Button variant="default" size="sm" className="min-h-11" disabled={current >= pages} onClick={() => onPage(current + 1)}>
          {t("common.next")}
          <ChevronRight size={14} aria-hidden="true" />
        </Button>
      </div>
    </div>
  );
}
