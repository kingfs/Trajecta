import React from "react";
import { useNavigate, useSearchParams } from "react-router-dom";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { toast } from "sonner";
import { EyeOff, RotateCw, ShieldX, X } from "lucide-react";
import { Badge } from "../../components/ui/badge";
import { Button } from "../../components/ui/button";
import { Panel } from "../../components/ui/surface";
import { ErrorRegion, LoadingRegion } from "../../components/ui/states";
import { EmptyState } from "../../components/common/EmptyState";
import { Pager } from "../../components/common/Pager";
import { useJSON } from "../../hooks/useJSON";
import { useRefresh } from "../../hooks/useRefresh";
import { apiPaths, apiURL, postJSON } from "../../lib/api";
import { useI18n } from "../../lib/i18n";
import { canOpenSystemPage } from "../../lib/nav";
import { formatDateTime, setOrDeleteParam } from "../../lib/monitor";
import { cn } from "../../lib/utils";
import { formatEvidenceTarget } from "../../lib/conversation";
import { findingStepHref, locateFindingInConversation } from "../../lib/findingLocate";
import {
  FINDING_SEVERITY_ORDER,
  FINDING_TRIAGE_OPEN,
  applyFindingTriageOverlay,
  buildFindingTriageRequest,
  findingRowKey,
  groupFindingsBySeverity,
  normalizeFindingSeverity,
  summarizeFindingTriage,
  uniqueFindingFingerprints,
} from "../../lib/findingGroups";

/*
 * 质量 → 发现项, as an inbox.
 *
 * The old panel was a flat server-paginated table with a modal drawer: reading
 * one finding hid the queue, and every decision was made one row at a time.
 * The redesign makes the queue itself the object:
 *
 *   - the page arrives newest-first and is read grouped by severity (critical
 *     first), because "how bad" is the first question a queue answers;
 *   - a decision is made on a selection, and it is keyed by the server's group
 *     fingerprint, so marking one row covers every occurrence of the issue;
 *   - the preview is a non-modal column beside the list, so choosing a row never
 *     hides the rows around it, and Esc puts it away.
 *
 * The URL keeps `category`, `severity`, `page` and the client-side `detector`
 * facet, so a narrowed inbox stays shareable. Triage writes are admin-only; a
 * signed-in reader without the role still reads the whole inbox, the batch bar
 * says why it is disabled.
 */
const PAGE_SIZE = 50;

const SEVERITY_TONE = {
  critical: "danger",
  high: "danger",
  medium: "warning",
  low: "default",
  info: "info",
};

const TRIAGE_TONE = {
  read: "success",
  ignored: "default",
  suppressed: "warning",
  open: "default",
};

// One keystroke per decision, matching the four batch buttons in reading order.
const TRIAGE_SHORTCUTS = {
  r: "read",
  i: "ignored",
  s: "suppressed",
  o: FINDING_TRIAGE_OPEN,
};

function severityLabel(t, severity) {
  const normalized = normalizeFindingSeverity(severity);
  const key = `quality.severity.${normalized}`;
  const label = t(key);
  return label === key ? normalized : label;
}

function triageLabel(t, status) {
  const key = `quality.triage.${status || FINDING_TRIAGE_OPEN}`;
  const label = t(key);
  return label === key ? status || FINDING_TRIAGE_OPEN : label;
}

function isTextEntry(target) {
  const tag = String(target?.tagName || "").toLowerCase();
  return tag === "input" || tag === "textarea" || tag === "select" || Boolean(target?.isContentEditable);
}

function uniqueValues(items, field) {
  const values = new Set();
  for (const item of items) {
    const value = String(item?.[field] || "").trim();
    if (value) values.add(value);
  }
  return [...values].sort();
}

function FacetChip({ active, onClick, children, title }) {
  return (
    <button
      type="button"
      aria-pressed={active}
      title={title}
      onClick={onClick}
      className={cn(
        "cursor-pointer rounded-pill border px-2 py-0.5 text-xs transition-colors outline-none focus-visible:ring-2 focus-visible:ring-ring",
        active
          ? "border-brand-border bg-brand-soft text-brand-strong"
          : "border-border-subtle text-muted-foreground hover:border-border-strong hover:text-foreground",
      )}
    >
      {children}
    </button>
  );
}

