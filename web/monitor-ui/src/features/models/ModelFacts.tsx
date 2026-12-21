import { ExternalLink } from "lucide-react";
import { useState } from "react";
import { DetailMetaPill, InlineTag } from "@/components/patterns/badges";
import { Panel } from "@/components/patterns/panel";
import { Button } from "@/components/ui/button";
import type { ModelFacts as ModelFactsData, ModelListItem } from "@/lib/api/schemas";
import { useI18n } from "@/lib/i18n";
import { modelCapabilityChips, modelContextWindow, modelDescription, modelMaxOutput, safeExternalURL } from "@/lib/modelFacts";
import { formatCount, formatTokenCount } from "@/lib/monitor";
import type { ModelChannel } from "./types";

/*
 * The detail page's facts card (new console layout): catalogue identity,
 * description, numeric facts and capabilities in one panel, with the long
 * description collapsed to three lines and expandable on demand.
 *
 * It carries everything the old `ModelFactsCard` showed - provider eyebrow,
 * model code, canonical catalogue id, website / model card links, language
 * aware description, context and max output (falling back to the channel rows),
 * family and series, capability chips, tags, the catalogue match state and the
 * unmatched explanation - so the layout change does not drop a single field.
 */
const LABEL = "text-label font-semibold uppercase tracking-[0.08em] text-faint";
const MUTED = "text-xs leading-relaxed text-muted-foreground";
const PANEL_TITLE = "m-0 text-base font-semibold text-foreground";

export function ModelFacts({
  model,
  modelItem,
  facts,
  channels,
  language,
}: {
  model: string;
  modelItem?: ModelListItem;
  facts: ModelFactsData | null;
  channels: ModelChannel[];
  language: string;
}) {
  const { t } = useI18n();
  const [expanded, setExpanded] = useState(false);
  const description = modelDescription(facts, language);
  const contextWindow = modelContextWindow(facts, channels);
  const maxOutput = modelMaxOutput(facts, channels);
  const capabilities = modelCapabilityChips(facts, t);
  const officialURL = safeExternalURL(facts?.official_url);
  const modelCardURL = safeExternalURL(facts?.model_card_url);
  const availableChannels = channels.filter((channel) => channel.available).length;
  const totalChannels = modelItem?.channel_count ?? channels.length;
  return (
    <Panel
      title={<h2 className={PANEL_TITLE}>{t("models.facts")}</h2>}
      actions={
        facts ? (
          <InlineTag tone="green">{t("models.factsMatched")}</InlineTag>
        ) : (
          <InlineTag tone="gold">{t("models.factsUnmatched")}</InlineTag>
        )
      }
    >
      <div className="model-facts-head flex min-w-0 flex-wrap items-start justify-between gap-4">
        <div className="model-facts-identity grid min-w-0 gap-1">
          {facts?.provider ? <p className={`eyebrow m-0 ${LABEL}`}>{facts.provider}</p> : null}
          <code className="font-mono text-xs [overflow-wrap:anywhere] text-faint" title={model}>
            {model}
          </code>
          {facts?.id && facts.id !== model ? (
            <span className={`trace-subline ${MUTED}`}>{t("models.factsCanonical", { id: facts.id })}</span>
          ) : null}
        </div>
        <div className="model-facts-links flex flex-wrap gap-3">
          {officialURL ? (
            <a
              className="model-facts-link inline-flex items-center gap-1 text-xs text-brand no-underline hover:underline"
              href={officialURL}
              target="_blank"
              rel="noreferrer"
            >
              <ExternalLink size={13} aria-hidden="true" />
              {t("models.squareOfficial")}
            </a>
          ) : null}
          {modelCardURL ? (
            <a
              className="model-facts-link inline-flex items-center gap-1 text-xs text-brand no-underline hover:underline"
              href={modelCardURL}
              target="_blank"
              rel="noreferrer"
            >
              <ExternalLink size={13} aria-hidden="true" />
              {t("models.squareModelCard")}
            </a>
          ) : null}
        </div>
      </div>
      {description ? (
        <div className="model-facts-description-block">
          <p className={`model-facts-description m-0 text-sm leading-relaxed text-muted-foreground ${expanded ? "" : "line-clamp-3"}`}>
            {description}
          </p>
          <Button variant="ghost" size="sm" className="mt-1 px-0" onClick={() => setExpanded((value) => !value)}>
            {expanded ? t("common.showLess") : t("common.showAll")}
          </Button>
        </div>
      ) : (
        <p className="model-facts-description model-facts-description-empty m-0 text-sm leading-relaxed text-faint">
          {t("models.factsNoDescription")}
        </p>
      )}
      <div className="model-facts-metrics flex flex-wrap gap-2">
        <DetailMetaPill
          label={t("models.squareContext")}
          value={contextWindow ? formatTokenCount(contextWindow) : t("models.squareUnknown")}
        />
        <DetailMetaPill label={t("models.squareMaxOutput")} value={maxOutput ? formatTokenCount(maxOutput) : t("models.squareUnknown")} />
        {facts?.family ? <DetailMetaPill label={t("models.factsFamily")} value={facts.family} /> : null}
        {facts?.series && facts.series.toLowerCase() !== String(facts.family || "").toLowerCase() ? (
          <DetailMetaPill label={t("models.factsSeries")} value={facts.series} />
        ) : null}
        <DetailMetaPill label={t("models.available")} value={`${formatCount(availableChannels)}/${formatCount(totalChannels)}`} />
      </div>
      {capabilities.length ? (
        <div className="model-facts-chips flex flex-wrap items-center gap-1.5">
          {capabilities.map((chip: string) => (
            <InlineTag key={chip} tone="default">
              {chip}
            </InlineTag>
          ))}
        </div>
      ) : null}
      {facts?.tags?.length ? (
        <div className="model-facts-tags flex flex-wrap items-center gap-1.5">
          {facts.tags.slice(0, 16).map((tag) => (
            <span className="text-xs text-faint before:mr-px before:content-['#']" key={tag}>
              {tag}
            </span>
          ))}
        </div>
      ) : null}
      {!facts ? <p className={`trace-subline m-0 ${MUTED}`}>{t("models.factsUnmatchedDetail")}</p> : null}
    </Panel>
  );
}
