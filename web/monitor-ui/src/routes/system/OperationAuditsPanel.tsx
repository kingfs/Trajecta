import { type FormEvent, useCallback, useEffect, useMemo, useRef, useState } from "react";
import { AsyncBoundary } from "@/components/patterns/async-boundary";
import { InlineTag } from "@/components/patterns/badges";
import { DataTable, type DataTableColumn } from "@/components/patterns/data-table";
import { EmptyState } from "@/components/patterns/empty-state";
import { ErrorState } from "@/components/patterns/error-state";
import { FilterBar, FilterField } from "@/components/patterns/filter-bar";
import { SkeletonTable } from "@/components/patterns/skeleton";
import { FILTER_STATE_OPTIONS, parseAsInteger, parseAsString, useQueryStates } from "@/components/patterns/url-state";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { useJSON } from "@/hooks/useJSON";
import { useRefresh } from "@/hooks/useRefresh";
import { requestJSON } from "@/lib/api";
import type { OperationAuditItem, OperationAuditList } from "@/lib/api/schemas";
import { operationAuditListSchema } from "@/lib/api/schemas";
import { useI18n } from "@/lib/i18n";
import { formatCount, formatDateTime } from "@/lib/monitor";
import {
  buildOperationAuditURL,
  normalizeOperationAuditLimit,
  OPERATION_AUDIT_DEFAULT_LIMIT,
  OPERATION_AUDIT_OUTCOMES,
  OPERATION_AUDIT_SOURCES,
  operationAuditActiveFilterCount,
  operationAuditActorView,
  operationAuditChangeSummaryCompact,
  operationAuditChangeSummaryCount,
  operationAuditChangeSummaryPretty,
  operationAuditOutcomeLabelKey,
  operationAuditOutcomeTone,
  operationAuditRouteView,
  operationAuditSourceLabelKey,
  operationAuditSourceTone,
  operationAuditTargetView,
  operationAuditTokenRef,
} from "@/lib/operationAudits";
import { SystemPanel } from "./format";

/*
 * The admin-only Operation Audit tab.
 *
 * Every management write recorded by #120 leaves one append-only row in the
 * operation audit log; this panel is the read surface over `GET
 * /api/operation-audits`. It only renders the safe column set the endpoint
 * returns (never request/response bodies, raw paths or credentials) and offers
 * no write, delete or export control. Newest rows come first.
 *
 * Filtering is URL state (nuqs), so a view can be linked and Back returns to the
 * previous filter set. Paging follows the endpoint's keyset contract: "Load
 * more" appends the next `cursor` page, and a filter change starts over from the
 * newest row. Because the list is newest-first, a newly recorded row can never
 * shift a page that is already loaded.
 */

const SELECT_CLASS =
  "h-8 min-w-0 rounded-md border border-border bg-secondary px-3 font-sans text-sm leading-[1.4] text-foreground outline-none transition-colors hover:border-border-strong focus:border-[color:var(--accent-solid)] focus:shadow-[0_0_0_3px_var(--accent-soft)] disabled:cursor-not-allowed disabled:opacity-50";
const MUTED = "text-xs leading-relaxed text-muted-foreground";

type QueryFilters = {
  q: string;
  source: string;
  outcome: string;
  actor: string;
  action: string;
  target_type: string;
  target_id: string;
  since: string;
  until: string;
  limit: number;
};

type FilterDraft = {
  q: string;
  source: string;
  outcome: string;
  actor: string;
  action: string;
  target_type: string;
  target_id: string;
  since: string;
  until: string;
  limit: string;
};

const EMPTY_DRAFT: FilterDraft = {
  q: "",
  source: "",
  outcome: "",
  actor: "",
  action: "",
  target_type: "",
  target_id: "",
  since: "",
  until: "",
  limit: String(OPERATION_AUDIT_DEFAULT_LIMIT),
};

