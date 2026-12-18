import { DetailMetaPill, InlineTag } from "@/components/patterns/badges";
import { Panel } from "@/components/patterns/panel";
import type { Channel } from "@/lib/api/schemas";
import { formatDateTime } from "@/lib/format";
import { useI18n } from "@/lib/i18n";

/* Block 1: identity and connection facts (Task 3.25). */
export function ChannelOverview({ channel }: { channel: Channel }) {
  const { t } = useI18n();
  return (
    <Panel title={t("providers.overview")}>
      <div className="flex flex-wrap items-center gap-2">
        <InlineTag tone={channel.enabled ? "green" : "default"}>{channel.enabled ? t("common.enabled") : t("common.disabled")}</InlineTag>
        <InlineTag tone="accent">{channel.provider_preset}</InlineTag>
        <InlineTag>{channel.api_type}</InlineTag>
        {channel.plan ? <InlineTag tone="gold">{channel.plan}</InlineTag> : null}
      </div>
      <div className="mt-3 flex flex-wrap items-center gap-2">
        <DetailMetaPill label={t("providers.baseURL")} value={channel.base_url} mono />
        <DetailMetaPill label={t("providers.priority")} value={channel.priority} />
        <DetailMetaPill label={t("providers.weight")} value={channel.weight} />
        <DetailMetaPill label={t("providers.updatedAt")} value={formatDateTime(channel.updated_at)} />
      </div>
    </Panel>
  );
}
