import React, { useEffect, useId, useMemo, useState } from "react";
import { Link, useSearchParams } from "react-router-dom";
import { ArrowUpRight, ExternalLink } from "lucide-react";
import { Badge } from "../../components/ui/badge";
import { Button } from "../../components/ui/button";
import { Input } from "../../components/ui/input";
import { MetricTile } from "../../components/ui/metric-tile";
import { SegmentedControl, SegmentedControlItem } from "../../components/ui/segmented-control";
import { Skeleton } from "../../components/ui/skeleton";
import { ErrorRegion } from "../../components/ui/states";
import { FieldLabel, Surface } from "../../components/ui/surface";
import { EmptyState } from "../../components/common/EmptyState";
import { Pager } from "../../components/common/Pager";
import { useJSON } from "../../hooks/useJSON";
import { useRefresh } from "../../hooks/useRefresh";
import { apiPaths, apiURL } from "../../lib/api";
import { useI18n } from "../../lib/i18n";
import { cn } from "../../lib/utils";
import {
  buildModelLink,
  formatCount,
  formatDuration,
  formatRatio,
  formatTokenCount,
  normalizeAnalyticsWindow,
  setOrDeleteParam,
} from "../../lib/monitor";
import {
  modelCapabilityChips,
  modelChannelCounts,
  modelContextWindow,
  modelDisplayName,
  modelFactsLinks,
  modelMaxOutput,
  modelProtocolLabels,
  modelTraffic7d,
  modelVendorLabel,
  trafficSuccessTone,
} from "../../lib/modelFacts";

const PAGE_SIZE = 24;

/**
 * The model square: what this installation can route right now.
 *
 * One bento card per model name, listing every channel that declares it. The
 * card is enriched from Argus (the static catalogue compiled into the server)
 * when the name resolves, which supplies the vendor, capabilities, modalities
 * and the vendor links; the 7-day success rate and request count are the
 * model's own recent traffic, a fixed week rather than this page's window.
 *
 * Usage beyond that week is deliberately absent here. A model with no traffic is
 * exactly the case this page exists for, so ranking cards by requests would bury
 * it; the sibling 实时统计 tab owns the windowed, traffic-facing list.
 */