function FacetGroup({ label, children }) {
  return (
    <div className="flex flex-wrap items-center gap-1">
      <span className="text-label font-semibold tracking-[0.08em] text-faint uppercase">{label}</span>
      {children}
    </div>
  );
}

/*
 * A group checkbox that can be partial: selecting two of four critical findings
 * must not paint the box as fully checked, because pressing it then means "clear
 * the group" while the reader believes it means "select the group".
 */
function GroupCheckbox({ checked, indeterminate, onChange, label }) {
  const ref = React.useRef(null);
  React.useEffect(() => {
    if (ref.current) ref.current.indeterminate = Boolean(indeterminate);
  }, [indeterminate]);
  return (
    <input
      ref={ref}
      type="checkbox"
      className="size-3.5 shrink-0 accent-[var(--accent-solid)]"
      checked={checked}
      onChange={onChange}
      aria-label={label}
    />
  );
}

export function FindingsPanel() {
  const { t } = useI18n();
  const navigate = useNavigate();
  const refresh = useRefresh();
  const queryClient = useQueryClient();
  const [searchParams, setSearchParams] = useSearchParams();

  const page = Math.max(1, Number.parseInt(searchParams.get("page") || "1", 10) || 1);
  const category = searchParams.get("category") || "";
  const severity = searchParams.get("severity") || "";
  const detector = searchParams.get("detector") || "";

  const params = new URLSearchParams({ limit: String(PAGE_SIZE), page: String(page) });
  if (category) params.set("category", category);
  if (severity) params.set("severity", severity);
  const findingsURL = apiURL(apiPaths.findings, params);

  const findings = useJSON(findingsURL, [page, category, severity]);
  const me = useJSON(apiPaths.authMe);
  // The triage write is admin-only; the read is open to every signed-in role.
  const canTriage = canOpenSystemPage(me.data);

  // Batch selection + the optimistic triage overlay are local to the panel: the
  // write is one POST for many fingerprints and the read is the server's truth,
  // so the overlay only has to bridge the gap between the click and the refetch.
  const [selection, setSelection] = React.useState(() => new Set());
  const [overlay, setOverlay] = React.useState({});
  const [activeKey, setActiveKey] = React.useState("");
  const rowRefs = React.useRef(new Map());
  const focusRequested = React.useRef(false);
  // The previewed finding lives in the URL (`?finding=<row key>`), so a link to
  // an inbox row is shareable. The located bytes stay component state: they are
  // the one thing that must not enter an address bar.
  const previewKey = searchParams.get("finding") || "";
  const setPreviewKey = (key) => {
    const next = new URLSearchParams(searchParams);
    setOrDeleteParam(next, "finding", key);
    if (next.toString() === searchParams.toString()) return;
    setSearchParams(next, { replace: true });
  };

  const rawItems = findings.data?.items || [];
  const items = React.useMemo(() => applyFindingTriageOverlay(rawItems, overlay), [rawItems, overlay]);
  const itemsByKey = React.useMemo(
    () => new Map(items.map((item, index) => [findingRowKey(item, index), item])),
    [items],
  );

  // `detector` is a client-side facet: the server has no detector filter, so it
  // narrows the page on screen. It is called out in the toolbar so a narrowed
  // page is not mistaken for a narrowed inbox.
  const detectorOptions = React.useMemo(() => uniqueValues(rawItems, "detector"), [rawItems]);
  const visibleItems = React.useMemo(
    () => (detector ? items.filter((item) => String(item?.detector || "") === detector) : items),
    [items, detector],
  );
  const groups = React.useMemo(() => groupFindingsBySeverity(visibleItems), [visibleItems]);
  const flatRows = React.useMemo(() => groups.flatMap((group) => group.items), [groups]);
  const categoryOptions = React.useMemo(() => {
    const options = uniqueValues(rawItems, "category");
    return category && !options.includes(category) ? [category, ...options] : options;
  }, [rawItems, category]);

  const selectedFinding = previewKey ? itemsByKey.get(previewKey) || null : null;
  const selectedRows = React.useMemo(
    () => items.filter((item, index) => selection.has(findingRowKey(item, index))),
    [items, selection],
  );
  const selectedFingerprints = React.useMemo(
    () => uniqueFindingFingerprints(selectedRows),
    [selectedRows],
  );

  const total = findings.data?.total ?? 0;
  const totalPages = Math.max(1, Math.ceil(total / PAGE_SIZE));
  const currentPage = Math.min(page, totalPages);
  const filtersActive = Boolean(category || severity || detector);
  // One row is always the grid's tab stop, even before the reader has moved the
  // cursor: otherwise the first Tab would skip the list entirely.
  const activeRowKey = activeKey || previewKey || (flatRows.length ? findingRowKey(flatRows[0], 0) : "");

  // A new page or a filter switches the rows under the reader; keeping the
  // selection would let a batch mark rows that are no longer on screen.
  React.useEffect(() => {
    setSelection(new Set());
    setActiveKey("");
  }, [page, category, severity, detector]);

  // A stale `?finding=` (an older page or a pruned row) must not leave the
  // preview column pointing at nothing.
  React.useEffect(() => {
    if (!previewKey || !findings.data) return;
    if (!itemsByKey.has(previewKey)) setPreviewKey("");
  }, [previewKey, findings.data, itemsByKey]);

  // Escape closes the preview even when the focus sits on a batch button. It is
  // deliberately bound above the list so the same key works from the toolbar.
  const onPanelKeyDown = (event) => {
    if (event.key === "Escape" && previewKey) {
      event.stopPropagation();
      setPreviewKey("");
      return;
    }
    if (isTextEntry(event.target)) return;
    if (event.metaKey || event.ctrlKey || event.altKey) return;
    const shortcut = TRIAGE_SHORTCUTS[event.key];
    if (shortcut) {
      const targets = selectedRows.length ? selectedRows : selectedFinding ? [selectedFinding] : [];
      if (targets.length) {
        event.preventDefault();
        applyTriage(targets, shortcut);
      }
    }
  };

  const onRowKeyDown = (event) => {
    if (event.target !== event.currentTarget) return;
    if (event.key === " " || event.key === "Spacebar") {
      // Space marks for the batch; Enter opens the preview (the button's own
      // click). Without this the browser would scroll and the row would open.
      event.preventDefault();
      event.stopPropagation();
      const row = itemsByKey.get(event.currentTarget.dataset.rowKey);
      if (row) toggleRow(row);
    }
  };

  const onListKeyDown = (event) => {
    if (isTextEntry(event.target)) return;
    if (event.metaKey || event.ctrlKey || event.altKey) return;
    if (event.key !== "j" && event.key !== "k" && event.key !== "ArrowDown" && event.key !== "ArrowUp" && event.key !== "Home" && event.key !== "End") {
      return;
    }
    if (!flatRows.length) return;
    event.preventDefault();
    const currentIndex = flatRows.findIndex((row, index) => findingRowKey(row, index) === activeRowKey);
    const start = currentIndex < 0 ? -1 : currentIndex;
    let next = start;
    if (event.key === "Home") next = 0;
    else if (event.key === "End") next = flatRows.length - 1;
    else if (event.key === "j" || event.key === "ArrowDown") next = Math.min(flatRows.length - 1, Math.max(0, start + 1));
    else next = Math.max(0, (start < 0 ? 0 : start) - 1);
    moveActiveTo(next);
  };

  const moveActiveTo = (index) => {
    const row = flatRows[index];
    if (!row) return;
    const key = findingRowKey(row, index);
    focusRequested.current = true;
    setActiveKey(key);
    // Moving the cursor also moves the preview: j/k is the keyboard's way of
    // reading the queue, and a cursor that does not change what is shown on the
    // right would make the reader press Enter after every step.
    setPreviewKey(key);
  };

  React.useEffect(() => {
    if (!focusRequested.current) return;
    focusRequested.current = false;
    const element = rowRefs.current.get(activeKey);
    element?.focus({ preventScroll: false });
    element?.scrollIntoView({ block: "nearest" });
  }, [activeKey]);

  const registerRow = (key) => (element) => {
    if (element) rowRefs.current.set(key, element);
    else rowRefs.current.delete(key);
  };

  const selectRow = (finding) => {
    const index = items.findIndex((item) => item === finding);
    setPreviewKey(findingRowKey(finding, index < 0 ? 0 : index));
    setActiveKey(findingRowKey(finding, index < 0 ? 0 : index));
  };

  const toggleRow = (finding) => {
    const index = items.findIndex((item) => item === finding);
    const key = findingRowKey(finding, index < 0 ? 0 : index);
    setSelection((current) => {
      const next = new Set(current);
      if (next.has(key)) next.delete(key);
      else next.add(key);
      return next;
    });
  };

  const toggleGroup = (group) => {
    const keys = group.items.map((item) => {
      const index = items.findIndex((candidate) => candidate === item);
      return findingRowKey(item, index < 0 ? 0 : index);
    });
    setSelection((current) => {
      const next = new Set(current);
      const allSelected = keys.every((key) => next.has(key));
      for (const key of keys) {
        if (allSelected) next.delete(key);
        else next.add(key);
      }
      return next;
    });
  };

  const setFilter = (key, value) => {
    const next = new URLSearchParams(searchParams);
    setOrDeleteParam(next, key, value);
    next.delete("page");
    next.delete("finding");
    setSearchParams(next);
  };

  const resetFilters = () => {
    const next = new URLSearchParams(searchParams);
    for (const key of ["category", "severity", "detector", "page", "finding"]) next.delete(key);
    setSearchParams(next);
  };

  const setPage = (nextPage) => {
    const next = new URLSearchParams(searchParams);
    if (nextPage <= 1) next.delete("page");
    else next.set("page", String(nextPage));
    next.delete("finding");
    setSearchParams(next);
  };

  // One write for the whole selection: the server caps a batch at 500, the page
  // at 200, so a page-wide select is always one request.
  const triage = useMutation({
    mutationFn: ({ fingerprints, status }) => postJSON(apiPaths.findingsTriage, buildFindingTriageRequest(fingerprints, status)),
    onMutate: ({ fingerprints, status }) => {
      setOverlay((current) => {
        const next = { ...current };
        for (const fingerprint of fingerprints) next[fingerprint] = status;
        return next;
      });
    },
    onSuccess: async (_data, variables) => {
      toast.success(
        variables.status === FINDING_TRIAGE_OPEN
          ? t("quality.findings.triageCleared", { count: variables.fingerprints.length })
          : t("quality.findings.triageSuccess", { count: variables.fingerprints.length }),
      );
      // Wait for the fresh read before dropping the overlay, otherwise the rows
      // flash back to the decision they had before the write.
      await queryClient.invalidateQueries({ queryKey: ["GET", findingsURL] });
      setOverlay((current) => {
        const next = { ...current };
        for (const fingerprint of variables.fingerprints) delete next[fingerprint];
        return next;
      });
      setSelection(new Set());
    },
    onError: (_error, variables) => {
      // Roll back exactly the fingerprints this write touched; another write may
      // have set a different one meanwhile.
      setOverlay((current) => {
        const next = { ...current };
        for (const fingerprint of variables.fingerprints) delete next[fingerprint];
        return next;
      });
      toast.error(t("quality.findings.triageFailed"));
    },
  });

  function applyTriage(rows, status) {
    if (!canTriage || triage.isPending) return;
    const fingerprints = uniqueFindingFingerprints(rows);
    if (!fingerprints.length) return;
    triage.mutate({ fingerprints, status });
  }

  const openStep = async (finding) => {
    const fallback = finding.node_id || finding.evidence_path || "";
    let located = null;
    try {
      located = await locateFindingInConversation(finding.trace_id, finding.id);
    } catch {
      located = null;
    }
    if (!located?.anchor) {
      // Still a single click to the trace: the anchor is a convenience, the
      // evidence path is what the server stored. Say so instead of silently
      // landing on the top of a long conversation.
      toast.error(t(located ? "quality.findings.locateMissing" : "quality.findings.locateFailed"));
    }
    navigate(findingStepHref(finding.trace_id, located?.anchor || fallback, { findingID: finding.finding_id }));
  };

  const groupSelection = (group) => {
    const keys = group.items.map((item) => {
      const index = items.findIndex((candidate) => candidate === item);
      return findingRowKey(item, index < 0 ? 0 : index);
    });
    return { all: keys.length > 0 && keys.every((key) => selection.has(key)), keys };
  };

  return (
    <Panel
      flush
      header={
        <span className="flex min-w-0 flex-col">
          <span>{t("quality.findings.title")}</span>
          <span className="text-xs font-normal text-faint">{t("quality.findings.subtitle")}</span>
        </span>
      }
      actions={
        <>
          <Badge tone={total ? "warning" : "success"}>{t("quality.findings.total", { count: total })}</Badge>
          <Pager page={currentPage} totalPages={totalPages} onChange={setPage} />
        </>
      }
      onKeyDown={onPanelKeyDown}
    >
      <div className="flex flex-wrap items-center gap-x-4 gap-y-2 border-b border-border-subtle px-3 py-2">
        <FacetGroup label={t("quality.findings.severityFacet")}>
          <FacetChip active={!severity} onClick={() => setFilter("severity", "")}>
            {t("quality.findings.facetAll")}
          </FacetChip>
          {FINDING_SEVERITY_ORDER.map((value) => (
            <FacetChip
              key={value}
              active={severity === value}
              onClick={() => setFilter("severity", severity === value ? "" : value)}
            >
              {severityLabel(t, value)}
            </FacetChip>
          ))}
        </FacetGroup>
        <span className="h-4 w-px bg-border-subtle" aria-hidden="true" />
        <FacetGroup label={t("quality.findings.categoryFacet")}>
          <FacetChip active={!category} onClick={() => setFilter("category", "")}>
            {t("quality.findings.facetAll")}
          </FacetChip>
          {categoryOptions.map((value) => (
            <FacetChip
              key={value}
              active={category === value}
              onClick={() => setFilter("category", category === value ? "" : value)}
            >
              {value}
            </FacetChip>
          ))}
        </FacetGroup>
        {detectorOptions.length ? (
          <>
            <span className="h-4 w-px bg-border-subtle" aria-hidden="true" />
            <FacetGroup label={t("quality.findings.detectorFacet")}>
              <FacetChip active={!detector} onClick={() => setFilter("detector", "")} title={t("quality.findings.detectorPageOnly")}>
                {t("quality.findings.facetAll")}
              </FacetChip>
              {detectorOptions.map((value) => (
                <FacetChip
                  key={value}
                  active={detector === value}
                  title={t("quality.findings.detectorPageOnly")}
                  onClick={() => setFilter("detector", detector === value ? "" : value)}
                >
                  {value}
                </FacetChip>
              ))}
            </FacetGroup>
          </>
        ) : null}
        {filtersActive ? (
          <Button variant="subtle" size="sm" onClick={resetFilters}>
            {t("quality.findings.resetFilters")}
          </Button>
        ) : null}
      </div>

      <div className="flex flex-wrap items-center gap-2 border-b border-border-subtle px-3 py-2">
        <span className="text-xs text-faint tabular-nums">
          {selectedRows.length
            ? t("quality.findings.selected", { count: selectedRows.length })
            : t("quality.findings.batchHint")}
        </span>
        <Button
          variant="ghost"
          size="sm"
          disabled={!canTriage || !selectedFingerprints.length || triage.isPending}
          onClick={() => applyTriage(selectedRows, "read")}
        >
          {t("quality.findings.batchRead")}
        </Button>
        <Button
          variant="ghost"
          size="sm"
          disabled={!canTriage || !selectedFingerprints.length || triage.isPending}
          onClick={() => applyTriage(selectedRows, "ignored")}
        >
          {t("quality.findings.batchIgnored")}
        </Button>
        <Button
          variant="ghost"
          size="sm"
          disabled={!canTriage || !selectedFingerprints.length || triage.isPending}
          onClick={() => applyTriage(selectedRows, "suppressed")}
        >
          {t("quality.findings.batchSuppressed")}
        </Button>
        <Button
          variant="subtle"
          size="sm"
          disabled={!canTriage || !selectedFingerprints.length || triage.isPending}
          onClick={() => applyTriage(selectedRows, FINDING_TRIAGE_OPEN)}
        >
          {t("quality.findings.batchOpen")}
        </Button>
        {selectedRows.length ? (
          <Button variant="subtle" size="sm" onClick={() => setSelection(new Set())}>
            {t("quality.findings.clearSelection")}
          </Button>
        ) : null}
        {triage.isPending ? <RotateCw size={13} aria-hidden="true" className="animate-spin text-faint" /> : null}
        {!canTriage ? (
          <span className="inline-flex items-center gap-1 text-xs text-faint">
            <ShieldX size={12} aria-hidden="true" />
            {t("quality.findings.adminOnly")}
          </span>
        ) : null}
        <span className="ml-auto hidden text-label text-faint md:inline">{t("quality.findings.previewKeyboard")}</span>
      </div>

      {findings.error ? (
        <ErrorRegion
          title={t("quality.findings.loadError")}
          detail={findings.error}
          onRetry={() => refresh()}
          retryLabel={t("quality.retry")}
        />
      ) : null}
      {findings.loading && !findings.data ? <LoadingRegion label={t("quality.findings.loading")} rows={8} columns={4} /> : null}

      {findings.data && !flatRows.length ? (
        <EmptyState
          title={filtersActive || detector ? t("quality.findings.noMatch") : t("quality.findings.empty")}
          detail={filtersActive || detector ? t("quality.findings.noMatchDetail") : t("quality.findings.emptyDetail")}
          action={
            filtersActive || detector ? (
              <Button variant="ghost" size="sm" onClick={resetFilters}>
                {t("quality.findings.resetFilters")}
              </Button>
            ) : null
          }
        />
      ) : null}

      {flatRows.length ? (
        <div className="grid min-h-0 gap-4 p-3 lg:h-[clamp(360px,calc(100dvh_-_19rem),820px)] lg:grid-cols-[minmax(0,1fr)_20rem] lg:grid-rows-[minmax(0,1fr)]">
          <div
            className="max-h-[70dvh] min-h-0 min-w-0 overflow-auto lg:max-h-none"
            onKeyDown={onListKeyDown}
          >
            {groups.map((group) => {
              const summary = summarizeFindingTriage(group.items);
              const selectionState = groupSelection(group);
              return (
                <section key={group.severity} aria-labelledby={`finding-group-${group.severity}`}>
                  <div className="sticky top-0 z-10 flex items-center gap-2 border-b border-border-subtle bg-secondary px-3 py-1.5">
                    <GroupCheckbox
                      checked={selectionState.all}
                      indeterminate={!selectionState.all && selectionState.keys.some((key) => selection.has(key))}
                      onChange={() => toggleGroup(group)}
                      label={t("quality.findings.selectGroup", {
                        count: group.count,
                        severity: severityLabel(t, group.severity),
                      })}
                    />
                    <Badge tone={SEVERITY_TONE[group.severity] || "default"} dot>
                      {severityLabel(t, group.severity)}
                    </Badge>
                    <h2
                      id={`finding-group-${group.severity}`}
                      className="text-label font-semibold tracking-[0.08em] text-faint uppercase"
                      title={[
                        t("quality.triage.read") + `: ${summary.read}`,
                        t("quality.triage.ignored") + `: ${summary.ignored}`,
                        t("quality.triage.suppressed") + `: ${summary.suppressed}`,
                      ].join(" · ")}
                    >
                      {t("quality.findings.groupSummary", { count: summary.total, open: summary.open })}
                    </h2>
                  </div>
                  <ul className="divide-y divide-border-subtle">
                    {group.items.map((finding) => {
                      const index = items.findIndex((candidate) => candidate === finding);
                      const key = findingRowKey(finding, index < 0 ? 0 : index);
                      const status = overlay[finding.fingerprint] || finding.triage?.status || FINDING_TRIAGE_OPEN;
                      const marked = selection.has(key);
                      const previewing = previewKey === key;
                      return (
                        <li key={key} className="flex items-center gap-2 pr-2">
                          <div className="flex items-center self-stretch pl-3">
                            <input
                              type="checkbox"
                              className="size-3.5 shrink-0 accent-[var(--accent-solid)]"
                              checked={marked}
                              onChange={() => toggleRow(finding)}
                              aria-label={finding.title || finding.category || key}
                            />
                          </div>
                          <button
                            type="button"
                            ref={registerRow(key)}
                            data-row-key={key}
                            tabIndex={activeRowKey === key ? 0 : -1}
                            aria-pressed={previewing}
                            className={cn(
                              "grid min-w-0 flex-1 cursor-pointer items-center gap-3 border-l-2 px-2 py-2 text-left transition-colors outline-none focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-inset",
                              previewing ? "border-l-brand bg-brand-soft/40" : "border-l-transparent hover:bg-accent/60",
                              marked && "bg-accent/50",
                            )}
                            style={{ gridTemplateColumns: "minmax(0,1.8fr) 88px minmax(0,1fr) 84px 84px" }}
                            onClick={() => selectRow(finding)}
                            onFocus={() => setActiveKey(key)}
                            onKeyDown={onRowKeyDown}
                          >
                            <span className="flex min-w-0 flex-col">
                              <strong className="truncate text-sm font-medium text-foreground">
                                {finding.title || finding.category || key}
                              </strong>
                              <span className="truncate text-xs text-faint">
                                {[finding.detector, finding.detector_version, finding.description || finding.evidence_path]
                                  .filter(Boolean)
                                  .join(" · ")}
                              </span>
                            </span>
                            <span className="min-w-0">
                              <Badge className="max-w-full truncate">{finding.category || "—"}</Badge>
                            </span>
                            <span className="truncate font-mono text-xs text-muted-foreground">{finding.trace_id || "—"}</span>
                            <span className="truncate text-xs text-faint tabular-nums">{formatDateTime(finding.created_at)}</span>
                            <span className="flex justify-end">
                              <Badge
                                tone={TRIAGE_TONE[status] || "default"}
                                title={finding.triage?.note || undefined}
                                className={status === FINDING_TRIAGE_OPEN ? "border-transparent bg-transparent px-0 text-faint" : undefined}
                              >
                                {triageLabel(t, status)}
                              </Badge>
                            </span>
                          </button>
                        </li>
                      );
                    })}
                  </ul>
                </section>
              );
            })}
          </div>

          <aside className="min-h-0 min-w-0 overflow-auto" aria-label={t("quality.findings.preview")}>
            {selectedFinding ? (
              <Preview
                finding={selectedFinding}
                onClose={() => setPreviewKey("")}
                onOpenStep={() => openStep(selectedFinding)}
                onLocate={() => locateFindingInConversation(selectedFinding.trace_id, selectedFinding.id)}
                onOpenTrace={() =>
                  navigate(findingStepHref(selectedFinding.trace_id, selectedFinding.node_id || selectedFinding.evidence_path, { findingID: selectedFinding.finding_id }))
                }
                t={t}
              />
            ) : (
              <EmptyState
                compact
                icon={<EyeOff size={16} aria-hidden="true" />}
                title={t("quality.findings.previewEmpty")}
                detail={t("quality.findings.previewEmptyDetail")}
              />
            )}
          </aside>
        </div>
      ) : null}
    </Panel>
  );
}

