import React, { useEffect, useMemo, useState } from "react";
import { useSearchParams } from "react-router-dom";
import { toast } from "sonner";
import { Columns3, Download, Filter, Search } from "lucide-react";
import { Button } from "../../components/ui/button";
import { Input } from "../../components/ui/input";
import { Badge } from "../../components/ui/badge";
import { DataTable } from "../../components/ui/data-table";
import { Dialog, DialogClose, DialogContent, DialogFooter, DialogHeader, DialogTitle } from "../../components/ui/dialog";
import { MetricTile } from "../../components/ui/metric-tile";
import { Popover, PopoverContent, PopoverTrigger } from "../../components/ui/popover";
import { SegmentedControl, SegmentedControlItem } from "../../components/ui/segmented-control";
import { Sheet, SheetContent, SheetSection, SheetSectionTitle } from "../../components/ui/sheet";
import { Panel } from "../../components/ui/surface";
import { ErrorRegion, LoadingRegion } from "../../components/ui/states";
import { EmptyState } from "../../components/common/EmptyState";
import { Pager } from "../../components/common/Pager";
import { useJSON } from "../../hooks/useJSON";
import { useRefresh } from "../../hooks/useRefresh";
import { apiPaths, apiURL, postJSON, requestJSON } from "../../lib/api";
import { useI18n } from "../../lib/i18n";
import { canOpenSystemPage } from "../../lib/nav";
import { formatDateTime, formatRawNumber, formatTokenCount, normalizeListWindow, setOrDeleteParam } from "../../lib/monitor";
import {
  DENSITY_COMPACT,
  DENSITY_COMFORTABLE,
  PROJECTS_COLUMNS_KEY,
  formatDensityParam,
  formatSortParam,
  parseDensityParam,
  parsePageParam,
  parseSortParam,
  readColumnVisibility,
  sanitizeSort,
  downloadCSV,
  toggleColumnAndPersist,
} from "./table-state";

/*
 * 流量 → 项目.
 *
 * A project is the directory a client harness declared about itself in the
 * request prompt, not a path a model touched, so a session with no declaration
 * is in no project at all. Two controls make that honest over time:
 *
 * - 识别健康 counts the declaration blocks that produced no usable project,
 *   which is how a harness changing its prompt format becomes visible instead
 *   of silently lowering the attribution rate;
 * - 合并 lets an operator declare that two paths are the same project (a
 *   container mount and the host checkout, a worktree and its repository).
 *   A merge is applied when reading, so it rewrites no history and deleting
 *   the alias undoes it.
 *
 * The list itself is the same table idiom as the other two tabs: page, sort and
 * row density in the URL, visible columns per browser, and the details in a
 * drawer so the table stays put while a merge is decided.
 */
const PAGE_SIZE = 50;

const COLUMN_DEFS = [
  { id: "root", labelKey: "projects.directory", sortable: true, width: "minmax(0,2fr)", csv: (item) => item.root },
  { id: "sessions", labelKey: "projects.sessions", sortable: true, width: "96px", csv: (item) => item.session_count ?? 0 },
  { id: "requests", labelKey: "common.requests", sortable: true, width: "96px", csv: (item) => item.request_count ?? 0 },
  { id: "tokens", labelKey: "common.tokens", sortable: true, width: "104px", csv: (item) => item.total_tokens ?? 0 },
  { id: "lastSeen", labelKey: "projects.lastActive", sortable: true, width: "148px", csv: (item) => item.last_seen || "" },
];

const COLUMN_IDS = COLUMN_DEFS.map((column) => column.id);