export function ModelSquarePanel() {
  const { t } = useI18n();
  const refresh = useRefresh();
  const [searchParams, setSearchParams] = useSearchParams();
  const scope = searchParams.get("scope") === "all" ? "all" : "enabled";
  // The square and the usage tab are two lists on one page. They deliberately
  // do not share `q`/`page`: the square searches catalogue fields (provider,
  // description) that the usage list does not, and a search typed there used to
  // leave the usage tab empty after a switch. `square_*` keeps each tab's
  // filter and page its own.
  const queryValue = searchParams.get("square_q") || "";
  const windowValue = normalizeAnalyticsWindow(searchParams.get("window"));
  const page = Math.max(1, Number.parseInt(searchParams.get("square_page") || "1", 10) || 1);
  const [queryDraft, setQueryDraft] = useState(queryValue);

  const params = new URLSearchParams();
  if (scope === "all") {
    params.set("scope", "all");
  }
  if (queryValue) {
    params.set("square_q", queryValue);
  }
  const square = useJSON(apiURL(apiPaths.modelSquare, params), [scope, queryValue]);
  const items = square.data?.items || [];
  const summary = square.data?.summary || {};
  const totalPages = Math.max(1, Math.ceil(items.length / PAGE_SIZE));
  const currentPage = Math.min(page, totalPages);
  const pageItems = useMemo(() => items.slice((currentPage - 1) * PAGE_SIZE, currentPage * PAGE_SIZE), [items, currentPage]);

  useEffect(() => {
    setQueryDraft(queryValue);
  }, [queryValue]);

  // A filter or a scope change can leave the URL on a page that no longer
  // exists. Clamp it once the new list arrives instead of showing an empty grid.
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

  const applySearch = (event) => {
    event.preventDefault();
    const next = new URLSearchParams(searchParams);
    setOrDeleteParam(next, "square_q", queryDraft);
    next.delete("square_page");
    setSearchParams(next);
  };

  const clearSearch = () => {
    setQueryDraft("");
    const next = new URLSearchParams(searchParams);
    next.delete("square_q");
    next.delete("square_page");
    setSearchParams(next);
  };

  const selectScope = (nextScope) => {
    const next = new URLSearchParams(searchParams);
    setOrDeleteParam(next, "scope", nextScope === "all" ? "all" : "");
    next.delete("square_page");
    setSearchParams(next);
  };

  const setPage = (nextPage) => {
    const next = new URLSearchParams(searchParams);
    if (nextPage <= 1) {
      next.delete("square_page");
    } else {
      next.set("square_page", String(nextPage));
    }
    setSearchParams(next);
  };

  const showSkeleton = square.loading && !square.data;

  return (
    <>
      {square.error ? (
        <ErrorRegion
          title={t("models.squareLoadError")}
          detail={square.error}
          onRetry={refresh}
          retryLabel={t("models.retry")}
        />
      ) : showSkeleton ? (
        <SquareSkeleton />
      ) : (
        <SquareStats summary={summary} />
      )}

      <div className="flex flex-wrap items-center gap-2">
        <form className="flex min-w-0 flex-1 flex-wrap items-center gap-2" onSubmit={applySearch}>
          <Input
            className="min-w-[240px] max-w-md flex-1"
            type="search"
            value={queryDraft}
            onChange={(event) => setQueryDraft(event.target.value)}
            placeholder={t("models.squareSearch")}
            aria-label={t("models.squareSearch")}
          />
          <Button variant="ghost" type="submit">
            {t("common.apply")}
          </Button>
          <Button variant="ghost" type="button" onClick={clearSearch} disabled={!queryValue}>
            {t("common.reset")}
          </Button>
        </form>
        <SegmentedControl value={scope} onValueChange={selectScope} aria-label={t("models.squareScope")}>
          <SegmentedControlItem value="enabled" active={scope === "enabled"}>
            {t("models.squareScopeEnabled")}
          </SegmentedControlItem>
          <SegmentedControlItem value="all" active={scope === "all"}>
            {t("models.squareScopeAll")}
          </SegmentedControlItem>
        </SegmentedControl>
        <Pager page={currentPage} totalPages={totalPages} onChange={setPage} />
      </div>

      {square.data && pageItems.length ? (
        <section
          className="grid grid-cols-1 gap-3 sm:grid-cols-2 xl:grid-cols-3"
          aria-label={t("models.squareCatalogTitle")}
        >
          {pageItems.map((item) => (
            <ModelCard key={item.model} item={item} windowValue={windowValue} />
          ))}
        </section>
      ) : null}

      {square.data && !pageItems.length ? (
        <Surface>
          <EmptyState
            title={queryValue ? t("models.squareNoMatch") : t("models.squareEmpty")}
            detail={queryValue ? t("models.squareNoMatchDetail") : t("models.squareEmptyDetail")}
            action={
              queryValue ? (
                <Button variant="default" size="sm" onClick={clearSearch}>
                  {t("common.reset")}
                </Button>
              ) : (
                <Button asChild variant="default" size="sm">
                  <Link to="/channels">{t("models.thenAddChannel")}</Link>
                </Button>
              )
            }
          />
        </Surface>
      ) : null}
    </>
  );
}

/**
 * The header band.
 *
 * Bento, not four equal tiles: the catalogue size is the headline and carries
 * the callable-rate progress bar plus the available/unavailable split, so it
 * spans two columns; the three readings that qualify whether that number is
 * healthy take one column each. The grid has five columns because 2 + 1 + 1 + 1
 * is the sum of the spans - the old `lg:grid-cols-4` held five spans and wrapped
 * its last tile onto a second row. At the `sm` step the headline takes all three
 * columns so the three readings still share one row, and below `sm` everything
 * stacks.
 */
