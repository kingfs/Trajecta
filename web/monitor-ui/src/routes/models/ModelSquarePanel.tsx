import { ArrowUpRight, ExternalLink } from "lucide-react";
import { type FormEvent, useEffect, useId, useMemo, useState } from "react";
import { Link, useSearchParams } from "react-router-dom";
import { InlineTag } from "@/components/patterns/badges";
import { DataPagination as Pager } from "@/components/patterns/data-pagination";
import { CollapsibleCard } from "@/components/patterns/display";
import { EmptyState } from "@/components/patterns/empty-state";
import { Stat, StatStrip } from "@/components/patterns/stat-strip";
import { Button } from "@/components/ui/button";
import { Card } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { SegmentedControl, SegmentedControlItem } from "@/components/ui/segmented-control";
import { useJSON } from "@/hooks/useJSON";
import { apiPaths, apiURL } from "@/lib/api";
import { type ModelSquare, type ModelSquareChannel, type ModelSquareItem, modelSquareSchema } from "@/lib/api/schemas";
import { useI18n } from "@/lib/i18n";
import {
  modelCapabilityChips,
  modelContextWindow,
  modelDescription,
  modelDisplayName,
  modelMaxOutput,
  safeExternalURL,
} from "@/lib/modelFacts";
import { buildModelLink, formatCount, formatTokenCount, normalizeAnalyticsWindow, setOrDeleteParam } from "@/lib/monitor";
import { ModelAliasesPanel } from "../RoutingPage";

const PAGE_SIZE = 24;

/*
 * The new visual system for the catalogue, written as utilities so the panel
 * keeps its shape once the legacy sheet is gone. Every legacy class token stays
 * on its element - `panel-head`, `filter-bar`, `model-square-grid`,
 * `model-square-card`, `trace-tag-group` - because the smoke suite queries them
 * and the sibling model panels share the same strings.
 *
 * The card is a flex column so the footers line up when descriptions differ,
 * and the grid sizes by a readable card width rather than a fixed column count,
 * which is what keeps two cards on a laptop and one on a phone.
 */
const PANEL = "overflow-hidden rounded-xl p-0 shadow-[0_1px_2px_rgba(0,0,0,0.04)]";
const PANEL_HEAD = "mb-0 flex flex-wrap items-start justify-between gap-3 border-b border-border-subtle px-5 py-4";
const PANEL_TITLE = "m-0 text-base font-semibold text-foreground";
const MUTED = "text-xs leading-relaxed text-muted-foreground";
const TAG_ROW = "flex flex-wrap items-center gap-1.5";
const FILTER_BAR = "filter-bar mb-0 flex flex-wrap items-end gap-3 p-5";
const SQUARE_GRID = "model-square-grid grid grid-cols-[repeat(auto-fill,minmax(min(100%,340px),1fr))] items-stretch gap-4";
const SQUARE_CARD =
  "model-square-card flex min-w-0 flex-col overflow-hidden rounded-xl border border-border-subtle bg-card transition-[border-color,transform] hover:-translate-y-px hover:border-border-strong";
const SQUARE_CARD_DIM = "opacity-[0.84]";
const SQUARE_MAIN =
  "model-square-main flex min-w-0 flex-1 flex-col gap-3 p-5 text-inherit no-underline focus-visible:outline-2 focus-visible:outline-offset-[-2px] focus-visible:outline-brand";
const SQUARE_HEAD = "model-square-head flex min-w-0 flex-wrap items-start justify-between gap-3";
const SQUARE_IDENTITY = "model-square-identity grid min-w-0 gap-1";
const SQUARE_PROVIDER = "model-square-provider text-[11px] font-semibold uppercase tracking-[0.08em] text-faint";
const SQUARE_TITLE = "m-0 text-lg font-semibold leading-[1.2] [overflow-wrap:anywhere] text-foreground";
const SQUARE_TAGS = "trace-tag-group flex flex-wrap items-center gap-1.5";
const SQUARE_DESCRIPTION = "model-square-description m-0 line-clamp-3 text-sm leading-relaxed text-muted-foreground";
const SQUARE_DESCRIPTION_EMPTY =
  "model-square-description model-square-description-empty m-0 line-clamp-3 text-sm leading-relaxed text-faint italic";
