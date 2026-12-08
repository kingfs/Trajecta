import { Home } from "lucide-react";
import { type FormEvent, useEffect, useState } from "react";
import { Link, useParams, useSearchParams } from "react-router-dom";
import { BreakdownList } from "@/components/monitor/BreakdownList";
import { RequestList } from "@/components/monitor/RequestList";
import { RoutingFailureTimeline } from "@/components/monitor/RoutingFailureTimeline";
import { DetailMetaPill, InlineTag, TokenBadge } from "@/components/patterns/badges";
import { EmptyState } from "@/components/patterns/empty-state";
import { Stat, StatStrip } from "@/components/patterns/stat-strip";
import { WindowToggle } from "@/components/patterns/window-toggle";
import { Button } from "@/components/ui/button";
import { Card } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { useJSON } from "@/hooks/useJSON";
import { apiPaths, apiURL } from "@/lib/api";
import type { CountItem, TraceListItem } from "@/lib/api/schemas";
import { useI18n } from "@/lib/i18n";
import {
  buildRoutingLink,
  buildTraceLink,
  computeTTFTRatio,
  formatCapacity,
  formatDateTime,
  formatDuration,
  formatEndpointTag,
  formatFailureReason,
  formatHealthLabel,
  formatMultiplier,
  formatRatio,
  healthTone,
  metricThresholdTone,
  normalizeUpstreamWindow,
  resolveThresholdState,
  setOrDeleteParam,
} from "@/lib/monitor";

type UpstreamTarget = {
  id?: string;
  name?: string;
  provider_preset?: string;
  routing_profile?: string;
  protocol_family?: string;
  health_state?: string;
  base_url?: string;
  last_seen?: string;
  request_count?: number;
  success_rate?: number;
  avg_ttft?: number;
  total_tokens?: number;
  current_rpm?: number;
  current_tpm?: number;
  failed_request?: number;
  inflight?: number;
  weight?: number;
  capacity_hint?: number;
  error_rate?: number;
  timeout_rate?: number;
  ttft_fast_ms?: number;
  latency_fast_ms?: number;
  last_refresh_status?: string;
  models?: string[];
  recent_models?: string[];
  last_model?: string;
};

type HealthThresholds = {
  error_rate_degraded?: number;
  error_rate_open?: number;
  timeout_rate_degraded?: number;
  timeout_rate_open?: number;
  ttft_degraded_ratio?: number;
  failure_threshold?: number;
  open_window?: string;
};

type UpstreamFailure = {
  trace_id: string;
  status_code: number;
  endpoint: string;
  reason?: string;
  model?: string;
  recorded_at: string;
  error_text?: string;
};

type UpstreamDetail = {
  target?: UpstreamTarget;
  breakdown?: {
    failed_traces?: number;
    failure_reasons?: CountItem[];
    models?: CountItem[];
    endpoints?: CountItem[];
  };
  traces?: TraceListItem[];
  timeline?: UpstreamFailure[];
  failure_timeline?: unknown[];
  health_thresholds?: HealthThresholds;
};

