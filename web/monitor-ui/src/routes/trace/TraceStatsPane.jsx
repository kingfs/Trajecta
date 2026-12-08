import React, { useEffect, useRef } from "react";
import { Link } from "react-router-dom";
import { Badge } from "../../components/ui/badge";
import { Button } from "../../components/ui/button";
import { CollapsibleCard, CodeBlock, StatCard } from "../../components/common/Display";
import { EmptyState } from "../../components/common/EmptyState";
import { Surface } from "../../components/ui/surface";
import { TraceWaterfall } from "../../components/monitor/TraceWaterfall";
import { useI18n } from "../../lib/i18n";
import { formatDateTime, formatDuration, formatTokenCount } from "../../lib/monitor";
import { exchangeLabel, formatSequence } from "./routing.js";

/*
 * The 统计 tab: what the exchange cost, and when each part of it happened.
 *
 * It is the timing half of the retired 请求信息 tab, plus the recorded event
 * stream that used to be a second card of 原始数据. The routing decision and
 * the request identity are not here - they are the inspector, which is visible
 * beside every tab - so this pane is only the measurements: the four headline
 * numbers, the latency waterfall, the related upstream calls, and the events.
 */

function RelatedUpstreamCallsPanel({ calls = [], currentTraceID = "", fromSessionID = "" }) {
  const { t } = useI18n();
  return (
    <Surface as="section" className="flex min-w-0 flex-col">
      <header className="flex shrink-0 flex-wrap items-center justify-between gap-3 border-b border-border-subtle px-4 py-2.5">
        <h2 className="text-sm font-semibold text-foreground">
          {t(calls.length === 1 ? "traceDetail.childCallsOne" : "traceDetail.childCalls", { count: calls.length })}
        </h2>
        <Badge tone="warning">{t("traceDetail.lineage")}</Badge>
      </header>
      <div className="flex min-w-0 flex-col divide-y divide-border-subtle">
        {calls.map((call, index) => {
          const traceID = call.trace_id || call.id || "";
          const statusCode = Number(call.status_code || 0);
          const failed = statusCode >= 400 || Boolean(call.error_text);
          return (
            <article key={traceID || `${call.exchange_kind || "call"}-${index}`} className="flex min-w-0 flex-col gap-2 p-4">
              <div className="flex min-w-0 flex-wrap items-start justify-between gap-3">
                <div className="flex min-w-0 flex-col gap-0.5">
                  <strong className="truncate text-sm font-semibold text-foreground">{call.model || t("traceDetail.unknownModel")}</strong>
                  <span className="truncate font-mono text-label text-faint">{traceID || call.cassette_path || "-"}</span>
                </div>
                <div className="flex flex-wrap items-center gap-1.5">
                  <Badge tone={failed ? "danger" : "success"}>{statusCode || (failed ? t("traceDetail.errorLabel") : t("traceDetail.statusOk"))}</Badge>
                  <Badge tone={call.exchange_kind === "model" ? "warning" : "default"}>
                    {exchangeLabel(call.exchange_role || call.exchange_kind || "model", t)}
                  </Badge>
                  {call.selected_upstream_id || call.upstream_id || call.route_target ? (
                    <Badge tone="success">{call.selected_upstream_id || call.upstream_id || call.route_target}</Badge>
                  ) : null}
                </div>
              </div>
              <dl className="flex min-w-0 flex-wrap gap-x-4 gap-y-1 text-label">
                <div className="flex items-baseline gap-1.5">
                  <dt className="text-faint">{t("traceDetail.metaSequence")}</dt>
                  <dd className="font-mono text-foreground">{formatSequence(call.sequence_index)}</dd>
                </div>
                <div className="flex items-baseline gap-1.5">
                  <dt className="text-faint">{t("sessions.duration")}</dt>
                  <dd className="font-mono text-foreground">{formatDuration(call.duration_ms || 0, { precise: true })}</dd>
                </div>
                <div className="flex items-baseline gap-1.5">
                  <dt className="text-faint">ttft</dt>
                  <dd className="font-mono text-foreground">{formatDuration(call.ttft_ms || 0, { precise: true })}</dd>
                </div>
                {call.response_id ? (
                  <div className="flex items-baseline gap-1.5">
                    <dt className="text-faint">{t("traceDetail.metaResponse")}</dt>
                    <dd className="truncate font-mono text-foreground">{call.response_id}</dd>
                  </div>
                ) : null}
              </dl>
              {call.error_text ? (
                <pre className="m-0 overflow-auto rounded-md border border-danger-border bg-danger-soft p-2 font-mono text-xs whitespace-pre-wrap text-danger-strong">
                  {call.error_text}
                </pre>
              ) : null}
              <div className="flex flex-wrap gap-1.5">
                {traceID && traceID !== currentTraceID ? (
                  <Button asChild variant="primary" size="sm">
                    <Link to={`/traces/${encodeURIComponent(traceID)}?view=requests&from_session=${encodeURIComponent(fromSessionID)}${failed ? "&focus=failure" : ""}`}>
                      {t("traceDetail.openChildTrace")}
                    </Link>
                  </Button>
                ) : null}
                {traceID ? (
                  <Button asChild variant="ghost" size="sm">
                    <Link to={`/traces/${encodeURIComponent(traceID)}?tab=raw&view=requests&from_session=${encodeURIComponent(fromSessionID)}&focus=${failed ? "response" : ""}`}>
                      {t("requests.raw")}
                    </Link>
                  </Button>
                ) : null}
              </div>
            </article>
          );
        })}
      </div>
    </Surface>
  );
}