const SQUARE_RELATIONS = "model-square-relations flex flex-wrap gap-2 text-xs text-faint";
const SQUARE_METRICS = "model-square-metrics grid grid-cols-3 gap-2";
const SQUARE_METRIC = "model-square-metric grid min-w-0 gap-0.5 rounded-md border border-border-subtle bg-secondary px-2.5 py-2";
const SQUARE_CHIPS = "m-0 flex min-w-0 flex-wrap items-center gap-1.5 border-0 p-0";
const SQUARE_CHANNELS =
  "m-0 flex min-w-0 flex-wrap items-center gap-1.5 border-x-0 border-b-0 border-t border-dashed border-border-subtle p-0 pt-2";
const SQUARE_CHANNEL_BASE =
  "model-square-channel inline-flex max-w-full items-center gap-1.5 overflow-hidden rounded-pill border bg-secondary px-2 py-0.5 text-[11px] text-ellipsis whitespace-nowrap";
const SQUARE_CHANNEL = `${SQUARE_CHANNEL_BASE} border-border-subtle text-muted-foreground`;
const SQUARE_CHANNEL_ON = `${SQUARE_CHANNEL_BASE} model-square-channel-on border-success-border text-foreground`;
const SQUARE_CHANNEL_DOT = "model-square-channel-dot size-1.5 shrink-0 rounded-full";
const SQUARE_FOOTER =
  "model-square-footer flex flex-wrap items-center justify-between gap-2 border-t border-border-subtle bg-secondary px-5 py-2.5";
const SQUARE_LINKS = "model-square-links flex min-w-0 flex-wrap items-center gap-3";
const SQUARE_LINK =
  "model-square-link inline-flex items-center gap-1 text-xs text-muted-foreground no-underline hover:text-foreground hover:underline";
const SQUARE_DETAIL_LINK =
  "model-square-detail-link inline-flex items-center gap-1 whitespace-nowrap text-xs text-brand no-underline hover:text-brand-hover hover:underline";
const SQUARE_UNMATCHED = "model-square-unmatched text-xs text-faint";

type Translate = (key: string, values?: Record<string, unknown>) => string;

/**
 * The model square: what this installation can route right now.
 *
 * One card per model name, listing every channel that declares it. The card is
 * enriched from Argus (the static catalogue compiled into the server) when the
 * name resolves, which is what supplies the provider, description,
 * capabilities and the link an operator follows to read the vendor's own page.
 *
 * Usage is deliberately absent here. A model with no traffic is exactly the
 * case this page exists for, so ranking cards by requests would bury it; the
 * sibling 实时统计 tab owns those numbers.
 */
