import { InlineTag } from "@/components/patterns/badges";
import { Panel } from "@/components/patterns/panel";
import { Button } from "@/components/ui/button";
import type { Channel } from "@/lib/api/schemas";
import { useI18n } from "@/lib/i18n";

/* Block 3: probe result and the facts that do not belong in the row (3.25). */
export function ChannelAdvanced({ channel, probing, onProbe }: { channel: Channel; probing?: boolean; onProbe?: () => void }) {
  const { t } = useI18n();
  return (
    <Panel
      title={t("providers.advanced")}
      actions={
        <Button variant="primary" className="min-h-11" disabled={probing} onClick={onProbe}>
          {t("providers.testConnection")}
        </Button>
      }
    >
      <div className="flex flex-wrap items-center gap-2">
        <InlineTag>
          {t("providers.source")}: {channel.source}
        </InlineTag>
        <InlineTag>
          {t("providers.protocolFamily")}: {channel.protocol_family}
        </InlineTag>
        <InlineTag>
          {t("providers.secretStorage")}: {channel.secret_storage_mode}
        </InlineTag>
        <InlineTag tone={channel.last_probe_status === "failed" ? "danger" : "default"}>
          {t("providers.lastProbe")}: {channel.last_probe_status || t("providers.notProbed")}
        </InlineTag>
      </div>
      {channel.last_probe_error ? <p className="mt-2 text-xs text-danger-strong">{channel.last_probe_error}</p> : null}
    </Panel>
  );
}
