import { RequestList } from "@/components/monitor/RequestList";
import { EmptyState } from "@/components/patterns/empty-state";
import { Panel } from "@/components/patterns/panel";
import { SegmentedControl, SegmentedControlItem } from "@/components/ui/segmented-control";
import type { SessionDetail } from "@/lib/api/schemas";
import { useI18n } from "@/lib/i18n";
import { SessionAuditPanel } from "../SessionAuditPanel";
import { SubTabs } from "../SubTabs";
import { type SessionTraceFilter, TRACES_VIEWS, type TracesView } from "../sessionViews";

export type TracesTabProps = {
  detail: SessionDetail;
  sessionID: string;
  view: TracesView;
  filter: SessionTraceFilter;
  onFilterChange: (filter: SessionTraceFilter) => void;
  onViewChange: (view: TracesView) => void;
};

/*
 * The Traces tab.
 *
 * Exchanges is the legacy request list, now framed as a Panel inside the
 * redesigned shell: it keeps the all/failed filter, the grouping of a session's
 * failures and the `from_session` links the trace page uses to come back. Audit
 * is the second sub-view - the failed traces are the entries worth opening the
 * auditor for, so they sit beside the full list instead of in a tab of their
 * own.
 */
export default function TracesTab({ detail, sessionID, view, filter, onFilterChange, onViewChange }: TracesTabProps) {
  const { t } = useI18n();
  const traces = detail.traces ?? [];
  const failedTraces = traces.filter((trace) => trace.status_code < 200 || trace.status_code >= 300);
  const visibleTraces = filter === "failed" ? failedTraces : traces;
  const subTabs = TRACES_VIEWS.map((item) => ({ value: item.value, label: t(item.labelKey) }));

  return (
    <div className="flex flex-col gap-4">
      <SubTabs label={t("sessionDetail.sessionViews")} value={view} tabs={subTabs} onChange={onViewChange} />

      {view === "exchanges" ? (
        <Panel
          className="session-traces-panel"
          title={
            <h2 className="m-0 text-base font-semibold text-foreground">
              {filter === "failed" ? t("sessionDetail.failedRequestList") : t("sessionDetail.groupedRequestList")}
            </h2>
          }
          actions={
            <>
              <SegmentedControl
                value={filter}
                onValueChange={(next) => onFilterChange(next as SessionTraceFilter)}
                aria-label={t("sessionDetail.traceFilterLabel")}
              >
                <SegmentedControlItem value="all" active={filter === "all"}>
                  {t("sessionDetail.all")}
                </SegmentedControlItem>
                <SegmentedControlItem value="failed" active={filter === "failed"}>
                  {t("sessionDetail.failedOnly")}
                </SegmentedControlItem>
              </SegmentedControl>
              <span className="session-filter-count text-xs text-muted-foreground">
                {t("sessionDetail.traceCount", { visible: visibleTraces.length, total: traces.length })}
              </span>
            </>
          }
          flush
          bodyClassName="p-[var(--panel-pad)]"
        >
          {filter === "failed" && visibleTraces.length === 0 ? (
            <EmptyState title={t("sessionDetail.noFailedTraces")} detail={t("sessionDetail.noFailedTracesDetail")} />
          ) : (
            <RequestList items={visibleTraces} fromSessionID={sessionID} focusFailures groupSessionFailures />
          )}
        </Panel>
      ) : null}

      {view === "audit" ? (
        <SessionAuditPanel failedCount={detail.breakdown?.failed_traces ?? 0} traces={traces} sessionID={sessionID} />
      ) : null}
    </div>
  );
}
