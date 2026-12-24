import { InlineTag } from "@/components/patterns/badges";
import type { Channel } from "@/lib/api/schemas";
import { useI18n } from "@/lib/i18n";
import { probeStatusLabelKey } from "@/lib/monitor";

/* Enabled state and the last probe result, always with words. */
export function ChannelStatus({ channel }: { channel: Channel }) {
  const { t } = useI18n();
  const probe = channel.last_probe_status ?? "";
  const probeTone = probe === "success" ? "green" : probe === "failed" ? "danger" : "default";
  const probeKey = probeStatusLabelKey(probe);
  return (
    <div className="flex min-w-0 flex-wrap items-center gap-1.5">
      <InlineTag tone={channel.enabled ? "green" : "default"}>{channel.enabled ? t("common.enabled") : t("common.disabled")}</InlineTag>
      {probe ? <InlineTag tone={probeTone}>{probeKey ? t(probeKey) : probe}</InlineTag> : null}
    </div>
  );
}

/** A zero/absent timestamp is "never probed", not 0001-01-01. */
export function probeAtLabel(channel: Channel, format: (value: string) => string, never: string): string {
  const value = channel.last_probe_at ?? "";
  if (!value || value.startsWith("0001-")) {
    return never;
  }
  return format(value);
}
