import { useState } from "react";
import { InlineTag } from "@/components/patterns/badges";
import { Panel } from "@/components/patterns/panel";
import { Button } from "@/components/ui/button";
import type { ModelFacts as ModelFactsData, ModelListItem } from "@/lib/api/schemas";
import { useI18n } from "@/lib/i18n";
import { formatTokenCount } from "@/lib/monitor";

/*
 * The facts card (Task 3.28): catalogue facts and the Argus description live
 * here, not in the inventory list. The description collapses to a few lines
 * and expands on demand; the channel count appears once, on the channels card.
 */
export function ModelFacts({ model, facts, channelCount }: { model: ModelListItem; facts?: ModelFactsData; channelCount: number }) {
  const { t } = useI18n();
  const [expanded, setExpanded] = useState(false);
  const description = facts?.description_cn || facts?.description || facts?.summary || "";
  return (
    <Panel title={t("models.facts")}>
      <div className="flex flex-wrap items-center gap-2">
        <InlineTag tone="accent">{model.model}</InlineTag>
        {facts?.provider ? <InlineTag>{facts.provider}</InlineTag> : null}
        {facts?.family ? <InlineTag>{facts.family}</InlineTag> : null}
        {channelCount > 0 ? <InlineTag tone="green">{t("models.channelsCount", { count: channelCount })}</InlineTag> : null}
      </div>
      <dl className="mt-3 grid grid-cols-2 gap-2 text-xs md:grid-cols-4">
        <div>
          <dt className="text-faint">{t("models.context")}</dt>
          <dd className="m-0 tabular-nums text-foreground">{facts?.context_length ? formatTokenCount(facts.context_length) : "—"}</dd>
        </div>
        <div>
          <dt className="text-faint">{t("models.maxOutput")}</dt>
          <dd className="m-0 tabular-nums text-foreground">{facts?.max_output ? formatTokenCount(facts.max_output) : "—"}</dd>
        </div>
        <div>
          <dt className="text-faint">{t("models.protocols")}</dt>
          <dd className="m-0 text-foreground">{(facts?.capabilities ?? []).slice(0, 3).join(" · ") || "—"}</dd>
        </div>
        <div>
          <dt className="text-faint">{t("models.available")}</dt>
          <dd className="m-0 text-foreground">
            {model.enabled_channel_count}/{model.channel_count}
          </dd>
        </div>
      </dl>
      {description ? (
        <div className="mt-3">
          <p className={`m-0 text-sm leading-relaxed text-muted-foreground ${expanded ? "" : "line-clamp-3"}`}>{description}</p>
          <Button variant="ghost" size="sm" className="mt-1 px-0" onClick={() => setExpanded((value) => !value)}>
            {expanded ? t("overview.showLess") : t("overview.showAll")}
          </Button>
        </div>
      ) : null}
    </Panel>
  );
}
