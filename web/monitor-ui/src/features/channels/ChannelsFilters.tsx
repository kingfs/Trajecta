import { Input } from "@/components/ui/input";
import { useI18n } from "@/lib/i18n";
import { formatCount } from "@/lib/monitor";

/*
 * Search for the channel configuration list. The value is owned by the URL
 * (the page passes it down and writes back), so a refresh keeps the filter;
 * this component is a controlled input plus a small count of what the search
 * left visible. Disabled channels have their own collapsible section now, so
 * there is no status dropdown here.
 */
export function ChannelsFilters({
  query,
  total,
  visible,
  onQuery,
}: {
  query: string;
  total: number;
  visible: number;
  onQuery: (value: string) => void;
}) {
  const { t } = useI18n();
  const filtered = visible !== total;
  return (
    <div data-slot="channels-filters" className="filter-bar flex flex-wrap items-center gap-2">
      <Input
        type="search"
        value={query}
        onChange={(event) => onQuery(event.target.value)}
        placeholder={t("providers.searchPlaceholder")}
        aria-label={t("providers.searchPlaceholder")}
        className="w-full sm:w-72"
      />
      <span className="ml-auto text-xs text-muted-foreground">
        {filtered ? `${formatCount(visible)} / ${formatCount(total)}` : `${formatCount(total)}`}
      </span>
    </div>
  );
}