export function ModelSquarePanel() {
  const { t } = useI18n();
  const [searchParams, setSearchParams] = useSearchParams();
  const scope: "all" | "enabled" = searchParams.get("scope") === "all" ? "all" : "enabled";
  // The square and the usage tab are two lists on one page. They deliberately
  // do not share `q`/`page`: the square searches catalogue fields (provider,
  // description) that the usage list does not, and a search typed there used to
  // leave the usage tab empty after a switch. `square_*` keeps each tab's
  // filter and page its own.
  const queryValue = searchParams.get("square_q") || "";
  const windowValue = normalizeAnalyticsWindow(searchParams.get("window") ?? undefined);
  const page = Math.max(1, Number.parseInt(searchParams.get("square_page") || "1", 10) || 1);
  const [queryDraft, setQueryDraft] = useState(queryValue);

  const params = new URLSearchParams();
  if (scope === "all") {
    params.set("scope", "all");
  }
  if (queryValue) {
    params.set("square_q", queryValue);
  }
  const square = useJSON<ModelSquare>(apiURL(apiPaths.modelSquare, params), [scope, queryValue], { schema: modelSquareSchema });
  const items = square.data?.items ?? [];
  const summary = square.data?.summary;
  const totalPages = Math.max(1, Math.ceil(items.length / PAGE_SIZE));
  const currentPage = Math.min(page, totalPages);
  const pageItems = useMemo(() => items.slice((currentPage - 1) * PAGE_SIZE, currentPage * PAGE_SIZE), [items, currentPage]);

  useEffect(() => {
    setQueryDraft(queryValue);
  }, [queryValue]);

  useEffect(() => {
    if (!square.data || page <= totalPages) {
      return;
    }
    const next = new URLSearchParams(searchParams);
    if (totalPages <= 1) {
      next.delete("square_page");
    } else {
      next.set("square_page", String(totalPages));
    }
    setSearchParams(next, { replace: true });
  }, [square.data, page, totalPages, searchParams, setSearchParams]);

  const applySearch = (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    const next = new URLSearchParams(searchParams);
    setOrDeleteParam(next, "square_q", queryDraft);
    next.delete("square_page");
    setSearchParams(next);
  };

  const selectScope = (nextScope: string) => {
    const next = new URLSearchParams(searchParams);
    setOrDeleteParam(next, "scope", nextScope === "all" ? "all" : "");
    next.delete("square_page");
    setSearchParams(next);
  };

  return (
    <>
      <StatStrip className="mb-0" aria-label={t("models.squareStatsLabel")}>
        <Stat label={t("models.squareStatsModels")} value={formatCount(summary?.models ?? 0)} />
        <Stat
          label={t("models.squareStatsAvailable")}
          value={formatCount(summary?.available ?? 0)}
          tone={summary?.available ? "success" : "default"}
        />
        <Stat label={t("models.squareStatsChannels")} value={formatCount(summary?.channels ?? 0)} />
        <Stat
          label={t("models.squareStatsMatched")}
          value={formatCount(summary?.matched ?? 0)}
          detail={t("models.squareStatsMatchedDetail")}
        />
      </StatStrip>

      <Card as="section" className={PANEL}>
        <div className={`panel-head ${PANEL_HEAD}`}>
          <div className="min-w-0">
            <h2 className={PANEL_TITLE}>{t("models.squareCatalogTitle")}</h2>
            <p className={`trace-subline mt-1 ${MUTED}`}>{t("models.squareSubtitle")}</p>
          </div>
          <div className={`panel-head-actions ${TAG_ROW}`}>
            <Pager page={currentPage} totalPages={totalPages} onChange={(nextPage) => setPage(searchParams, setSearchParams, nextPage)} />
          </div>
        </div>
        <form className={FILTER_BAR} onSubmit={applySearch}>
          <Input
            className="min-w-[260px]"
            type="search"
            value={queryDraft}
            onChange={(event) => setQueryDraft(event.target.value)}
            placeholder={t("models.squareSearch")}
          />
          <SegmentedControl value={scope} onValueChange={selectScope} aria-label={t("models.squareScope")}>
            <SegmentedControlItem value="enabled" active={scope === "enabled"}>
              {t("models.squareScopeEnabled")}
            </SegmentedControlItem>
            <SegmentedControlItem value="all" active={scope === "all"}>
              {t("models.squareScopeAll")}
            </SegmentedControlItem>
          </SegmentedControl>
          <Button variant="ghost" type="submit">
            {t("common.apply")}
          </Button>
          <Button
            variant="ghost"
            type="button"
            onClick={() => {
              setQueryDraft("");
              const next = new URLSearchParams(searchParams);
              next.delete("square_q");
              next.delete("square_page");
              setSearchParams(next);
            }}
          >
            {t("common.reset")}
          </Button>
        </form>
      </Card>

      {square.error ? <EmptyState title={t("models.squareLoadError")} detail={square.error} tone="danger" /> : null}
      {square.loading && !square.data ? <EmptyState title={t("models.squareLoading")} detail={t("models.squareLoadingDetail")} /> : null}

      {square.data ? (
        pageItems.length ? (
          <section className={SQUARE_GRID} aria-label={t("models.squareCatalogTitle")}>
            {pageItems.map((item) => (
              <ModelSquareCard key={item.model} item={item} windowValue={windowValue} />
            ))}
          </section>
        ) : (
          <EmptyState
            title={queryValue ? t("models.squareNoMatch") : t("models.squareEmpty")}
            detail={queryValue ? t("models.squareNoMatchDetail") : t("models.squareEmptyDetail")}
          />
        )
      ) : null}

      {/* The alias table is a model-resolution fact and lives with the model
          catalogue. It stays collapsed because most visits are about "what can
          I call", and the panel only mounts when it is opened. */}
      <CollapsibleCard title={t("routing.modelAliases")} subtitle={t("routing.modelResolution")} defaultOpen={false}>
        <ModelAliasesPanel />
      </CollapsibleCard>
    </>
  );
}

