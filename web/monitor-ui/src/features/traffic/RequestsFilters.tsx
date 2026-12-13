import { X } from "lucide-react";
import { Button } from "@/components/ui/button";
import { useI18n } from "@/lib/i18n";

export type ActiveFilter = { key: string; label: string; value: string };

/*
 * The mobile filter summary (Task 3.14). The URL stays the single source of
 * truth: this component only renders the active chips and calls back with the
 * key to drop, so it never reads or writes the query string itself
 * (the URL hook must stay out of this directory).
 */
export function RequestsFilters({
  filters,
  onRemove,
  onClear,
  children,
}: {
  filters: readonly ActiveFilter[];
  onRemove: (key: string) => void;
  onClear: () => void;
  children?: React.ReactNode;
}) {
  const { t } = useI18n();
  return (
    <div data-slot="requests-filters" className="flex flex-col gap-2">
      <details className="rounded-lg border border-border-subtle bg-card md:hidden">
        <summary className="flex cursor-pointer list-none items-center justify-between px-4 py-2 text-sm font-medium text-foreground [&::-webkit-details-marker]:hidden">
          <span>
            {t("common.filters")} ({filters.length})
          </span>
          <span className="text-xs text-faint">{t("common.show")}</span>
        </summary>
        <div className="border-t border-border-subtle p-4">{children}</div>
      </details>
      {filters.length > 0 ? (
        <div className="flex flex-wrap items-center gap-1.5">
          {filters.map((filter) => (
            <button
              key={filter.key}
              type="button"
              onClick={() => onRemove(filter.key)}
              className="inline-flex min-h-8 items-center gap-1 rounded-pill border border-border-subtle bg-secondary px-2.5 text-xs text-muted-foreground"
              title={filter.label}
            >
              <span className="truncate">
                {filter.label}: {filter.value}
              </span>
              <X size={12} aria-hidden="true" />
            </button>
          ))}
          <Button variant="ghost" size="sm" className="min-h-8" onClick={onClear}>
            {t("common.clearAll")}
          </Button>
        </div>
      ) : null}
    </div>
  );
}
