import { type ReactNode, useState } from "react";
import { Link, useSearchParams } from "react-router-dom";
import { BreakdownList } from "@/components/monitor/BreakdownList";
import { RequestList } from "@/components/monitor/RequestList";
import { InlineTag } from "@/components/patterns/badges";
import { MultiLineChart } from "@/components/patterns/charts";
import { EmptyState } from "@/components/patterns/empty-state";
import { PageHeader } from "@/components/patterns/page-header";
import { Stat, StatStrip } from "@/components/patterns/stat-strip";
import { WindowToggle } from "@/components/patterns/window-toggle";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card } from "@/components/ui/card";
import { SegmentedControl, SegmentedControlItem } from "@/components/ui/segmented-control";
import { useJSON } from "@/hooks/useJSON";
import { apiPaths, apiURL } from "@/lib/api";
import {
  type CountItem,
  type EventSummary,
  eventSummarySchema,
  type Finding,
  type Overview,
  overviewSchema,
  type RoutingFailure,
} from "@/lib/api/schemas";
import { formatEvidenceTarget } from "@/lib/conversation";
import { useI18n } from "@/lib/i18n";
import {
  buildModelLink,
  buildRoutingLink,
  buildTraceLink,
  formatCount,
  formatDateTime,
  formatDuration,
  formatEndpointTag,
  formatFailureReason,
  formatProviderTag,
  formatRateAvg,
  formatTokenCount,
  normalizeAnalyticsWindow,
  normalizeUpstreamWindow,
  setOrDeleteParam,
} from "@/lib/monitor";
import { cn } from "@/lib/utils";

/*
 * The overview answers three questions in order: how much traffic and how did it
 * go (the tiles), what does the shape of that traffic look like (trends and
 * distribution), and what needs a human (the attention lists). Two blocks that
 * used to live here did not belong to any of them: the provider card grid was a
 * second, worse copy of the provider page, and derived-data health is a property
 * of the parsing pipeline rather than of the last hour of traffic - it now has
 * its own tab under 质量.
 */

/** One dimension of the distribution switch, with the rows it draws. */
type BreakdownOption = {
  id: string;
  label: string;
  items: CountItem[];
  formatter: (item: CountItem) => string;
};

/*
 * The panel surface every section of this page shares.
 *
 * `Card` already supplies the frame and the fill, so the strings below are
 * overrides: `p-0` turns its uniform padding into a header/body split, `mb-0`
 * drops the legacy sheet's stacked-card margin because the page root owns the
 * rhythm with `gap-4`, and the header and body then carry their own insets.
 *
 * The legacy tokens (`panel-head`, `breakdown-title`, `overview-queue-row`, ...)
 * stay on their elements: they are the Playwright hooks, and the smoke suite
 * queries them.
 */
const PANEL = "mb-0 rounded-xl border border-border-subtle bg-card p-0 shadow-[0_1px_2px_rgba(0,0,0,0.04)]";
const PANEL_HEAD = "panel-head flex flex-wrap items-start justify-between gap-3 border-b border-border-subtle px-5 py-4";
const PANEL_BODY = "flex flex-col gap-4 p-5";
const PANEL_ACTIONS = "panel-head-actions flex flex-wrap items-center gap-2";
const PANEL_TITLE = "m-0 text-base font-semibold text-foreground";
const LABEL = "text-[11px] font-semibold tracking-[0.08em] uppercase text-faint";
const MUTED = "text-xs leading-relaxed text-muted-foreground";
const TAG_ROW = "trace-tag-group flex flex-wrap items-center gap-1.5";
const CHART_PANEL = "usage-chart-panel min-w-0 rounded-lg border border-border-subtle p-4";
const QUEUE_ROW =
  "overview-queue-row grid min-w-0 items-center gap-3 border-b border-border-subtle py-3 last:border-0 hover:bg-accent/40 sm:grid-cols-[minmax(0,1fr)_auto]";
/*
 * `BreakdownList` still renders the bordered `.breakdown-card` surface from the
 * legacy sheet. Inside a panel that would be a card in a card - the console
 * flattened it with `.overview-breakdown .breakdown-card` - so the same rule is
 * restated here as parent variants, which is what keeps the list flat once the
 * sheet is gone.
 */