export function ProjectsPanel() {
  const { t } = useI18n();
  const refresh = useRefresh();
  const [searchParams, setSearchParams] = useSearchParams();
  const page = parsePageParam(searchParams.get("page"));
  const query = searchParams.get("q") || "";
  const windowValue = normalizeListWindow(searchParams.get("window"));
  const sort = sanitizeSort(parseSortParam(searchParams.get("sort")), COLUMN_IDS);
  const density = parseDensityParam(searchParams.get("density"));

  const [filters, setFilters] = useState({ query });
  const [selected, setSelected] = useState(null);
  const [mergeSource, setMergeSource] = useState(null);
  const [mergeTarget, setMergeTarget] = useState("");
  const [busy, setBusy] = useState(false);
  const [columnVisibility, setColumnVisibility] = useState(() =>
    readColumnVisibility(window.localStorage, PROJECTS_COLUMNS_KEY, COLUMN_IDS),
  );

  const requestParams = new URLSearchParams({ page: String(page), page_size: String(PAGE_SIZE) });
  if (query) requestParams.set("q", query);
  requestParams.set("window", windowValue);
  const { loading, data, error } = useJSON(apiURL(apiPaths.projects, requestParams), [page, query, windowValue]);
  const detection = useJSON(apiURL(apiPaths.projectsDetection, { window: windowValue }), [windowValue]);
  const aliases = useJSON(apiPaths.projectAliases);
  const me = useJSON(apiPaths.authMe);
  const canAdmin = canOpenSystemPage(me.data);
  // Merge targets come from the unfiltered project list, so a merge can point at
  // a project the current search or window does not show.
  const targets = useJSON(
    canAdmin ? apiURL(apiPaths.projects, { window: "all", page: "1", page_size: "200" }) : null,
    [canAdmin],
  );

  useEffect(() => {
    setFilters({ query });
  }, [query]);

  const items = data?.items ?? [];
  const identified = data?.identified_sessions ?? 0;
  const totalSessions = data?.total_sessions ?? 0;
  const coverage = totalSessions > 0 ? (100 * identified) / totalSessions : 0;
  const detectionData = detection.data ?? {};
  const rejected = detectionData.rejected ?? 0;
  const aliasItems = aliases.data?.items ?? [];
  const targetItems = useMemo(
    () => (targets.data?.items ?? []).filter((item) => item.root_key !== mergeSource?.root_key),
    [targets.data, mergeSource],
  );

  const writeParams = (mutate) => {
    const next = new URLSearchParams(searchParams);
    mutate(next);
    setSearchParams(next);
  };

  const applyFilters = (event) => {
    event.preventDefault();
    writeParams((next) => {
      next.delete("page");
      setOrDeleteParam(next, "q", filters.query);
    });
  };

  const resetFilters = () => {
    setFilters({ query: "" });
    writeParams((next) => {
      next.delete("page");
      next.delete("q");
    });
  };

  const onSortChange = (next) => {
    writeParams((params) => {
      params.delete("page");
      setOrDeleteParam(params, "sort", formatSortParam(next));
    });
  };

  const setDensity = (next) => {
    writeParams((params) => setOrDeleteParam(params, "density", formatDensityParam(next)));
  };

  const toggleColumn = (columnId) => {
    setColumnVisibility((current) =>
      toggleColumnAndPersist(window.localStorage, PROJECTS_COLUMNS_KEY, current, COLUMN_IDS, columnId),
    );
  };

  const goToPage = (nextPage) => writeParams((next) => next.set("page", String(nextPage)));

  const openSessions = (rootKey) => {
    writeParams((next) => {
      next.set("tab", "sessions");
      next.set("project", rootKey);
      next.delete("page");
    });
  };

  const openMerge = (item) => {
    setSelected(null);
    setMergeSource(item);
    setMergeTarget("");
  };

  const closeMerge = () => {
    if (busy) {
      return;
    }
    setMergeSource(null);
    setMergeTarget("");
  };

  const submitMerge = async (event) => {
    event.preventDefault();
    const target = targetItems.find((item) => item.root_key === mergeTarget);
    if (!target || !mergeSource) {
      return;
    }
    setBusy(true);
    try {
      await postJSON(apiPaths.projectAliases, {
        alias_key: mergeSource.root_key,
        canonical_key: target.root_key,
        canonical_root: target.root,
        note: "",
      });
      toast.success(t("projects.mergeSuccess"));
      setMergeSource(null);
      setMergeTarget("");
      refresh();
    } catch (err) {
      toast.error(err?.payload?.error || err?.message || t("common.actionFailed"));
    } finally {
      setBusy(false);
    }
  };

  const deleteAlias = async (aliasKey) => {
    setBusy(true);
    try {
      await requestJSON(apiURL(apiPaths.projectAliases, { alias_key: aliasKey }), { method: "DELETE" });
      toast.success(t("projects.aliasDeleted"));
      refresh();
    } catch (err) {
      toast.error(err?.payload?.error || err?.message || t("common.actionFailed"));
    } finally {
      setBusy(false);
    }
  };

  // Attribution is filled by the continuous sweep, not by a one-shot request:
  // this button restarts that sweep from the newest trace and the worker walks
  // history in the background at its own pace. The progress and the throttle
  // live on 系统 → 分析队列.
  const backfill = async () => {
    if (!window.confirm(t("projects.backfillConfirm"))) return;
    setBusy(true);
    try {
      await postJSON(apiPaths.analysisQueueResetBackfill, {});
      toast.success(t("projects.backfillStarted"));
      refresh();
    } catch (err) {
      toast.error(err?.payload?.error || err?.message || t("common.actionFailed"));
    } finally {
      setBusy(false);
    }
  };

  const exportCSV = () => {
    const visible = COLUMN_DEFS.filter((column) => columnVisibility[column.id] !== false);
    downloadCSV(
      `trajecta-projects-${page}.csv`,
      visible.map((column) => t(column.labelKey)),
      items.map((item) => visible.map((column) => column.csv(item))),
    );
  };

  const columns = useMemo(
    () => [
      {
        id: "root",
        width: COLUMN_DEFS[0].width,
        header: t("projects.directory"),
        sortable: true,
        sortValue: (item) => item.root || "",
        cell: (item) => (
          <span className="flex min-w-0 flex-col gap-0.5">
            <strong className="truncate font-mono text-xs font-medium text-foreground" title={item.root}>
              {item.root}
            </strong>
            <span className="flex flex-wrap items-center gap-1">
              {item.path_count > 1 ? (
                <Badge tone="accent" title={t("projects.mergedPaths")}>
                  {item.path_count} {t("projects.paths")}
                </Badge>
              ) : null}
              {(item.sources || []).map((source) => (
                <Badge key={source}>{source}</Badge>
              ))}
            </span>
          </span>
        ),
      },
      {
        id: "sessions",
        width: COLUMN_DEFS[1].width,
        align: "right",
        header: t("projects.sessions"),
        sortable: true,
        sortValue: (item) => Number(item.session_count) || 0,
        cell: (item) => <span className="tabular-nums">{item.session_count ?? 0}</span>,
      },
      {
        id: "requests",
        width: COLUMN_DEFS[2].width,
        align: "right",
        header: t("common.requests"),
        sortable: true,
        sortValue: (item) => Number(item.request_count) || 0,
        cell: (item) => <span className="tabular-nums">{formatTokenCount(item.request_count ?? 0)}</span>,
      },
      {
        id: "tokens",
        width: COLUMN_DEFS[3].width,
        align: "right",
        header: t("common.tokens"),
        sortable: true,
        sortValue: (item) => Number(item.total_tokens) || 0,
        cell: (item) => <span className="tabular-nums">{formatTokenCount(item.total_tokens ?? 0)}</span>,
      },
      {
        id: "lastSeen",
        width: COLUMN_DEFS[4].width,
        header: t("projects.lastActive"),
        sortable: true,
        sortValue: (item) => item.last_seen || "",
        cell: (item) => <span className="text-xs text-muted-foreground tabular-nums">{formatDateTime(item.last_seen)}</span>,
      },
    ],
    [t],
  );

  return (
    <>
      {error ? (
        <ErrorRegion title={t("projects.loadError")} detail={error} onRetry={refresh} retryLabel={t("common.refresh")} />
      ) : loading && !data ? (
        <LoadingRegion label={t("projects.loading")} rows={1} columns={4} />
      ) : (
      <section className="grid grid-cols-2 gap-3 md:grid-cols-4" aria-label={t("projects.title")}>
        <MetricTile label={t("projects.title")} value={data ? formatTokenCount(data.total ?? 0) : "—"} />
        <MetricTile label={t("projects.identifiedSessions")} value={data ? formatTokenCount(identified) : "—"} />
        <MetricTile
          label={t("projects.coverage")}
          value={data ? `${coverage.toFixed(1)}%` : "—"}
          tone={coverage >= 80 ? "success" : "warning"}
          title={`${formatRawNumber(identified)} / ${formatRawNumber(totalSessions)}`}
        />
        <MetricTile label={t("projects.totalSessions")} value={data ? formatTokenCount(totalSessions) : "—"} />
      </section>
      )}
      <p className="text-xs text-faint">{t("projects.coverageNote")}</p>

      <Panel
        flush
        className="flex min-h-[420px] flex-col"
        header={
          <span className="flex min-w-0 items-center gap-2">
            <h2 className="truncate text-sm font-semibold text-foreground">{t("projects.recentTitle")}</h2>
            <Badge>{data ? formatTokenCount(data.total ?? 0) : "—"}</Badge>
          </span>
        }
        actions={
          <>
            <Popover>
              <PopoverTrigger asChild>
                <Button variant="ghost" size="sm" aria-label={t("requests.filter")}>
                  <Filter size={13} aria-hidden="true" />
                  {t("requests.filter")}
                  {query ? <Badge tone="accent">1</Badge> : null}
                </Button>
              </PopoverTrigger>
              <PopoverContent align="end" className="w-80">
                <form className="flex flex-col gap-2" onSubmit={applyFilters}>
                  <div className="relative">
                    <Search size={13} aria-hidden="true" className="pointer-events-none absolute top-1/2 left-2.5 -translate-y-1/2 text-faint" />
                    <Input
                      className="pl-7"
                      type="search"
                      placeholder={t("projects.search")}
                      aria-label={t("projects.search")}
                      value={filters.query}
                      onChange={(event) => setFilters({ query: event.target.value })}
                    />
                  </div>
                  <div className="flex items-center justify-end gap-2 pt-1">
                    <Button variant="ghost" size="sm" type="button" onClick={resetFilters}>
                      {t("common.reset")}
                    </Button>
                    <Button variant="primary" size="sm" type="submit">
                      {t("common.apply")}
                    </Button>
                  </div>
                </form>
              </PopoverContent>
            </Popover>

            <Popover>
              <PopoverTrigger asChild>
                <Button variant="ghost" size="sm">
                  <Columns3 size={13} aria-hidden="true" />
                  {t("requests.columns")}
                </Button>
              </PopoverTrigger>
              <PopoverContent align="end" className="w-56 p-2">
                <p className="px-2 py-1 text-label font-semibold tracking-[0.08em] text-faint uppercase">{t("requests.columns")}</p>
                <ul className="space-y-0.5">
                  {COLUMN_DEFS.map((column) => (
                    <li key={column.id}>
                      <label className="flex cursor-pointer items-center gap-2 rounded-md px-2 py-1 text-sm hover:bg-accent">
                        <input
                          type="checkbox"
                          className="size-3.5 accent-[var(--accent-solid)]"
                          checked={columnVisibility[column.id] !== false}
                          onChange={() => toggleColumn(column.id)}
                        />
                        <span className="truncate">{t(column.labelKey)}</span>
                      </label>
                    </li>
                  ))}
                </ul>
              </PopoverContent>
            </Popover>

            <SegmentedControl value={density} onValueChange={setDensity} aria-label={t("requests.density")}>
              <SegmentedControlItem value={DENSITY_COMPACT} active={density === DENSITY_COMPACT}>
                {t("requests.densityCompact")}
              </SegmentedControlItem>
              <SegmentedControlItem value={DENSITY_COMFORTABLE} active={density === DENSITY_COMFORTABLE}>
                {t("requests.densityComfortable")}
              </SegmentedControlItem>
            </SegmentedControl>

            <Button variant="ghost" size="sm" onClick={exportCSV} disabled={items.length === 0}>
              <Download size={13} aria-hidden="true" />
              {t("requests.export")}
            </Button>
            {canAdmin ? (
              <Button variant="ghost" size="sm" onClick={backfill} disabled={busy}>
                {t("projects.backfill")}
              </Button>
            ) : null}
          </>
        }
      >
        {error ? (
          <div className="p-4">
            <ErrorRegion title={t("projects.loadError")} detail={error} onRetry={refresh} retryLabel={t("common.refresh")} />
          </div>
        ) : loading && !data ? (
          <LoadingRegion label={t("projects.loading")} rows={8} columns={5} />
        ) : (
          <div className="min-h-0 flex-1 p-3">
            <DataTable
              className="h-[calc(100dvh-500px)] min-h-[260px]"
              ariaLabel={t("projects.recentTitle")}
              columns={columns}
              rows={items}
              density={density}
              sort={sort}
              onSortChange={onSortChange}
              columnVisibility={columnVisibility}
              selectedId={selected?.root_key ?? null}
              getRowId={(item) => item.root_key}
              onRowClick={setSelected}
              empty={<EmptyState title={t("projects.noFound")} detail={t("projects.noFoundDetail")} compact />}
            />
          </div>
        )}

        <div className="flex shrink-0 flex-wrap items-center justify-between gap-2 border-t border-border-subtle px-3 py-2">
          <span className="text-xs text-faint tabular-nums">
            {data ? t("common.pageXOfY", { page: data.page ?? page, pages: Math.max(data.total_pages ?? 1, 1) }) : ""}
          </span>
          <Pager page={data?.page ?? page} totalPages={Math.max(data?.total_pages ?? 1, 1)} onChange={goToPage} />
        </div>
      </Panel>

      <Panel header={t("projects.detectionTitle")} actions={<Badge tone={rejected > 0 ? "warning" : "success"}>{rejected > 0 ? t("projects.detectionRejected") : t("projects.detectionDeclared")}</Badge>}>
        <p className="mb-3 text-xs text-muted-foreground">{t("projects.detectionNote")}</p>
        {detection.error ? (
          <ErrorRegion title={t("projects.detectionError")} detail={detection.error} onRetry={refresh} retryLabel={t("common.refresh")} compact />
        ) : detection.loading && !detection.data ? (
          <LoadingRegion label={t("projects.detectionTitle")} rows={2} columns={3} />
        ) : (
        <>
        <div className="mb-3 flex flex-wrap items-center gap-2 text-sm">
          <span className="text-faint">{t("projects.detectionDeclared")}</span>
          <strong className="tabular-nums">{detectionData.declared ?? 0}</strong>
          <span className="text-faint">{t("projects.detectionRejected")}</span>
          <strong className={rejected > 0 ? "text-warning tabular-nums" : "tabular-nums"}>{rejected}</strong>
        </div>
        {(detectionData.by_reason || []).length ? (
          <div className="mb-3 flex flex-wrap gap-1.5">
            {(detectionData.by_reason || []).map((reason) => (
              <Badge key={reason.label} title={t("projects.detectionReasonHint")}>
                {reason.label} · {reason.count}
              </Badge>
            ))}
          </div>
        ) : null}
        {(detectionData.recent || []).length ? (
          <ul className="divide-y divide-border-subtle border-t border-border-subtle">
            {(detectionData.recent || []).map((item) => (
              <li key={item.trace_id} className="flex flex-wrap items-center gap-2 py-2 text-xs">
                <span className="font-mono text-warning">{item.reason}</span>
                <span className="min-w-0 flex-1 truncate font-mono text-muted-foreground" title={item.evidence}>
                  {item.evidence || "—"}
                </span>
                <span className="text-faint">
                  {item.harness || t("projects.unknownHarness")} · {formatDateTime(item.recorded_at)}
                </span>
                <a className="text-brand hover:underline" href={`/traces/${encodeURIComponent(item.trace_id)}`}>
                  {t("projects.detectionOpenTrace")}
                </a>
              </li>
            ))}
          </ul>
        ) : (
          <p className="text-xs text-faint">{t("projects.detectionEmpty")}</p>
        )}
        </>
        )}
        {aliasItems.length ? (
          <div className="mt-3 border-t border-border-subtle pt-3">
            <h3 className="mb-2 text-label font-semibold tracking-[0.08em] text-faint uppercase">{t("projects.aliasesTitle")}</h3>
            {aliasItems.map((alias) => (
              <div key={alias.alias_key} className="flex flex-wrap items-center gap-2 py-1 text-xs">
                <span className="font-mono">{alias.alias_key}</span>
                <span className="text-faint">→ {alias.canonical_root || alias.canonical_key}</span>
                {canAdmin ? (
                  <Button variant="ghost" size="sm" type="button" disabled={busy} onClick={() => deleteAlias(alias.alias_key)}>
                    {t("projects.aliasDelete")}
                  </Button>
                ) : null}
              </div>
            ))}
          </div>
        ) : null}
      </Panel>

      <Sheet
        open={Boolean(selected)}
        onOpenChange={(open) => {
          if (!open) setSelected(null);
        }}
      >
        <SheetContent title={selected ? selected.root : ""} closeLabel={t("common.close")}>
        {selected ? (
          <>
            <SheetSection>
              <SheetSectionTitle>{t("projects.title")}</SheetSectionTitle>
              <p className="font-mono text-xs break-all">{selected.root}</p>
              <p className="mt-1 font-mono text-xs break-all text-faint">{selected.root_key}</p>
              <div className="mt-2 flex flex-wrap gap-1">
                {(selected.sources || []).map((source) => (
                  <Badge key={source}>{source}</Badge>
                ))}
                {selected.path_count > 1 ? (
                  <Badge tone="accent">
                    {selected.path_count} {t("projects.paths")}
                  </Badge>
                ) : null}
              </div>
            </SheetSection>
            <SheetSection>
              <dl className="grid grid-cols-2 gap-x-4 gap-y-2 text-sm">
                <dt className="text-faint">{t("projects.sessions")}</dt>
                <dd className="tabular-nums">{formatRawNumber(selected.session_count ?? 0)}</dd>
                <dt className="text-faint">{t("common.requests")}</dt>
                <dd className="tabular-nums">{formatRawNumber(selected.request_count ?? 0)}</dd>
                <dt className="text-faint">{t("common.tokens")}</dt>
                <dd className="tabular-nums">{formatTokenCount(selected.total_tokens ?? 0)}</dd>
                <dt className="text-faint">{t("projects.lastActive")}</dt>
                <dd className="tabular-nums">{formatDateTime(selected.last_seen)}</dd>
              </dl>
            </SheetSection>
            <SheetSection>
              <div className="flex flex-wrap gap-2">
                <Button variant="primary" size="sm" onClick={() => openSessions(selected.root_key)}>
                  {t("projects.openSessions")}
                </Button>
                {canAdmin ? (
                  <Button variant="ghost" size="sm" onClick={() => openMerge(selected)}>
                    {t("projects.merge")}
                  </Button>
                ) : null}
              </div>
            </SheetSection>
          </>
        ) : null}
        </SheetContent>
      </Sheet>

      <Dialog open={Boolean(mergeSource)} onOpenChange={(open) => (open ? null : closeMerge())}>
        {mergeSource ? (
          <DialogContent className="max-w-md">
            <form onSubmit={submitMerge}>
              <DialogHeader>
                <div className="min-w-0">
                  <p className="text-label font-semibold tracking-[0.08em] text-faint uppercase">{t("projects.mergeTitle")}</p>
                  <DialogTitle className="truncate font-mono text-sm">{mergeSource.root}</DialogTitle>
                </div>
                <DialogClose asChild>
                  <Button variant="default" size="icon" type="button" aria-label={t("common.close")}>
                    x
                  </Button>
                </DialogClose>
              </DialogHeader>
              <p className="mb-3 text-xs text-muted-foreground">{t("projects.mergeNote")}</p>
              <label className="flex flex-col gap-1 text-sm">
                <span className="text-faint">{t("projects.mergeTarget")}</span>
                <select
                  className="h-8 rounded-md border border-border bg-input px-2 text-sm text-foreground outline-none focus-visible:ring-2 focus-visible:ring-ring"
                  value={mergeTarget}
                  onChange={(event) => setMergeTarget(event.target.value)}
                  required
                >
                  <option value="">{t("projects.mergeSelect")}</option>
                  {targetItems.map((item) => (
                    <option key={item.root_key} value={item.root_key}>
                      {item.root}
                    </option>
                  ))}
                </select>
              </label>
              <DialogFooter>
                <Button variant="ghost" type="button" onClick={closeMerge} disabled={busy}>
                  {t("common.cancel")}
                </Button>
                <Button variant="primary" type="submit" disabled={busy || !mergeTarget}>
                  {t("projects.mergeConfirm")}
                </Button>
              </DialogFooter>
            </form>
          </DialogContent>
        ) : null}
      </Dialog>
    </>
  );
}
