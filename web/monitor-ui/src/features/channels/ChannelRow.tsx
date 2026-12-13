import { Trash2, Zap } from "lucide-react";
import { Link } from "react-router-dom";
import { Switch } from "@/components/patterns/switch-control";
import { Button } from "@/components/ui/button";
import type { Channel } from "@/lib/api/schemas";
import { formatDateTime } from "@/lib/format";
import { useI18n } from "@/lib/i18n";
import { ChannelStatus, probeAtLabel } from "./ChannelStatus";

/*
 * One channel row (Task 3.23). Only the name is a link; probe and delete are
 * sibling buttons, never controls nested inside an anchor. The plugin/source/
 * storage facts moved to the detail page or a tooltip.
 */
export function ChannelRow({
  channel,
  onProbe,
  onDelete,
  onToggle,
}: {
  channel: Channel;
  onProbe?: (channel: Channel) => void;
  onDelete?: (channel: Channel) => void;
  onToggle?: (channel: Channel, enabled: boolean) => void;
}) {
  const { t } = useI18n();
  return (
    <div
      data-slot="channel-row"
      className="grid min-h-14 grid-cols-2 items-center gap-2 border-b border-border-subtle px-4 py-2 last:border-b-0 md:grid-cols-[1.4fr_1fr_0.7fr_0.9fr_1fr_auto]"
    >
      <Link className="min-w-0 truncate font-medium text-foreground hover:underline" to={`/channels/${encodeURIComponent(channel.id)}`}>
        {channel.name || channel.id}
      </Link>
      <span className="truncate text-xs text-muted-foreground">{channel.provider_preset}</span>
      <span className="text-xs tabular-nums text-muted-foreground">
        {channel.enabled_model_count}/{channel.model_count}
      </span>
      <div className="flex min-w-0 items-center gap-2">
        <ChannelStatus channel={channel} />
        {onToggle ? (
          <Switch checked={channel.enabled} onChange={(enabled) => onToggle(channel, enabled)} label={t("providers.enabled")} />
        ) : null}
      </div>
      <span className="hidden truncate text-xs text-muted-foreground md:block">
        {probeAtLabel(channel, (value) => formatDateTime(value), t("providers.notProbed"))}
      </span>
      <div className="flex items-center justify-end gap-1">
        {onProbe ? (
          <Button
            variant="ghost"
            size="icon"
            className="min-h-9 min-w-9"
            aria-label={t("providers.probe")}
            onClick={() => onProbe(channel)}
          >
            <Zap size={14} aria-hidden="true" />
          </Button>
        ) : null}
        {onDelete ? (
          <Button variant="ghost" size="icon" className="min-h-9 min-w-9" aria-label={t("common.delete")} onClick={() => onDelete(channel)}>
            <Trash2 size={14} aria-hidden="true" />
          </Button>
        ) : null}
        <Link className="text-xs font-medium text-brand-strong hover:underline" to={`/channels/${encodeURIComponent(channel.id)}`}>
          {t("common.open")}
        </Link>
      </div>
    </div>
  );
}