function setPage(searchParams: URLSearchParams, setSearchParams: ReturnType<typeof useSearchParams>[1], nextPage: number) {
  const next = new URLSearchParams(searchParams);
  if (nextPage <= 1) {
    next.delete("square_page");
  } else {
    next.set("square_page", String(nextPage));
  }
  setSearchParams(next);
}

function ModelSquareCard({ item, windowValue }: { item: ModelSquareItem; windowValue: string }) {
  const { language, t } = useI18n();
  const titleID = useId();
  const facts = item.facts ?? null;
  const channels = item.channels ?? [];
  const protocols = Array.isArray(item.protocols) ? item.protocols : [];
  const title = modelDisplayName(item, facts);
  const description = modelDescription(facts, language);
  const contextWindow = modelContextWindow(facts, channels);
  const maxOutput = modelMaxOutput(facts, channels);
  const capabilities = modelCapabilityChips(facts, t);
  const providers = providerCount(channels);
  const officialURL = safeExternalURL(facts?.official_url);
  const modelCardURL = safeExternalURL(facts?.model_card_url);
  // The series and the configured display name are both shown only when they
  // add a distinction: repeating the card title as a "series" chip is noise.
  const relations: string[] = [];
  for (const relation of [facts?.series || facts?.family, item.display_name]) {
    const value = String(relation || "").trim();
    if (!value || value.toLowerCase() === String(title).toLowerCase() || value.toLowerCase() === item.model.toLowerCase()) {
      continue;
    }
    if (!relations.some((existing) => existing.toLowerCase() === value.toLowerCase())) {
      relations.push(value);
    }
  }
  const detailLink = buildModelLink(item.model, windowValue);
  return (
    <article className={item.available ? SQUARE_CARD : `${SQUARE_CARD} model-square-card-unavailable ${SQUARE_CARD_DIM}`}>
      <Link className={SQUARE_MAIN} to={detailLink} aria-labelledby={titleID}>
        <header className={SQUARE_HEAD}>
          <div className={SQUARE_IDENTITY}>
            <span className={SQUARE_PROVIDER}>{facts?.provider || channelProviderLabel(channels, t)}</span>
            <h2 className={SQUARE_TITLE} id={titleID}>
              {title}
            </h2>
            <code className="font-mono text-xs [overflow-wrap:anywhere] text-faint" title={item.model}>
              {item.model}
            </code>
          </div>
          <div className={SQUARE_TAGS}>
            <InlineTag tone={item.available ? "green" : "default"}>
              {item.available ? t("models.squareAvailable") : t("models.squareUnavailable")}
            </InlineTag>
            <InlineTag tone="accent">{t("models.squareChannelCount", { count: formatCount(channels.length) })}</InlineTag>
          </div>
        </header>

        <p className={description ? SQUARE_DESCRIPTION : SQUARE_DESCRIPTION_EMPTY}>{description || t("models.squareNoDescription")}</p>

        {relations.length ? (
          <div className={SQUARE_RELATIONS}>
            {relations.map((relation) => (
              <span key={relation}>{relation}</span>
            ))}
          </div>
        ) : null}

        <div className={SQUARE_METRICS}>
          <SquareMetric
            label={t("models.squareContext")}
            value={contextWindow ? formatTokenCount(contextWindow) : t("models.squareUnknown")}
          />
          <SquareMetric label={t("models.squareMaxOutput")} value={maxOutput ? formatTokenCount(maxOutput) : t("models.squareUnknown")} />
          <SquareMetric label={t("models.squareProviders")} value={providers ? formatCount(providers) : t("models.squareUnknown")} />
        </div>

        {protocols.length ? (
          <fieldset className={`model-square-capabilities ${SQUARE_CHIPS}`} aria-label={t("models.squareProtocols")}>
            {protocols.map((protocol) => (
              <InlineTag key={protocol} tone="accent">
                {protocol}
              </InlineTag>
            ))}
          </fieldset>
        ) : null}

        {capabilities.length ? (
          <fieldset className={`model-square-capabilities ${SQUARE_CHIPS}`} aria-label={t("models.squareCapabilities")}>
            {capabilities.map((chip: string) => (
              <InlineTag key={chip} tone="default">
                {chip}
              </InlineTag>
            ))}
          </fieldset>
        ) : null}

        <fieldset className={`model-square-channels ${SQUARE_CHANNELS}`} aria-label={t("models.squareChannelSupport")}>
          {channels.map((channel) => (
            <span
              key={channel.channel_id}
              className={channel.available ? `${SQUARE_CHANNEL} ${SQUARE_CHANNEL_ON}` : SQUARE_CHANNEL}
              title={channelTitle(channel, item.model, t)}
            >
              <span className={`${SQUARE_CHANNEL_DOT} ${channel.available ? "bg-success-solid" : "bg-faint"}`} aria-hidden="true" />
              {channel.channel_name || channel.channel_id}
            </span>
          ))}
        </fieldset>
      </Link>

      <footer className={SQUARE_FOOTER}>
        <div className={SQUARE_LINKS}>
          {officialURL ? (
            <a className={SQUARE_LINK} href={officialURL} target="_blank" rel="noreferrer">
              <ExternalLink size={13} aria-hidden="true" />
              {t("models.squareOfficial")}
            </a>
          ) : null}
          {modelCardURL ? (
            <a className={SQUARE_LINK} href={modelCardURL} target="_blank" rel="noreferrer">
              <ExternalLink size={13} aria-hidden="true" />
              {t("models.squareModelCard")}
            </a>
          ) : null}
          {!facts ? <span className={SQUARE_UNMATCHED}>{t("models.squareUnmatched")}</span> : null}
        </div>
        <Link className={SQUARE_DETAIL_LINK} to={detailLink}>
          {t("models.squareDetail")}
          <ArrowUpRight size={13} aria-hidden="true" />
        </Link>
      </footer>
    </article>
  );
}

