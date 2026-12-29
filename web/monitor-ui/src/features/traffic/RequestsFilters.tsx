import { X } from "lucide-react";
import { Button } from "@/components/ui/button";
import { useI18n } from "@/lib/i18n";

export type ActiveFilter = {
  key: string;
  label: string;
  /** Raw query-parameter value handed back when this chip is removed. */
  value: string;
  /** Visible value; defaults to `value` (for example a channel's display name). */
  display?: string;
};

/*
 * The applied-filter summary. The URL stays the single source of truth: this
 * component only renders the active chips and calls back with the parameter and
 * value to drop, so it never reads or writes the query string itself.
 *
 * A multi-select contributes one chip per selected value. Removing one chip
 * drops only that value from the repeated parameter; other values of the same
 * filter and every other filter stay applied.
 */
export function RequestsFilters({
  filters,
  onRemove,
  onClear,
}: {
  filters: readonly ActiveFilter[];
  onRemove: (key: string, value: string) => void;
  onClear: () => void;
}) {
  const { t } = useI18n();
  if (!filters.length) {
    return null;
  }
  return (
    <div data-slot="requests-filters" className="requests-filters flex flex-wrap items-center gap-1.5">
      {filters.map((filter) => {
        const display = filter.display ?? filter.value;
        return (
          <button
            key={`${filter.key}:${filter.value}`}
            type="button"
            data-filter-key={filter.key}
            data-filter-value={filter.value}
            onClick={() => onRemove(filter.key, filter.value)}
            className="filter-chip inline-flex min-h-8 max-w-full items-center gap-1 rounded-pill border border-border-subtle bg-secondary px-2.5 text-xs text-muted-foreground outline-none hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring"
            title={`${filter.label}: ${display}`}
          >
            <span className="min-w-0 truncate">
              {filter.label}: {display}
            </span>
            <X size={12} aria-hidden="true" />
          </button>
        );
      })}
      <Button variant="subtle" size="sm" className="min-h-8" onClick={onClear}>
        {t("common.clearFilters")}
      </Button>
    </div>
  );
}
