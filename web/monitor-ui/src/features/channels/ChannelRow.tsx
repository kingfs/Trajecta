import { ArrowUpRight, Trash2, Zap } from "lucide-react";
import { Link } from "react-router-dom";
import { InlineTag } from "@/components/patterns/badges";
import { Switch } from "@/components/patterns/switch-control";
import { Button } from "@/components/ui/button";
import type { Channel, UsageSummary } from "@/lib/api/schemas";
import { useI18n } from "@/lib/i18n";
import { buildProviderLink, formatCount, formatDateTime, formatRateAvg } from "@/lib/monitor";
import { providerSourceLabel, usageCoverageDetail } from "./ChannelHelpers";
import { MetaMetric } from "./ChannelMetric";
import { ChannelStatus, probeAtLabel } from "./ChannelStatus";

/** The shared column tracks of the channel table header and each data row. */
export const CHANNEL_ROW_GRID = "lg:grid-cols-[minmax(0,1.5fr)_minmax(0,0.8fr)_minmax(0,1fr)_10rem]";

/*
 * One channel row of the new table layout.
 *
 * The name is the navigation link; probe, delete and open are sibling buttons
 * rather than controls nested inside an anchor. Everything the old card carried
 * that the row itself no longer has room for - the vendor, source and storage
 * tags, the usage metrics and the routing hint - still appears here, with the
 * metric strip wrapping under the row on a narrow console.
 */
export function ChannelRow({
  channel,
  windowValue,
  busy = false,
  onProbe,
  onToggle,
  onDelete,
}: {
  channel: Channel;
  windowValue?: string;
  busy?: boolean;
  onProbe?: (channel: Channel) => void;
  onToggle?: (channel: Channel, enabled: boolean) => void;
  onDelete?: (channel: Channel) => void;
}) {
  const { t, language } = useI18n();
  const summary: Partial<UsageSummary> = channel.summary || {};
  const planLabel = language === "en" ? channel.plan_name : channel.plan_name_zh || channel.plan_name;
  const link = buildProviderLink(channel.id, windowValue);
  return (
    <div
      data-slot="channel-row"
      className={`grid gap-3 border-b border-border-subtle px-4 py-3 last:border-b-0 hover:bg-accent/30 lg:items-start ${CHANNEL_ROW_GRID}`}
    >
      <div className="grid min-w-0 gap-1.5">
        <div className="flex min-w-0 flex-wrap items-center gap-1.5">
          <Link className="min-w-0 truncate text-sm font-semibold text-foreground hover:underline" to={link}>
            {channel.name || channel.id}
          </Link>
          {planLabel ? <InlineTag tone="accent">{planLabel}</InlineTag> : null}
          {channel.provider_preset && channel.plugin_enabled === false ? (
            <InlineTag tone="danger">{t("providers.pluginDisabled")}</InlineTag>
          ) : null}
        </div>
        <div className="flex flex-wrap items-center gap-1.5">
          <InlineTag tone={channel.source === "bootstrap" ? "gold" : "green"}>{providerSourceLabel(channel.source)}</InlineTag>
          {channel.secret_storage_mode ? (
            <InlineTag tone={channel.secret_storage_mode === "plaintext-local" ? "gold" : "green"}>{channel.secret_storage_mode}</InlineTag>
          ) : null}
          {channel.provider_preset ? <InlineTag>{channel.provider_preset}</InlineTag> : null}
        </div>
        <span className="mono min-w-0 font-mono text-xs break-all text-muted-foreground">{channel.base_url}</span>
      </div>

      <div className="grid min-w-0 gap-0.5 text-xs text-muted-foreground">
        <span className="text-sm font-semibold tabular-nums text-foreground">
          {formatCount(channel.enabled_model_count)} / {formatCount(channel.model_count)}
        </span>
        <span>{t("providers.models")}</span>
        <span className="min-w-0 truncate">{probeAtLabel(channel, (value) => formatDateTime(value), t("providers.neverProbed"))}</span>
      </div>

      <div className="flex min-w-0 flex-wrap items-center gap-2">
        <ChannelStatus channel={channel} />
        <Switch
          checked={Boolean(channel.enabled)}
          onChange={(enabled) => onToggle?.(channel, enabled)}
          disabled={busy}
          label={`${channel.name || channel.id} enabled`}
        />
      </div>

      <div className="flex flex-wrap items-center gap-1 lg:justify-end">
        <Button
          variant="ghost"
          size="sm"
          type="button"
          onClick={() => onProbe?.(channel)}
          title={t("providers.probe")}
          aria-label={t("providers.probe")}
        >
          <Zap size={14} aria-hidden="true" />
          <span>{t("providers.probe")}</span>
        </Button>
        <Button
          variant="default"
          size="icon"
          type="button"
          onClick={() => onDelete?.(channel)}
          disabled={busy}
          title={t("providers.deleteTitle")}
          aria-label={t("providers.deleteConfirm", { name: channel.name || channel.id })}
        >
          <Trash2 size={14} aria-hidden="true" />
        </Button>
        <Button asChild variant="default" size="icon">
          <Link to={link} title={t("channels.openChannel")} aria-label={t("channels.openChannel")}>
            <ArrowUpRight size={14} aria-hidden="true" />
          </Link>
        </Button>
      </div>

      <div className="grid grid-cols-2 gap-2 sm:grid-cols-3 lg:col-span-4 lg:grid-cols-5">
        <MetaMetric
          label={t("overview.models")}
          value={`${formatCount(channel.enabled_model_count)} / ${formatCount(channel.model_count)}`}
        />
        <MetaMetric label={t("overview.requests")} value={formatCount(summary.request_count)} />
        <MetaMetric
          label={t("overview.tokens")}
          value={formatCount(summary.total_tokens)}
          detail={usageCoverageDetail(summary.missing_usage_request, t)}
        />
        <MetaMetric
          label={t("overview.rpm")}
          value={formatCount(summary.current_rpm ?? 0)}
          detail={t("overview.rateAvgDetail", { avg: formatRateAvg(summary.avg_rpm ?? 0) })}
        />
        <MetaMetric
          label={t("overview.tpm")}
          value={formatCount(summary.current_tpm ?? 0)}
          detail={t("overview.rateAvgDetail", { avg: formatRateAvg(summary.avg_tpm ?? 0) })}
        />
      </div>
      <p className="m-0 text-xs leading-relaxed text-muted-foreground lg:col-span-4">
        {!channel.enabled
          ? t("providers.routingDisabled")
          : !channel.enabled_model_count
            ? t("providers.chooseModels")
            : t("providers.routingEnabled")}
      </p>
    </div>
  );
}
