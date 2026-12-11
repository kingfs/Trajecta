import { Trash2 } from "lucide-react";
import { type FormEvent, useCallback, useEffect, useMemo, useState } from "react";
import { AsyncBoundary } from "@/components/patterns/async-boundary";
import { InlineTag } from "@/components/patterns/badges";
import { useConfirm } from "@/components/patterns/confirm-dialog";
import { DataPagination as Pager } from "@/components/patterns/data-pagination";
import { DataTable, type DataTableColumn } from "@/components/patterns/data-table";
import { EmptyState } from "@/components/patterns/empty-state";
import { FilterBar, FilterField } from "@/components/patterns/filter-bar";
import { PANEL } from "@/components/patterns/surface";
import { FILTER_STATE_OPTIONS, parseAsInteger, parseAsString, useQueryStates } from "@/components/patterns/url-state";
import { Button } from "@/components/ui/button";
import { Card } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { useJSON } from "@/hooks/useJSON";
import { useRefresh } from "@/hooks/useRefresh";
import { apiPaths, apiURL, deleteJSON, postJSON } from "@/lib/api";
import { secretSuppressionInputSchema } from "@/lib/api/writeSchemas";
import { useI18n } from "@/lib/i18n";
import { formatDateTime } from "@/lib/monitor";
import { useWriteMutation } from "@/lib/mutations";

const PAGE_SIZE = 25;

const PANEL_HEAD = "mb-0 flex flex-wrap items-start justify-between gap-3 border-b border-border-subtle px-5 py-4";
const PANEL_BODY = "flex flex-col gap-4 p-5";
const SECTION_TITLE = "text-base font-semibold text-foreground";
const TAG_ROW = "flex flex-wrap items-center gap-1.5";
const MUTED = "text-xs leading-relaxed text-muted-foreground";
const LABEL = "text-label font-semibold uppercase tracking-[0.08em] text-faint";
const SUPPRESSION_FORM =
  "suppression-form-grid grid grid-cols-1 items-end gap-3 min-[900px]:grid-cols-[minmax(0,0.8fr)_minmax(0,1.6fr)_minmax(0,1fr)_auto]";
const SUPPRESSION_FIELD = "suppression-field grid min-w-0 gap-1";

type Suppression = {
  id: number;
  rule?: string;
  reason?: string;
  real?: string;
  created_at: string;
  decode_error?: boolean;
};

type SuppressionList = {
  items: Suppression[] | null;
  total: number;
  total_pages?: number;
  rules?: string[];
  available?: boolean;
};

/**
 * The false-positive list.
 *
 * A mapping delete cleans up the recorded real-to-stand-in pair; it does not
 * stop the detector from matching the value again. This page is the other
 * decision: while an entry exists, the Vault skips the matching rule/value
 * before rendering a stand-in, so no mapping, mask event or audit row is
 * produced. The rule and the note are kept so the detector can be tuned against
 * what was suppressed later.
 */