function PerformancePanel({ performance }) {
  const { t } = useI18n();
  if (performance.error) {
    return <EmptyState title={t("traceDetail.loadPerformanceError")} detail={performance.error} tone="danger" />;
  }
  if (performance.loading && !performance.data) {
    return <EmptyState title={t("traceDetail.loadingPerformance")} detail={t("traceDetail.loadingPerformanceDetail")} />;
  }
  const perf = performance.data?.performance;
  if (!perf) {
    return <EmptyState title={t("traceDetail.noPerformanceData")} detail={t("traceDetail.noPerformanceDataDetail")} />;
  }
  return (
    <Surface as="section" className="flex min-w-0 flex-col">
      <header className="flex shrink-0 items-center justify-between gap-3 border-b border-border-subtle px-4 py-2.5">
        <h2 className="text-sm font-semibold text-foreground">{t("traceDetail.requestMetrics")}</h2>
      </header>
      <div className="flex min-w-0 flex-col gap-3 p-4">
        <div className="grid min-w-0 grid-cols-2 gap-3 lg:grid-cols-4">
          <StatCard label={t("traceDetail.duration")} value={formatDuration(perf.duration_ms || 0, { precise: true })} />
          <StatCard label="TTFT" value={formatDuration(perf.ttft_ms || 0, { precise: true })} />
          <StatCard label={t("traceDetail.tokensPerSec")} value={Number(perf.tokens_per_sec || 0).toFixed(2)} accent="accent-green" />
          <StatCard label={t("traceDetail.cache")} value={`${Number(perf.cache_ratio || 0).toFixed(1)}%`} accent="accent-gold" />
        </div>
        <dl className="flex min-w-0 flex-wrap gap-x-4 gap-y-1 text-label">
          {[
            [t("traceDetail.metaStatus"), perf.status_code || 0],
            [t("traceDetail.totalTokens"), formatTokenCount(perf.total_tokens || 0)],
            [t("traceDetail.input"), formatTokenCount(perf.prompt_tokens || 0)],
            [t("traceDetail.output"), formatTokenCount(perf.completion_tokens || 0)],
            [t("traceDetail.cached"), formatTokenCount(perf.cached_tokens || 0)],
            [t("routing.stream"), perf.is_stream ? t("traceDetail.yes") : t("traceDetail.no")],
            [t("traceDetail.metaUpstream"), perf.selected_upstream_id || "-"],
            [t("traceDetail.metaPolicy"), perf.routing_policy || "-"],
          ].map(([label, value]) => (
            <div key={label} className="flex items-baseline gap-1.5">
              <dt className="text-faint">{label}</dt>
              <dd className="font-mono text-foreground tabular-nums">{value}</dd>
            </div>
          ))}
        </dl>
        {perf.provider_error ? (
          <pre className="m-0 overflow-auto rounded-md border border-danger-border bg-danger-soft p-2 font-mono text-xs whitespace-pre-wrap text-danger-strong">
            {perf.provider_error}
          </pre>
        ) : null}
      </div>
    </Surface>
  );
}

