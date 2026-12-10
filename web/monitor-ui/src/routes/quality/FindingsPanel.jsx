import React from "react";
import { Card } from "../../components/ui/card";
import { Input } from "../../components/ui/input";
import { Button } from "../../components/ui/button";
import { Link, useSearchParams } from "react-router-dom";
import { EmptyState } from "../../components/common/EmptyState";
import { Pager } from "../../components/common/Pager";
import { DetailMetaPill, InlineTag } from "../../components/common/Badges";
import { useJSON } from "../../hooks/useJSON";
import { apiPaths, apiURL } from "../../lib/api";
import { useI18n } from "../../lib/i18n";
import { buildTraceLink, setOrDeleteParam } from "../../lib/monitor";
import { formatEvidenceTarget } from "../../lib/conversation";

const PAGE_SIZE = 25;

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

  return (
    <>
      <Card as="section" className="p-0">
        <div className="panel-head mb-0 flex h-12 items-center border-b border-border-subtle px-4">
          <div>
            <h2>{t("audit.crossTraceFindings")}</h2>
          </div>
          <div className="panel-head-actions">
            <InlineTag tone={items.length ? "danger" : "green"}>{t("audit.totalFindings", { count: total })}</InlineTag>
            <Pager page={currentPage} totalPages={totalPages} onChange={setPage} />
          </div>
        </div>
        <form className="filter-bar mb-0 items-center border-b border-border-subtle px-4 py-2.5" onSubmit={(event) => event.preventDefault()}>
          <Input className="h-8 min-w-[180px] font-mono text-xs" type="search" placeholder={t("audit.category")} value={category} onChange={(event) => setFilter("category", event.target.value)} />
          <select className="filter-input h-8 font-mono text-xs" aria-label={t("common.severity")} value={severity} onChange={(event) => setFilter("severity", event.target.value)}>
            <option value="">{t("audit.anySeverity")}</option>
            <option value="critical">{t("audit.severityCritical")}</option>
            <option value="high">{t("audit.severityHigh")}</option>
            <option value="medium">{t("audit.severityMedium")}</option>
            <option value="low">{t("audit.severityLow")}</option>
          </select>
          <Button className="h-8 font-mono text-xs" variant="ghost" type="button" onClick={resetFilters}>{t("common.reset")}</Button>
        </form>
        {findings.error ? <EmptyState title={t("audit.loadFindingsError")} detail={findings.error} tone="danger" /> : null}
        {findings.loading && !findings.data ? <EmptyState title={t("audit.loadingFindings")} detail={t("audit.loadingFindingsDetail")} /> : null}
        {items.length ? (
          <div className="finding-list divide-y divide-border-subtle font-mono text-xs">
            {items.map((finding) => (
              <article key={`${finding.trace_id}-${finding.id}`} className="finding-card space-y-2 px-4 py-3 transition-colors hover:bg-surface-hover">
                <div className="finding-card-head">
                  <div>
                    <strong>{finding.title || finding.category}</strong>
                    <span>{finding.description || finding.evidence_path}</span>
                  </div>
                  <div className="trace-tag-group">
                    <InlineTag tone={finding.severity === "high" || finding.severity === "critical" ? "danger" : "gold"}>{finding.severity}</InlineTag>
                    <InlineTag>{finding.category}</InlineTag>
                  </div>
                </div>
                <div className="detail-meta-strip">
                  <DetailMetaPill label={t("common.trace")} value={finding.trace_id} mono />
                  <DetailMetaPill label={t("common.node")} value={finding.node_id || "-"} mono />
                  <DetailMetaPill label={t("common.detector")} value={`${finding.detector || "-"} ${finding.detector_version || ""}`.trim()} />
                </div>
                <div className="finding-card-where">
                  <Link className="mono" to={buildTraceLink(finding.trace_id, "quality", "", "conversation", "", finding.node_id || finding.evidence_path || "")} title={finding.evidence_path || finding.node_id}>
                    {t("conversation.openStep")}
                    <span className="finding-card-where-label mono">{formatEvidenceTarget(finding.evidence_path || finding.node_id)}</span>
                  </Link>
                </div>
                <div className="action-group action-group-start">
                  <Button asChild variant="ghost" className="h-8 font-mono text-xs" to={`/traces/${encodeURIComponent(finding.trace_id)}?tab=audit`}><Link to={`/traces/${encodeURIComponent(finding.trace_id)}?tab=audit`}>{t("audit.openFinding")}</Link></Button>
                  <Button asChild variant="ghost" className="h-8 font-mono text-xs" to={`/traces/${encodeURIComponent(finding.trace_id)}?tab=protocol`}><Link to={`/traces/${encodeURIComponent(finding.trace_id)}?tab=protocol`}>{t("audit.protocol")}</Link></Button>
                </div>
              </article>
            ))}
          </div>
        ) : findings.data ? (
          <EmptyState title={t("audit.noFindings")} detail={t("audit.noFindingsDetail")} />
        ) : null}
      </Card>
    </>
  );
}
