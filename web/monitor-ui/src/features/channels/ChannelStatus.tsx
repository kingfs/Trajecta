import { CircleCheck, CircleX } from "lucide-react";
import { InlineTag } from "@/components/patterns/badges";
import type { Channel } from "@/lib/api/schemas";
import { useI18n } from "@/lib/i18n";

/*
 * Enabled state as one mutually exclusive badge, with an icon and a word so
 * the colour is not the only carrier. Green means "enabled" and nothing else
 * in the row; the disabled state stays neutral instead of borrowing the error
 * hue. The last probe verdict is a separate chip in the row's status column,
 * so the same state is never said twice with two different colours.
 */
export function ChannelStatus({ channel }: { channel: Channel }) {
  const { t } = useI18n();
  const enabled = Boolean(channel.enabled);
  return (
    <InlineTag
      tone={enabled ? "green" : "default"}
      className={enabled ? undefined : "border-border-subtle bg-secondary text-muted-foreground"}
    >
      {enabled ? <CircleCheck className="size-3" aria-hidden="true" /> : <CircleX className="size-3" aria-hidden="true" />}
      {enabled ? t("common.enabled") : t("common.disabled")}
    </InlineTag>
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
