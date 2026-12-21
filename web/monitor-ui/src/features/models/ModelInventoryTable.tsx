import { ArrowUpRight, ExternalLink } from "lucide-react";
import type React from "react";
import { type FormEvent, useEffect, useMemo, useState } from "react";
import { Link, type SetURLSearchParams, useSearchParams } from "react-router-dom";
import { DataPagination as Pager } from "@/components/patterns/data-pagination";
import { EmptyState } from "@/components/patterns/empty-state";
import { Panel } from "@/components/patterns/panel";
import { Stat, StatStrip } from "@/components/patterns/stat-strip";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { SegmentedControl, SegmentedControlItem } from "@/components/ui/segmented-control";
import { useJSON } from "@/hooks/useJSON";
import { apiPaths, apiURL } from "@/lib/api";
import { type ModelSquare, type ModelSquareChannel, type ModelSquareItem, modelSquareSchema } from "@/lib/api/schemas";
import { useI18n } from "@/lib/i18n";
import { modelContextWindow, modelDisplayName, modelMaxOutput, safeExternalURL } from "@/lib/modelFacts";
import { buildModelLink, formatCount, formatTokenCount, normalizeAnalyticsWindow, setOrDeleteParam } from "@/lib/monitor";

const PAGE_SIZE = 24;

/*
 * The catalogue half of the Models page, in the inventory-table layout of the
 * new console: one row per configured model, with the vendors, the channel
 * coverage, the numeric facts, the served protocols and the callable state.
 * The card descriptions and capability chips live on the detail page's facts
 * card, so the list stays scannable.
 *
 * The table is enriched with the pieces the old model square answered directly:
 * the search box and scope switch still drive `square_q`/`scope`, the pager
 * still drives `square_page`, the summary strip still leads the page, every
 * channel that declares the row is still listed as a support chip, and the
 * external catalogue links and detail link stay in the row footer. None of the
 * filter, paging or deep-link behaviour changed with the layout.
 *
 * The legacy class tokens (`model-square-channel`, `trace-tag-group`,
 * `filter-bar`, `panel-head`) stay on their elements because the smoke suite
 * and the sibling model panels query them.
 */
const MUTED = "text-xs leading-relaxed text-muted-foreground";
const TAG_ROW = "flex flex-wrap items-center gap-1.5";
const FILTER_BAR = "filter-bar flex flex-wrap items-end gap-3";
const INVENTORY = "grid overflow-hidden rounded-lg border border-border-subtle bg-card";
const INVENTORY_HEAD =
  "hidden grid-cols-[1.4fr_1fr_0.8fr_0.7fr_0.7fr_1fr_0.6fr] gap-2 border-b border-border-subtle bg-secondary px-4 py-2 text-label font-medium tracking-[0.04em] text-faint uppercase md:grid";
const ROW = "grid min-h-14 grid-cols-2 items-center gap-2 px-4 py-2 md:min-h-16 md:grid-cols-[1.4fr_1fr_0.8fr_0.7fr_0.7fr_1fr_0.6fr]";
const ROW_FOOTER = "flex flex-wrap items-center justify-between gap-2 border-t border-dashed border-border-subtle px-4 py-2";
const ROW_CELL = "min-w-0 text-xs tabular-nums text-muted-foreground";
const ROW_CELL_WIDE = `${ROW_CELL} hidden md:block`;
const SQUARE_CHANNEL_BASE =
  "model-square-channel inline-flex max-w-full items-center gap-1.5 overflow-hidden rounded-pill border bg-secondary px-2 py-0.5 text-label text-ellipsis whitespace-nowrap";
const SQUARE_CHANNEL = `${SQUARE_CHANNEL_BASE} border-border-subtle text-muted-foreground`;
const SQUARE_CHANNEL_ON = `${SQUARE_CHANNEL_BASE} model-square-channel-on border-success-border text-foreground`;
const SQUARE_CHANNEL_DOT = "model-square-channel-dot size-1.5 shrink-0 rounded-full";
const SQUARE_LINK =
  "model-square-link inline-flex items-center gap-1 text-xs text-muted-foreground no-underline hover:text-foreground hover:underline";
