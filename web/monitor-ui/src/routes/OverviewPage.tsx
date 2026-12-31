import { type ReactNode, useState } from "react";
import { Link, useSearchParams } from "react-router-dom";
import { BreakdownList } from "@/components/monitor/BreakdownList";
import { KpiRow } from "@/components/monitor/KpiRow";
import { InlineTag } from "@/components/patterns/badges";
import { MultiLineChart } from "@/components/patterns/charts";
import { EmptyState } from "@/components/patterns/empty-state";
import { PageHeader } from "@/components/patterns/page-header";
import { Panel } from "@/components/patterns/panel";
import { WindowToggle } from "@/components/patterns/window-toggle";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { SegmentedControl, SegmentedControlItem } from "@/components/ui/segmented-control";
import { OnboardingChecklist } from "@/features/overview/OnboardingChecklist";
import { UsageQualityPanel } from "@/features/overview/UsageQualityPanel";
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
  type TraceListItem,
} from "@/lib/api/schemas";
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
 * go (the KPI row), what does the shape of that traffic look like (trends and
 * distribution), and what needs a human (the review queue).
 *
 * The layout follows the new dashboard (PR #147): one four-column KPI strip,
 * charts on the left, and the review queue beside them on desktop and below on
 * mobile. Two blocks that used to live here did not belong to any of them: the
 * provider card grid was a second, worse copy of the provider page, and
 * derived-data health is a property of the parsing pipeline rather than of the
 * last hour of traffic - it now has its own tab under 质量.
 */

/** One dimension of the distribution switch, with the rows it draws. */
type BreakdownOption = {
  id: string;
  label: string;
  items: CountItem[];
  formatter: (item: CountItem) => string;
};

/*
 * The three trend views the workspace chart can draw. The fourth old chart
 * (TTFT and latency) stays its own panel below, so every series the old
 * four-up chart grid rendered is still one click away.
 */
type ChartDimension = "requests" | "tokens" | "rate";

/*
 * The panel surface every section of this page shares.
 *
 * `Panel` supplies the frame and the header/body split, so only the page's own
 * grids, row shapes and overrides live below. The page root owns the rhythm
 * with `gap-4`, and the panels carry their own insets.
 *
 * The legacy tokens (`panel-head`, `breakdown-title`, `overview-queue-row`, ...)
 * stay on their elements: they are the Playwright hooks, and the smoke suite
 * queries them.
 */
const LABEL = "text-label font-semibold tracking-[0.08em] uppercase text-faint";
const MUTED = "text-xs leading-relaxed text-muted-foreground";
const REVIEW_ROW =
  "overview-queue-row group flex min-w-0 flex-wrap items-baseline gap-x-2 gap-y-0.5 border-b border-border-subtle px-1.5 py-1.5 -mx-1.5 last:border-0 hover:bg-accent/40";
const REVIEW_TIME = "shrink-0 text-xs leading-relaxed tabular-nums text-muted-foreground";
const REVIEW_ID = "min-w-0 flex-1 truncate font-mono text-xs leading-relaxed text-foreground group-hover:underline";
const REVIEW_SESSION = "w-full truncate font-mono text-[11px] leading-relaxed text-faint";
/*
 * `BreakdownList` still renders the bordered `.breakdown-card` surface from the
 * legacy sheet. Inside a panel that would be a card in a card - the console
 * flattened it with `.overview-breakdown .breakdown-card` - so the same rule is
 * restated here as parent variants, which is what keeps the list flat once the
 * sheet is gone.
 */
const BREAKDOWN_PANEL = cn(
  "overview-breakdown",
  "[&_.breakdown-card]:rounded-none [&_.breakdown-card]:border-0 [&_.breakdown-card]:bg-transparent [&_.breakdown-card]:p-0",
);
/*
 * The attention panels are columns inside the review panel, not cards: the
 * legacy sheet drew a rule and an asymmetric inset on each one, so those two
 * properties are cleared here and the list's own rhythm does the separating.
 */
const ATTENTION_PANEL = "overview-attention-panel min-w-0 border-0 p-0";

export function OverviewPage() {
  const { t } = useI18n();
  const [searchParams, setSearchParams] = useSearchParams();
  const windowValue = normalizeAnalyticsWindow(searchParams.get("window") ?? undefined);
  const [breakdownKind, setBreakdownKind] = useState("models");
  const [chartDimension, setChartDimension] = useState<ChartDimension>("requests");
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
  const timeline = data?.timeline ?? [];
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

  const chartOptions: { id: ChartDimension; label: string }[] = [
    { id: "requests", label: t("overview.requestsFailures") },
    { id: "tokens", label: t("overview.tokens") },
    { id: "rate", label: t("overview.rate") },
  ];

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
    <div className="flex w-full flex-col gap-4 px-6 pb-12 pt-2 shell shell-list">
      <PageHeader
        title={t("overview.title")}
        actions={<WindowToggle value={windowValue} onChange={setWindow} label={t("overview.window")} />}
      />

      {/* The three-step onboarding checklist from its own read; it renders in
          both the empty and populated states and never blocks the dashboard. */}
      <OnboardingChecklist />

      {error ? <EmptyState title={t("overview.loadError")} detail={error} tone="danger" /> : null}
      {loading && !data ? <EmptyState title={t("overview.loading")} detail={t("overview.loadingDetail")} /> : null}

      {/* The four-cell summary strip; see KpiRow for what each cell carries.
          Kept outside the data gate, like the old page, so a read failure still
          leaves the panels (and their retry target) on screen. */}
      <KpiRow summary={summary} />

      {rateBreachCount > 0 ? (
        <Button asChild variant="ghost" className="icon-text-button max-w-full self-start whitespace-normal sm:whitespace-nowrap">
          <Link to="/events?category=rate_breach" className="max-w-full">
            <span className="shrink-0">{t("overview.rateBreach")}</span>
            <Badge variant="danger" className="nav-item-badge nav-item-badge-alert min-w-0 whitespace-normal break-words">
              {t("overview.rateBreachDetail", { count: formatCount(rateBreachCount) })}
            </Badge>
          </Link>
        </Button>
      ) : null}

      {/* The new layout (PR #147): trends and the distribution on the left, the
          review queue on the right on wide screens and below on narrow ones.
          The distribution stays in the wider column so its six dimensions and
          linked rows do not have to wrap inside the review rail. */}
      <div className="overview-layout grid gap-4 xl:grid-cols-[minmax(0,2fr)_minmax(0,1fr)]">
        <div className="flex min-w-0 flex-col gap-4">
          <Panel
            title={<h2 className="m-0 text-base font-semibold text-foreground">{t("overview.workspaceActivity")}</h2>}
            actions={
              <SegmentedControl
                value={chartDimension}
                onValueChange={(next) => setChartDimension(next as ChartDimension)}
                aria-label={t("overview.workspaceActivity")}
              >
                {chartOptions.map((option) => (
                  <SegmentedControlItem key={option.id} value={option.id} active={chartDimension === option.id}>
                    {option.label}
                  </SegmentedControlItem>
                ))}
              </SegmentedControl>
            }
            bodyClassName="gap-0 p-0"
          >
            <div className="overview-chart-grid min-w-0 p-5">
              {chartDimension === "requests" ? (
                <MultiLineChart
                  items={timeline.map((item) => ({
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
                  height={240}
                  annotatePeaks
                />
              ) : chartDimension === "tokens" ? (
                <MultiLineChart
                  items={timeline.map((item) => ({ time: item.time, value: item.total_tokens }))}
                  series={[{ key: "value", name: t("overview.tokens") }]}
                  metric="value"
                  height={240}
                  valueFormatter={formatTokenCount}
                  annotatePeaks
                />
              ) : (
                <div className="grid min-w-0 gap-4 md:grid-cols-2">
                  <section className="usage-chart-panel min-w-0 rounded-lg border border-border-subtle bg-secondary p-4">
                    <div className="mb-2 flex flex-wrap items-baseline justify-between gap-2">
                      <div className={cn("breakdown-title", LABEL)}>{t("overview.rpm")}</div>
                      <span className="text-xs text-faint">{t("overview.peakMinute", { value: formatCount(summary?.peak_rpm ?? 0) })}</span>
                    </div>
                    <MultiLineChart
                      items={timeline.map((item) => ({ time: item.time, value: Number(item.rpm || 0) }))}
                      series={[{ key: "value", name: t("overview.rpm") }]}
                      metric="value"
                      height={220}
                      valueFormatter={formatRateAvg}
                      annotatePeaks
                    />
                  </section>
                  <section className="usage-chart-panel min-w-0 rounded-lg border border-border-subtle bg-secondary p-4">
                    <div className="mb-2 flex flex-wrap items-baseline justify-between gap-2">
                      <div className={cn("breakdown-title", LABEL)}>{t("overview.tpm")}</div>
                      <span className="text-xs text-faint">
                        {t("overview.peakMinute", { value: formatTokenCount(summary?.peak_tpm ?? 0) })}
                      </span>
                    </div>
                    <MultiLineChart
                      items={timeline.map((item) => ({ time: item.time, value: Number(item.tpm || 0) }))}
                      series={[{ key: "value", name: t("overview.tpm") }]}
                      metric="value"
                      height={220}
                      valueFormatter={formatTokenCount}
                      annotatePeaks
                    />
                  </section>
                </div>
              )}
            </div>
          </Panel>

          <Panel
            title={<h2 className="m-0 text-base font-semibold text-foreground">{t("overview.ttftLatency")}</h2>}
            actions={<span className={cn("system-note", MUTED)}>{t("overview.trend")}</span>}
            bodyClassName="gap-0 p-0"
          >
            <div className="min-w-0 p-5">
              <MultiLineChart
                items={timeline.map((item) => ({
                  time: item.time,
                  series: {
                    ttft: { value: Number(item.avg_ttft_ms || 0) },
                    latency: { value: Number(item.avg_duration_ms || 0) },
                  },
                }))}
                series={[
                  { key: "ttft", name: t("common.avgTtft") },
                  { key: "latency", name: t("overview.latency") },
                ]}
                metric="value"
                height={200}
                valueFormatter={formatDuration}
                annotatePeaks
              />
            </div>
          </Panel>

          {/* Six separate breakdown lists used to be six full-height columns of
              the same shape; one list plus a dimension switch shows the same
              data without making the page scroll sideways. */}
          <Panel
            className={BREAKDOWN_PANEL}
            title={<h2 className="m-0 text-base font-semibold text-foreground">{t("overview.topBreakdowns")}</h2>}
            actions={
              <SegmentedControl value={breakdownKind} onValueChange={setBreakdownKind} aria-label={t("overview.distribution")}>
                {breakdownOptions.map((option) => (
                  <SegmentedControlItem key={option.id} value={option.id} active={breakdownKind === option.id}>
                    {option.label}
                  </SegmentedControlItem>
                ))}
              </SegmentedControl>
            }
          >
            <BreakdownList
              title={activeBreakdown.label}
              items={activeBreakdown.items}
              formatter={activeBreakdown.formatter}
              linkFor={(item: CountItem) => buildOverviewBreakdownLink(activeBreakdown.id, item.label, windowValue)}
            />
          </Panel>
        </div>

        <div className="flex min-w-0 flex-col gap-4">
          <Panel
            title={<h2 className="m-0 text-base font-semibold text-foreground">{t("overview.needsReview")}</h2>}
            actions={
              <>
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
              </>
            }
            bodyClassName="gap-0 p-0"
          >
            {/* Four queues in one column: the review rail is one destination
                for a human, so the four lists stack rather than competing with
                the trends for a second half-width grid. */}
            <div className="overview-attention-grid grid gap-y-5 p-5">
              <AttentionPanel title={t("overview.recentFailuresTitle")} emptyTitle={t("overview.noRecentFailures")}>
                {attention?.recent_failures?.length ? <TraceReviewList items={attention.recent_failures} focus="failure" /> : null}
              </AttentionPanel>
              <AttentionPanel title={t("overview.slowTraces")} emptyTitle={t("overview.noSlowTraces")}>
                {attention?.slow_traces?.length ? <TraceReviewList items={attention.slow_traces} /> : null}
              </AttentionPanel>
              <AttentionPanel title={t("overview.highRiskFindings")} emptyTitle={t("overview.noHighRiskFindings")}>
                {attention?.high_risk_findings?.length ? <FindingQueue items={attention.high_risk_findings} /> : null}
              </AttentionPanel>
              <AttentionPanel title={t("overview.routingFailures")} emptyTitle={t("overview.noRoutingFailures")}>
                {attention?.routing_failures?.length ? <RoutingFailureQueue items={attention.routing_failures} /> : null}
              </AttentionPanel>
            </div>
          </Panel>
        </div>
      </div>

      {/* Request quality by endpoint / model / provider. It sits below the
          activity and review panels so its summary, hotspots, trend and row
          list get the full content width on every screen size. */}
      <UsageQualityPanel windowValue={windowValue} />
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

function TraceReviewList({ items, focus = "" }: { items: readonly TraceListItem[]; focus?: string }) {
  return (
    <div className="overview-queue grid gap-0">
      {items.map((item) => {
        const traceID = item.id;
        const title = item.session_id ? `${item.session_id} · ${traceID}` : traceID;
        return (
          <Link className={REVIEW_ROW} key={traceID} to={buildTraceLink(traceID, "overview", "", "", focus)} title={title}>
            <time className={REVIEW_TIME} dateTime={item.recorded_at}>
              {formatDateTime(item.recorded_at)}
            </time>
            <span className={REVIEW_ID}>{traceID}</span>
            {item.session_id ? (
              <span className={REVIEW_SESSION} title={item.session_id}>
                {item.session_id}
              </span>
            ) : null}
          </Link>
        );
      })}
    </div>
  );
}

function FindingQueue({ items }: { items: Finding[] }) {
  const { t } = useI18n();
  return (
    <div className="overview-queue grid gap-0">
      {items.map((item) => {
        const severityKey = `quality.severity.${item.severity}`;
        const severity = t(severityKey);
        return (
          <Link
            className={REVIEW_ROW}
            key={item.id}
            to={buildTraceLink(item.trace_id, "overview", "", "conversation", "", item.node_id || item.evidence_path || "")}
            title={item.title || item.category || item.trace_id}
          >
            <time className={REVIEW_TIME} dateTime={item.created_at}>
              {formatDateTime(item.created_at)}
            </time>
            <InlineTag tone={item.severity === "critical" ? "danger" : "gold"}>
              {severity === severityKey ? item.severity : severity}
            </InlineTag>
            <span className={REVIEW_ID}>{item.trace_id}</span>
          </Link>
        );
      })}
    </div>
  );
}

function RoutingFailureQueue({ items }: { items: RoutingFailure[] }) {
  return (
    <div className="overview-queue grid gap-0">
      {items.map((item) => (
        <Link
          className={REVIEW_ROW}
          key={`${item.trace_id}-${item.recorded_at}`}
          to={buildTraceLink(item.trace_id, "overview", "", "", "failure")}
          title={`${item.model || "unknown-model"} · ${item.status_code} · ${formatFailureReason(item.reason)}`}
        >
          <time className={REVIEW_TIME} dateTime={item.recorded_at}>
            {formatDateTime(item.recorded_at)}
          </time>
          <span className={REVIEW_ID}>{item.trace_id}</span>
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
