import { type FormEvent, useEffect, useMemo, useState } from "react";
import { Link, type SetURLSearchParams, useSearchParams } from "react-router-dom";
import { InlineTag } from "@/components/patterns/badges";
import { DataPagination as Pager } from "@/components/patterns/data-pagination";
import { EmptyState } from "@/components/patterns/empty-state";
import { Stat, StatStrip } from "@/components/patterns/stat-strip";
import { Button } from "@/components/ui/button";
import { Card } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { useJSON } from "@/hooks/useJSON";
import { apiPaths, apiURL } from "@/lib/api";
import { type ModelList, type ModelListItem, modelListSchema } from "@/lib/api/schemas";
import { useI18n } from "@/lib/i18n";
import { buildModelLink, formatCount, formatDateTime, formatRateAvg, normalizeAnalyticsWindow, setOrDeleteParam } from "@/lib/monitor";

const PAGE_SIZE = 18;

/*
 * The new visual system for the usage half of the page, written as utilities so
 * it keeps its shape once the legacy sheet is gone. Every legacy class token
 * stays on its element - `panel-head`, `filter-bar`, `model-market-grid`,
 * `model-market-card`, `trace-tag-group` - because the sibling catalogue panel
 * shares the same strings and the smoke suite queries them.
 *
 * A usage card is a narrow two-column box, so its six metrics wrap to two rows
 * of three on a laptop and to two columns on a phone instead of shrinking each
 * label below a readable width.
 */
const PANEL = "overflow-hidden rounded-xl p-0 shadow-[0_1px_2px_rgba(0,0,0,0.04)]";
const PANEL_HEAD = "mb-0 flex flex-wrap items-start justify-between gap-3 border-b border-border-subtle px-5 py-4";
const PANEL_TITLE = "m-0 text-base font-semibold text-foreground";
const TAG_ROW = "flex flex-wrap items-center gap-1.5";
const FILTER_BAR = "filter-bar mb-0 flex flex-wrap items-end gap-3 p-5";
const MARKET_GRID = "model-market-grid grid grid-cols-1 items-start gap-4 md:grid-cols-2";
const MARKET_CARD =
  "model-market-card grid min-w-0 gap-4 overflow-hidden rounded-xl border border-border-subtle bg-card p-5 shadow-[0_1px_2px_rgba(0,0,0,0.04)] transition-[border-color,transform] hover:-translate-y-px hover:border-border-strong";
const MARKET_HEAD = "model-market-card-head flex min-w-0 flex-wrap items-start justify-between gap-3";
const MARKET_TITLE = "m-0 text-lg font-semibold leading-[1.2] [overflow-wrap:anywhere] text-foreground";
const MARKET_METRICS = "model-market-metrics grid grid-cols-2 gap-2.5 sm:grid-cols-3";
const MARKET_METRIC = "model-market-metric grid min-w-0 gap-1 rounded-lg border border-border-subtle bg-secondary px-3 py-2.5";
const MARKET_FOOTER =
  "model-market-footer flex min-w-0 flex-wrap items-center justify-between gap-3 text-xs leading-relaxed text-muted-foreground";

type Translate = (key: string, values?: Record<string, unknown>) => string;

/**
 * The traffic-facing half of the model page: it answers "what is being used"
 * over the selected window. Only models with recorded requests appear here -
 * a model that is configured but idle belongs to the model square, which is
 * where availability, not usage, is the subject.
 *
 * The panel owns its search and pager but not the window picker: the window is
 * the page header's control and is rendered by the tab strip's actions slot.
 */
export function ModelsUsagePanel() {
  const { t } = useI18n();
  const [searchParams, setSearchParams] = useSearchParams();
  const windowValue = normalizeAnalyticsWindow(searchParams.get("window") ?? undefined);
  const queryValue = searchParams.get("q") || "";
  const page = Math.max(1, Number.parseInt(searchParams.get("page") || "1", 10) || 1);
  const [queryDraft, setQueryDraft] = useState(queryValue);
  const params = new URLSearchParams();
  params.set("window", windowValue);
  if (queryValue) {
    params.set("q", queryValue);
  }
  const models = useJSON<ModelList>(apiURL(apiPaths.models, params), [windowValue, queryValue], { schema: modelListSchema });
  const items = models.data?.items ?? [];
  const totals = useMemo(() => summarizeModels(items), [items]);
  const totalPages = Math.max(1, Math.ceil(items.length / PAGE_SIZE));
  const currentPage = Math.min(page, totalPages);
  const pageItems = useMemo(() => items.slice((currentPage - 1) * PAGE_SIZE, currentPage * PAGE_SIZE), [items, currentPage]);

  useEffect(() => {
    setQueryDraft(queryValue);
  }, [queryValue]);

  // A filter or a window change can leave the URL on a page that no longer
  // exists. Clamp it once the new list arrives instead of showing an empty grid.
  useEffect(() => {
    if (!models.data || page <= totalPages) {
      return;
    }
    const next = new URLSearchParams(searchParams);
    if (totalPages <= 1) {
      next.delete("page");
    } else {
      next.set("page", String(totalPages));
    }
    setSearchParams(next, { replace: true });
  }, [models.data, page, totalPages, searchParams, setSearchParams]);

  const applySearch = (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    const next = new URLSearchParams(searchParams);
    setOrDeleteParam(next, "q", queryDraft);
    next.delete("page");
    setSearchParams(next);
  };

  return (
    <>
      <StatStrip className="mb-0" aria-label={t("models.catalogTitle")}>
        <Stat label={t("models.title")} value={formatCount(items.length)} />
        <Stat label={t("common.requests")} value={formatCount(totals.requests)} />
        <Stat label={t("common.failed")} value={formatCount(totals.failed)} tone={totals.failed ? "danger" : "default"} />
        <Stat label={t("common.tokens")} value={formatCount(totals.tokens)} detail={usageCoverageDetail(totals.missing, t)} />
      </StatStrip>

      <Card as="section" className={PANEL}>
        <div className={`panel-head ${PANEL_HEAD}`}>
          <div className="min-w-0">
            <h2 className={PANEL_TITLE}>{t("models.catalogTitle")}</h2>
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
            placeholder={t("models.search")}
          />
          <Button variant="ghost" type="submit">
            {t("common.apply")}
          </Button>
          <Button
            variant="ghost"
            type="button"
            onClick={() => {
              setQueryDraft("");
              const next = new URLSearchParams(searchParams);
              next.delete("q");
              next.delete("page");
              setSearchParams(next);
            }}
          >
            {t("common.reset")}
          </Button>
        </form>
      </Card>

      {models.error ? <EmptyState title={t("models.loadError")} detail={models.error} tone="danger" /> : null}
      {models.loading && !models.data ? <EmptyState title={t("models.loading")} detail={t("models.loadingDetail")} /> : null}

      {models.data ? (
        <section className={MARKET_GRID} aria-label={t("models.catalogTitle")}>
          {pageItems.length ? (
            pageItems.map((item) => <ModelCard key={item.model} item={item} windowValue={windowValue} />)
          ) : (
            <EmptyState className="md:col-span-2" title={t("models.noModels")} detail={t("models.noModelsDetail")} />
          )}
        </section>
      ) : null}
    </>
  );
}

