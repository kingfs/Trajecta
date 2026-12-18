import { useParams } from "react-router-dom";
import { InlineTag } from "@/components/patterns/badges";
import { PageHeader } from "@/components/patterns/page-header";
import { Panel } from "@/components/patterns/panel";
import { SkeletonText } from "@/components/patterns/skeleton";
import { useJSON } from "@/hooks/useJSON";
import { apiPaths, apiURL } from "@/lib/api";
import { type ModelDetail, modelDetailSchema } from "@/lib/api/schemas";
import { useI18n } from "@/lib/i18n";
import { normalizeAnalyticsWindow } from "@/lib/monitor";
import { ModelFacts } from "./ModelFacts";

/* Three blocks instead of one 841-line page (Task 3.28). */
export function ModelDetailPage() {
  const { model = "" } = useParams();
  const { t } = useI18n();
  const detail = useJSON<ModelDetail>(apiURL(apiPaths.model(model), { window: normalizeAnalyticsWindow(undefined) }), [model], {
    schema: modelDetailSchema,
  });
  const channels = detail.data?.channels ?? [];
  const vision = channels.some((channel) => channel.supports_image === true);
  const protocols = Array.from(
    new Set(
      channels.flatMap((channel) =>
        Object.entries(channel.interfaces ?? {})
          .filter(([, supported]) => supported === true)
          .map(([name]) => name),
      ),
    ),
  );
  return (
    <div className="shell shell-detail flex w-full flex-col gap-4 px-6 pt-2 pb-12">
      <PageHeader title={detail.data?.model.display_name || model} />
      {vision ? (
        <div className="flex flex-wrap items-center gap-1.5">
          <InlineTag tone="accent">{t("models.imageBadge")}</InlineTag>
        </div>
      ) : null}
      {detail.loading && !detail.data ? <SkeletonText lines={5} /> : null}
      {detail.data ? (
        <>
          <ModelFacts model={detail.data.model} facts={detail.data.facts} channelCount={detail.data.available_channel_count} />
          <Panel title={t("providers.title")}>
            {channels.length === 0 ? (
              <p className="m-0 text-sm text-muted-foreground">{t("providers.none")}</p>
            ) : (
              <ul className="m-0 flex list-none flex-col gap-1.5 p-0">
                {channels.map((channel) => (
                  <li key={channel.channel_id} className="flex min-w-0 items-center gap-2">
                    <span className="truncate text-sm text-foreground">{channel.channel_name || channel.channel_id}</span>
                    <InlineTag tone={channel.available ? "green" : "default"}>
                      {channel.available ? t("models.available") : t("models.unavailable")}
                    </InlineTag>
                    {channel.supports_image === true ? <InlineTag tone="accent">{t("models.imageBadge")}</InlineTag> : null}
                  </li>
                ))}
              </ul>
            )}
          </Panel>
          <Panel title={t("models.protocols")}>
            <div className="flex flex-wrap gap-1.5">
              {protocols.length ? (
                protocols.map((protocol) => <InlineTag key={protocol}>{protocol}</InlineTag>)
              ) : (
                <span className="text-sm text-muted-foreground">—</span>
              )}
            </div>
          </Panel>
        </>
      ) : null}
    </div>
  );
}
