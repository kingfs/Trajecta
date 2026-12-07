import React from "react";
import { useSearchParams } from "react-router-dom";
import { Input } from "../../components/ui/input";
import { Button } from "../../components/ui/button";
import { Badge } from "../../components/ui/badge";
import { DataTable } from "../../components/ui/data-table";
import { Sheet, SheetContent, SheetSection, SheetSectionTitle } from "../../components/ui/sheet";
import { Panel } from "../../components/ui/surface";
import { EmptyState } from "../../components/common/EmptyState";
import { Pager } from "../../components/common/Pager";
import { DetailMetaPill } from "../../components/common/Badges";
import { useJSON } from "../../hooks/useJSON";
import { apiPaths, apiURL } from "../../lib/api";
import { useI18n } from "../../lib/i18n";
import { buildTraceLink, setOrDeleteParam } from "../../lib/monitor";
import { formatEvidenceTarget } from "../../lib/conversation";

/*
 * 质量 → 发现项.
 *
 * Console 2.0 turns the finding queue into an inbox: a dense table with the
 * severity as the first column, and a preview drawer that keeps the reader in
 * the queue instead of throwing them into a trace page per row.
 *
 * The URL remains the state (`category`, `severity`, `page`), so a filtered
 * queue is still shareable.
 */
const PAGE_SIZE = 25;
const SEVERITY_TONE = {
  critical: "danger",
  high: "danger",
  medium: "warning",
  low: "default",
};
const SEVERITY_LABEL = {
  critical: "audit.severityCritical",
  high: "audit.severityHigh",
  medium: "audit.severityMedium",
  low: "audit.severityLow",
};