export function UpstreamDetailPage() {
  const { upstreamID = "" } = useParams();
  const { t } = useI18n();
  const [searchParams, setSearchParams] = useSearchParams();
  const windowValue = normalizeUpstreamWindow(searchParams.get("window") ?? undefined);
  const modelValue = searchParams.get("model") || "";
  const [modelDraft, setModelDraft] = useState(modelValue);
  const [catalogQuery, setCatalogQuery] = useState("");
  const params = new URLSearchParams();
  params.set("window", windowValue);
  if (modelValue) {
    params.set("model", modelValue);
  }
  const detail = useJSON<UpstreamDetail>(apiURL(apiPaths.upstream(upstreamID), params), [upstreamID, windowValue, modelValue]);
  const target = detail.data?.target;
  const breakdown = detail.data?.breakdown;
  const traces = detail.data?.traces ?? [];
  const timeline = detail.data?.timeline ?? [];
  const failureTimeline = detail.data?.failure_timeline ?? [];
  const thresholds = detail.data?.health_thresholds;
  const topFailureReason = breakdown?.failure_reasons?.[0]?.label || "";
  const catalogModels = target?.models ?? [];
  const recentModels = target?.recent_models ?? [];
  const normalizedCatalogQuery = catalogQuery.trim().toLowerCase();
  const visibleCatalogModels = normalizedCatalogQuery
    ? catalogModels.filter((model) => model.toLowerCase().includes(normalizedCatalogQuery))
    : catalogModels;
  const visibleRecentModels = normalizedCatalogQuery
    ? recentModels.filter((model) => model.toLowerCase().includes(normalizedCatalogQuery))
    : recentModels;

  const setWindow = (nextWindow: string) => {
    const next = new URLSearchParams(searchParams);
    setOrDeleteParam(next, "window", nextWindow === "today" ? "" : nextWindow);
    setSearchParams(next);
  };
  const applyModel = (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    const next = new URLSearchParams(searchParams);
    setOrDeleteParam(next, "model", modelDraft);
    setSearchParams(next);
  };

  useEffect(() => {
    setModelDraft(modelValue);
  }, [modelValue]);

  return (
    <div className="mx-auto flex w-full max-w-[1440px] flex-col gap-4 px-6 pb-12 pt-2 shell shell-detail">
      <header className="sticky top-[var(--sticky-top,0px)] z-20 -mx-6 mb-0 flex flex-wrap items-start justify-between gap-4 border-b border-border-subtle bg-background px-6 py-4 supports-[backdrop-filter]:bg-background/80 supports-[backdrop-filter]:backdrop-blur-[14px] topbar detail-topbar">
        <div className="flex min-w-0 flex-col gap-3.5 detail-title-block">
          <div className="flex flex-wrap items-end gap-4 detail-heading-row">
            <h1 className="m-0 min-w-0 text-xl font-semibold leading-tight tracking-[-0.02em] break-words text-foreground">
              {target?.name || target?.id || upstreamID || t("upstreamDetail.upstreamFallback")}
            </h1>
            <div className="flex flex-wrap items-center gap-1.5 pb-2 trace-tag-group detail-tag-group">
              <InlineTag tone={healthTone(target?.health_state)}>{formatHealthLabel(target?.health_state)}</InlineTag>
              <InlineTag tone="accent">{target?.provider_preset || "custom"}</InlineTag>
              <InlineTag>{target?.routing_profile || target?.protocol_family || "route"}</InlineTag>
            </div>
          </div>
          <div className="flex flex-wrap items-center gap-2 detail-meta-strip">
            <DetailMetaPill label={t("upstreamDetail.id")} value={target?.id || upstreamID} mono />
            <DetailMetaPill label={t("upstreamDetail.baseUrl")} value={target?.base_url || "-"} mono />
            <DetailMetaPill label={t("upstreamDetail.lastSeen")} value={formatDateTime(target?.last_seen)} />
            <DetailMetaPill label={t("common.requests")} value={target?.request_count ?? 0} />
            <DetailMetaPill label={t("common.success")} value={`${Number(target?.success_rate || 0).toFixed(1)}%`} />
          </div>
        </div>
        <div className="flex flex-wrap items-center justify-end gap-2 topbar-meta detail-toolbar">
          <div className="flex flex-wrap items-center gap-2 detail-toolbar-actions">
            <Button asChild variant="default" size="icon">
              <Link
                to={buildRoutingLink(windowValue, modelValue)}
                title={t("upstreamDetail.backToRouting")}
                aria-label={t("upstreamDetail.backToRouting")}
              >
                <Home size={16} aria-hidden="true" />
              </Link>
            </Button>
          </div>
          <div className="flex flex-wrap items-center justify-end gap-2 detail-toolbar-tokens">
            <TokenBadge label={t("metric.ttft")} value={target?.avg_ttft ?? 0} icon="duration" format="duration" />
            <TokenBadge label={t("metric.totalTokens")} value={target?.total_tokens ?? 0} icon="total" accent="token-badge-strong" />
            <TokenBadge label={t("overview.rpm")} value={target?.current_rpm ?? 0} icon="rate" />
            <TokenBadge label={t("overview.tpm")} value={target?.current_tpm ?? 0} icon="rate" accent="token-badge-strong" />
            <TokenBadge label={t("common.failed")} value={target?.failed_request ?? 0} icon="failed" />
          </div>
          <WindowToggle value={windowValue} onChange={setWindow} label={t("upstreamDetail.windowLabel")} />
        </div>
      </header>

      <Card as="section" className="mb-0 overflow-hidden rounded-xl p-0 shadow-[0_1px_2px_rgba(0,0,0,0.04)]">
        <div className="mb-0 flex flex-wrap items-start justify-between gap-3 border-b border-border-subtle px-5 py-4 panel-head">
          <div className="min-w-0">
            <h2 className="m-0 text-base font-semibold text-foreground">{t("upstreamDetail.windowAndModel")}</h2>
          </div>
        </div>
        <div className="p-5">
          <form className="m-0 flex flex-wrap items-end gap-3 border-0 bg-transparent p-0 filter-bar" onSubmit={applyModel}>
            <Input
              className="min-w-[260px]"
              type="search"
              name="model"
              value={modelDraft}
              onChange={(event) => setModelDraft(event.target.value)}
              placeholder={t("upstreamDetail.filterByModel")}
            />
            <Button variant="ghost" type="submit">
              {t("common.apply")}
            </Button>
            <Button
              variant="ghost"
              type="button"
              onClick={() => {
                setModelDraft("");
                const next = new URLSearchParams(searchParams);
                next.delete("model");
                setSearchParams(next);
              }}
            >
              {t("common.reset")}
            </Button>
          </form>
        </div>
      </Card>

      {detail.error ? <EmptyState title={t("upstreamDetail.loadError")} detail={detail.error} tone="danger" /> : null}
      {detail.loading && !detail.data ? (
        <EmptyState title={t("upstreamDetail.loading")} detail={t("upstreamDetail.loadingDetail")} />
      ) : null}

      {detail.data ? (
        <div className="mb-0 grid grid-cols-1 items-start gap-4.5 detail-grid detail-grid-compact">
          <Card as="section" className="mb-0 overflow-hidden rounded-xl p-0 shadow-[0_1px_2px_rgba(0,0,0,0.04)]">
            <div className="mb-0 flex flex-wrap items-start justify-between gap-3 border-b border-border-subtle px-5 py-4 panel-head">
              <div className="min-w-0">
                <h2 className="m-0 text-base font-semibold text-foreground">{t("upstreamDetail.routingHealth")}</h2>
              </div>
            </div>
            <div className="p-5">
              <StatStrip>
                <Stat label={t("common.requests")} value={target?.request_count ?? 0} />
                <Stat
                  label={t("common.failed")}
                  value={breakdown?.failed_traces ?? 0}
                  tone={(breakdown?.failed_traces ?? 0) > 0 ? "danger" : "default"}
                />
                <Stat label={t("upstreamDetail.inflight")} value={target?.inflight ?? 0} />
                <Stat label={t("providers.capacity")} value={formatCapacity(target?.weight, target?.capacity_hint)} />
              </StatStrip>
            </div>
          </Card>
          <Card as="section" className="mb-0 overflow-hidden rounded-xl p-0 shadow-[0_1px_2px_rgba(0,0,0,0.04)]">
            <div className="mb-0 flex flex-wrap items-start justify-between gap-3 border-b border-border-subtle px-5 py-4 panel-head">
              <div className="min-w-0">
                <h2 className="m-0 text-base font-semibold text-foreground">{t("upstreamDetail.decisionSignals")}</h2>
              </div>
            </div>
            <div className="grid grid-cols-1 gap-4 p-5 md:grid-cols-2 xl:grid-cols-3 session-breakdown-grid">
              <section className="grid min-w-0 gap-2 rounded-xl border border-border-subtle bg-secondary p-4 breakdown-card">
                <div className="text-[11px] font-semibold tracking-[0.08em] text-faint mb-0 uppercase breakdown-title">
                  {t("upstreamDetail.healthState")}
                </div>
                <div className="grid min-w-0 gap-2 routing-summary-stack">
                  <strong className="text-sm font-semibold break-words text-foreground trace-model-name">
                    {formatHealthLabel(target?.health_state)}
                  </strong>
                  <div className="flex flex-wrap items-center gap-1.5 trace-tag-group">
                    <InlineTag tone={healthTone(target?.health_state)}>{formatHealthLabel(target?.health_state)}</InlineTag>
                    {topFailureReason ? <InlineTag tone="accent">{formatFailureReason(topFailureReason)}</InlineTag> : null}
                  </div>
                  <span className="text-xs leading-relaxed break-words text-muted-foreground trace-subline">
                    {buildUpstreamHealthSummary(target, breakdown?.failure_reasons || [], thresholds)}
                  </span>
                </div>
              </section>
              <section className="grid min-w-0 gap-2 rounded-xl border border-border-subtle bg-secondary p-4 breakdown-card">
                <div className="text-[11px] font-semibold tracking-[0.08em] text-faint mb-0 uppercase breakdown-title">
                  {t("upstreamDetail.liveMetrics")}
                </div>
                <div className="flex flex-wrap items-center gap-2 detail-meta-strip">
                  <DetailMetaPill label={t("upstreamDetail.error")} value={formatRatio(target?.error_rate)} />
                  <DetailMetaPill label={t("upstreamDetail.timeout")} value={formatRatio(target?.timeout_rate)} />
                  <DetailMetaPill label="ttft" value={formatDuration(target?.ttft_fast_ms || target?.avg_ttft || 0)} />
                  <DetailMetaPill label={t("upstreamDetail.latency")} value={formatDuration(target?.latency_fast_ms || 0)} />
                  <DetailMetaPill label={t("upstreamDetail.refresh")} value={target?.last_refresh_status || "unknown"} />
                </div>
              </section>
              <section className="grid min-w-0 gap-2 rounded-xl border border-border-subtle bg-secondary p-4 breakdown-card">
                <div className="text-[11px] font-semibold tracking-[0.08em] text-faint mb-0 uppercase breakdown-title">
                  {t("upstreamDetail.thresholdChecks")}
                </div>
                <div className="flex flex-col breakdown-list">
                  <div className="flex flex-wrap items-center justify-between gap-3 border-t-0 border-b border-border-subtle py-2 last:border-b-0 breakdown-row">
                    <span className="text-xs text-muted-foreground breakdown-label">{t("upstreamDetail.errorRate")}</span>
                    <div className="flex flex-wrap items-center gap-1.5 trace-tag-group">
                      <InlineTag
                        tone={metricThresholdTone(
                          resolveThresholdState(target?.error_rate, thresholds?.error_rate_degraded, thresholds?.error_rate_open),
                        )}
                      >
                        {resolveThresholdState(target?.error_rate, thresholds?.error_rate_degraded, thresholds?.error_rate_open)}
                      </InlineTag>
                      <strong className="text-sm font-semibold tabular-nums text-foreground">
                        {formatRatio(target?.error_rate)} / {formatRatio(thresholds?.error_rate_degraded)} /{" "}
                        {formatRatio(thresholds?.error_rate_open)}
                      </strong>
                    </div>
                  </div>
                  <div className="flex flex-wrap items-center justify-between gap-3 border-t-0 border-b border-border-subtle py-2 last:border-b-0 breakdown-row">
                    <span className="text-xs text-muted-foreground breakdown-label">{t("upstreamDetail.timeoutRate")}</span>
                    <div className="flex flex-wrap items-center gap-1.5 trace-tag-group">
                      <InlineTag
                        tone={metricThresholdTone(
                          resolveThresholdState(target?.timeout_rate, thresholds?.timeout_rate_degraded, thresholds?.timeout_rate_open),
                        )}
                      >
                        {resolveThresholdState(target?.timeout_rate, thresholds?.timeout_rate_degraded, thresholds?.timeout_rate_open)}
                      </InlineTag>
                      <strong className="text-sm font-semibold tabular-nums text-foreground">
                        {formatRatio(target?.timeout_rate)} / {formatRatio(thresholds?.timeout_rate_degraded)} /{" "}
                        {formatRatio(thresholds?.timeout_rate_open)}
                      </strong>
                    </div>
                  </div>
                  <div className="flex flex-wrap items-center justify-between gap-3 border-t-0 border-b border-border-subtle py-2 last:border-b-0 breakdown-row">
                    <span className="text-xs text-muted-foreground breakdown-label">{t("upstreamDetail.ttftRatio")}</span>
                    <div className="flex flex-wrap items-center gap-1.5 trace-tag-group">
                      <InlineTag
                        tone={metricThresholdTone(resolveThresholdState(computeTTFTRatio(target), thresholds?.ttft_degraded_ratio, null))}
                      >
                        {resolveThresholdState(computeTTFTRatio(target), thresholds?.ttft_degraded_ratio, null)}
                      </InlineTag>
                      <strong className="text-sm font-semibold tabular-nums text-foreground">
                        {formatMultiplier(computeTTFTRatio(target))} / {formatMultiplier(thresholds?.ttft_degraded_ratio)}
                      </strong>
                    </div>
                  </div>
                  <div className="flex flex-wrap items-center justify-between gap-3 border-t-0 border-b border-border-subtle py-2 last:border-b-0 breakdown-row">
                    <span className="text-xs text-muted-foreground breakdown-label">{t("upstreamDetail.routerGates")}</span>
                    <strong className="text-sm font-semibold tabular-nums text-foreground">
                      {t("upstreamDetail.routerGateValue", {
                        failures: thresholds?.failure_threshold ?? 0,
                        window: thresholds?.open_window || "-",
                      })}
                    </strong>
                  </div>
                </div>
              </section>
            </div>
          </Card>
          <Card as="section" className="mb-0 overflow-hidden rounded-xl p-0 shadow-[0_1px_2px_rgba(0,0,0,0.04)]">
            <div className="mb-0 flex flex-wrap items-start justify-between gap-3 border-b border-border-subtle px-5 py-4 panel-head">
              <div className="min-w-0">
                <h2 className="m-0 text-base font-semibold text-foreground">{t("upstreamDetail.modelsAndEndpoints")}</h2>
              </div>
            </div>
            <div className="grid grid-cols-1 gap-4 p-5 sm:grid-cols-2 session-breakdown-grid">
              <BreakdownList
                title={t("upstreamDetail.models")}
                items={breakdown?.models ?? []}
                linkFor={undefined as never}
                formatter={(item: CountItem) => item.label}
              />
              <BreakdownList
                title={t("upstreamDetail.endpoints")}
                items={breakdown?.endpoints ?? []}
                linkFor={undefined as never}
                formatter={(item: CountItem) => formatEndpointTag(item.label)}
              />
            </div>
          </Card>
          <Card as="section" id="models" className="mb-0 overflow-hidden rounded-xl p-0 shadow-[0_1px_2px_rgba(0,0,0,0.04)]">
            <div className="mb-0 flex flex-wrap items-start justify-between gap-3 border-b border-border-subtle px-5 py-4 panel-head">
              <div className="min-w-0">
                <h2 className="m-0 text-base font-semibold text-foreground">{t("upstreamDetail.fullRoutingSurface")}</h2>
              </div>
              <div className="flex flex-wrap items-center gap-2 panel-head-actions">
                <span className="text-xs text-muted-foreground session-filter-count">
                  {t("upstreamDetail.indexedCount", { visible: visibleCatalogModels.length, total: catalogModels.length })}
                </span>
                <span className="text-xs text-muted-foreground session-filter-count">
                  {t("upstreamDetail.recentCount", { visible: visibleRecentModels.length, total: recentModels.length })}
                </span>
              </div>
            </div>
            <div className="flex flex-col gap-4 p-5">
              <form
                className="m-0 flex flex-wrap items-end gap-3 border-0 bg-transparent p-0 filter-bar"
                onSubmit={(event) => event.preventDefault()}
              >
                <Input
                  className="min-w-[260px]"
                  type="search"
                  value={catalogQuery}
                  onChange={(event) => setCatalogQuery(event.target.value)}
                  placeholder={t("upstreamDetail.searchModels")}
                />
              </form>
              <div className="grid grid-cols-1 gap-4 sm:grid-cols-2 session-breakdown-grid">
                <section className="grid min-w-0 gap-2 rounded-xl border border-border-subtle bg-secondary p-4 breakdown-card">
                  <div className="text-[11px] font-semibold tracking-[0.08em] text-faint mb-0 uppercase breakdown-title">
                    {t("upstreamDetail.recentlyRoutedModels")}
                  </div>
                  {visibleRecentModels.length ? (
                    <div className="grid max-h-96 gap-2 overflow-y-auto model-catalog-list">
                      {visibleRecentModels.map((model) => (
                        <div
                          key={`recent-${model}`}
                          className="flex items-center justify-between gap-3 rounded-lg border border-border-subtle bg-card px-3.5 py-2.5 transition-colors hover:bg-accent/40 model-catalog-row"
                          title={model}
                        >
                          <strong className="min-w-0 truncate text-sm font-medium text-foreground">{model}</strong>
                          {target?.last_model === model ? <InlineTag tone="accent">{t("upstreamDetail.lastTag")}</InlineTag> : null}
                        </div>
                      ))}
                    </div>
                  ) : (
                    <EmptyState title={t("upstreamDetail.noRecentModels")} detail={t("upstreamDetail.noRecentModelsDetail")} compact />
                  )}
                </section>
                <section className="grid min-w-0 gap-2 rounded-xl border border-border-subtle bg-secondary p-4 breakdown-card">
                  <div className="text-[11px] font-semibold tracking-[0.08em] text-faint mb-0 uppercase breakdown-title">
                    {t("upstreamDetail.indexedModels")}
                  </div>
                  {visibleCatalogModels.length ? (
                    <div className="grid max-h-96 gap-2 overflow-y-auto model-catalog-list">
                      {visibleCatalogModels.map((model) => (
                        <div
                          key={`catalog-${model}`}
                          className="flex items-center justify-between gap-3 rounded-lg border border-border-subtle bg-card px-3.5 py-2.5 transition-colors hover:bg-accent/40 model-catalog-row"
                          title={model}
                        >
                          <strong className="min-w-0 truncate text-sm font-medium text-foreground">{model}</strong>
                        </div>
                      ))}
                    </div>
                  ) : (
                    <EmptyState title={t("upstreamDetail.noIndexedModels")} detail={t("upstreamDetail.noIndexedModelsDetail")} compact />
                  )}
                </section>
              </div>
            </div>
          </Card>
        </div>
      ) : null}

      <Card as="section" className="mb-0 overflow-hidden rounded-xl p-0 shadow-[0_1px_2px_rgba(0,0,0,0.04)]">
        <div className="mb-0 flex flex-wrap items-start justify-between gap-3 border-b border-border-subtle px-5 py-4 panel-head">
          <div className="min-w-0">
            <h2 className="m-0 text-base font-semibold text-foreground">{t("upstreamDetail.timeBucketedFailures")}</h2>
          </div>
        </div>
        <div className="p-5">
          {failureTimeline.length ? (
            <RoutingFailureTimeline items={failureTimeline as never[]} />
          ) : (
            <EmptyState title={t("upstreamDetail.noFailureTimeline")} detail={t("upstreamDetail.noFailureTimelineDetail")} />
          )}
        </div>
      </Card>

      <Card as="section" className="mb-0 overflow-hidden rounded-xl p-0 shadow-[0_1px_2px_rgba(0,0,0,0.04)]">
        <div className="mb-0 flex flex-wrap items-start justify-between gap-3 border-b border-border-subtle px-5 py-4 panel-head">
          <div className="min-w-0">
            <h2 className="m-0 text-base font-semibold text-foreground">{t("upstreamDetail.latestFailedTraces")}</h2>
          </div>
        </div>
        <div className="p-5">
          {timeline.length ? (
            <div className="grid grid-cols-1 gap-3 sm:grid-cols-2 upstream-failure-list upstream-failure-list-detail">
              {timeline.map((failure) => (
                <Link
                  key={failure.trace_id}
                  className="grid gap-2 rounded-xl border border-border-subtle bg-secondary p-3.5 transition-colors hover:bg-accent/40 upstream-failure-card"
                  to={buildTraceLink(failure.trace_id, "requests", "", "", "failure")}
                >
                  <div className="flex flex-wrap items-center gap-1.5 trace-tag-group">
                    <InlineTag tone="danger">{failure.status_code}</InlineTag>
                    <InlineTag tone="accent">{formatEndpointTag(failure.endpoint)}</InlineTag>
                    {failure.reason ? <InlineTag>{formatFailureReason(failure.reason)}</InlineTag> : null}
                  </div>
                  <strong className="text-sm font-semibold break-words text-foreground">
                    {failure.model || t("upstreamDetail.unknownModel")}
                  </strong>
                  <span className="text-xs text-muted-foreground">{formatDateTime(failure.recorded_at)}</span>
                  {failure.error_text ? (
                    <div className="text-xs leading-relaxed break-words text-danger upstream-failure-detail">{failure.error_text}</div>
                  ) : null}
                </Link>
              ))}
            </div>
          ) : (
            <EmptyState title={t("upstreamDetail.noRecentFailures")} detail={t("upstreamDetail.noRecentFailuresDetail")} />
          )}
        </div>
      </Card>

      <Card as="section" className="mb-0 overflow-hidden rounded-xl p-0 shadow-[0_1px_2px_rgba(0,0,0,0.04)]">
        <div className="mb-0 flex flex-wrap items-start justify-between gap-3 border-b border-border-subtle px-5 py-4 panel-head">
          <div className="min-w-0">
            <h2 className="m-0 text-base font-semibold text-foreground">{t("upstreamDetail.latestRoutedTraces")}</h2>
          </div>
        </div>
        <div className="p-5">
          {traces.length ? (
            <RequestList items={traces} focusFailures />
          ) : (
            <EmptyState title={t("upstreamDetail.noRoutedTraces")} detail={t("upstreamDetail.noRoutedTracesDetail")} />
          )}
        </div>
      </Card>
    </div>
  );
}