const SQUARE_DETAIL_LINK =
  "model-square-detail-link inline-flex items-center gap-1 whitespace-nowrap text-xs text-brand no-underline hover:text-brand-hover hover:underline";
const SQUARE_UNMATCHED = "model-square-unmatched text-xs text-faint";
const EMPTY_ACTION = "min-h-11";

type Translate = (key: string, values?: Record<string, unknown>) => string;

/**
 * The inventory view: the same three filters the old model square exposed -
 * scope (callable only by default, or every configured model), the catalogue
 * search and the 24-per-page pager - over the new table.
 */
export function ModelInventoryPanel() {
  const { t } = useI18n();
  const [searchParams, setSearchParams] = useSearchParams();
  const scope: "all" | "enabled" = searchParams.get("scope") === "all" ? "all" : "enabled";
  // The inventory and the usage tab are two lists on one page. They deliberately
  // do not share `q`/`page`: the inventory searches catalogue fields that the
  // usage list does not, and a search typed there used to leave the usage tab
  // empty after a switch. `square_*` keeps each tab's filter and page its own.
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

  const emptyState = queryValue ? (
    <EmptyState title={t("models.squareNoMatch")} detail={t("models.squareNoMatchDetail")} />
  ) : (
    <EmptyState
      title={t("models.none")}
      detail={t("models.noneDetail")}
      action={
        <Button asChild variant="primary" className={EMPTY_ACTION}>
          <Link to="/channels">{t("models.goToChannels")}</Link>
        </Button>
      }
    />
  );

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

      <Panel
        title={
          <div className="min-w-0">
            <h2 className="m-0 text-base font-semibold text-foreground">{t("models.squareCatalogTitle")}</h2>
            <p className={`trace-subline m-0 mt-1 font-normal ${MUTED}`}>{t("models.squareSubtitle")}</p>
          </div>
        }
        actions={
          <div className={TAG_ROW}>
            <Pager page={currentPage} totalPages={totalPages} onChange={(nextPage) => setPage(searchParams, setSearchParams, nextPage)} />
          </div>
        }
      >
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
      </Panel>

      {square.error ? <EmptyState title={t("models.squareLoadError")} detail={square.error} tone="danger" /> : null}
      {square.loading && !square.data ? <EmptyState title={t("models.squareLoading")} detail={t("models.squareLoadingDetail")} /> : null}

      {square.data ? <ModelInventoryTable items={pageItems} windowValue={windowValue} emptyState={emptyState} /> : null}
    </>
  );
}

function setPage(searchParams: URLSearchParams, setSearchParams: SetURLSearchParams, nextPage: number) {
  const next = new URLSearchParams(searchParams);
  if (nextPage <= 1) {
    next.delete("square_page");
  } else {
    next.set("square_page", String(nextPage));
  }
  setSearchParams(next);
}

/**
 * The seven-column inventory table: model, vendors, available/total channels,
 * context, max output, protocols and callable state. The channel support chips
 * and the catalogue links sit in a second, dashed row so the seven columns keep
 * their alignment on a laptop while a phone still shows the identity, coverage
 * and state (the numeric and protocol columns fold away below `md`).
 */
export function ModelInventoryTable({
  items,
  windowValue,
  emptyState,
}: {
  items: readonly ModelSquareItem[];
  windowValue: string;
  /** Rendered instead of the columns when the filtered list has no rows. */
  emptyState?: React.ReactNode;
}) {
  const { t } = useI18n();
  if (items.length === 0) {
    return <>{emptyState ?? <EmptyState title={t("models.none")} detail={t("models.noneDetail")} />}</>;
  }
  return (
    <div data-slot="model-inventory" className={INVENTORY}>
      <div className={INVENTORY_HEAD}>
        <span>{t("common.model")}</span>
        <span>{t("models.squareProviders")}</span>
        <span>{t("models.squareChannelSupport")}</span>
        <span>{t("models.context")}</span>
        <span>{t("models.maxOutput")}</span>
        <span>{t("models.protocols")}</span>
        <span>{t("providers.status")}</span>
      </div>
      {items.map((item) => (
        <ModelInventoryRow key={item.model} item={item} windowValue={windowValue} />
      ))}
    </div>
  );
}

