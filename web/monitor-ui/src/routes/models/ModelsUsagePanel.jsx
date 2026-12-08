import React, { useEffect, useMemo, useState } from "react";
import { useNavigate, useSearchParams } from "react-router-dom";
import { Badge } from "../../components/ui/badge";
import { Button } from "../../components/ui/button";
import { DataTable } from "../../components/ui/data-table";
import { Input } from "../../components/ui/input";
import { MetricTile } from "../../components/ui/metric-tile";
import { Skeleton } from "../../components/ui/skeleton";
import { ErrorRegion } from "../../components/ui/states";
import { Tooltip } from "../../components/ui/tooltip";
import { Surface } from "../../components/ui/surface";
import { EmptyState } from "../../components/common/EmptyState";
import { Pager } from "../../components/common/Pager";
import { useJSON } from "../../hooks/useJSON";
import { useRefresh } from "../../hooks/useRefresh";
import { apiPaths, apiURL } from "../../lib/api";
import { useI18n } from "../../lib/i18n";
import {
  buildModelLink,
  formatCount,
  formatDateTime,
  normalizeAnalyticsWindow,
  setOrDeleteParam,
} from "../../lib/monitor";

const PAGE_SIZE = 25;

/**
 * The traffic-facing half of the model page: it answers "what is being used"
 * over the selected window. Only models with recorded requests appear here - a
 * model that is configured but idle belongs to the model square, which is where
 * availability, not usage, is the subject.
 *
 * The list is a table now, not a card grid: these rows are all the same shape
 * and the reader is comparing numbers down a column. The panel owns its search
 * and pager but not the window picker: the window is the page header's control
 * and is rendered by the tab strip's actions slot.
 */
export function ModelsUsagePanel() {
  const { t } = useI18n();
  const navigate = useNavigate();
  const refresh = useRefresh();
  const [searchParams, setSearchParams] = useSearchParams();
  const windowValue = normalizeAnalyticsWindow(searchParams.get("window"));
  const queryValue = searchParams.get("q") || "";
  const page = Math.max(1, Number.parseInt(searchParams.get("page") || "1", 10) || 1);
  const [queryDraft, setQueryDraft] = useState(queryValue);
  const params = new URLSearchParams();
  params.set("window", windowValue);
  if (queryValue) {
    params.set("q", queryValue);
  }
  const models = useJSON(apiURL(apiPaths.models, params), [windowValue, queryValue]);
  const items = models.data?.items || [];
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

  const applySearch = (event) => {
    event.preventDefault();
    const next = new URLSearchParams(searchParams);
    setOrDeleteParam(next, "q", queryDraft);
    next.delete("page");
    setSearchParams(next);
  };

  const clearSearch = () => {
    setQueryDraft("");
    const next = new URLSearchParams(searchParams);
    next.delete("q");
    next.delete("page");
    setSearchParams(next);
  };

  const setPage = (nextPage) => {
    const next = new URLSearchParams(searchParams);
    if (nextPage <= 1) {
      next.delete("page");
    } else {
      next.set("page", String(nextPage));
    }
    setSearchParams(next);
  };

  const columns = useMemo(
    () => [
      {
        id: "model",
        width: "minmax(160px,1.4fr)",
        header: t("common.model"),
        cell: (item) => (
          <span className="flex min-w-0 items-baseline gap-2">
            <strong className="truncate font-medium text-foreground">{item.display_name || item.model}</strong>
            {item.display_name && item.display_name !== item.model ? (
              <span className="truncate font-mono text-xs text-faint">{item.model}</span>
            ) : null}
          </span>
        ),
      },
      {
        id: "channels",
        width: "130px",
        header: t("models.squareChannelSupport"),
        cell: (item) => (
          <span className="flex min-w-0 items-center gap-2">
            <Badge tone="accent">
              {t("models.enabled", { count: formatCount(item.enabled_channel_count || 0) })}
            </Badge>
            <span className="truncate text-xs text-faint tabular-nums">
              {t("models.channels", { count: formatCount(item.channel_count || 0) })}
            </span>
          </span>
        ),
      },
      {
        id: "requests",
        width: "88px",
        align: "right",
        header: t("common.requests"),
        cell: (item) => <span className="tabular-nums">{formatCount(item.summary?.request_count ?? 0)}</span>,
      },
      {
        id: "errors",
        width: "76px",
        align: "right",
        header: t("common.errors"),
        cell: (item) => {
          const failed = Number(item.summary?.failed_request || 0);
          return <span className={failed > 0 ? "tabular-nums text-danger" : "tabular-nums text-faint"}>{formatCount(failed)}</span>;
        },
      },
      {
        id: "tokens",
        width: "110px",
        align: "right",
        header: t("common.tokens"),
        cell: (item) => (
          <TokenCell
            tokens={item.summary?.total_tokens}
            missing={item.summary?.missing_usage_request}
            label={t("models.missingUsageShort")}
          />
        ),
      },
      {
        id: "rates",
        width: "132px",
        align: "right",
        header: t("models.rpmTpm"),
        cell: (item) => (
          <span className="flex min-w-0 items-center justify-end gap-2 tabular-nums">
            <span className="text-foreground">{formatCount(item.summary?.current_rpm ?? 0)}</span>
            <span aria-hidden="true" className="text-faint">
              /
            </span>
            <span className="text-muted-foreground">{formatCount(item.summary?.current_tpm ?? 0)}</span>
          </span>
        ),
      },
      {
        id: "lastSeen",
        width: "150px",
        header: t("models.lastSeen"),
        cell: (item) => (
          <span className="text-xs text-muted-foreground tabular-nums">{formatDateTime(item.summary?.last_seen)}</span>
        ),
      },
    ],
    [t],
  );

  return (
    <>
      {models.error ? (
        <ErrorRegion
          title={t("models.loadError")}
          detail={models.error}
          onRetry={refresh}
          retryLabel={t("models.retry")}
        />
      ) : models.loading && !models.data ? (
        <div role="status" aria-busy="true" aria-label={t("models.loading")} className="flex flex-col gap-3">
          <section className="grid grid-cols-2 gap-3 lg:grid-cols-4">
            {Array.from({ length: 4 }, (_, index) => (
              <Skeleton key={index} className="h-24" />
            ))}
          </section>
          <Skeleton className="h-[560px]" />
        </div>
      ) : (
        <UsageStats totals={totals} count={items.length} />
      )}

      <div className="flex flex-wrap items-center gap-2">
        <form className="flex min-w-0 flex-1 flex-wrap items-center gap-2" onSubmit={applySearch}>
          <Input
            className="min-w-[240px] max-w-md flex-1"
            type="search"
            value={queryDraft}
            onChange={(event) => setQueryDraft(event.target.value)}
            placeholder={t("models.search")}
            aria-label={t("models.search")}
          />
          <Button variant="ghost" type="submit">
            {t("common.apply")}
          </Button>
          <Button variant="ghost" type="button" onClick={clearSearch} disabled={!queryValue}>
            {t("common.reset")}
          </Button>
        </form>
        <Pager page={currentPage} totalPages={totalPages} onChange={setPage} />
      </div>

      {models.data ? (
        pageItems.length ? (
          <DataTable
            ariaLabel={t("models.catalogTitle")}
            columns={columns}
            rows={pageItems}
            className="h-[560px]"
            getRowId={(item) => item.model}
            onRowClick={(item) => navigate(buildModelLink(item.model, windowValue, "usage"))}
            empty={<EmptyState title={t("models.noModels")} detail={t("models.noModelsDetail")} compact />}
          />
        ) : (
          <Surface>
            <EmptyState title={t("models.noModels")} detail={t("models.noModelsDetail")} />
          </Surface>
        )
      ) : null}
    </>
  );
}

