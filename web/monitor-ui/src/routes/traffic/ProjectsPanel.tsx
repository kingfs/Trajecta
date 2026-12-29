import { type FormEvent, useEffect, useMemo, useState } from "react";
import { useSearchParams } from "react-router-dom";
import { InlineTag } from "@/components/patterns/badges";
import { useConfirm } from "@/components/patterns/confirm-dialog";
import { DataPagination as Pager } from "@/components/patterns/data-pagination";
import { EmptyState } from "@/components/patterns/empty-state";
import { FilterBar, FilterField } from "@/components/patterns/filter-bar";
import { Panel } from "@/components/patterns/panel";
import { Stat, StatStrip } from "@/components/patterns/stat-strip";
import {
  FILTER_STATE_OPTIONS,
  parseAsInteger,
  parseAsString,
  parseAsStringLiteral,
  useQueryParam,
  useQueryStates,
} from "@/components/patterns/url-state";
import { Button } from "@/components/ui/button";
import { Dialog, DialogClose, DialogContent, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { toast } from "@/components/ui/sonner";
import { useJSON } from "@/hooks/useJSON";
import { useRefresh } from "@/hooks/useRefresh";
import { apiPaths, apiURL, postJSON, requestJSON } from "@/lib/api";
import {
  type ProjectDetection,
  type ProjectList,
  type ProjectListItem,
  projectDetectionSchema,
  projectListSchema,
} from "@/lib/api/schemas";
import { projectAliasInputSchema } from "@/lib/api/writeSchemas";
import { useI18n } from "@/lib/i18n";
import { DEFAULT_WINDOW, formatDateTime, formatRawNumber, formatTokenCount, MONITOR_WINDOW_OPTIONS } from "@/lib/monitor";
import { canOpenSystemPage } from "@/lib/nav";

const PAGE_SIZE = 50;

/*
 * The new visual system, written as utilities so both panels keep their shape
 * once the legacy sheet is gone. Every legacy class token stays on its element:
 * the smoke suite queries `panel-head` and the `project-*` rows, and the sibling
 * panels share these same strings.
 */
const TAG_ROW = "flex flex-wrap items-center gap-1.5";
const ROW = "grid items-center gap-3 border-b border-border-subtle px-4 py-3 last:border-0 hover:bg-accent/40";
const MUTED = "text-xs leading-relaxed text-muted-foreground";
const LABEL = "text-label font-semibold tracking-[0.08em] uppercase text-faint";
const FILTER_BAR = "filter-bar";
const FILTER_INPUT =
  "filter-input h-8 min-w-[180px] rounded-md border border-border bg-secondary px-3 font-sans text-sm leading-[1.4] text-foreground outline-none transition-colors hover:border-border-strong focus:border-[color:var(--accent-solid)] focus:shadow-[0_0_0_3px_var(--accent-soft)]";
const PROJECT_COLUMNS = "sm:grid-cols-[minmax(0,2.2fr)_minmax(0,0.55fr)_minmax(0,0.55fr)_minmax(0,0.7fr)_minmax(0,0.9fr)]";
const PROJECT_HEAD = "hidden items-center gap-3 border-b border-border-subtle bg-secondary px-4 py-2.5 sm:grid";

type ProjectAlias = { alias_key: string; canonical_key: string; canonical_root?: string };

type AliasList = { items: ProjectAlias[] | null };

type MonitorUser = { role?: string; scope?: string };

type ApiError = { message?: string; payload?: { error?: string } };

// The project list answers "how many sessions do we have per project".
//
// A project is the directory a client harness declared about itself in the
// request prompt, not a path a model touched, so a session with no declaration
// is in no project at all. Two controls make that honest over time:
//
// - 识别健康 counts the declaration blocks that produced no usable project,
//   which is how a harness changing its prompt format becomes visible instead
//   of silently lowering the attribution rate;
// - 合并 lets an operator declare that two paths are the same project (a
//   container mount and the host checkout, a worktree and its repository).
//   A merge is applied when reading, so it rewrites no history and deleting
//   the alias undoes it.
export function ProjectsPanel() {
  const { t } = useI18n();
  const confirm = useConfirm();
  const refresh = useRefresh();
  // The committed filter is the URL, read and written through the shared nuqs
  // wrappers: `q` and `page` are this panel's own refinements, and `window` is
  // the page header's choice, read here only. The router's `setSearchParams` is
  // kept for the hand-off to the session tab, which is a navigation rather
  // than a filter.
  const [, setSearchParams] = useSearchParams();
  const [{ q: query, page: requestedPage }, commitQuery] = useQueryStates(
    {
      q: parseAsString.withDefault(""),
      page: parseAsInteger.withDefault(1),
    },
    FILTER_STATE_OPTIONS,
  );
  const [windowValue] = useQueryParam("window", parseAsStringLiteral(MONITOR_WINDOW_OPTIONS), { defaultValue: DEFAULT_WINDOW });
  const page = Math.max(1, requestedPage);
  // The search box is a draft of the committed `q`: typing does not refilter
  // the list until 应用 is pressed, so the URL stays the one source of truth.
  const [queryDraft, setQueryDraft] = useState(query);
  const [mergeSource, setMergeSource] = useState<ProjectListItem | null>(null);
  const [mergeTarget, setMergeTarget] = useState("");
  const [busy, setBusy] = useState(false);

  const requestParams = new URLSearchParams({
    page: String(page),
    page_size: String(PAGE_SIZE),
  });
  if (query) {
    requestParams.set("q", query);
  }
  requestParams.set("window", windowValue);
  const { loading, data, error } = useJSON<ProjectList>(apiURL(apiPaths.projects, requestParams), [page, query, windowValue], {
    schema: projectListSchema,
  });
  const detection = useJSON<ProjectDetection>(apiURL(apiPaths.projectsDetection, { window: windowValue }), [windowValue], {
    schema: projectDetectionSchema,
  });
  const aliases = useJSON<AliasList>(apiPaths.projectAliases);
  const me = useJSON<MonitorUser>(apiPaths.authMe);
  const canAdmin = canOpenSystemPage(me.data);
  // Merge targets come from the unfiltered all-time project list, so a merge
  // can point at a project that the current search or window does not show.
  // That scan is expensive on a large deployment, so the request stays parked
  // until the merge dialog is actually open; only the dialog needs it.
  const mergeOpen = mergeSource !== null;
  const targets = useJSON<ProjectList>(
    canAdmin && mergeOpen ? apiURL(apiPaths.projects, { window: "all", page: "1", page_size: "200" }) : null,
    [canAdmin, mergeOpen],
    { schema: projectListSchema },
  );

  useEffect(() => {
    setQueryDraft(query);
  }, [query]);

  const items = data?.items ?? [];
  const identified = data?.identified_sessions ?? 0;
  const totalSessions = data?.total_sessions ?? 0;
  const coverage = totalSessions > 0 ? (100 * identified) / totalSessions : 0;
  const detectionData = detection.data;
  const rejected = detectionData?.rejected ?? 0;
  const aliasItems = aliases.data?.items ?? [];
  const targetItems = useMemo<ProjectListItem[]>(
    () => (targets.data?.items ?? []).filter((item) => item.root_key !== mergeSource?.root_key),
    [targets.data, mergeSource],
  );

  const goToPage = (nextPage: number) => {
    void commitQuery({ page: nextPage });
  };
  const applyFilters = (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    void commitQuery({ page: 1, q: queryDraft.trim() });
  };
  const resetFilters = () => {
    setQueryDraft("");
    void commitQuery({ page: 1, q: "" });
  };
  const openProject = (rootKey: string) => {
    // Start from the URL actually shown rather than react-router's snapshot:
    // the filter updates above are written straight to the history entry, so
    // the router's copy can be one filter change behind.
    const next = new URLSearchParams(window.location.search);
    next.set("tab", "sessions");
    next.set("project", rootKey);
    next.delete("page");
    setSearchParams(next);
  };

  const openMerge = (item: ProjectListItem) => {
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
  const submitMerge = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    const target = targetItems.find((item) => item.root_key === mergeTarget);
    if (!target || !mergeSource) {
      return;
    }
    setBusy(true);
    try {
      const parsed = projectAliasInputSchema.safeParse({
        alias_key: mergeSource.root_key,
        canonical_key: target.root_key,
        canonical_root: target.root,
        note: "",
      });
      if (!parsed.success) {
        toast.error(parsed.error.issues[0]?.message || t("common.actionFailed"));
        return;
      }
      await postJSON(apiPaths.projectAliases, parsed.data);
      toast.success(t("projects.mergeSuccess"));
      closeMerge();
      refresh();
    } catch (err) {
      const error = err as ApiError;
      toast.error(error.payload?.error || error.message || t("common.actionFailed"));
    } finally {
      setBusy(false);
    }
  };
  const deleteAlias = async (aliasKey: string) => {
    setBusy(true);
    try {
      await requestJSON(apiURL(apiPaths.projectAliases, { alias_key: aliasKey }), { method: "DELETE" });
      toast.success(t("projects.aliasDeleted"));
      refresh();
    } catch (err) {
      const error = err as ApiError;
      toast.error(error.payload?.error || error.message || t("common.actionFailed"));
    } finally {
      setBusy(false);
    }
  };
  // Attribution is filled by the continuous sweep, not by a one-shot request:
  // this button restarts that sweep from the newest trace and the worker walks
  // history in the background at its own pace. The progress and the throttle
  // live on 系统 → 分析队列.
  const backfill = async () => {
    if (!(await confirm({ title: t("projects.backfillConfirm"), tone: "danger" }))) return;
    setBusy(true);
    try {
      await postJSON(apiPaths.analysisQueueResetBackfill, {});
      toast.success(t("projects.backfillStarted"));
      refresh();
    } catch (err) {
      const error = err as ApiError;
      toast.error(error.payload?.error || error.message || t("common.actionFailed"));
    } finally {
      setBusy(false);
    }
  };

  return (
    <>
      <StatStrip className="mb-0">
        <Stat label={t("projects.title")} value={data?.total ?? 0} />
        <Stat label={t("projects.identifiedSessions")} value={identified} />
        <Stat
          label={t("projects.coverage")}
          value={`${coverage.toFixed(1)}%`}
          title={`${formatRawNumber(identified)} / ${formatRawNumber(totalSessions)}`}
          tone={coverage >= 80 ? "success" : "default"}
        />
        <Stat label={t("projects.totalSessions")} value={totalSessions} />
      </StatStrip>
      <p className={`${MUTED} system-note m-0`}>{t("projects.coverageNote")}</p>

      <Panel
        title={<h2 className="text-base font-semibold tracking-[-0.01em] text-foreground">{t("projects.recentTitle")}</h2>}
        actions={
          <>
            {canAdmin ? (
              <Button variant="ghost" type="button" onClick={backfill} disabled={busy}>
                {t("projects.backfill")}
              </Button>
            ) : null}
            <Pager page={data?.page ?? page} totalPages={Math.max(data?.total_pages ?? 1, 1)} onChange={goToPage} />
          </>
        }
      >
        <form onSubmit={applyFilters}>
          <FilterBar className={FILTER_BAR} activeCount={query ? 1 : 0} collapsible>
            <FilterField label={t("projects.search")}>
              {({ id }) => (
                <Input
                  id={id}
                  className="min-w-[260px]"
                  type="search"
                  placeholder={t("projects.search")}
                  value={queryDraft}
                  onChange={(event) => setQueryDraft(event.target.value)}
                />
              )}
            </FilterField>
            <Button variant="ghost" type="submit">
              {t("common.apply")}
            </Button>
            <Button variant="ghost" type="button" onClick={resetFilters}>
              {t("common.reset")}
            </Button>
          </FilterBar>
        </form>

        {error ? <EmptyState title={t("projects.loadError")} detail={error} tone="danger" /> : null}
        {loading && !data ? <EmptyState title={t("projects.loading")} detail={t("projects.loadingDetail")} /> : null}
        {!loading && !error && !items.length ? <EmptyState title={t("projects.noFound")} detail={t("projects.noFoundDetail")} /> : null}
        {items.length ? (
          <div className="project-table grid border-0 bg-transparent">
            <div className={`${PROJECT_HEAD} ${PROJECT_COLUMNS} ${LABEL} project-table-head`}>
              <span>{t("projects.directory")}</span>
              <span>{t("projects.sessions")}</span>
              <span>{t("common.requests")}</span>
              <span>{t("common.tokens")}</span>
              <span>{t("projects.actions")}</span>
            </div>
            {items.map((item) => (
              <div key={item.root_key} className={`${ROW} ${PROJECT_COLUMNS} project-row`}>
                <button
                  type="button"
                  className="project-open w-full min-w-0 cursor-pointer border-0 bg-transparent p-0 text-left"
                  onClick={() => openProject(item.root_key)}
                  title={t("projects.openSessions")}
                >
                  <span className="project-path-cell flex min-w-0 flex-col gap-1.5">
                    <strong className="min-w-0 font-mono text-sm font-semibold wrap-anywhere text-foreground mono project-path">
                      {item.root}
                    </strong>
                    <span className={`${TAG_ROW} trace-tag-group`}>
                      {item.path_count > 1 ? (
                        <InlineTag tone="accent" title={t("projects.mergedPaths")}>
                          {item.path_count} {t("projects.paths")}
                        </InlineTag>
                      ) : null}
                      {(item.sources || []).map((source) => (
                        <InlineTag key={source}>{source}</InlineTag>
                      ))}
                    </span>
                  </span>
                </button>
                <span className="flex min-w-0 flex-col gap-0.5 trace-metric-stack">
                  <strong className="font-sans text-sm font-semibold tabular-nums text-foreground">{item.session_count}</strong>
                  <span className="truncate text-xs text-faint">{formatDateTime(item.last_seen)}</span>
                </span>
                <span className="flex min-w-0 flex-col gap-0.5 trace-metric-stack">
                  <strong className="font-sans text-sm font-semibold tabular-nums text-foreground">{item.request_count}</strong>
                </span>
                <span className="flex min-w-0 flex-col gap-0.5 trace-metric-stack">
                  <strong className="font-sans text-sm font-semibold tabular-nums text-foreground" title={String(item.total_tokens ?? 0)}>
                    {formatTokenCount(item.total_tokens ?? 0)}
                  </strong>
                </span>
                <span className="flex flex-wrap items-center gap-2 action-group">
                  {canAdmin ? (
                    <Button variant="ghost" size="sm" type="button" onClick={() => openMerge(item)}>
                      {t("projects.merge")}
                    </Button>
                  ) : null}
                </span>
              </div>
            ))}
          </div>
        ) : null}
      </Panel>

      <Panel
        title={
          <>
            <h2 className="text-base font-semibold tracking-[-0.01em] text-foreground">{t("projects.detectionTitle")}</h2>
            <p className={`font-normal ${MUTED} system-note m-0 mt-1`}>{t("projects.detectionNote")}</p>
          </>
        }
        actions={
          <>
            <span className="inline-flex items-center gap-1.5 text-xs whitespace-nowrap text-muted-foreground project-detection-count">
              {t("projects.detectionDeclared")}
              <strong className="font-semibold tabular-nums text-foreground">{detectionData?.declared ?? 0}</strong>
            </span>
            <span
              className={`inline-flex items-center gap-1.5 text-xs whitespace-nowrap text-muted-foreground project-detection-count${rejected > 0 ? " is-warn" : ""}`}
            >
              {t("projects.detectionRejected")}
              <strong className={`font-semibold tabular-nums ${rejected > 0 ? "text-danger-strong" : "text-foreground"}`}>
                {rejected}
              </strong>
            </span>
          </>
        }
      >
        {(detectionData?.by_reason ?? []).length ? (
          <div className={`${TAG_ROW} project-detection-reasons p-0`}>
            {(detectionData?.by_reason ?? []).map((reason) => (
              <InlineTag key={reason.label} tone="default" title={t("projects.detectionReasonHint")}>
                {reason.label} · {reason.count}
              </InlineTag>
            ))}
          </div>
        ) : null}
        {(detectionData?.recent ?? []).length ? (
          <ul className="project-rejection-list m-0 flex list-none flex-col p-0">
            {(detectionData?.recent ?? []).map((item) => (
              <li
                key={item.trace_id}
                className="grid items-center gap-x-3 gap-y-1 border-b border-border-subtle py-3 text-xs last:border-0 project-rejection sm:grid-cols-[minmax(0,0.6fr)_minmax(0,1.6fr)_minmax(0,0.9fr)_auto]"
              >
                <span className="mono min-w-0 truncate font-mono text-xs text-foreground">{item.reason}</span>
                <span
                  className="mono project-rejection-evidence min-w-0 truncate font-mono text-xs text-muted-foreground"
                  title={item.evidence}
                >
                  {item.evidence || "—"}
                </span>
                <span className="min-w-0 truncate text-xs text-muted-foreground trace-subline">
                  {item.harness || t("projects.unknownHarness")} · {formatDateTime(item.recorded_at)}
                </span>
                <a
                  className="text-xs font-medium text-brand hover:underline project-rejection-link"
                  href={`/traces/${encodeURIComponent(item.trace_id)}`}
                >
                  {t("projects.detectionOpenTrace")}
                </a>
              </li>
            ))}
          </ul>
        ) : (
          <p className={`${MUTED} system-note m-0`}>{t("projects.detectionEmpty")}</p>
        )}
        {aliasItems.length ? (
          <div className="flex flex-col gap-2 border-t border-border-subtle px-0 pt-4 project-alias-list">
            <h3 className="m-0 text-sm font-semibold text-foreground">{t("projects.aliasesTitle")}</h3>
            {aliasItems.map((alias) => (
              <div
                key={alias.alias_key}
                className="flex flex-wrap items-center gap-3 border-b border-border-subtle py-2 text-xs last:border-0 project-alias-row"
              >
                <span className="mono min-w-0 truncate font-mono text-xs text-foreground">{alias.alias_key}</span>
                <span className="min-w-0 truncate text-xs text-muted-foreground trace-subline">
                  → {alias.canonical_root || alias.canonical_key}
                </span>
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

      <Dialog open={Boolean(mergeSource)} onOpenChange={(open) => (open ? null : closeMerge())}>
        {mergeSource ? (
          <DialogContent className="project-merge-modal">
            <form className="flex flex-col gap-4" onSubmit={submitMerge}>
              <DialogHeader className="flex flex-wrap items-start justify-between gap-3">
                <div className="min-w-0">
                  <p className={`${LABEL} eyebrow m-0`}>{t("projects.mergeTitle")}</p>
                  <DialogTitle className="mono min-w-0 font-mono text-base font-semibold wrap-anywhere text-foreground">
                    {mergeSource.root}
                  </DialogTitle>
                </div>
                <DialogClose asChild>
                  <Button variant="default" size="icon" type="button" aria-label={t("common.close")}>
                    x
                  </Button>
                </DialogClose>
              </DialogHeader>
              <p className={`${MUTED} system-note m-0`}>{t("projects.mergeNote")}</p>
              <label
                className="flex flex-col gap-1.5 text-xs font-medium text-muted-foreground project-merge-label"
                htmlFor="project-merge-target"
              >
                {t("projects.mergeTarget")}
                <select
                  id="project-merge-target"
                  className={`${FILTER_INPUT} filter-select font-normal`}
                  value={mergeTarget}
                  onChange={(event) => setMergeTarget(event.target.value)}
                  disabled={targets.loading}
                  required
                >
                  <option value="">{targets.loading ? t("projects.mergeLoading") : t("projects.mergeSelect")}</option>
                  {targetItems.map((item) => (
                    <option key={item.root_key} value={item.root_key}>
                      {item.root}
                    </option>
                  ))}
                </select>
              </label>
              <DialogFooter className="flex flex-wrap items-center justify-end gap-2">
                <Button variant="ghost" type="button" onClick={closeMerge} disabled={busy}>
                  {t("common.cancel")}
                </Button>
                <Button variant="default" type="submit" disabled={busy || !mergeTarget}>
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