function SquareStats({ summary }) {
  const { t } = useI18n();
  const models = Number(summary.models || 0);
  const available = Number(summary.available || 0);
  const matched = Number(summary.matched || 0);
  const unavailable = Math.max(0, models - available);
  const unmatched = Math.max(0, models - matched);
  const callableRate = models ? Math.round((available / models) * 100) : 0;
  return (
    <section
      className="grid grid-cols-1 gap-3 sm:grid-cols-3 lg:grid-cols-5"
      aria-label={t("models.squareStatsLabel")}
    >
      <Surface className="flex min-w-0 flex-col justify-between gap-2 p-4 sm:col-span-3 lg:col-span-2">
        <div className="flex min-w-0 items-start justify-between gap-3">
          <div className="min-w-0">
            <FieldLabel>{t("models.squareStatsModels")}</FieldLabel>
            <strong className="mt-1 block text-2xl leading-none font-semibold tabular-nums">
              {formatCount(models)}
            </strong>
          </div>
          <span className="shrink-0 text-xs text-muted-foreground tabular-nums">
            {t("models.squareAvailableRate", { pct: callableRate })}
          </span>
        </div>
        <div className="h-1.5 overflow-hidden rounded-pill bg-secondary" aria-hidden="true">
          <div className="h-full rounded-pill bg-success" style={{ width: `${callableRate}%` }} />
        </div>
        <div className="flex min-w-0 flex-wrap items-center justify-between gap-x-3 gap-y-1 text-xs tabular-nums">
          <span className="flex items-center gap-2 text-success-strong">
            <span aria-hidden="true" className="size-1.5 rounded-pill bg-success" />
            {t("models.squareStatsAvailable")} {formatCount(available)}
          </span>
          <span className="flex items-center gap-2 text-faint">
            <span aria-hidden="true" className="size-1.5 rounded-pill bg-border-strong" />
            {t("models.squareStatsUnavailable")} {formatCount(unavailable)}
          </span>
        </div>
      </Surface>
      <MetricTile
        label={t("models.squareStatsChannels")}
        value={formatCount(summary.channels || 0)}
      />
      <MetricTile
        label={t("models.squareStatsMatched")}
        value={formatCount(matched)}
        detail={t("models.squareStatsMatchedDetail")}
      />
      <MetricTile label={t("models.squareStatsUnmatched")} value={formatCount(unmatched)} />
    </section>
  );
}

/**
 * One collapsed model card. Everything inside the main link is read-only facts;
 * the two vendor links and the detail link live in the footer so an anchor is
 * never nested inside another anchor.
 */