/*
 * The preview column. It is not a modal and not a card: the panel already draws
 * the surface, so the preview is a section separated by the column gap. Its
 * locate state is local, which is what keeps the matched bytes out of the URL
 * (see lib/findingLocate.js).
 */
function Preview({ finding, onClose, onOpenStep, onLocate, onOpenTrace, t }) {
  const [locating, setLocating] = React.useState(false);
  const [opening, setOpening] = React.useState(false);
  const [located, setLocated] = React.useState(null);
  const [locateError, setLocateError] = React.useState("");

  React.useEffect(() => {
    setLocated(null);
    setLocateError("");
    setLocating(false);
    setOpening(false);
  }, [finding.id, finding.trace_id]);

  const openStep = async () => {
    setOpening(true);
    try {
      await onOpenStep();
    } finally {
      setOpening(false);
    }
  };

  const runLocate = async () => {
    setLocating(true);
    setLocateError("");
    try {
      const result = await onLocate();
      if (result?.anchor) {
        setLocated({ anchor: result.anchor, value: result.value || "" });
      } else {
        setLocateError(t("quality.findings.locateMissing"));
      }
      return result;
    } catch {
      setLocateError(t("quality.findings.locateFailed"));
      return null;
    } finally {
      setLocating(false);
    }
  };

  const status = finding.triage?.status || FINDING_TRIAGE_OPEN;

  return (
    <div className="flex min-w-0 flex-col gap-3">
      <div className="flex items-start justify-between gap-2">
        <div className="flex min-w-0 flex-wrap items-center gap-1.5">
          <Badge tone={SEVERITY_TONE[normalizeFindingSeverity(finding.severity)] || "default"} dot>
            {severityLabel(t, finding.severity)}
          </Badge>
          <Badge
            tone={TRIAGE_TONE[status] || "default"}
            title={finding.triage?.note || undefined}
            className={status === FINDING_TRIAGE_OPEN ? "border-transparent bg-transparent px-0 text-faint" : undefined}
          >
            {triageLabel(t, status)}
          </Badge>
        </div>
        <Button variant="subtle" size="icon-sm" onClick={onClose} aria-label={t("common.close")} title={t("common.close")}>
          <X size={14} aria-hidden="true" />
        </Button>
      </div>

      <div className="min-w-0">
        <h3 className="text-sm font-semibold text-foreground">{finding.title || finding.category || "—"}</h3>
        {finding.description ? <p className="mt-1 text-xs text-muted-foreground">{finding.description}</p> : null}
      </div>

      <dl className="grid grid-cols-[5rem_minmax(0,1fr)] gap-x-2 gap-y-1.5 text-xs">
        <dt className="text-faint">{t("common.trace")}</dt>
        <dd className="truncate font-mono text-muted-foreground" title={finding.trace_id}>
          {finding.trace_id || "—"}
        </dd>
        <dt className="text-faint">{t("quality.findings.node")}</dt>
        <dd className="truncate font-mono text-muted-foreground" title={finding.node_id}>
          {finding.node_id || "—"}
        </dd>
        <dt className="text-faint">{t("common.detector")}</dt>
        <dd className="truncate text-muted-foreground">
          {`${finding.detector || "—"} ${finding.detector_version || ""}`.trim()}
        </dd>
        <dt className="text-faint">{t("common.category")}</dt>
        <dd className="truncate text-muted-foreground">{finding.category || "—"}</dd>
        <dt className="text-faint">{t("quality.findings.createdAt")}</dt>
        <dd className="text-muted-foreground tabular-nums">{formatDateTime(finding.created_at)}</dd>
        <dt className="text-faint">{t("quality.findings.evidencePath")}</dt>
        <dd className="font-mono text-xs break-all text-muted-foreground">
          {formatEvidenceTarget(finding.evidence_path || finding.node_id || "")}
        </dd>
      </dl>

      {finding.evidence_excerpt ? (
        <div className="min-w-0">
          <p className="text-label font-semibold tracking-[0.08em] text-faint uppercase">{t("quality.findings.evidenceExcerpt")}</p>
          <pre className="m-0 mt-1 overflow-auto rounded-md border border-border-subtle bg-[var(--surface-inset)] p-2 font-mono text-xs leading-relaxed break-words whitespace-pre-wrap text-muted-foreground">
            {finding.evidence_excerpt}
          </pre>
        </div>
      ) : null}

      {finding.triage?.note ? (
        <div className="min-w-0">
          <p className="text-label font-semibold tracking-[0.08em] text-faint uppercase">{t("quality.findings.note")}</p>
          <p className="mt-1 text-xs break-words text-muted-foreground">{finding.triage.note}</p>
        </div>
      ) : null}

      <div className="min-w-0 rounded-md border border-border-subtle bg-[var(--surface-inset)] p-2">
        {located ? (
          <div className="flex min-w-0 flex-col gap-1">
            <p className="text-label font-semibold tracking-[0.08em] text-faint uppercase">{t("quality.findings.locatedValue")}</p>
            <code className="max-h-24 overflow-auto font-mono text-xs break-all whitespace-pre-wrap text-foreground">{located.value || "—"}</code>
            <p className="truncate font-mono text-label text-faint" title={located.anchor}>
              {t("quality.findings.locatedAnchor")}: {located.anchor}
            </p>
          </div>
        ) : (
          <p className="text-xs text-faint">{locating ? t("quality.findings.locating") : t("quality.findings.previewEmptyDetail")}</p>
        )}
        {locateError ? <p className="mt-1 text-xs text-danger">{locateError}</p> : null}
      </div>

      <div className="flex flex-wrap items-center gap-2">
        <Button variant="primary" size="sm" onClick={openStep} disabled={opening || locating}>
          {opening || locating ? t("quality.findings.locating") : t("quality.findings.openStep")}
        </Button>
        <Button variant="ghost" size="sm" onClick={runLocate} disabled={locating || opening}>
          {locating ? t("quality.findings.locating") : t("quality.findings.locate")}
        </Button>
        <Button variant="subtle" size="sm" onClick={onOpenTrace}>
          {t("quality.findings.openTrace")}
        </Button>
      </div>

      <p className="text-label text-faint">{t("quality.findings.previewKeyboard")}</p>
    </div>
  );
}
