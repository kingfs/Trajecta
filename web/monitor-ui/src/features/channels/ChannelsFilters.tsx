import { Input } from "@/components/ui/input";
import { useI18n } from "@/lib/i18n";
import { formatCount } from "@/lib/monitor";

/*
 * Search and status filter for the channel list. The values are owned by the
 * URL (the page passes them down and writes back), so a refresh keeps the
 * filter; this component is a controlled pair of inputs plus a small count of
 * what the filter left visible.
 */
export function ChannelsFilters({
  query,
  status,
  total,
  visible,
  onQuery,
  onStatus,
}: {
  query: string;
  status: string;
  total: number;
  visible: number;
  onQuery: (value: string) => void;
  onStatus: (value: string) => void;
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
      <select
        value={status}
        onChange={(event) => onStatus(event.target.value)}
        aria-label={t("common.status")}
        className="h-8 rounded-md border border-border bg-secondary px-2 font-sans text-sm text-foreground outline-none transition-colors hover:border-border-strong focus:border-[color:var(--accent-solid)] focus:shadow-[0_0_0_3px_var(--accent-soft)]"
      >
        <option value="">{t("requests.facetAll")}</option>
        <option value="enabled">{t("common.enabled")}</option>
        <option value="disabled">{t("common.disabled")}</option>
      </select>
      <span className="ml-auto text-xs text-muted-foreground">
        {filtered ? `${formatCount(visible)} / ${formatCount(total)}` : `${formatCount(total)}`}
      </span>
    </div>
  );
}