const BREAKDOWN_PANEL = cn(
  PANEL,
  "overview-breakdown",
  "[&_.breakdown-card]:rounded-none [&_.breakdown-card]:border-0 [&_.breakdown-card]:bg-transparent [&_.breakdown-card]:p-0",
);
/*
 * The panels are columns of the grid, not cards: the legacy sheet drew a rule
 * and an asymmetric inset on each one, so those two properties are cleared here
 * and the grid's gap does the separating.
 *
 * The two rules the sheet scoped to this panel are restated as parent variants,
 * because they are page rules rather than component rules: the request list
 * inside is a bordered table with a header, and inside an attention column only
 * its rows belong - the surface is flattened and the header is dropped.
 */
const ATTENTION_PANEL = cn(
  "overview-attention-panel min-w-0 border-0 p-0",
  "[&_.trace-table]:gap-0 [&_.trace-table]:rounded-none [&_.trace-table]:border-0 [&_.trace-table]:bg-transparent",
  "[&_.trace-table-head]:hidden",
);

export function OverviewPage() {
  const { t } = useI18n();
  const [searchParams, setSearchParams] = useSearchParams();
  const windowValue = normalizeAnalyticsWindow(searchParams.get("window") ?? undefined);
  const [breakdownKind, setBreakdownKind] = useState("models");
  // The traffic half only. The pipeline-health half is all-time and scans tables
  // that do not shrink with the window, and this page renders none of it.
  const { loading, data, error } = useJSON<Overview>(
    apiURL(apiPaths.overview, { window: windowValue, sections: "traffic" }),
    [windowValue],
    { schema: overviewSchema },
  );
  // The same URL the rail reads for its unread badge. Asking for it with this
  // page's window used to make the page issue a second summary request whose
  // unread count disagreed with the badge ten pixels to its left; one URL also
  // lets TanStack Query answer both call sites with one request.
  const { data: eventSummary } = useJSON<EventSummary>(apiURL(apiPaths.eventsSummary, { window: "all" }), [], {
    schema: eventSummarySchema,
  });

  const summary = data?.summary;
  const breakdown = data?.breakdown;
  const attention = data?.attention;
  const findingCount = (breakdown?.finding_categories ?? []).reduce((sum, item) => sum + Number(item.count || 0), 0);
  const rateBreachCount = (eventSummary?.by_category ?? [])
    .filter((item) => item.label === "rate_breach")
    .reduce((sum, item) => sum + Number(item.count || 0), 0);
  // The same count feeds the link's tone and its chip, so it is read once.
  const unreadEvents = Number(eventSummary?.unread ?? 0);

  const setWindow = (nextWindow: string) => {
    const next = new URLSearchParams(searchParams);
    setOrDeleteParam(next, "window", nextWindow === "today" ? "" : nextWindow);
    setSearchParams(next);
  };

  const breakdownOptions: BreakdownOption[] = [
    { id: "models", label: t("nav.models"), items: breakdown?.models ?? [], formatter: (item) => item.label || "unknown-model" },
    { id: "providers", label: t("nav.providers"), items: breakdown?.providers ?? [], formatter: (item) => formatProviderTag(item.label) },
    {
      id: "endpoints",
      label: t("overview.endpoints"),
      items: breakdown?.endpoints ?? [],
      formatter: (item) => formatEndpointTag(item.label),
    },
    {
      id: "upstreams",
      label: t("overview.upstreams"),
      items: breakdown?.upstreams ?? [],
      formatter: (item) => item.label || "unknown-upstream",
    },
    {
      id: "routing_failures",
      label: t("overview.routingFailures"),
      items: breakdown?.routing_failure_reasons ?? [],
      formatter: (item) => formatFailureReason(item.label),
    },
    {
      id: "finding_categories",
      label: t("overview.findingCategories"),
      items: breakdown?.finding_categories ?? [],
      formatter: (item) => formatFailureReason(item.label),
    },
  ];
  const activeBreakdown = breakdownOptions.find((option) => option.id === breakdownKind) ?? breakdownOptions[0];
  if (!activeBreakdown) {
    return null;
  }

  return (
    <div className="mx-auto flex w-full max-w-[1440px] flex-col gap-4 px-6 pb-12 pt-2 shell shell-list">
      <PageHeader
        title={t("overview.title")}
        actions={<WindowToggle value={windowValue} onChange={setWindow} label={t("overview.window")} />}
      />

      {error ? <EmptyState title={t("overview.loadError")} detail={error} tone="danger" /> : null}
      {loading && !data ? <EmptyState title={t("overview.loading")} detail={t("overview.loadingDetail")} /> : null}

      <StatStrip aria-label={t("overview.title")} className="mb-0">
        <Stat
          label={t("overview.requests")}
          value={formatCount(summary?.request_count ?? 0)}
          detail={t("overview.activeSessions", { count: formatCount(summary?.session_count ?? 0) })}
        />
        <Stat
          label={t("common.successRate")}
          value={`${Number(summary?.success_rate ?? 0).toFixed(1)}%`}
          detail={t("overview.successful", { count: formatCount(summary?.success_request ?? 0) })}
          tone="success"
        />
        <Stat
          label={t("overview.failed")}
          value={formatCount(summary?.failed_request ?? 0)}
          detail={t("overview.recentFailures", { count: attention?.recent_failures?.length ?? 0 })}
          tone={(summary?.failed_request ?? 0) > 0 ? "danger" : "default"}
        />
        <Stat
          label={t("overview.tokens")}
          value={formatTokenCount(summary?.total_tokens ?? 0)}
          detail={t("overview.streamingTraces", { count: formatCount(summary?.stream_count ?? 0) })}
          title={String(summary?.total_tokens ?? 0)}
        />
        <Stat
          label={t("overview.rpm")}
          value={formatCount(summary?.current_rpm ?? 0)}
          detail={t("overview.rateDetail", { avg: formatRateAvg(summary?.avg_rpm ?? 0), peak: formatCount(summary?.peak_rpm ?? 0) })}
        />
        <Stat
          label={t("overview.tpm")}
          value={formatTokenCount(summary?.current_tpm ?? 0)}
          detail={t("overview.rateDetail", { avg: formatRateAvg(summary?.avg_tpm ?? 0), peak: formatTokenCount(summary?.peak_tpm ?? 0) })}
        />
        <Stat
          label={t("common.avgTtft")}
          value={formatDuration(summary?.avg_ttft_ms ?? 0)}
          detail={`p95 ${formatDuration(summary?.p95_ttft_ms ?? 0)}`}
        />
        <Stat
          label={t("overview.latency")}
          value={formatDuration(summary?.avg_duration_ms ?? 0)}
          detail={`p95 ${formatDuration(summary?.p95_duration_ms ?? 0)}`}
        />
      </StatStrip>

      {rateBreachCount > 0 ? (
        <Button asChild variant="ghost" className="icon-text-button w-fit self-start">
          <Link to="/events?category=rate_breach">
            <span>{t("overview.rateBreach")}</span>
            <Badge variant="danger" className="nav-item-badge nav-item-badge-alert">
              {t("overview.rateBreachDetail", { count: formatCount(rateBreachCount) })}
            </Badge>
          </Link>
        </Button>
      ) : null}

      <Card as="section" className={PANEL}>
        <div className={PANEL_HEAD}>
          <div className="min-w-0">
            <h2 className={PANEL_TITLE}>{t("overview.workspaceActivity")}</h2>
          </div>
          <div className={PANEL_ACTIONS}>
            <span className={cn("system-note", MUTED)}>{t("overview.trend")}</span>
          </div>
        </div>
        <div className="overview-chart-grid grid gap-4 p-5 sm:grid-cols-2 xl:grid-cols-4">
          <section className={CHART_PANEL}>
            <div className={cn("breakdown-title mb-3", LABEL)}>{t("overview.requestsFailures")}</div>
            <MultiLineChart
              items={(data?.timeline ?? []).map((item) => ({
                time: item.time,
                series: {
                  requests: { value: item.request_count },
                  failures: { value: item.failed_request },
                },
              }))}
              series={[
                { key: "requests", name: t("overview.requests") },
                { key: "failures", name: t("overview.failed") },
              ]}
              metric="value"
              height={220}
            />
          </section>
          <section className={CHART_PANEL}>
            <div className={cn("breakdown-title mb-3", LABEL)}>{t("overview.tokens")}</div>
            <MultiLineChart
              items={(data?.timeline ?? []).map((item) => ({ time: item.time, value: item.total_tokens }))}
              series={[{ key: "value", name: t("overview.tokens") }]}
              metric="value"
              height={220}
            />
          </section>
          <section className={CHART_PANEL}>
            <div className={cn("breakdown-title mb-3", LABEL)}>{t("overview.rate")}</div>
            <MultiLineChart
              items={(data?.timeline ?? []).map((item) => ({
                time: item.time,
                series: {
                  rpm: { value: Number(item.rpm || 0) },
                  tpm: { value: Number(item.tpm || 0) },
                },
              }))}
              series={[
                { key: "rpm", name: t("overview.rpm") },
                { key: "tpm", name: t("overview.tpm") },
              ]}
              metric="value"
              height={220}
            />
          </section>
          <section className={CHART_PANEL}>
            <div className={cn("breakdown-title mb-3", LABEL)}>{t("overview.ttftLatency")}</div>
            <MultiLineChart
              items={(data?.timeline ?? []).map((item) => ({
                time: item.time,
                series: {
                  ttft: { value: Number(item.avg_ttft_ms || 0) / 1000 },
                  latency: { value: Number(item.avg_duration_ms || 0) / 1000 },
                },
              }))}
              series={[
                { key: "ttft", name: `${t("common.avgTtft")} s` },
                { key: "latency", name: `${t("overview.latency")} s` },
              ]}
              metric="value"
              height={220}
            />
          </section>
        </div>
      </Card>

      {/* Six separate breakdown lists used to be six full-height columns of the
          same shape; one list plus a dimension switch shows the same data
          without making the page scroll sideways. */}
      <Card as="section" className={BREAKDOWN_PANEL}>
        <div className={PANEL_HEAD}>
          <div className="min-w-0">
            <h2 className={PANEL_TITLE}>{t("overview.topBreakdowns")}</h2>
          </div>
          <div className={PANEL_ACTIONS}>
            <SegmentedControl value={breakdownKind} onValueChange={setBreakdownKind} aria-label={t("overview.distribution")}>
              {breakdownOptions.map((option) => (
                <SegmentedControlItem key={option.id} value={option.id} active={breakdownKind === option.id}>
                  {option.label}
                </SegmentedControlItem>
              ))}
            </SegmentedControl>
          </div>
        </div>
        <div className={PANEL_BODY}>
          <BreakdownList
            title={activeBreakdown.label}
            items={activeBreakdown.items}
            formatter={activeBreakdown.formatter}
            linkFor={(item: CountItem) => buildOverviewBreakdownLink(activeBreakdown.id, item.label, windowValue)}
          />
        </div>
      </Card>

      <Card as="section" className={PANEL}>
        <div className={PANEL_HEAD}>
          <div className="min-w-0">
            <h2 className={PANEL_TITLE}>{t("overview.needsReview")}</h2>
          </div>
          <div className={PANEL_ACTIONS}>
            <Button asChild variant="ghost" className="icon-text-button">
              <Link to="/audit">
                <span>{t("overview.audit")}</span>
                <Badge className="nav-item-badge">{formatCount(findingCount)}</Badge>
              </Link>
            </Button>
            <Button asChild variant="ghost" className="icon-text-button">
              <Link to="/events">
                <span>{t("overview.systemEvents")}</span>
                <Badge
                  variant={unreadEvents > 0 ? "danger" : "default"}
                  className={`nav-item-badge${unreadEvents > 0 ? " nav-item-badge-alert" : ""}`}
                >
                  {formatCount(unreadEvents)}
                </Badge>
              </Link>
            </Button>
            <Button asChild variant="ghost">
              <Link to={buildRoutingLink(normalizeUpstreamWindow(windowValue))}>{t("overview.routing")}</Link>
            </Button>
          </div>
        </div>
        <div className="overview-attention-grid grid gap-x-8 gap-y-5 p-5 lg:grid-cols-2">
          <AttentionPanel title={t("overview.recentFailuresTitle")} emptyTitle={t("overview.noRecentFailures")}>
            {attention?.recent_failures?.length ? (
              <RequestList items={attention.recent_failures} fromView="overview" focusFailures />
            ) : null}
          </AttentionPanel>
          <AttentionPanel title={t("overview.slowTraces")} emptyTitle={t("overview.noSlowTraces")}>
            {attention?.slow_traces?.length ? <RequestList items={attention.slow_traces} fromView="overview" /> : null}
          </AttentionPanel>
          <AttentionPanel title={t("overview.highRiskFindings")} emptyTitle={t("overview.noHighRiskFindings")}>
            {attention?.high_risk_findings?.length ? <FindingQueue items={attention.high_risk_findings} /> : null}
          </AttentionPanel>
          <AttentionPanel title={t("overview.routingFailures")} emptyTitle={t("overview.noRoutingFailures")}>
            {attention?.routing_failures?.length ? <RoutingFailureQueue items={attention.routing_failures} /> : null}
          </AttentionPanel>
        </div>
      </Card>
    </div>
  );
}

