import { EmptyState } from "@/components/patterns/empty-state";
import type { Channel } from "@/lib/api/schemas";
import { useI18n } from "@/lib/i18n";
import { ChannelRow } from "./ChannelRow";

/*
 * Channels as a table (Task 3.22): name / vendor / models / status / last probe
 * / actions. The two trend charts moved off the list page; the first row is the
 * first channel now, not a 535x327 chart.
 */
export function ChannelsTable({ items, emptyAction }: { items: readonly Channel[]; emptyAction?: React.ReactNode }) {
  const { t } = useI18n();
  if (items.length === 0) {
    return <EmptyState title={t("providers.none")} detail={t("providers.noneDetail")} className="m-5" action={emptyAction} />;
  }
  return (
    <div data-slot="channels-table" className="grid">
      <div className="hidden grid-cols-[1.4fr_1fr_0.7fr_0.7fr_1fr_auto] gap-2 border-b border-border-subtle bg-secondary px-4 py-2 text-label font-medium tracking-[0.04em] text-faint uppercase md:grid">
        <span>{t("providers.name")}</span>
        <span>{t("providers.preset")}</span>
        <span>{t("providers.models")}</span>
        <span>{t("providers.status")}</span>
        <span>{t("providers.lastProbe")}</span>
        <span>{t("common.actions")}</span>
      </div>
      {items.map((item) => (
        <ChannelRow key={item.id} channel={item} />
      ))}
    </div>
  );
}