function EventStreamPanel({ events, focusTarget = "" }) {
  const { t } = useI18n();
  const panelRef = useRef(null);

  useEffect(() => {
    if ((focusTarget !== "timeline" && focusTarget !== "timeline_error") || !panelRef.current) {
      return;
    }
    panelRef.current.scrollIntoView({ block: "start", behavior: "smooth" });
  }, [focusTarget]);

  if (!events.length) {
    return <EmptyState title={t("traceDetail.noTimelineEvents")} detail={t("traceDetail.noTimelineEventsDetail")} />;
  }

  const focused = focusTarget === "timeline" || focusTarget === "timeline_error";

  return (
    <Surface
      as="section"
      ref={panelRef}
      className={`flex min-w-0 flex-col ${focused ? "ring-2 ring-ring ring-inset" : ""}`}
    >
      <header className="flex shrink-0 items-center justify-between gap-3 border-b border-border-subtle px-4 py-2.5">
        <h2 className="text-sm font-semibold text-foreground">{t("traceDetail.recordedEvents")}</h2>
        <Badge>{t("traceDetail.eventCount", { count: events.length })}</Badge>
      </header>
      <ol className="flex min-w-0 flex-col divide-y divide-border-subtle">
        {events.map((event, index) => (
          <li key={`${event.type}-${index}`} className="flex min-w-0 gap-3 px-4 py-2.5">
            <span
              aria-hidden="true"
              className={[
                "mt-1.5 size-2 shrink-0 rounded-pill",
                event.type === "error" ? "bg-danger-solid" : event.type?.startsWith("llm.") ? "bg-brand-solid" : "bg-border-strong",
              ].join(" ")}
            />
            <div className="flex min-w-0 flex-1 flex-col gap-1.5">
              <div className="flex min-w-0 flex-wrap items-center justify-between gap-2">
                <div className="flex min-w-0 items-baseline gap-2">
                  <strong className="truncate text-xs font-semibold text-foreground">{event.type || t("traceDetail.eventFallback")}</strong>
                  <span className="shrink-0 font-mono text-label text-faint">{formatDateTime(event.time)}</span>
                </div>
                <div className="flex flex-wrap items-center gap-1.5">
                  {event.status_code ? (
                    <Badge tone={Number(event.status_code) >= 400 ? "danger" : "success"}>{event.status_code}</Badge>
                  ) : null}
                  {event.method ? <Badge>{event.method}</Badge> : null}
                  <span className="text-label text-faint">{event.is_stream ? t("routing.stream") : t("traceDetail.recordTag")}</span>
                </div>
              </div>
              {event.url ? <div className="truncate font-mono text-label text-muted-foreground">{event.url}</div> : null}
              {event.header_bytes || event.body_bytes ? (
                <dl className="flex flex-wrap gap-x-4 gap-y-1 text-label">
                  {event.header_bytes ? (
                    <div className="flex items-baseline gap-1.5">
                      <dt className="text-faint">{t("traceDetail.headerBytes")}</dt>
                      <dd className="font-mono text-foreground tabular-nums">{formatTokenCount(event.header_bytes)}</dd>
                    </div>
                  ) : null}
                  {event.body_bytes ? (
                    <div className="flex items-baseline gap-1.5">
                      <dt className="text-faint">{t("traceDetail.bodyBytes")}</dt>
                      <dd className="font-mono text-foreground tabular-nums">{formatTokenCount(event.body_bytes)}</dd>
                    </div>
                  ) : null}
                </dl>
              ) : null}
              {/* When the backend expanded this event into a tree, `message`
                  holds that whole rendering, which is the duplication this
                  panel no longer shows. A message of its own - an error - has
                  no tree and is the one worth printing. */}
              {event.message && !event.timeline_items?.length ? (
                <div className="text-xs leading-relaxed text-muted-foreground">{event.message}</div>
              ) : null}
              {event.attributes ? (
                <CollapsibleCard title={t("traceDetail.eventAttributes")} subtitle={t("traceDetail.eventAttributesHint")} defaultOpen={false}>
                  <CodeBlock value={JSON.stringify(event.attributes, null, 2)} />
                </CollapsibleCard>
              ) : null}
            </div>
          </li>
        ))}
      </ol>
    </Surface>
  );
}

export function TraceStatsPane({ performance, header, events, upstreamCalls, currentTraceID, fromSessionID, focusTarget }) {
  return (
    <div className="flex min-w-0 flex-col gap-4">
      <PerformancePanel performance={performance} />
      <TraceWaterfall header={header} events={events} className="" />
      {upstreamCalls.length ? (
        <RelatedUpstreamCallsPanel calls={upstreamCalls} currentTraceID={currentTraceID} fromSessionID={fromSessionID} />
      ) : null}
      <EventStreamPanel events={events} focusTarget={focusTarget} />
    </div>
  );
}