function draftFromFilters(filters: QueryFilters): FilterDraft {
  return {
    q: filters.q,
    source: filters.source,
    outcome: filters.outcome,
    actor: filters.actor,
    action: filters.action,
    target_type: filters.target_type,
    target_id: filters.target_id,
    since: filters.since,
    until: filters.until,
    limit: String(normalizeOperationAuditLimit(filters.limit)),
  };
}

type ExtraPages = {
  forURL: string;
  items: OperationAuditItem[];
  cursor: string;
  hasMore: boolean;
  total: number;
  refreshedAt: string;
};

const EMPTY_MORE: ExtraPages = {
  forURL: "",
  items: [],
  cursor: "",
  hasMore: false,
  total: 0,
  refreshedAt: "",
};

function parseAuditPage(payload: unknown, url: string): OperationAuditList {
  const result = operationAuditListSchema.safeParse(payload);
  if (result.success) {
    return result.data;
  }
  const issue = result.error.issues[0];
  const path = issue && issue.path.length > 0 ? issue.path.map(String).join(".") : "(root)";
  throw new Error(`unexpected response from ${url}: ${path}: ${issue?.message ?? "invalid payload"}`);
}

export function OperationAuditsPanel() {
  const { t } = useI18n();
  const refreshAll = useRefresh();
  const [filters, setFilters] = useQueryStates(
    {
      q: parseAsString.withDefault(""),
      source: parseAsString.withDefault(""),
      outcome: parseAsString.withDefault(""),
      actor: parseAsString.withDefault(""),
      action: parseAsString.withDefault(""),
      target_type: parseAsString.withDefault(""),
      target_id: parseAsString.withDefault(""),
      since: parseAsString.withDefault(""),
      until: parseAsString.withDefault(""),
      limit: parseAsInteger.withDefault(OPERATION_AUDIT_DEFAULT_LIMIT),
    },
    FILTER_STATE_OPTIONS,
  );

  const [draft, setDraft] = useState<FilterDraft>(() => draftFromFilters(filters));
  // The committed filters live in the URL; when Back/Forward changes them the
  // draft follows so the form never disagrees with the request on screen.
  useEffect(() => {
    setDraft({
      q: filters.q,
      source: filters.source,
      outcome: filters.outcome,
      actor: filters.actor,
      action: filters.action,
      target_type: filters.target_type,
      target_id: filters.target_id,
      since: filters.since,
      until: filters.until,
      limit: String(normalizeOperationAuditLimit(filters.limit)),
    });
  }, [
    filters.q,
    filters.source,
    filters.outcome,
    filters.actor,
    filters.action,
    filters.target_type,
    filters.target_id,
    filters.since,
    filters.until,
    filters.limit,
  ]);

  const requestURL = useMemo(
    () =>
      buildOperationAuditURL({
        q: filters.q,
        source: filters.source,
        outcome: filters.outcome,
        actor: filters.actor,
        action: filters.action,
        target_type: filters.target_type,
        target_id: filters.target_id,
        since: filters.since,
        until: filters.until,
        limit: filters.limit,
      }),
    [
      filters.q,
      filters.source,
      filters.outcome,
      filters.actor,
      filters.action,
      filters.target_type,
      filters.target_id,
      filters.since,
      filters.until,
      filters.limit,
    ],
  );

  const audits = useJSON<OperationAuditList>(requestURL, [], {
    schema: operationAuditListSchema,
    // A filter change must not show the previous filter's rows while its own
    // first page is in flight.
    placeholderData: undefined,
  });

  const [more, setMore] = useState<ExtraPages>(EMPTY_MORE);
  const [loadingMore, setLoadingMore] = useState(false);
  const [moreError, setMoreError] = useState<{ forURL: string; message: string } | null>(null);
  const loadingMoreRef = useRef(false);
  const requestURLRef = useRef(requestURL);
  requestURLRef.current = requestURL;
  const epochRef = useRef(0);

  // A new filter set is a new list: appended pages and any load-more error
  // belong to the old request URL and must not leak into the new one. The epoch
  // also invalidates an in-flight "Load more" that finishes after a round trip
  // through another filter set.
  // biome-ignore lint/correctness/useExhaustiveDependencies: requestURL is the reset trigger.
  useEffect(() => {
    epochRef.current += 1;
    loadingMoreRef.current = false;
    setLoadingMore(false);
    setMoreError(null);
    setMore(EMPTY_MORE);
  }, [requestURL]);

  const firstPage = audits.data;
  const extra = more.forURL === requestURL ? more : null;
  const items = useMemo(() => [...(firstPage?.items ?? []), ...(extra?.items ?? [])], [firstPage, extra]);
  const total = extra ? extra.total : (firstPage?.total ?? 0);
  const hasMore = extra ? extra.hasMore : Boolean(firstPage?.has_more);
  const cursor = extra ? extra.cursor : (firstPage?.next_cursor ?? "");
  const refreshedAt = extra?.refreshedAt || firstPage?.refreshed_at || "";
  const appendError = moreError?.forURL === requestURL ? moreError.message : "";
  const activeFilterCount = operationAuditActiveFilterCount(filters);
  const loaded = Boolean(firstPage);

  const resetPaging = useCallback(() => {
    loadingMoreRef.current = false;
    setLoadingMore(false);
    setMoreError(null);
    setMore(EMPTY_MORE);
  }, []);

  const handleRefresh = useCallback(() => {
    resetPaging();
    refreshAll();
  }, [resetPaging, refreshAll]);

  const handleLoadMore = useCallback(async () => {
    if (loadingMoreRef.current || !cursor) {
      return;
    }
    const baseURL = requestURL;
    const baseEpoch = epochRef.current;
    const nextCursor = cursor;
    const baseTotal = firstPage?.total ?? 0;
    const stillCurrent = () => requestURLRef.current === baseURL && epochRef.current === baseEpoch;
    loadingMoreRef.current = true;
    setLoadingMore(true);
    setMoreError(null);
    try {
      const url = buildOperationAuditURL({
        q: filters.q,
        source: filters.source,
        outcome: filters.outcome,
        actor: filters.actor,
        action: filters.action,
        target_type: filters.target_type,
        target_id: filters.target_id,
        since: filters.since,
        until: filters.until,
        limit: filters.limit,
        cursor: nextCursor,
      });
      const page = parseAuditPage(await requestJSON<unknown>(url), url);
      if (!stillCurrent()) {
        return;
      }
      setMore((current) => {
        const base =
          current.forURL === baseURL
            ? current
            : { forURL: baseURL, items: [], cursor: "", hasMore: false, total: baseTotal, refreshedAt: "" };
        return {
          forURL: baseURL,
          items: [...base.items, ...page.items],
          cursor: page.next_cursor ?? "",
          hasMore: page.has_more,
          total: page.total,
          refreshedAt: page.refreshed_at,
        };
      });
    } catch (failure) {
      if (!stillCurrent()) {
        return;
      }
      setMoreError({ forURL: baseURL, message: failure instanceof Error ? failure.message : String(failure) });
    } finally {
      if (stillCurrent()) {
        loadingMoreRef.current = false;
        setLoadingMore(false);
      }
    }
  }, [
    cursor,
    filters.q,
    filters.source,
    filters.outcome,
    filters.actor,
    filters.action,
    filters.target_type,
    filters.target_id,
    filters.since,
    filters.until,
    filters.limit,
    firstPage?.total,
    requestURL,
  ]);

  const applyFilters = (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    const limit = normalizeOperationAuditLimit(draft.limit);
    setDraft((current) => ({ ...current, limit: String(limit) }));
    resetPaging();
    void setFilters({
      q: draft.q.trim(),
      source: draft.source,
      outcome: draft.outcome,
      actor: draft.actor.trim(),
      action: draft.action.trim(),
      target_type: draft.target_type.trim(),
      target_id: draft.target_id.trim(),
      since: draft.since.trim(),
      until: draft.until.trim(),
      limit,
    });
  };

  const resetFilters = useCallback(() => {
    setDraft({ ...EMPTY_DRAFT });
    resetPaging();
    void setFilters({
      q: null,
      source: null,
      outcome: null,
      actor: null,
      action: null,
      target_type: null,
      target_id: null,
      since: null,
      until: null,
      limit: null,
    });
  }, [resetPaging, setFilters]);

  const getRowId = useCallback((item: OperationAuditItem) => item.id, []);

  const columns = useMemo<DataTableColumn<OperationAuditItem>[]>(
    () => [
      {
        id: "occurred_at",
        header: t("system.auditColTime"),
        sortValue: (item) => item.occurred_at,
        cell: (item) => <span className="text-xs tabular-nums">{formatDateTime(item.occurred_at)}</span>,
      },
      {
        id: "source",
        header: t("system.auditFilterSource"),
        sortValue: (item) => item.source,
        cell: (item) => <SourceCell source={item.source} />,
      },
      {
        id: "actor",
        header: t("system.auditFilterActor"),
        sortValue: (item) => {
          const actor = operationAuditActorView(item);
          return actor.username || operationAuditTokenRef(actor);
        },
        cell: (item) => <ActorCell item={item} />,
      },
      {
        id: "action",
        header: t("system.auditFilterAction"),
        sortValue: (item) => item.action,
        cell: (item) =>
          item.action ? (
            <code className="font-mono text-xs whitespace-normal break-all">{item.action}</code>
          ) : (
            <span className="text-muted-foreground">—</span>
          ),
      },
      {
        id: "target",
        header: t("system.auditColTarget"),
        sortValue: (item) => {
          const target = operationAuditTargetView(item);
          return target.primary;
        },
        cell: (item) => <TargetCell item={item} />,
        className: "min-w-[11rem] whitespace-normal",
      },
      {
        id: "outcome",
        header: t("system.auditFilterOutcome"),
        sortValue: (item) => item.outcome,
        cell: (item) => <OutcomeCell item={item} />,
      },
      {
        id: "route",
        header: t("system.auditColRoute"),
        sortValue: (item) => {
          const route = operationAuditRouteView(item);
          return [route.method, route.route].filter(Boolean).join(" ");
        },
        cell: (item) => <RouteCell item={item} />,
        className: "min-w-[12rem] whitespace-normal",
      },
      {
        id: "request_id",
        header: t("system.auditColRequestId"),
        sortValue: (item) => item.request_id,
        cell: (item) =>
          item.request_id ? (
            <code className="font-mono text-xs whitespace-normal break-all">{item.request_id}</code>
          ) : (
            <span className="text-muted-foreground">—</span>
          ),
        className: "max-w-[12rem]",
      },
      {
        id: "client_ip",
        header: t("system.auditColClientIp"),
        sortValue: (item) => item.client_ip,
        cell: (item) =>
          item.client_ip ? <code className="font-mono text-xs">{item.client_ip}</code> : <span className="text-muted-foreground">—</span>,
      },
      {
        id: "user_agent",
        header: t("system.auditColUserAgent"),
        sortValue: (item) => item.user_agent,
        cell: (item) =>
          item.user_agent ? (
            <span className="block max-w-[18rem] truncate" title={item.user_agent}>
              {item.user_agent}
            </span>
          ) : (
            <span className="text-muted-foreground">—</span>
          ),
      },
      {
        id: "change_summary",
        header: t("system.auditColChangeSummary"),
        sortValue: (item) => operationAuditChangeSummaryCompact(item.change_summary),
        cell: (item) => <ChangeSummaryCell summary={item.change_summary} />,
        className: "max-w-[24rem] whitespace-normal",
      },
    ],
    [t],
  );

  const emptyState = useMemo(
    () =>
      activeFilterCount > 0 ? (
        <EmptyState
          title={t("system.auditEmptyFiltered")}
          detail={t("system.auditEmptyFilteredDetail")}
          action={
            <Button variant="ghost" type="button" onClick={resetFilters}>
              {t("common.reset")}
            </Button>
          }
        />
      ) : (
        <EmptyState title={t("system.auditEmpty")} detail={t("system.auditEmptyDetail")} />
      ),
    [activeFilterCount, resetFilters, t],
  );

  const pagination = (
    <div className="flex flex-wrap items-center justify-between gap-2 px-3 py-2">
      <div className="flex flex-wrap items-center gap-2">
        <span className="text-xs text-muted-foreground">
          {hasMore
            ? t("system.auditShowing", { loaded: formatCount(items.length), total: formatCount(total) })
            : t("system.auditAllLoaded", { total: formatCount(total) })}
        </span>
        {hasMore ? <InlineTag tone="gold">{t("system.auditHasMore")}</InlineTag> : null}
        {refreshedAt ? (
          <span className="text-xs text-muted-foreground">{t("system.auditRefreshed", { time: formatDateTime(refreshedAt) })}</span>
        ) : null}
      </div>
      {hasMore ? (
        <Button
          variant="ghost"
          size="sm"
          type="button"
          disabled={loadingMore || !cursor}
          onClick={() => {
            void handleLoadMore();
          }}
        >
          {loadingMore ? t("system.auditLoadingMore") : t("system.auditLoadMore")}
        </Button>
      ) : null}
    </div>
  );

  return (
    <SystemPanel
      title={t("system.auditTitle")}
      description={t("system.auditIntro")}
      actions={
        <>
          <InlineTag tone={total > 0 ? "accent" : "default"}>
            {t("system.auditTotal", { count: loaded ? formatCount(total) : "—" })}
          </InlineTag>
          <Button variant="ghost" type="button" onClick={handleRefresh}>
            {t("common.refresh")}
          </Button>
        </>
      }
    >
      {/* The page-size input carries min/max attributes, but applyFilters owns
          the clamp so out-of-range drafts become 200/1 instead of being
          blocked by native constraint validation before the request. */}
      <form onSubmit={applyFilters} noValidate>
        <FilterBar
          activeCount={activeFilterCount}
          collapsible
          actions={
            <>
              <Button variant="primary" type="submit">
                {t("common.apply")}
              </Button>
              <Button variant="ghost" type="button" onClick={resetFilters}>
                {t("common.reset")}
              </Button>
            </>
          }
        >
          <FilterField label={t("system.auditFilterQ")}>
            {({ id }) => (
              <Input
                id={id}
                className="w-[240px]"
                type="search"
                placeholder={t("system.auditFilterQPlaceholder")}
                value={draft.q}
                onChange={(event) => setDraft((current) => ({ ...current, q: event.target.value }))}
              />
            )}
          </FilterField>
          <FilterField label={t("system.auditFilterSource")}>
            {({ id }) => (
              <select
                id={id}
                className={`${SELECT_CLASS} w-[160px]`}
                value={draft.source}
                onChange={(event) => setDraft((current) => ({ ...current, source: event.target.value }))}
              >
                <option value="">{t("system.auditFilterAllSources")}</option>
                {OPERATION_AUDIT_SOURCES.map((source) => {
                  const key = operationAuditSourceLabelKey(source);
                  return (
                    <option key={source} value={source}>
                      {key ? t(key) : source}
                    </option>
                  );
                })}
              </select>
            )}
          </FilterField>
          <FilterField label={t("system.auditFilterOutcome")}>
            {({ id }) => (
              <select
                id={id}
                className={`${SELECT_CLASS} w-[150px]`}
                value={draft.outcome}
                onChange={(event) => setDraft((current) => ({ ...current, outcome: event.target.value }))}
              >
                <option value="">{t("system.auditFilterAllOutcomes")}</option>
                {OPERATION_AUDIT_OUTCOMES.map((outcome) => {
                  const key = operationAuditOutcomeLabelKey(outcome);
                  return (
                    <option key={outcome} value={outcome}>
                      {key ? t(key) : outcome}
                    </option>
                  );
                })}
              </select>
            )}
          </FilterField>
          <FilterField label={t("system.auditFilterActor")}>
            {({ id }) => (
              <Input
                id={id}
                className="w-[170px]"
                type="text"
                placeholder={t("system.auditFilterActorPlaceholder")}
                value={draft.actor}
                onChange={(event) => setDraft((current) => ({ ...current, actor: event.target.value }))}
              />
            )}
          </FilterField>
          <FilterField label={t("system.auditFilterAction")}>
            {({ id }) => (
              <Input
                id={id}
                className="w-[190px]"
                type="text"
                placeholder={t("system.auditFilterActionPlaceholder")}
                value={draft.action}
                onChange={(event) => setDraft((current) => ({ ...current, action: event.target.value }))}
              />
            )}
          </FilterField>
          <FilterField label={t("system.auditFilterTargetType")}>
            {({ id }) => (
              <Input
                id={id}
                className="w-[160px]"
                type="text"
                placeholder={t("system.auditFilterTargetTypePlaceholder")}
                value={draft.target_type}
                onChange={(event) => setDraft((current) => ({ ...current, target_type: event.target.value }))}
              />
            )}
          </FilterField>
          <FilterField label={t("system.auditFilterTargetId")}>
            {({ id }) => (
              <Input
                id={id}
                className="w-[180px]"
                type="text"
                placeholder={t("system.auditFilterTargetIdPlaceholder")}
                value={draft.target_id}
                onChange={(event) => setDraft((current) => ({ ...current, target_id: event.target.value }))}
              />
            )}
          </FilterField>
          <FilterField label={t("system.auditFilterSince")}>
            {({ id }) => (
              <Input
                id={id}
                className="w-[200px]"
                type="text"
                placeholder={`${t("system.auditFilterSince")} · YYYY-MM-DD`}
                value={draft.since}
                onChange={(event) => setDraft((current) => ({ ...current, since: event.target.value }))}
              />
            )}
          </FilterField>
          <FilterField label={t("system.auditFilterUntil")}>
            {({ id }) => (
              <Input
                id={id}
                className="w-[200px]"
                type="text"
                placeholder={`${t("system.auditFilterUntil")} · YYYY-MM-DD`}
                value={draft.until}
                onChange={(event) => setDraft((current) => ({ ...current, until: event.target.value }))}
              />
            )}
          </FilterField>
          <FilterField label={t("system.auditFilterLimit")}>
            {({ id }) => (
              <Input
                id={id}
                className="w-[110px]"
                type="number"
                min="1"
                max="200"
                step="1"
                placeholder={t("system.auditFilterLimit")}
                value={draft.limit}
                onChange={(event) => setDraft((current) => ({ ...current, limit: event.target.value }))}
              />
            )}
          </FilterField>
        </FilterBar>
      </form>
      <p className={`${MUTED} system-note m-0`}>{t("system.auditFilterHint")}</p>

      <AsyncBoundary
        loading={audits.loading}
        error={audits.error || null}
        data={audits.data}
        skeleton={<SkeletonTable rows={5} columns={6} />}
        onRetry={handleRefresh}
        errorTitle={t("system.auditLoadError")}
      >
        {() => (
          <>
            {appendError ? (
              <ErrorState
                title={t("system.auditLoadError")}
                message={appendError}
                onRetry={() => {
                  void handleLoadMore();
                }}
                className="mb-3"
              />
            ) : null}
            <DataTable
              name="system-operation-audits"
              rows={items}
              columns={columns}
              getRowId={getRowId}
              label={t("system.auditTitle")}
              framed
              empty={emptyState}
              pagination={pagination}
            />
          </>
        )}
      </AsyncBoundary>
    </SystemPanel>
  );
}

