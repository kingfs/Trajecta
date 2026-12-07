import { type FormEvent, useEffect, useMemo, useState } from "react";
import { useSearchParams } from "react-router-dom";
import { toast } from "sonner";
import { InlineTag } from "@/components/patterns/badges";
import { useConfirm } from "@/components/patterns/confirm-dialog";
import { DataPagination as Pager } from "@/components/patterns/data-pagination";
import { StatCard } from "@/components/patterns/display";
import { EmptyState } from "@/components/patterns/empty-state";
import { FilterBar, FilterField } from "@/components/patterns/filter-bar";
import {
  FILTER_STATE_OPTIONS,
  parseAsInteger,
  parseAsString,
  parseAsStringLiteral,
  useQueryParam,
  useQueryStates,
} from "@/components/patterns/url-state";
import { Button } from "@/components/ui/button";
import { Card } from "@/components/ui/card";
import { Dialog, DialogClose, DialogContent, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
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
import { useI18n } from "@/lib/i18n";
import { DEFAULT_WINDOW, formatDateTime, formatRawNumber, formatTokenCount, MONITOR_WINDOW_OPTIONS } from "@/lib/monitor";
import { canOpenSystemPage } from "@/lib/nav";

const PAGE_SIZE = 50;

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
  // Merge targets come from the unfiltered project list, so a merge can point
  // at a project that the current search or window does not show.
  const targets = useJSON<ProjectList>(
    canAdmin ? apiURL(apiPaths.projects, { window: "all", page: "1", page_size: "200" }) : null,
    [canAdmin],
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
      await postJSON(apiPaths.projectAliases, {
        alias_key: mergeSource.root_key,
        canonical_key: target.root_key,
        canonical_root: target.root,
        note: "",
      });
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
      <section className="hero-grid">
        <StatCard label={t("projects.title")} value={data?.total ?? 0} />
        <StatCard label={t("projects.identifiedSessions")} value={identified} />
        <StatCard
          label={t("projects.coverage")}
          value={`${coverage.toFixed(1)}%`}
          title={`${formatRawNumber(identified)} / ${formatRawNumber(totalSessions)}`}
          accent={coverage >= 80 ? "accent-green" : undefined}
        />
        <StatCard label={t("projects.totalSessions")} value={totalSessions} />
        <p className="system-note">{t("projects.coverageNote")}</p>
      </section>

      <Card as="section">
        <div className="panel-head">
          <div>
            <h2>{t("projects.recentTitle")}</h2>
          </div>
          <div className="panel-head-actions">
            {canAdmin ? (
              <Button variant="ghost" type="button" onClick={backfill} disabled={busy}>
                {t("projects.backfill")}
              </Button>
            ) : null}
            <Pager page={data?.page ?? page} totalPages={Math.max(data?.total_pages ?? 1, 1)} onChange={goToPage} />
          </div>
        </div>
        <form onSubmit={applyFilters}>
          <FilterBar className="filter-bar">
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

        {items.length ? (
          <div className="project-table">
            <div className="project-table-head">
              <span>{t("projects.directory")}</span>
              <span>{t("projects.sessions")}</span>
              <span>{t("common.requests")}</span>
              <span>{t("common.tokens")}</span>
              <span>{t("projects.actions")}</span>
            </div>
            {items.map((item) => (
              <div key={item.root_key} className="project-row">
                <button
                  type="button"
                  className="project-open"
                  onClick={() => openProject(item.root_key)}
                  title={t("projects.openSessions")}
                >
                  <span className="project-path-cell">
                    <strong className="mono project-path">{item.root}</strong>
                    <span className="trace-tag-group">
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
                <span className="trace-metric-stack">
                  <strong>{item.session_count}</strong>
                  <span>{formatDateTime(item.last_seen)}</span>
                </span>
                <span className="trace-metric-stack">
                  <strong>{item.request_count}</strong>
                </span>
                <span className="trace-metric-stack">
                  <strong title={String(item.total_tokens ?? 0)}>{formatTokenCount(item.total_tokens ?? 0)}</strong>
                </span>
                <span className="action-group">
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
        {!loading && !error && !items.length ? <EmptyState title={t("projects.noFound")} detail={t("projects.noFoundDetail")} /> : null}
      </Card>

      <Card as="section">
        <div className="panel-head">
          <div>
            <h2>{t("projects.detectionTitle")}</h2>
            <p className="system-note">{t("projects.detectionNote")}</p>
          </div>
          <div className="panel-head-actions">
            <span className="project-detection-count">
              {t("projects.detectionDeclared")} <strong>{detectionData?.declared ?? 0}</strong>
            </span>
            <span className={`project-detection-count${rejected > 0 ? " is-warn" : ""}`}>
              {t("projects.detectionRejected")} <strong>{rejected}</strong>
            </span>
          </div>
        </div>
        {(detectionData?.by_reason ?? []).length ? (
          <div className="project-detection-reasons">
            {(detectionData?.by_reason ?? []).map((reason) => (
              <InlineTag key={reason.label} tone="default" title={t("projects.detectionReasonHint")}>
                {reason.label} · {reason.count}
              </InlineTag>
            ))}
          </div>
        ) : null}
        {(detectionData?.recent ?? []).length ? (
          <ul className="project-rejection-list">
            {(detectionData?.recent ?? []).map((item) => (
              <li key={item.trace_id} className="project-rejection">
                <span className="mono">{item.reason}</span>
                <span className="project-rejection-evidence mono" title={item.evidence}>
                  {item.evidence || "—"}
                </span>
                <span className="trace-subline">
                  {item.harness || t("projects.unknownHarness")} · {formatDateTime(item.recorded_at)}
                </span>
                <a className="project-rejection-link" href={`/traces/${encodeURIComponent(item.trace_id)}`}>
                  {t("projects.detectionOpenTrace")}
                </a>
              </li>
            ))}
          </ul>
        ) : (
          <p className="system-note">{t("projects.detectionEmpty")}</p>
        )}
        {aliasItems.length ? (
          <div className="project-alias-list">
            <h3>{t("projects.aliasesTitle")}</h3>
            {aliasItems.map((alias) => (
              <div key={alias.alias_key} className="project-alias-row">
                <span className="mono">{alias.alias_key}</span>
                <span className="trace-subline">→ {alias.canonical_root || alias.canonical_key}</span>
                {canAdmin ? (
                  <Button variant="ghost" size="sm" type="button" disabled={busy} onClick={() => deleteAlias(alias.alias_key)}>
                    {t("projects.aliasDelete")}
                  </Button>
                ) : null}
              </div>
            ))}
          </div>
        ) : null}
      </Card>

      <Dialog open={Boolean(mergeSource)} onOpenChange={(open) => (open ? null : closeMerge())}>
        {mergeSource ? (
          <DialogContent className="project-merge-modal">
            <form onSubmit={submitMerge}>
              <DialogHeader>
                <div>
                  <p className="eyebrow">{t("projects.mergeTitle")}</p>
                  <DialogTitle className="mono">{mergeSource.root}</DialogTitle>
                </div>
                <DialogClose asChild>
                  <Button variant="default" size="icon" type="button" aria-label={t("common.close")}>
                    x
                  </Button>
                </DialogClose>
              </DialogHeader>
              <p className="system-note">{t("projects.mergeNote")}</p>
              <label className="project-merge-label" htmlFor="project-merge-target">
                {t("projects.mergeTarget")}
                <select
                  id="project-merge-target"
                  className="filter-input filter-select"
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