export function SecretSuppressionsPanel() {
  const { t } = useI18n();
  const confirm = useConfirm();
  const refresh = useRefresh();
  // The filter is URL state. nuqs parses and writes the same `q`/`page`
  // parameters this page used to mirror into `useState`; `clearOnDefault` keeps
  // the canonical URL short (`/quality?tab=suppressions`, not `?q=&page=1`).
  const [filters, setFilters] = useQueryStates(
    {
      q: parseAsString.withDefault(""),
      page: parseAsInteger.withDefault(1),
    },
    FILTER_STATE_OPTIONS,
  );
  const q = filters.q;
  // The server clamps the response to the served range, but the pager reads the
  // URL. Keep the displayed page at least 1 so a hand-written `?page=0` still
  // requests the first page.
  const page = Math.max(1, filters.page);

  const [query, setQuery] = useState(q);
  const [rule, setRule] = useState("");
  const [real, setReal] = useState("");
  const [reason, setReason] = useState("");

  useEffect(() => {
    setQuery(q);
  }, [q]);

  const params = new URLSearchParams({ page: String(page), page_size: String(PAGE_SIZE) });
  if (q) {
    params.set("q", q);
  }
  const suppressions = useJSON<SuppressionList>(apiURL(apiPaths.secretSuppressions, params), [page, q]);
  const data = suppressions.data;
  const total = data?.total ?? 0;
  const totalPages = Math.max(1, data?.total_pages ?? 1);
  const rules = data?.rules ?? [];
  const available = data?.available !== false;

  // Deleting the last row of the last page leaves the URL pointing past the
  // served range; the server clamps the response, but the pager reads the query
  // parameter. Pull the URL back to the page that still exists.
  useEffect(() => {
    if (data && page > totalPages) {
      void setFilters({ page: totalPages <= 1 ? null : totalPages });
    }
  }, [data, page, totalPages, setFilters]);

  const add = useWriteMutation({
    mutationFn: (payload: { rule: string; real: string; reason: string }) => postJSON(apiPaths.secretSuppressions, payload),
    inputSchema: secretSuppressionInputSchema,
    success: "quality.suppressions.added",
    error: "quality.suppressions.addError",
    onSuccess: () => {
      setRule("");
      setReal("");
      setReason("");
      refresh();
    },
  });

  const remove = useWriteMutation({
    mutationFn: (id: number) => deleteJSON(apiPaths.secretSuppression(id)),
    success: "quality.suppressions.deleted",
    error: "quality.suppressions.deleteError",
    onSuccess: () => refresh(),
  });
  const busyID = remove.isPending ? remove.variables : null;

  const submit = (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    if (!real) {
      return;
    }
    add.mutate({ rule: rule.trim(), real, reason: reason.trim() });
  };
  const applySearch = (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    void setFilters({ q: query.trim(), page: null });
  };
  const resetSearch = useCallback(() => {
    setQuery("");
    void setFilters({ q: null, page: null });
  }, [setFilters]);
  const setPage = (nextPage: number) => {
    void setFilters({ page: nextPage <= 1 ? null : nextPage });
  };
  const confirmDelete = useCallback(
    async (item: Suppression) => {
      if (!(await confirm({ title: t("quality.suppressions.deleteConfirm"), tone: "danger" }))) return;
      remove.mutate(item.id);
    },
    [confirm, t, remove.mutate],
  );

  // The table rebuilds its row model when either array changes identity, so
  // both are memoised; the empty state is a node for the same reason.
  const rows = useMemo(() => data?.items ?? [], [data]);
  const emptyState = useMemo(
    () => (
      <EmptyState
        title={q ? t("quality.suppressions.emptySearch") : t("quality.suppressions.empty")}
        detail={t("quality.suppressions.emptyDetail")}
        action={
          q ? (
            <Button variant="ghost" type="button" onClick={resetSearch}>
              {t("common.reset")}
            </Button>
          ) : null
        }
      />
    ),
    [q, t, resetSearch],
  );
  const getRowId = useCallback((item: Suppression) => String(item.id), []);
  const columns = useMemo<DataTableColumn<Suppression>[]>(
    () => [
      {
        id: "rule",
        header: t("quality.suppressions.rule"),
        sortValue: (item) => item.rule,
        cell: (item) => (
          <strong className="mono font-mono text-sm font-semibold text-foreground">
            {item.rule || t("quality.suppressions.allRules")}
          </strong>
        ),
      },
      {
        id: "value",
        header: t("quality.suppressions.value"),
        sortValue: (item) => item.real,
        // A 132-character key must wrap instead of widening the table.
        className: "max-w-[28rem] whitespace-normal break-words",
        cell: (item) =>
          item.decode_error ? (
            <span className="text-muted-foreground">{t("quality.suppressions.decodeError")}</span>
          ) : (
            <code className="mono font-mono text-xs">{item.real}</code>
          ),
      },
      {
        id: "reason",
        header: t("quality.suppressions.reason"),
        sortValue: (item) => item.reason,
        cell: (item) => item.reason || t("quality.suppressions.noReason"),
      },
      {
        id: "created",
        header: t("common.created"),
        sortValue: (item) => item.created_at,
        cell: (item) => formatDateTime(item.created_at),
      },
      {
        id: "actions",
        header: t("common.actions"),
        fixed: true,
        cell: (item) => (
          <Button
            variant="danger"
            size="sm"
            disabled={busyID === item.id}
            onClick={() => {
              void confirmDelete(item);
            }}
          >
            <Trash2 size={13} aria-hidden="true" />
            <span>{t("quality.suppressions.delete")}</span>
          </Button>
        ),
      },
    ],
    [busyID, confirmDelete, t],
  );

  if (data && !available) {
    return (
      <Card as="section" className={PANEL}>
        <div className={`${PANEL_HEAD} panel-head`}>
          <div className="min-w-0">
            <h2 className={SECTION_TITLE}>{t("quality.suppressions.title")}</h2>
            <span className={`block ${MUTED} trace-subline`}>{t("quality.suppressions.subtitle")}</span>
          </div>
        </div>
        <div className={PANEL_BODY}>
          <EmptyState title={t("quality.suppressions.unavailable")} detail={t("quality.suppressions.unavailableDetail")} />
        </div>
      </Card>
    );
  }

  return (
    <>
      <Card as="section" className={PANEL}>
        <div className={`${PANEL_HEAD} panel-head`}>
          <div className="min-w-0">
            <h2 className={SECTION_TITLE}>{t("quality.suppressions.addTitle")}</h2>
            <span className={`block ${MUTED} trace-subline`}>{t("quality.suppressions.addHint")}</span>
          </div>
        </div>
        <div className={PANEL_BODY}>
          <form className={SUPPRESSION_FORM} onSubmit={submit}>
            <label className={SUPPRESSION_FIELD} htmlFor="suppression-rule">
              <span className={`${LABEL} credential-mask-label`}>{t("quality.suppressions.rule")}</span>
              <Input
                id="suppression-rule"
                list="secret-suppression-rules"
                placeholder={t("quality.suppressions.rulePlaceholder")}
                value={rule}
                onChange={(event) => setRule(event.target.value)}
              />
            </label>
            <datalist id="secret-suppression-rules">
              {rules.map((name) => (
                <option key={name} value={name} />
              ))}
            </datalist>
            <label className={SUPPRESSION_FIELD} htmlFor="suppression-value">
              <span className={`${LABEL} credential-mask-label`}>{t("quality.suppressions.value")}</span>
              <Input
                id="suppression-value"
                className="mono"
                placeholder={t("quality.suppressions.valuePlaceholder")}
                value={real}
                onChange={(event) => setReal(event.target.value)}
              />
            </label>
            <label className={SUPPRESSION_FIELD} htmlFor="suppression-reason">
              <span className={`${LABEL} credential-mask-label`}>{t("quality.suppressions.reason")}</span>
              <Input
                id="suppression-reason"
                placeholder={t("quality.suppressions.reasonPlaceholder")}
                value={reason}
                onChange={(event) => setReason(event.target.value)}
              />
            </label>
            <Button variant="primary" type="submit" disabled={add.isPending || !real}>
              {add.isPending ? t("quality.suppressions.adding") : t("quality.suppressions.add")}
            </Button>
          </form>
        </div>
      </Card>

      <Card as="section" className={PANEL}>
        <div className={`${PANEL_HEAD} panel-head`}>
          <div className="min-w-0">
            <h2 className={SECTION_TITLE}>{t("quality.suppressions.title")}</h2>
            <span className={`block ${MUTED} trace-subline`}>{t("quality.suppressions.subtitle")}</span>
          </div>
          <div className={`${TAG_ROW} panel-head-actions`}>
            <InlineTag tone={total ? "gold" : "default"}>
              {q ? t("quality.suppressions.matchCount", { count: total }) : t("quality.suppressions.count", { count: total })}
            </InlineTag>
            <Button variant="ghost" type="button" onClick={() => refresh()}>
              {t("common.refresh")}
            </Button>
            <Pager page={page} totalPages={totalPages} onChange={setPage} />
          </div>
        </div>
        <div className={PANEL_BODY}>
          <p className={`${MUTED} system-note`}>{t("quality.suppressions.hint")}</p>

          <form onSubmit={applySearch}>
            <FilterBar
              actions={
                <>
                  <Button variant="ghost" type="submit">
                    {t("quality.suppressions.search")}
                  </Button>
                  <Button variant="ghost" type="button" onClick={resetSearch}>
                    {t("common.reset")}
                  </Button>
                </>
              }
            >
              <FilterField label={t("quality.suppressions.search")}>
                {({ id }) => (
                  <Input
                    id={id}
                    className="min-w-[220px]"
                    type="search"
                    placeholder={t("quality.suppressions.searchPlaceholder")}
                    value={query}
                    onChange={(event) => setQuery(event.target.value)}
                  />
                )}
              </FilterField>
            </FilterBar>
          </form>

          {/* AsyncBoundary owns loading and error; DataTable's own props stay unset
              so the skeleton is not drawn twice, and it owns the empty state. */}
          <AsyncBoundary
            loading={suppressions.loading}
            error={suppressions.error}
            data={data}
            onRetry={() => refresh()}
            errorTitle={t("quality.suppressions.loadError")}
          >
            {() => (
              <DataTable
                name="quality-suppressions"
                rows={rows}
                columns={columns}
                getRowId={getRowId}
                label={t("quality.suppressions.title")}
                empty={emptyState}
              />
            )}
          </AsyncBoundary>
        </div>
      </Card>
    </>
  );
}