export function FindingsPanel() {
  const { t } = useI18n();
  const [searchParams, setSearchParams] = useSearchParams();
  const [selected, setSelected] = React.useState(null);
  const page = Math.max(1, Number.parseInt(searchParams.get("page") || "1", 10) || 1);
  const category = searchParams.get("category") || "";
  const severity = searchParams.get("severity") || "";
  const params = new URLSearchParams({ limit: String(PAGE_SIZE), page: String(page) });
  if (category) {
    params.set("category", category);
  }
  if (severity) {
    params.set("severity", severity);
  }
  const findings = useJSON(apiURL(apiPaths.findings, params), [category, severity, page]);
  const items = findings.data?.items || [];
  const total = findings.data?.total ?? 0;
  const totalPages = Math.max(1, Math.ceil(total / PAGE_SIZE));
  const currentPage = Math.min(page, totalPages);

  const setFilter = (key, value) => {
    const next = new URLSearchParams(searchParams);
    setOrDeleteParam(next, key, value);
    next.delete("page");
    setSearchParams(next);
  };
  const resetFilters = () => {
    const next = new URLSearchParams(searchParams);
    next.delete("category");
    next.delete("severity");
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

  React.useEffect(() => {
    if (findings.data && page > totalPages) {
      const next = new URLSearchParams(searchParams);
      if (totalPages <= 1) {
        next.delete("page");
      } else {
        next.set("page", String(totalPages));
      }
      setSearchParams(next, { replace: true });
    }
  }, [findings.data, page, totalPages, searchParams, setSearchParams]);

  const traceLink = (finding) =>
    buildTraceLink(
      finding.trace_id,
      "quality",
      "",
      "conversation",
      "",
      finding.node_id || finding.evidence_path || "",
    );

  const columns = React.useMemo(
    () => [
      {
        id: "severity",
        width: "104px",
        header: t("common.severity"),
        cell: (finding) => (
          <Badge tone={SEVERITY_TONE[finding.severity] || "default"} dot>
            {SEVERITY_LABEL[finding.severity] ? t(SEVERITY_LABEL[finding.severity]) : finding.severity || "—"}
          </Badge>
        ),
      },
      {
        id: "title",
        width: "minmax(0, 1.6fr)",
        header: t("audit.title"),
        cell: (finding) => (
          <span className="flex min-w-0 flex-col">
            <strong className="truncate font-medium text-foreground">{finding.title || finding.category}</strong>
            <span className="truncate text-xs text-faint">{finding.description || finding.evidence_path}</span>
          </span>
        ),
      },
      {
        id: "category",
        width: "150px",
        header: t("audit.category"),
        cell: (finding) => <Badge>{finding.category || "—"}</Badge>,
      },
      {
        id: "trace",
        width: "minmax(0, 1fr)",
        header: t("common.trace"),
        cell: (finding) => <span className="truncate font-mono text-xs text-muted-foreground">{finding.trace_id}</span>,
      },
      {
        id: "detector",
        width: "150px",
        header: t("common.detector"),
        cell: (finding) => (
          <span className="truncate text-xs text-muted-foreground">
            {`${finding.detector || "-"} ${finding.detector_version || ""}`.trim()}
          </span>
        ),
      },
      {
        id: "actions",
        width: "132px",
        align: "right",
        header: t("common.actions"),
        cell: (finding) => (
          <span className="flex items-center justify-end gap-1">
            <Button asChild variant="ghost" size="sm">
              <a
                href={`/traces/${encodeURIComponent(finding.trace_id)}?tab=audit`}
                onClick={(event) => event.stopPropagation()}
              >
                {t("audit.openFinding")}
              </a>
            </Button>
          </span>
        ),
      },
    ],
    [t],
  );

  return (
    <>
      <Panel
        header={
          <h2 className="text-sm font-semibold text-foreground">{t("audit.crossTraceFindings")}</h2>
        }
        actions={
          <>
            <Badge tone={items.length ? "danger" : "success"}>{t("audit.totalFindings", { count: total })}</Badge>
            <Pager page={currentPage} totalPages={totalPages} onChange={setPage} />
          </>
        }
      >
        <form className="flex flex-wrap items-center gap-2 border-b border-border-subtle p-3" onSubmit={(event) => event.preventDefault()}>
          <Input
            className="w-[220px] min-w-[180px]"
            type="search"
            placeholder={t("audit.category")}
            value={category}
            onChange={(event) => setFilter("category", event.target.value)}
          />
          <select
            className="h-8 rounded-md border border-border bg-input px-2 text-sm text-foreground"
            aria-label={t("common.severity")}
            value={severity}
            onChange={(event) => setFilter("severity", event.target.value)}
          >
            <option value="">{t("audit.anySeverity")}</option>
            <option value="critical">{t("audit.severityCritical")}</option>
            <option value="high">{t("audit.severityHigh")}</option>
            <option value="medium">{t("audit.severityMedium")}</option>
            <option value="low">{t("audit.severityLow")}</option>
          </select>
          <Button variant="ghost" size="sm" type="button" onClick={resetFilters}>{t("common.reset")}</Button>
        </form>

        {findings.error ? <div className="p-4"><EmptyState title={t("audit.loadFindingsError")} detail={findings.error} tone="danger" /></div> : null}
        {findings.loading && !findings.data ? (
          <div className="p-4"><EmptyState title={t("audit.loadingFindings")} detail={t("audit.loadingFindingsDetail")} /></div>
        ) : null}

        <div className="h-[560px]">
          <DataTable
            ariaLabel={t("audit.crossTraceFindings")}
            columns={columns}
            rows={items}
            rowHeight={48}
            selectedId={selected ? `${selected.trace_id}-${selected.id}` : null}
            getRowId={(finding) => `${finding.trace_id}-${finding.id}`}
            onRowClick={(finding) => setSelected(finding)}
            empty={<EmptyState title={t("audit.noFindings")} detail={t("audit.noFindingsDetail")} compact />}
          />
        </div>
      </Panel>

      <Sheet
        open={Boolean(selected)}
        onOpenChange={(open) => (!open ? setSelected(null) : null)}
      >
        <SheetContent title={selected ? selected.title || selected.category : ""}>
          {selected ? (
            <>
            <SheetSection>
              <SheetSectionTitle>{t("common.severity")}</SheetSectionTitle>
              <Badge tone={SEVERITY_TONE[selected.severity] || "default"} dot>
                {SEVERITY_LABEL[selected.severity] ? t(SEVERITY_LABEL[selected.severity]) : selected.severity || "—"}
              </Badge>
              <p className="mt-2 text-sm text-muted-foreground">{selected.description || selected.evidence_path}</p>
            </SheetSection>
            <SheetSection>
              <SheetSectionTitle>{t("audit.location")}</SheetSectionTitle>
              <DetailMetaPill label={t("common.trace")} value={selected.trace_id} mono />
              <DetailMetaPill label={t("common.node")} value={selected.node_id || "-"} mono />
              <DetailMetaPill label={t("common.detector")} value={`${selected.detector || "-"} ${selected.detector_version || ""}`.trim()} />
              <p className="mt-2 font-mono text-xs break-all text-muted-foreground">
                {formatEvidenceTarget(selected.evidence_path || selected.node_id)}
              </p>
            </SheetSection>
            <SheetSection>
              <div className="flex flex-wrap gap-2">
                <Button asChild variant="primary" size="sm">
                  <a href={traceLink(selected)}>{t("conversation.openStep")}</a>
                </Button>
                <Button asChild variant="ghost" size="sm">
                  <a href={`/traces/${encodeURIComponent(selected.trace_id)}?tab=protocol`}>{t("audit.protocol")}</a>
                </Button>
              </div>
            </SheetSection>
            </>
          ) : null}
        </SheetContent>
      </Sheet>
    </>
  );
}
