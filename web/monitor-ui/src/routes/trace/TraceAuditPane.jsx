import React, { useState } from "react";
import { Badge } from "../../components/ui/badge";
import { Button } from "../../components/ui/button";
import { Surface } from "../../components/ui/surface";
import { CodeBlock } from "../../components/common/Display";
import { EmptyState } from "../../components/common/EmptyState";
import { CredentialMaskSection } from "../../components/monitor/CredentialMasks";
import { useI18n } from "../../lib/i18n";
import { describeConversationNode, formatEvidenceTarget } from "../../lib/conversation";
import { groupFindings } from "../../lib/findingGroups";

/*
 * The 审计 tab: the two halves of "what left this machine".
 *
 * The credential replacements sit above the findings because they are the
 * request's own fact - the bytes the proxy rewrote - while a finding is a
 * detector's reading of it. Both locate actions open the conversation on the
 * step where the value was proven; the value itself never travels in the URL.
 *
 * A finding names a place with an evidence path like
 * `trace#ba27…#node#node_1bf9…#path#$.input[159]`, which is precise and
 * unreadable, so the node is resolved to the same words the conversation uses
 * ("#160 · tool call · exec_command") and the row opens the conversation there.
 */
function AuditPanel({ findings, observation, onLocateFinding }) {
  const { t } = useI18n();
  const [locatingID, setLocatingID] = useState("");
  if (findings.error) {
    return <EmptyState title={t("audit.loadFindingsError")} detail={findings.error} tone="danger" />;
  }
  if (findings.loading && !findings.data) {
    return <EmptyState title={t("audit.loadingFindings")} detail={t("traceDetail.loadingFindingsDetail")} />;
  }
  const items = Array.isArray(findings.data?.items) ? findings.data.items : Array.isArray(findings.data) ? findings.data : [];
  const groups = groupFindings(items);
  const nodes = Array.isArray(observation?.nodes) ? observation.nodes : [];
  const nodesById = new Map(nodes.map((node) => [node.id, node]));
  const labelFor = (location) => {
    const node = location?.node_id ? nodesById.get(location.node_id) : null;
    return node ? describeConversationNode(node, t) : formatEvidenceTarget(location?.node_path || location?.node_id || "");
  };
  const locate = async (finding) => {
    if (locatingID || !onLocateFinding) {
      return;
    }
    setLocatingID(finding.id);
    try {
      await onLocateFinding(finding);
    } finally {
      setLocatingID("");
    }
  };

  return (
    <Surface as="section" className="flex min-w-0 flex-col">
      <header className="flex shrink-0 items-center justify-between gap-3 border-b border-border-subtle px-4 py-2.5">
        <h2 className="text-sm font-semibold text-foreground">{t("overview.findings")}</h2>
        {/* The count is the cards below, not the raw rows: one value found in
            several places is one issue. */}
        <Badge tone={groups.length ? "danger" : "success"}>
          {t(groups.length === 1 ? "traceDetail.findingCountOne" : "traceDetail.findingCount", { count: groups.length })}
        </Badge>
      </header>
      {groups.length ? (
        <ul className="flex min-w-0 flex-col divide-y divide-border-subtle">
          {groups.map((group) => {
            const locations = Array.isArray(group.locations) ? group.locations : [];
            const single = locations.length <= 1;
            const only = locations[0] || null;
            return (
              <li key={group.key || group.id} className="flex min-w-0 flex-col gap-2 px-4 py-3">
                <div className="flex min-w-0 flex-wrap items-start justify-between gap-2">
                  <div className="flex min-w-0 flex-col gap-0.5">
                    <strong className="truncate text-sm font-semibold text-foreground">{group.title || group.category}</strong>
                    <span className="truncate text-xs text-muted-foreground">{group.description || group.category}</span>
                  </div>
                  <div className="flex flex-wrap items-center gap-1.5">
                    <Badge tone={group.severity === "high" || group.severity === "critical" ? "danger" : "warning"}>
                      {group.severity}
                    </Badge>
                    <Badge>{group.category}</Badge>
                  </div>
                </div>
                <div className="flex min-w-0 flex-wrap items-center gap-2">
                  {single && only ? (
                    <Button
                      variant="ghost"
                      size="sm"
                      disabled={locatingID === only.finding_id}
                      aria-busy={locatingID === only.finding_id ? "true" : "false"}
                      onClick={() => locate(only.finding)}
                      title={`${t("audit.locateHint")} · ${only.node_path || only.node_id || ""}`}
                    >
                      {t("audit.locate")}
                      <span className="truncate font-mono text-label text-faint">{labelFor(only) || group.node_id}</span>
                    </Button>
                  ) : locations.length > 1 ? (
                    <div className="flex min-w-0 flex-wrap items-center gap-1.5">
                      <span className="text-label text-faint">{t("audit.occurrences", { count: locations.length })}</span>
                      {locations.map((location) => (
                        <Button
                          key={location.finding_id || location.node_path}
                          variant="ghost"
                          size="sm"
                          disabled={locatingID === location.finding_id}
                          aria-busy={locatingID === location.finding_id ? "true" : "false"}
                          onClick={() => locate(location.finding)}
                          title={`${t("audit.locateHint")} · ${location.node_path || location.node_id || ""}`}
                        >
                          {t("audit.locate")}
                          <span className="truncate font-mono text-label text-faint">{labelFor(location)}</span>
                        </Button>
                      ))}
                    </div>
                  ) : (
                    <span className="text-xs text-faint">{t("traceDetail.findingNoAnchor")}</span>
                  )}
                  <span className="text-label text-faint">
                    {`${group.detector || "-"} ${group.detector_version || ""}`.trim()} · {Number(group.confidence || 0).toFixed(2)}
                  </span>
                </div>
                {group.evidence_excerpt ? <CodeBlock value={group.evidence_excerpt} /> : null}
              </li>
            );
          })}
        </ul>
      ) : (
        <EmptyState title={t("audit.noFindings")} detail={t("traceDetail.noFindingsDetail")} compact />
      )}
    </Surface>
  );
}

export function TraceAuditPane({ traceID, findings, observation, onLocateFinding, onLocateMask }) {
  const { t } = useI18n();
  return (
    <div className="flex min-w-0 flex-col gap-4">
      <CredentialMaskSection traceID={traceID} t={t} InlineTag={Badge} onLocate={onLocateMask} />
      <AuditPanel findings={findings} observation={observation} onLocateFinding={onLocateFinding} />
    </div>
  );
}