function UsageStats({ totals, count }) {
  const { t } = useI18n();
  return (
    <section className="grid grid-cols-2 gap-3 lg:grid-cols-4" aria-label={t("models.catalogTitle")}>
      <MetricTile label={t("models.title")} value={formatCount(count)} />
      <MetricTile label={t("common.requests")} value={formatCount(totals.requests)} />
      <MetricTile
        label={t("common.failed")}
        value={formatCount(totals.failed)}
        tone={totals.failed > 0 ? "danger" : "default"}
      />
      <MetricTile
        label={t("common.tokens")}
        value={formatCount(totals.tokens)}
        detail={totals.missing > 0 ? t("providers.missingUsage", { count: formatCount(totals.missing) }) : undefined}
      />
    </section>
  );
}

/**
 * The token cell. A model whose requests carry no usage would render a plain 0,
 * which reads as "no tokens" instead of "usage was not recorded"; the tooltip is
 * what carries the count of requests the total is missing.
 */
function TokenCell({ tokens, missing, label }) {
  const total = <span className="tabular-nums">{formatCount(tokens ?? 0)}</span>;
  const count = Number(missing || 0);
  if (count <= 0) {
    return total;
  }
  return (
    <Tooltip content={`${label} · ${formatCount(count)}`}>
      <span tabIndex={0} className="inline-flex items-center gap-1 rounded-xs outline-none focus-visible:ring-2 focus-visible:ring-ring">
        {total}
        <span aria-hidden="true" className="text-warning">
          ·
        </span>
      </span>
    </Tooltip>
  );
}

function summarizeModels(items) {
  return items.reduce(
    (state, item) => {
      const summary = item.summary || {};
      state.requests += Number(summary.request_count || 0);
      state.failed += Number(summary.failed_request || 0);
      state.missing += Number(summary.missing_usage_request || 0);
      state.tokens += Number(summary.total_tokens || 0);
      return state;
    },
    { requests: 0, failed: 0, tokens: 0, missing: 0 },
  );
}