function AttentionPanel({ title, emptyTitle, children }: { title: ReactNode; emptyTitle: ReactNode; children?: ReactNode }) {
  const { t } = useI18n();
  return (
    <section className={ATTENTION_PANEL}>
      <div className={cn("breakdown-title mb-3", LABEL)}>{title}</div>
      {children || <EmptyState title={emptyTitle} detail={t("overview.noAttentionDetail")} compact />}
    </section>
  );
}

function FindingQueue({ items }: { items: Finding[] }) {
  const { t } = useI18n();
  return (
    <div className="overview-queue grid gap-0">
      {items.map((item) => (
        <Link
          className={QUEUE_ROW}
          key={item.id}
          to={buildTraceLink(item.trace_id, "overview", "", "conversation", "", item.node_id || item.evidence_path || "")}
        >
          <div className="min-w-0">
            <strong className="mb-1 block text-sm font-semibold wrap-anywhere text-foreground">
              {item.title || item.category || t("overview.finding")}
            </strong>
            <span className={cn("block truncate", MUTED)}>{formatEvidenceTarget(item.evidence_path || item.node_id) || item.trace_id}</span>
          </div>
          <div className={TAG_ROW}>
            <InlineTag tone={item.severity === "critical" ? "danger" : "gold"}>{item.severity}</InlineTag>
            <InlineTag>{formatFailureReason(item.category)}</InlineTag>
          </div>
        </Link>
      ))}
    </div>
  );
}