function SourceCell({ source }: { source: string }) {
  const { t } = useI18n();
  if (!source) {
    return <span className="text-muted-foreground">—</span>;
  }
  const key = operationAuditSourceLabelKey(source);
  return <InlineTag tone={operationAuditSourceTone(source)}>{key ? t(key) : source}</InlineTag>;
}

function ActorCell({ item }: { item: OperationAuditItem }) {
  const { t } = useI18n();
  const actor = operationAuditActorView(item);
  const roleLabel = actor.role ? (actor.roleKey ? t(actor.roleKey) : actor.role) : "";
  const tokenRef = operationAuditTokenRef(actor);
  if (!actor.username && !tokenRef) {
    return <span className="text-muted-foreground">—</span>;
  }
  return (
    <div className="grid min-w-[9rem] gap-0.5">
      {actor.username || roleLabel ? (
        <div className="flex flex-wrap items-center gap-1.5">
          {actor.username ? <strong className="font-medium">{actor.username}</strong> : null}
          {roleLabel ? <InlineTag tone="default">{roleLabel}</InlineTag> : null}
        </div>
      ) : null}
      {tokenRef ? (
        <span className="text-xs text-muted-foreground">
          {t("system.auditTokenLabel")} <code className="font-mono text-foreground">{tokenRef}</code>
        </span>
      ) : null}
    </div>
  );
}

