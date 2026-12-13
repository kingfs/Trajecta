import { Link } from "react-router-dom";
import { InlineTag } from "@/components/patterns/badges";
import { EmptyState } from "@/components/patterns/empty-state";
import type { Channel } from "@/lib/api/schemas";
import { formatDateTime } from "@/lib/format";
import { useI18n } from "@/lib/i18n";

/*
 * Channels as a table (Task 3.22): name / vendor / models / status / last probe
 * / actions. The two trend charts moved off the list page; the first row is the
 * first channel now, not a 535x327 chart.
 */
export function ChannelsTable({ items }: { items: readonly Channel[] }) {
  const { t } = useI18n();
  if (items.length === 0) {
    return <EmptyState title={t("providers.none")} detail={t("providers.noneDetail")} className="m-5" />;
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
      {items.map((item) => {
        const failed = item.last_probe_status === "failed";
        return (
          <div
            key={item.id}
            data-slot="channel-row"
            className="grid min-h-14 grid-cols-2 items-center gap-2 border-b border-border-subtle px-4 py-2 last:border-b-0 md:grid-cols-[1.4fr_1fr_0.7fr_0.7fr_1fr_auto]"
          >
            <Link className="min-w-0 truncate font-medium text-foreground hover:underline" to={`/channels/${encodeURIComponent(item.id)}`}>
              {item.name || item.id}
            </Link>
            <span className="truncate text-xs text-muted-foreground">{item.provider_preset}</span>
            <span className="text-xs tabular-nums text-muted-foreground">
              {item.enabled_model_count}/{item.model_count}
            </span>
            <InlineTag tone={item.enabled ? "green" : "default"}>{item.enabled ? t("common.enabled") : t("common.disabled")}</InlineTag>
            <span className="hidden truncate text-xs text-muted-foreground md:block">
              {item.last_probe_at ? `${formatDateTime(item.last_probe_at)}${failed ? " · failed" : ""}` : t("providers.notProbed")}
            </span>
            <Link
              className="justify-self-end text-xs font-medium text-brand-strong hover:underline"
              to={`/channels/${encodeURIComponent(item.id)}`}
            >
              {t("common.open")}
            </Link>
          </div>
        );
      })}
    </div>
  );
}
