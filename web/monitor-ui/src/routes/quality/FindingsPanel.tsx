import { useEffect } from "react";
import { Link, useSearchParams } from "react-router-dom";
import { DetailMetaPill, InlineTag } from "@/components/patterns/badges";
import { DataPagination as Pager } from "@/components/patterns/data-pagination";
import { EmptyState } from "@/components/patterns/empty-state";
import { Button } from "@/components/ui/button";
import { Card } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { useJSON } from "@/hooks/useJSON";
import { apiPaths, apiURL } from "@/lib/api";
import { type FindingList, findingListSchema } from "@/lib/api/schemas";
import { formatEvidenceTarget } from "@/lib/conversation";
import { useI18n } from "@/lib/i18n";
import { buildTraceLink, setOrDeleteParam } from "@/lib/monitor";

const PAGE_SIZE = 25;

/*
 * The new visual system, written as utilities so the panel keeps its shape once
 * the legacy sheet is gone. Every legacy class token stays on its element: the
 * smoke suite queries `.finding-list .finding-card` and the trace audit tab
 * shares the row styling.
 */
const PANEL = "rounded-xl border border-border-subtle bg-card p-0 shadow-[0_1px_2px_rgba(0,0,0,0.04)]";
const PANEL_HEAD = "mb-0 flex flex-wrap items-start justify-between gap-3 border-b border-border-subtle px-5 py-4";
const PANEL_BODY = "flex flex-col gap-4 p-5";
const SECTION_TITLE = "text-base font-semibold text-foreground";
const TAG_ROW = "flex flex-wrap items-center gap-1.5";
const ROW = "grid items-center gap-3 border-b border-border-subtle px-4 py-3 last:border-0 hover:bg-accent/40";
const FINDING_HEAD = "flex flex-wrap items-start justify-between gap-3";
const MUTED = "text-xs leading-relaxed text-muted-foreground";
const FILTER_BAR = "filter-bar mb-0 flex flex-wrap items-end gap-3";
const FILTER_INPUT =
  "filter-input h-8 min-w-[180px] rounded-md border border-border bg-secondary px-3 font-sans text-sm leading-[1.4] text-foreground outline-none transition-colors hover:border-border-strong focus:border-[color:var(--accent-solid)] focus:shadow-[0_0_0_3px_var(--accent-soft)]";

export function FindingsPanel() {
  const { t } = useI18n();
  const [searchParams, setSearchParams] = useSearchParams();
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
  const findings = useJSON<FindingList>(apiURL(apiPaths.findings, params), [category, severity, page], { schema: findingListSchema });
  const items = findings.data?.items ?? [];
  const total = findings.data?.total ?? 0;
  const totalPages = Math.max(1, Math.ceil(total / PAGE_SIZE));
  const currentPage = Math.min(page, totalPages);

  const setFilter = (key: string, value: string) => {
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
  const setPage = (nextPage: number) => {
    const next = new URLSearchParams(searchParams);
    if (nextPage <= 1) {
      next.delete("page");
    } else {
      next.set("page", String(nextPage));
    }
    setSearchParams(next);
  };

  useEffect(() => {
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

  return (
    <Card as="section" className={PANEL}>
      <div className={`${PANEL_HEAD} panel-head`}>
        <div className="min-w-0">
          <h2 className={SECTION_TITLE}>{t("audit.crossTraceFindings")}</h2>
        </div>
        <div className={`${TAG_ROW} panel-head-actions`}>
          <InlineTag tone={items.length ? "danger" : "green"}>{t("audit.totalFindings", { count: total })}</InlineTag>
          <Pager page={currentPage} totalPages={totalPages} onChange={setPage} />
        </div>
      </div>
      <div className={PANEL_BODY}>
        <form className={FILTER_BAR} onSubmit={(event) => event.preventDefault()}>
          <Input
            className="min-w-[180px]"
            type="search"
            placeholder={t("audit.category")}
            value={category}
            onChange={(event) => setFilter("category", event.target.value)}
          />
          <select
            className={FILTER_INPUT}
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
          <Button variant="ghost" type="button" onClick={resetFilters}>
            {t("common.reset")}
          </Button>
        </form>
        {findings.error ? <EmptyState title={t("audit.loadFindingsError")} detail={findings.error} tone="danger" /> : null}
        {findings.loading && !findings.data ? (
          <EmptyState title={t("audit.loadingFindings")} detail={t("audit.loadingFindingsDetail")} />
        ) : null}
        {items.length ? (
          <div className="finding-list grid">
            {items.map((finding) => (
              <article key={`${finding.trace_id}-${finding.id}`} className={`${ROW} finding-card`}>
                <div className={`${FINDING_HEAD} finding-card-head`}>
                  <div className="min-w-0">
                    <strong className="block text-sm font-semibold text-foreground">{finding.title || finding.category}</strong>
                    <span className={`block ${MUTED}`}>{finding.description || finding.evidence_path}</span>
                  </div>
                  <div className={`${TAG_ROW} trace-tag-group`}>
                    <InlineTag tone={finding.severity === "high" || finding.severity === "critical" ? "danger" : "gold"}>
                      {finding.severity}
                    </InlineTag>
                    <InlineTag>{finding.category}</InlineTag>
                  </div>
                </div>
                <div className={`${TAG_ROW} detail-meta-strip`}>
                  <DetailMetaPill label={t("common.trace")} value={finding.trace_id} mono />
                  <DetailMetaPill label={t("common.node")} value={finding.node_id || "-"} mono />
                  <DetailMetaPill
                    label={t("common.detector")}
                    value={`${finding.detector || "-"} ${finding.detector_version || ""}`.trim()}
                  />
                </div>
                <div className="finding-card-where flex flex-wrap items-center gap-2">
                  <Link
                    className="mono inline-flex min-w-0 flex-wrap items-center gap-2 font-mono text-xs text-brand hover:underline"
                    to={buildTraceLink(finding.trace_id, "quality", "", "conversation", "", finding.node_id || finding.evidence_path || "")}
                    title={finding.evidence_path || finding.node_id}
                  >
                    {t("conversation.openStep")}
                    <span className={`finding-card-where-label mono ${MUTED}`}>
                      {formatEvidenceTarget(finding.evidence_path || finding.node_id)}
                    </span>
                  </Link>
                </div>
                <div className={`${TAG_ROW} action-group action-group-start`}>
                  <Button asChild variant="ghost">
                    <Link to={`/traces/${encodeURIComponent(finding.trace_id)}?tab=audit`}>{t("audit.openFinding")}</Link>
                  </Button>
                  <Button asChild variant="ghost">
                    <Link to={`/traces/${encodeURIComponent(finding.trace_id)}?tab=protocol`}>{t("audit.protocol")}</Link>
                  </Button>
                </div>
              </article>
            ))}
          </div>
        ) : findings.data ? (
          <EmptyState title={t("audit.noFindings")} detail={t("audit.noFindingsDetail")} />
        ) : null}
      </div>
    </Card>
  );
}