function ModelInventoryRow({ item, windowValue }: { item: ModelSquareItem; windowValue: string }) {
  const { t } = useI18n();
  const facts = item.facts ?? null;
  const channels = item.channels ?? [];
  const protocols = itemProtocols(item, channels);
  const title = modelDisplayName(item, facts);
  const contextWindow = modelContextWindow(facts, channels);
  const maxOutput = modelMaxOutput(facts, channels);
  const vendors = Array.from(new Set(channels.map((channel) => channel.provider_preset).filter(Boolean)));
  const officialURL = safeExternalURL(facts?.official_url);
  const modelCardURL = safeExternalURL(facts?.model_card_url);
  const detailLink = buildModelLink(item.model, windowValue);
  return (
    <article
      data-slot="model-row"
      className={`${item.available ? "" : "model-square-card-unavailable opacity-[0.84]"} border-b border-border-subtle last:border-b-0`}
    >
      <div className={ROW}>
        <div className="grid min-w-0 gap-0.5">
          <Link
            className="min-w-0 truncate font-mono text-xs font-semibold text-foreground hover:underline"
            to={detailLink}
            title={item.model}
          >
            {title}
          </Link>
          {title !== item.model ? (
            <code className="truncate font-mono text-label text-faint" title={item.model}>
              {item.model}
            </code>
          ) : null}
        </div>
        <span className="truncate text-xs text-muted-foreground" title={vendors.join(" · ")}>
          {vendors.join(" · ") || "—"}
        </span>
        <span className={`${ROW_CELL} whitespace-nowrap`}>
          {formatCount(item.available_channel_count)}/{formatCount(item.channel_count)}
        </span>
        <span className={ROW_CELL_WIDE}>{contextWindow ? formatTokenCount(contextWindow) : "—"}</span>
        <span className={ROW_CELL_WIDE}>{maxOutput ? formatTokenCount(maxOutput) : "—"}</span>
        <span className={`${ROW_CELL_WIDE} truncate`} title={protocols.join(" · ")}>
          {protocols.slice(0, 3).join(" · ") || "—"}
        </span>
        <span className={`text-xs font-medium ${item.available ? "text-success-strong" : "text-muted-foreground"}`}>
          {item.available ? t("models.available") : t("models.unavailable")}
        </span>
      </div>
      <div className={ROW_FOOTER}>
        <fieldset className={`m-0 min-w-0 border-0 p-0 ${TAG_ROW}`} aria-label={t("models.squareChannelSupport")}>
          {channels.length ? (
            channels.map((channel) => (
              <span
                key={channel.channel_id}
                className={channel.available ? `${SQUARE_CHANNEL} ${SQUARE_CHANNEL_ON}` : SQUARE_CHANNEL}
                title={channelTitle(channel, item.model, t)}
              >
                <span className={`${SQUARE_CHANNEL_DOT} ${channel.available ? "bg-success-solid" : "bg-faint"}`} aria-hidden="true" />
                {channel.channel_name || channel.channel_id}
              </span>
            ))
          ) : (
            <span className="text-xs text-faint">—</span>
          )}
        </fieldset>
        <div className="flex min-w-0 flex-wrap items-center gap-3">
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
          <Link className={SQUARE_DETAIL_LINK} to={detailLink}>
            {t("models.squareDetail")}
            <ArrowUpRight size={13} aria-hidden="true" />
          </Link>
        </div>
      </div>
    </article>
  );
}

/**
 * The protocol column reads the aggregate badge set the backend derived from the
 * available channels. A response that omits it still lists what the channel rows
 * declare, so the column is never blank when the row has interfaces.
 */
function itemProtocols(item: ModelSquareItem, channels: ModelSquareChannel[]): string[] {
  if (Array.isArray(item.protocols) && item.protocols.length) {
    return item.protocols;
  }
  return Array.from(new Set(channels.flatMap((channel) => activeInterfaces(channel.interfaces))));
}

function activeInterfaces(interfaces: ModelSquareChannel["interfaces"] | undefined): string[] {
  if (!interfaces) {
    return [];
  }
  return Object.entries(interfaces)
    .filter(([, supported]) => supported === true)
    .map(([name]) => name);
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
      return channel.available ? t("models.available") : t("models.unavailable");
  }
}