function TargetCell({ item }: { item: OperationAuditItem }) {
  const target = operationAuditTargetView(item);
  if (!target.primary) {
    return <span className="text-muted-foreground">—</span>;
  }
  return (
    <div className="grid max-w-[18rem] gap-0.5">
      <span className="font-medium break-words">{target.primary}</span>
      {target.secondary ? <span className="font-mono text-xs break-all text-muted-foreground">{target.secondary}</span> : null}
    </div>
  );
}

function OutcomeCell({ item }: { item: OperationAuditItem }) {
  const { t } = useI18n();
  const key = operationAuditOutcomeLabelKey(item.outcome);
  const label = key ? t(key) : item.outcome || "—";
  return (
    <div className="flex min-w-[7rem] flex-wrap items-center gap-1.5">
      <InlineTag tone={operationAuditOutcomeTone(item.outcome)}>{label}</InlineTag>
      {item.error_code ? <code className="font-mono text-xs text-danger-strong">{item.error_code}</code> : null}
    </div>
  );
}

function RouteCell({ item }: { item: OperationAuditItem }) {
  const route = operationAuditRouteView(item);
  if (!route.method && !route.route) {
    return <span className="text-muted-foreground">—</span>;
  }
  return (
    <div className="grid max-w-[18rem] gap-0.5">
      {route.method ? <code className="font-mono text-xs font-semibold">{route.method}</code> : null}
      {route.route ? <code className="font-mono text-xs break-all text-muted-foreground">{route.route}</code> : null}
    </div>
  );
}

function ChangeSummaryCell({ summary }: { summary: Record<string, unknown> }) {
  const { t } = useI18n();
  const count = operationAuditChangeSummaryCount(summary);
  if (count === 0) {
    return <span className="text-muted-foreground">—</span>;
  }
  const compact = operationAuditChangeSummaryCompact(summary);
  const pretty = operationAuditChangeSummaryPretty(summary);
  return (
    <div className="grid max-w-[22rem] gap-1">
      <code className="block truncate font-mono text-xs text-muted-foreground" title={compact}>
        {compact}
      </code>
      {pretty ? (
        <details>
          <summary className="cursor-pointer text-xs text-brand select-none hover:underline">{t("system.auditChangeDetails")}</summary>
          <pre className="mt-1 max-h-64 overflow-auto rounded-md border border-border-subtle bg-secondary p-2 font-mono text-xs whitespace-pre-wrap break-words">
            {pretty}
          </pre>
        </details>
      ) : null}
    </div>
  );
}
