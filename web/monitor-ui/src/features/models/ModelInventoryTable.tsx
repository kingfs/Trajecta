import { Link } from "react-router-dom";
import { EmptyState } from "@/components/patterns/empty-state";
import { Button } from "@/components/ui/button";
import type { ModelSquareItem } from "@/lib/api/schemas";
import { useI18n } from "@/lib/i18n";
import { formatTokenCount } from "@/lib/monitor";

/*
 * Inventory, seven columns (Task 3.27): model, vendors, available/total
 * channels, context, max output, protocols, status. Descriptions stay out of
 * the list; the row links to the detail.
 */
export function ModelInventoryTable({ items }: { items: readonly ModelSquareItem[] }) {
  const { t } = useI18n();
  if (items.length === 0) {
    return (
      <EmptyState
        title={t("models.none")}
        detail={t("models.noneDetail")}
        action={
          <Button asChild variant="primary" className="min-h-11">
            <Link to="/channels">{t("models.goToChannels")}</Link>
          </Button>
        }
      />
    );
  }
  return (
    <div data-slot="model-inventory" className="grid overflow-hidden rounded-lg border border-border-subtle bg-card">
      <div className="hidden grid-cols-[1.4fr_1fr_0.8fr_0.7fr_0.7fr_1fr_0.6fr] gap-2 border-b border-border-subtle bg-secondary px-4 py-2 text-label font-medium tracking-[0.04em] text-faint uppercase md:grid">
        <span>{t("common.model")}</span>
        <span>{t("providers.title")}</span>
        <span>{t("models.channels")}</span>
        <span>{t("models.context")}</span>
        <span>{t("models.maxOutput")}</span>
        <span>{t("models.protocols")}</span>
        <span>{t("providers.status")}</span>
      </div>
      {items.map((item) => {
        const vendors = Array.from(new Set((item.channels ?? []).map((channel) => channel.provider_preset).filter(Boolean))).slice(0, 2);
        return (
          <div
            key={item.model}
            data-slot="model-row"
            className="grid min-h-14 grid-cols-2 items-center gap-2 border-b border-border-subtle px-4 py-2 last:border-b-0 md:grid-cols-[1.4fr_1fr_0.8fr_0.7fr_0.7fr_1fr_0.6fr]"
          >
            <Link
              className="min-w-0 truncate font-mono text-xs font-semibold text-foreground hover:underline"
              to={`/models/${encodeURIComponent(item.model)}`}
            >
              {item.display_name || item.model}
            </Link>
            <span className="truncate text-xs text-muted-foreground">{vendors.join(" · ") || "—"}</span>
            <span className="text-xs tabular-nums text-muted-foreground">
              {item.available_channel_count}/{item.channel_count}
            </span>
            <span className="hidden text-xs tabular-nums text-muted-foreground md:block">
              {item.facts?.context_length ? formatTokenCount(item.facts.context_length) : "—"}
            </span>
            <span className="hidden text-xs tabular-nums text-muted-foreground md:block">
              {item.facts?.max_output ? formatTokenCount(item.facts.max_output) : "—"}
            </span>
            <span className="hidden truncate text-xs text-muted-foreground md:block">
              {(item.protocols ?? []).slice(0, 3).join(" · ") || "—"}
            </span>
            <span className={`text-xs font-medium ${item.available ? "text-success-strong" : "text-muted-foreground"}`}>
              {item.available ? t("models.available") : t("models.unavailable")}
            </span>
          </div>
        );
      })}
    </div>
  );
}