function ModelCard({ item, windowValue }) {
  const { t } = useI18n();
  const titleID = useId();
  const facts = item.facts || null;
  const channels = Array.isArray(item.channels) ? item.channels : [];
  const title = modelDisplayName(item, facts);
  const vendor = modelVendorLabel(item, facts) || facts?.developer || "";
  const traffic = modelTraffic7d(item);
  const counts = modelChannelCounts(item);
  const protocols = modelProtocolLabels(item);
  const capabilities = modelCapabilityChips(facts, t);
  const contextWindow = modelContextWindow(facts, channels);
  const maxOutput = modelMaxOutput(facts, channels);
  const links = modelFactsLinks(facts);
  const detailLink = buildModelLink(item.model, windowValue);
  return (
    <Surface as="article" className={cn("flex min-w-0 flex-col", !item.available && "bg-secondary/20")}>
      <Link
        to={detailLink}
        aria-labelledby={titleID}
        className="flex min-w-0 flex-1 flex-col gap-3 rounded-t-lg p-4 outline-none focus-visible:ring-2 focus-visible:ring-ring"
      >
        <header className="flex min-w-0 items-start justify-between gap-3">
          <div className="min-w-0">
            <span className="block truncate text-label font-semibold tracking-[0.08em] text-faint uppercase">
              {vendor || t("models.squareConfigured")}
            </span>
            <h2 id={titleID} className="mt-1 truncate text-sm font-semibold text-foreground">
              {title}
            </h2>
            <code className="block truncate font-mono text-xs text-faint">{item.model}</code>
          </div>
          <Badge tone={item.available ? "success" : "default"} dot>
            {item.available ? t("models.squareAvailable") : t("models.squareUnavailable")}
          </Badge>
        </header>

        <dl className="grid grid-cols-2 gap-3 border-t border-border-subtle pt-3">
          <FactCell
            label={t("models.squareContext")}
            value={contextWindow ? formatTokenCount(contextWindow) : t("models.squareUnknown")}
          />
          <FactCell
            label={t("models.squareMaxOutput")}
            value={maxOutput ? formatTokenCount(maxOutput) : t("models.squareUnknown")}
          />
        </dl>

        <div className="flex min-w-0 flex-wrap items-center justify-between gap-x-3 gap-y-1 text-xs">
          <span className="text-faint">{t("models.traffic7d")}</span>
          {traffic.hasTraffic ? (
            <span className="flex min-w-0 flex-wrap items-center gap-x-2 gap-y-1">
              <Badge tone={trafficSuccessTone(traffic.successRate)}>{formatRatio(traffic.successRate)}</Badge>
              <span className="tabular-nums text-muted-foreground">
                {t("models.trafficRequests", { count: formatCount(traffic.requestCount) })}
              </span>
              {traffic.avgDurationMs > 0 ? (
                <span className="tabular-nums text-faint">
                  {t("models.trafficAvgDuration", { duration: formatDuration(traffic.avgDurationMs) })}
                </span>
              ) : null}
            </span>
          ) : (
            <span className="text-faint">{t("models.noTraffic7d")}</span>
          )}
        </div>

        <div className="flex min-w-0 items-center justify-between gap-3 text-xs">
          <span className="shrink-0 text-faint">{t("models.squareChannelSupport")}</span>
          <span className="truncate text-muted-foreground tabular-nums">
            {t("models.channelAvailability", {
              available: formatCount(counts.available),
              total: formatCount(counts.total),
            })}
          </span>
        </div>

        {protocols.length || capabilities.length ? (
          <div className="flex min-w-0 flex-wrap gap-1">
            {protocols.map((protocol) => (
              <Badge key={`protocol:${protocol}`} tone="accent">
                {protocol}
              </Badge>
            ))}
            {capabilities.map((capability) => (
              <Badge key={`capability:${capability}`}>{capability}</Badge>
            ))}
          </div>
        ) : null}

        {facts ? null : <span className="text-xs text-faint">{t("models.squareUnmatched")}</span>}
      </Link>

      <footer className="flex min-w-0 items-center justify-between gap-3 border-t border-border-subtle px-4 py-2">
        <div className="flex min-w-0 items-center gap-3">
          {links.official ? (
            <a
              className="flex shrink-0 items-center gap-1 rounded-sm text-xs text-brand outline-none hover:underline focus-visible:ring-2 focus-visible:ring-ring"
              href={links.official}
              target="_blank"
              rel="noreferrer"
            >
              <ExternalLink size={12} aria-hidden="true" />
              {t("models.squareOfficial")}
            </a>
          ) : null}
          {links.modelCard ? (
            <a
              className="flex shrink-0 items-center gap-1 rounded-sm text-xs text-brand outline-none hover:underline focus-visible:ring-2 focus-visible:ring-ring"
              href={links.modelCard}
              target="_blank"
              rel="noreferrer"
            >
              <ExternalLink size={12} aria-hidden="true" />
              {t("models.squareModelCard")}
            </a>
          ) : null}
        </div>
        <Link
          className="flex shrink-0 items-center gap-1 rounded-sm text-xs text-muted-foreground outline-none hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring"
          to={detailLink}
        >
          {t("models.squareDetail")}
          <ArrowUpRight size={12} aria-hidden="true" />
        </Link>
      </footer>
    </Surface>
  );
}

function FactCell({ label, value }) {
  return (
    <div className="min-w-0">
      <dt className="text-label font-semibold tracking-[0.08em] text-faint uppercase">{label}</dt>
      <dd className="truncate text-sm tabular-nums text-foreground">{value}</dd>
    </div>
  );
}

function SquareSkeleton() {
  const { t } = useI18n();
  return (
    <div role="status" aria-busy="true" aria-label={t("models.squareLoading")} className="flex flex-col gap-3">
      <section className="grid grid-cols-1 gap-3 sm:grid-cols-3 lg:grid-cols-5">
        <Skeleton className="h-24 sm:col-span-3 lg:col-span-2" />
        <Skeleton className="h-24" />
        <Skeleton className="h-24" />
        <Skeleton className="h-24" />
      </section>
      <section className="grid grid-cols-1 gap-3 sm:grid-cols-2 xl:grid-cols-3">
        {Array.from({ length: 6 }, (_, index) => (
          <Skeleton key={index} className="h-56" />
        ))}
      </section>
    </div>
  );
}
