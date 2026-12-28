import { ArrowUpRight, Trash2, Zap } from "lucide-react";
import { Link } from "react-router-dom";
import { InlineTag } from "@/components/patterns/badges";
import { Switch } from "@/components/patterns/switch-control";
import { Button } from "@/components/ui/button";
import type { Channel } from "@/lib/api/schemas";
import { useI18n } from "@/lib/i18n";
import { buildProviderLink, formatCount, formatDateTime, probeStatusLabelKey } from "@/lib/monitor";
import { providerSourceLabel, secretStorageLabel } from "./ChannelHelpers";
import { ChannelStatus, probeAtLabel } from "./ChannelStatus";

/** The shared column tracks of the channel table header and each data row. */
/*
 * The name takes what is left; the two reading columns are fixed, so the gap
 * between them is the name's spare width rather than a hole in the middle of
 * the row. A numeric column is right aligned in both the header and the row.
 *
 * There is no status column: the enabled state is on the name line beside the
 * switch, and the probe result belongs to the model column's second line. A
 * column of its own was empty for every channel that had not been probed yet.
 */
export const CHANNEL_ROW_GRID = "lg:grid-cols-[minmax(0,1fr)_13rem_12.5rem]";

/*
 * One channel row of the table layout.
 *
 * The identity cell is a fixed three-line stack: (1) name, enable switch and
 * the one enabled/disabled badge, (2) base URL, (3) the attribute chips in a
 * container of their own. Putting the switch and state beside the name answers
 * "which channel, is it on" on the first line, and keeping the chips out of the
 * name flow stops their left edge from drifting with the name length. Enabled
 * state and plugin state are different facts, so the plugin warning sits on
 * the attribute line instead of competing with the switch.
 *
 * The name is the navigation link; probe, delete and open are sibling buttons
 * rather than controls nested inside an anchor. Usage lives on the separate
 * usage tab, which keeps the row compact.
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
  const planLabel = language === "en" ? channel.plan_name : channel.plan_name_zh || channel.plan_name;
  const link = buildProviderLink(channel.id, windowValue);
  const name = channel.name || channel.id;
  const probe = channel.last_probe_status ?? "";
  const probeKey = probeStatusLabelKey(probe);
  return (
    <div
      data-slot="channel-row"
      className={`grid gap-3 border-b border-border-subtle px-4 py-3 last:border-b-0 hover:bg-accent/30 lg:items-center ${CHANNEL_ROW_GRID}`}
    >
      <div className="grid min-w-0 gap-1">
        <div className="flex min-w-0 items-center gap-2">
          <Link
            className="inline-flex min-h-7 min-w-0 items-center text-base font-semibold text-foreground hover:underline"
            to={link}
            title={name}
          >
            <span className="min-w-0 truncate">{name}</span>
          </Link>
          <Switch
            checked={Boolean(channel.enabled)}
            onChange={(enabled) => onToggle?.(channel, enabled)}
            disabled={busy}
            label={`${name} enabled`}
          />
          <ChannelStatus channel={channel} />
        </div>
        <span title={channel.base_url} className="mono min-w-0 truncate font-mono text-sm text-muted-foreground">
          {channel.base_url}
        </span>
        <div className="flex min-w-0 flex-wrap items-center gap-1.5">
          {channel.provider_preset ? (
            <InlineTag tone="default" className="border-border-subtle bg-secondary text-muted-foreground">
              {channel.provider_preset}
            </InlineTag>
          ) : null}
          {planLabel ? (
            <InlineTag tone="default" className="border-border-subtle bg-secondary text-muted-foreground">
              {planLabel}
            </InlineTag>
          ) : null}
          {channel.secret_storage_mode ? (
            <InlineTag tone="default" className="border-border-subtle bg-secondary text-muted-foreground">
              {secretStorageLabel(channel.secret_storage_mode)}
            </InlineTag>
          ) : null}
          <InlineTag tone="default" className="border-border-subtle bg-secondary text-muted-foreground">
            {providerSourceLabel(channel.source)}
          </InlineTag>
          {channel.provider_preset && channel.plugin_enabled === false ? (
            <>
              <InlineTag tone="gold" className="border-warning-border">
                {t("providers.pluginDisabled")}
              </InlineTag>
              <Link
                className="inline-flex min-h-7 items-center text-xs font-medium text-brand underline-offset-2 hover:underline"
                to="/plugins"
              >
                {t("providers.catalogNoPluginsLink")}
              </Link>
            </>
          ) : null}
        </div>
      </div>

      <div className="grid min-w-0 gap-0.5 text-xs text-muted-foreground lg:justify-items-end lg:text-right">
        <span
          className="text-sm font-semibold tabular-nums text-foreground"
          title={t("providers.modelsEnabledTitle", {
            enabled: formatCount(channel.enabled_model_count),
            total: formatCount(channel.model_count),
          })}
        >
          {t("providers.modelsEnabled", {
            enabled: formatCount(channel.enabled_model_count),
            total: formatCount(channel.model_count),
          })}
        </span>
        <span className="flex min-w-0 items-center gap-1.5">
          <span className="min-w-0 truncate">{probeAtLabel(channel, (value) => formatDateTime(value), t("providers.neverProbed"))}</span>
          {probe ? (
            <InlineTag
              tone={probe === "failed" ? "danger" : "default"}
              className={probe === "failed" ? undefined : "border-border-subtle bg-secondary text-muted-foreground"}
            >
              {probeKey ? t(probeKey) : probe}
            </InlineTag>
          ) : null}
        </span>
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
    </div>
  );
}
