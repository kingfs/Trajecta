import { useState } from "react";
import { useParams } from "react-router-dom";
import { PageHeader } from "@/components/patterns/page-header";
import { SkeletonText } from "@/components/patterns/skeleton";
import { useJSON } from "@/hooks/useJSON";
import { apiPaths, apiURL, postJSON } from "@/lib/api";
import { type Channel, channelSchema } from "@/lib/api/schemas";
import { useI18n } from "@/lib/i18n";
import { useWriteMutation } from "@/lib/mutations";
import { ChannelAdvanced } from "./ChannelAdvanced";
import { ChannelModels } from "./ChannelModels";
import { ChannelOverview } from "./ChannelOverview";

/* The rewritten channel detail: three blocks instead of one 1,800-line file (3.25). */
export function ChannelDetailPage() {
  const { channelID = "" } = useParams();
  const { t } = useI18n();
  const [windowValue] = useState("7d");
  const channel = useJSON<Channel>(apiURL(apiPaths.provider(channelID), { window: windowValue }), [channelID, windowValue], {
    schema: channelSchema,
  });
  const probe = useWriteMutation<unknown, void>({
    mutationFn: () => postJSON(apiPaths.providerProbe(channelID), { enable_discovered: false, detect_provider: true }),
    success: "providers.probeDone",
    error: "providers.probeError",
  });
  return (
    <div className="shell shell-detail flex w-full flex-col gap-4 px-6 pt-2 pb-12">
      <PageHeader title={channel.data?.name || channelID || t("providers.title")} />
      {channel.loading && !channel.data ? <SkeletonText lines={6} /> : null}
      {channel.data ? (
        <>
          <ChannelOverview channel={channel.data} />
          <ChannelModels channel={channel.data} />
          <ChannelAdvanced channel={channel.data} probing={probe.isPending} onProbe={() => probe.mutate()} />
        </>
      ) : null}
    </div>
  );
}