function setPage(searchParams: URLSearchParams, setSearchParams: SetURLSearchParams, nextPage: number) {
  const next = new URLSearchParams(searchParams);
  if (nextPage <= 1) {
    next.delete("page");
  } else {
    next.set("page", String(nextPage));
  }
  setSearchParams(next);
}

function ModelCard({ item, windowValue }: { item: ModelListItem; windowValue: string }) {
  const { t } = useI18n();
  const summary = item.summary;
  const today = item.today;
  const failed = Number(summary.failed_request || 0);
  return (
    <Link className={MARKET_CARD} to={buildModelLink(item.model, windowValue, "usage")}>
      <div className={MARKET_HEAD}>
        <div className="min-w-0">
          <p className="eyebrow m-0 text-[11px] font-semibold uppercase tracking-[0.08em] text-faint">{t("nav.models")}</p>
          <h2 className={MARKET_TITLE}>{item.display_name || item.model}</h2>
        </div>
        <div className={`trace-tag-group ${TAG_ROW}`}>
          <InlineTag tone="accent">{t("models.enabled", { count: formatCount(item.enabled_channel_count || 0) })}</InlineTag>
          <InlineTag>{t("models.channels", { count: formatCount(item.channel_count || 0) })}</InlineTag>
        </div>
      </div>
      <div className={MARKET_METRICS}>
        <Metric label={t("common.requests")} value={formatCount(summary.request_count)} />
        <Metric label={t("common.errors")} value={formatCount(failed)} danger={failed > 0} />
        <Metric
          label={t("common.tokens")}
          value={formatCount(summary.total_tokens)}
          detail={usageCoverageDetail(summary.missing_usage_request, t)}
        />
        <Metric
          label={t("overview.rpm")}
          value={formatCount(summary.current_rpm ?? 0)}
          detail={t("overview.rateAvgDetail", { avg: formatRateAvg(summary.avg_rpm ?? 0) })}
        />
        <Metric
          label={t("overview.tpm")}
          value={formatCount(summary.current_tpm ?? 0)}
          detail={t("overview.rateAvgDetail", { avg: formatRateAvg(summary.avg_tpm ?? 0) })}
        />
        <Metric
          label={t("models.today")}
          value={formatCount(today.total_tokens)}
          detail={usageCoverageDetail(today.missing_usage_request, t)}
        />
      </div>
      <div className={MARKET_FOOTER}>
        <span className="min-w-0 truncate" title={(item.channels ?? []).join(" · ")}>
          {(item.channels ?? []).slice(0, 4).join(" · ") || t("models.noChannel")}
        </span>
        <span className="whitespace-nowrap text-faint">{formatDateTime(summary.last_seen)}</span>
      </div>
    </Link>
  );
}

function Metric({ label, value, detail = "", danger = false }: { label: string; value: string; detail?: string; danger?: boolean }) {
  return (
    <span className={danger ? `${MARKET_METRIC} model-market-metric-danger` : MARKET_METRIC}>
      <span className="text-[11px] leading-[1.4] text-faint">{label}</span>
      <strong className={`text-lg leading-[1.15] font-semibold tabular-nums ${danger ? "text-danger" : "text-foreground"}`}>{value}</strong>
      {detail ? <small className="text-[11px] leading-[1.4] text-faint">{detail}</small> : null}
    </span>
  );
}

function summarizeModels(items: ModelListItem[]) {
  return items.reduce(
    (state, item) => {
      const summary = item.summary;
      state.requests += Number(summary.request_count || 0);
      state.failed += Number(summary.failed_request || 0);
      state.missing += Number(summary.missing_usage_request || 0);
      state.tokens += Number(summary.total_tokens || 0);
      return state;
    },
    { requests: 0, failed: 0, tokens: 0, missing: 0 },
  );
}

function usageCoverageDetail(missing: number | undefined, t: Translate): string {
  const count = Number(missing || 0);
  return count > 0 ? t("providers.missingUsage", { count: formatCount(count) }) : "";
}