function RoutingFailureQueue({ items }: { items: RoutingFailure[] }) {
  return (
    <div className="overview-queue grid gap-0">
      {items.map((item) => (
        <Link
          className={QUEUE_ROW}
          key={`${item.trace_id}-${item.recorded_at}`}
          to={buildTraceLink(item.trace_id, "overview", "", "", "failure")}
        >
          <div className="min-w-0">
            <strong className="mb-1 block text-sm font-semibold wrap-anywhere text-foreground">{item.model || "unknown-model"}</strong>
            <span className={cn("block truncate", MUTED)}>{formatDateTime(item.recorded_at)}</span>
          </div>
          <div className={TAG_ROW}>
            <InlineTag tone="danger">{item.status_code}</InlineTag>
            <InlineTag tone="accent">{formatEndpointTag(item.endpoint)}</InlineTag>
            <InlineTag>{formatFailureReason(item.reason)}</InlineTag>
          </div>
        </Link>
      ))}
    </div>
  );
}

function buildOverviewBreakdownLink(kind: string, value: unknown, windowValue: string) {
  const label = String(value || "").trim();
  if (!label) {
    return "";
  }
  switch (kind) {
    case "models":
      // The overview is a traffic reading, so its model link opens the model's
      // usage tab rather than the catalogue overview.
      return buildModelLink(label, windowValue, "usage");
    case "providers":
      return `/traces?provider=${encodeURIComponent(label)}`;
    case "endpoints":
      return `/traces?q=${encodeURIComponent(label)}`;
    case "upstreams":
      return `/traces?provider=${encodeURIComponent(label)}${windowValue && windowValue !== "today" ? `&window=${encodeURIComponent(windowValue)}` : ""}`;
    case "routing_failures":
      return `/events?category=routing_failure${windowValue && windowValue !== "today" ? `&window=${encodeURIComponent(windowValue)}` : ""}`;
    case "finding_categories":
      return `/audit?category=${encodeURIComponent(label)}`;
    default:
      return "";
  }
}