function buildUpstreamHealthSummary(
  target: UpstreamTarget | undefined,
  failureReasons: CountItem[] = [],
  thresholds: HealthThresholds | null = null,
) {
  const health = formatHealthLabel(target?.health_state || "unknown");
  const errorRate = formatRatio(target?.error_rate);
  const timeoutRate = formatRatio(target?.timeout_rate);
  const topReason = failureReasons[0]?.label ? formatFailureReason(failureReasons[0].label) : "no dominant failure reason";
  const signals = [];
  const errorState = resolveThresholdState(target?.error_rate, thresholds?.error_rate_degraded, thresholds?.error_rate_open);
  if (errorState !== "healthy" && errorState !== "unknown") {
    signals.push(`error ${errorState}`);
  }
  const timeoutState = resolveThresholdState(target?.timeout_rate, thresholds?.timeout_rate_degraded, thresholds?.timeout_rate_open);
  if (timeoutState !== "healthy" && timeoutState !== "unknown") {
    signals.push(`timeout ${timeoutState}`);
  }
  const ttftState = resolveThresholdState(computeTTFTRatio(target), thresholds?.ttft_degraded_ratio, null);
  if (ttftState !== "healthy" && ttftState !== "unknown") {
    signals.push(`ttft ${ttftState}`);
  }
  const signalText = signals.length ? ` Thresholds: ${signals.join(", ")}.` : "";
  return `${health} with error ${errorRate}, timeout ${timeoutRate}, dominant failure ${topReason}.${signalText}`;
}
