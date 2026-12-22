import { X } from "lucide-react";
import { Button } from "@/components/ui/button";
import { useI18n } from "@/lib/i18n";

export type ActiveFilter = { key: string; label: string; value: string };

/*
 * The applied-filter summary. The URL stays the single source of truth: this
 * component only renders the active chips and calls back with the key to drop,
 * so it never reads or writes the query string itself.
 */
export function RequestsFilters({
  filters,
  onRemove,
  onClear,
}: {
  filters: readonly ActiveFilter[];
  onRemove: (key: string) => void;
  onClear: () => void;
}) {
  const { t } = useI18n();
  if (!filters.length) {
    return null;
  }
  return (
    <div data-slot="requests-filters" className="requests-filters flex flex-wrap items-center gap-1.5">
      {filters.map((filter) => (
        <button
          key={filter.key}
          type="button"
          onClick={() => onRemove(filter.key)}
          className="filter-chip inline-flex min-h-8 max-w-full items-center gap-1 rounded-pill border border-border-subtle bg-secondary px-2.5 text-xs text-muted-foreground outline-none hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring"
          title={filter.label}
        >
          <span className="min-w-0 truncate">
            {filter.label}: {filter.value}
          </span>
          <X size={12} aria-hidden="true" />
        </button>
      ))}
      <Button variant="subtle" size="sm" className="min-h-8" onClick={onClear}>
        {t("common.clearFilters")}
      </Button>
    </div>
  );
}
