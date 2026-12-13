import { Input } from "@/components/ui/input";
import { useI18n } from "@/lib/i18n";

/*
 * Search and status filter for the channel list (Task 3.24). The values are
 * owned by the URL (the page passes them down and writes back), so a refresh
 * keeps the filter; this component is a controlled pair of inputs.
 */
export function ChannelsFilters({
  query,
  status,
  onQuery,
  onStatus,
}: {
  query: string;
  status: string;
  onQuery: (value: string) => void;
  onStatus: (value: string) => void;
}) {
  const { t } = useI18n();
  return (
    <div data-slot="channels-filters" className="filter-bar flex flex-wrap items-center gap-2">
      <Input
        value={query}
        onChange={(event) => onQuery(event.target.value)}
        placeholder={t("providers.searchPlaceholder")}
        aria-label={t("providers.searchPlaceholder")}
        className="w-full sm:w-72"
      />
      <select
        value={status}
        onChange={(event) => onStatus(event.target.value)}
        aria-label={t("providers.status")}
        className="min-h-9 rounded-md border border-border-subtle bg-card px-2 text-sm text-foreground"
      >
        <option value="">{t("providers.allStatuses")}</option>
        <option value="enabled">{t("common.enabled")}</option>
        <option value="disabled">{t("common.disabled")}</option>
      </select>
    </div>
  );
}
