import { useQueryClient } from "@tanstack/react-query";
import { useConfirm } from "@/components/patterns/confirm-dialog";
import { EmptyState } from "@/components/patterns/empty-state";
import { toast } from "@/components/ui/sonner";
import { apiPaths, deleteJSON, patchJSON, postJSON } from "@/lib/api";
import type { Channel } from "@/lib/api/schemas";
import { useI18n } from "@/lib/i18n";
import { useWriteMutation } from "@/lib/mutations";
import { ChannelRow } from "./ChannelRow";

/*
 * Channels as a table (Task 3.22): name / vendor / models / status / last probe
 * / actions. Probe, enable and delete are row actions here; the detail page
 * keeps the full configuration.
 */
export function ChannelsTable({ items, emptyAction }: { items: readonly Channel[]; emptyAction?: React.ReactNode }) {
  const { t } = useI18n();
  const queryClient = useQueryClient();
  const confirm = useConfirm();

  const refresh = () => {
    void queryClient.invalidateQueries({
      predicate: (query) =>
        query.queryKey[0] === "GET" &&
        ["/api/providers", "/api/channels"].some((prefix) => String(query.queryKey[1] ?? "").startsWith(prefix)),
    });
  };

  const probe = useWriteMutation<Channel, Channel>({
    mutationFn: (channel) => postJSON(apiPaths.providerProbe(channel.id), { enable_discovered: false, detect_provider: true }),
    success: "providers.probeDone",
    error: "providers.probeError",
    onSuccess: refresh,
  });
  const toggle = useWriteMutation<Channel, { channel: Channel; enabled: boolean }>({
    mutationFn: ({ channel, enabled }) => patchJSON(apiPaths.provider(channel.id), { enabled }),
    success: "providers.saved",
    error: "providers.saveFailed",
    onSuccess: refresh,
  });

  const remove = async (channel: Channel) => {
    const ok = await confirm({
      title: t("providers.deleteTitle"),
      description: t("providers.deleteHint"),
      confirmLabel: t("common.delete"),
      tone: "danger",
    });
    if (!ok) return;
    try {
      await deleteJSON(apiPaths.provider(channel.id));
      toast.success(t("providers.deleted"));
      refresh();
    } catch (error) {
      toast.error(error instanceof Error ? error.message : t("providers.saveFailed"));
    }
  };

  if (items.length === 0) {
    return <EmptyState title={t("providers.none")} detail={t("providers.noneDetail")} className="m-5" action={emptyAction} />;
  }
  return (
    <div data-slot="channels-table" className="grid">
      <div className="hidden grid-cols-[1.4fr_1fr_0.7fr_0.9fr_1fr_auto] gap-2 border-b border-border-subtle bg-secondary px-4 py-2 text-label font-medium tracking-[0.04em] text-faint uppercase md:grid">
        <span>{t("providers.name")}</span>
        <span>{t("providers.preset")}</span>
        <span>{t("providers.models")}</span>
        <span>{t("providers.status")}</span>
        <span>{t("providers.lastProbe")}</span>
        <span>{t("common.actions")}</span>
      </div>
      {items.map((channel) => (
        <ChannelRow
          key={channel.id}
          channel={channel}
          onProbe={(item) => probe.mutate(item)}
          onToggle={(item, enabled) => toggle.mutate({ channel: item, enabled })}
          onDelete={(item) => void remove(item)}
        />
      ))}
    </div>
  );
}