function SquareMetric({ label, value }: { label: string; value: string }) {
  return (
    <span className={SQUARE_METRIC}>
      <span className="text-[11px] leading-[1.4] text-faint">{label}</span>
      <strong className="text-sm font-semibold tabular-nums text-foreground">{value}</strong>
    </span>
  );
}

function channelProviderLabel(channels: ModelSquareChannel[], t: Translate) {
  const preset = channels.find((channel) => channel.provider_preset)?.provider_preset;
  return preset || t("models.squareConfigured");
}

function channelTitle(channel: ModelSquareChannel, model: string, t: Translate) {
  const name = channel.channel_name || channel.channel_id;
  const parts = [name];
  if (channel.channel_name && channel.channel_id && channel.channel_name !== channel.channel_id) {
    parts.push(channel.channel_id);
  }
  parts.push(channelStatusLabel(channel, t));
  if (channel.upstream_model && channel.upstream_model !== model) {
    parts.push(channel.upstream_model);
  }
  return parts.join(" · ");
}

function channelStatusLabel(channel: ModelSquareChannel, t: Translate) {
  if (!channel.channel_enabled) {
    return t("models.channelDisabled");
  }
  switch (channel.state) {
    case "removed":
      return t("channelDetail.stateRemoved");
    case "disabled":
      return t("channelDetail.stateDisabled");
    default:
      return channel.available ? t("models.squareAvailable") : t("models.squareUnavailable");
  }
}

function providerCount(channels: ModelSquareChannel[]) {
  const providers = new Set();
  for (const channel of channels) {
    if (channel.provider_preset) {
      providers.add(channel.provider_preset);
    }
  }
  return providers.size;
}
