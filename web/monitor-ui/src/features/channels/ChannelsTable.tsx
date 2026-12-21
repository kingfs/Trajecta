import { type ReactNode, useState } from "react";
import { useConfirm } from "@/components/patterns/confirm-dialog";
import { EmptyState } from "@/components/patterns/empty-state";
import { apiPaths, deleteJSON, patchJSON } from "@/lib/api";
import type { Channel } from "@/lib/api/schemas";
import { useI18n } from "@/lib/i18n";
import { useWriteMutation } from "@/lib/mutations";
import { ChannelProbeDialog } from "./ChannelProbeDialog";
import { ChannelRow } from "./ChannelRow";

/*
 * The channel list as a table: name / vendor / models / status / last probe /
 * actions, with probe, enable and delete as row actions. The row's own metric
 * strip keeps the usage numbers the old cards showed. A probe opens the batch
 * preview dialog so the operator still sees what would be applied before
 * writing anything (the old list probe flow).
 */
export function ChannelsTable({
  items,
  windowValue,
  onRefresh,
  empty,
}: {
  items: readonly Channel[];
  windowValue: string;
  onRefresh: () => void;
  empty?: ReactNode;
}) {
  const { t } = useI18n();
  const confirm = useConfirm();
  const [probing, setProbing] = useState<Channel | null>(null);

  const toggle = useWriteMutation<unknown, { channel: Channel; enabled: boolean }>({
    mutationFn: ({ channel, enabled }) => patchJSON(apiPaths.provider(channel.id), { enabled }),
    error: "common.actionFailed",
    onSuccess: () => onRefresh(),
  });

  const remove = useWriteMutation<unknown, Channel>({
    mutationFn: (channel) => deleteJSON(apiPaths.provider(channel.id)),
    error: "common.actionFailed",
    onSuccess: () => onRefresh(),
  });

  const requestDelete = async (channel: Channel) => {
    const ok = await confirm({
      title: t("providers.deleteConfirm", { name: channel.name || channel.id }),
      tone: "danger",
      confirmLabel: t("providers.deleteTitle"),
    });
    if (!ok) {
      return;
    }
    remove.mutate(channel);
  };

  if (items.length === 0) {
    return <>{empty ?? <EmptyState title={t("providers.none")} detail={t("providers.noneDetail")} className="m-5" />}</>;
  }

  return (
    <div data-slot="channels-table" className="grid">
      <div className="hidden grid-cols-[minmax(27rem,0.2fr)_minmax(7rem,0.12fr)_minmax(12rem,0.14fr)_minmax(14rem,0.14fr)] gap-3 border-b border-border-subtle bg-secondary px-4 py-2 text-label font-medium tracking-[0.04em] text-faint uppercase lg:grid">
        <span>{t("providers.name")}</span>
        <span>{t("providers.models")}</span>
        <span>{t("common.status")}</span>
        <span className="text-right">{t("common.actions")}</span>
      </div>
      {items.map((channel) => {
        const toggling = toggle.isPending && toggle.variables?.channel.id === channel.id;
        const deleting = remove.isPending && remove.variables?.id === channel.id;
        return (
          <ChannelRow
            key={channel.id}
            channel={channel}
            windowValue={windowValue}
            busy={toggling || deleting}
            onProbe={setProbing}
            onToggle={(item, enabled) => toggle.mutate({ channel: item, enabled })}
            onDelete={(item) => {
              void requestDelete(item);
            }}
          />
        );
      })}
      {probing ? <ChannelProbeDialog provider={probing} onClose={() => setProbing(null)} onApplied={onRefresh} /> : null}
    </div>
  );
}
