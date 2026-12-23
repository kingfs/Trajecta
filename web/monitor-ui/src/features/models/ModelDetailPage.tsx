import { Home, ScanSearch } from "lucide-react";
import { useEffect, useState } from "react";
import { Link, useParams, useSearchParams } from "react-router-dom";
import { DetailMetaPill, InlineTag, type InlineTagTone } from "@/components/patterns/badges";
import { SingleUsageCharts } from "@/components/patterns/charts";
import { EmptyState } from "@/components/patterns/empty-state";
import { Panel } from "@/components/patterns/panel";
import { Stat, StatStrip } from "@/components/patterns/stat-strip";
import { TabStrip, Tabs, TabsContent } from "@/components/patterns/tabbed-page";
import { WindowToggle } from "@/components/patterns/window-toggle";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { toast } from "@/components/ui/sonner";
import { useJSON } from "@/hooks/useJSON";
import { useRefresh } from "@/hooks/useRefresh";
import { apiPaths, apiURL, patchJSON, postJSON } from "@/lib/api";
import { type ModelDetail, type ModelListItem, modelDetailSchema, type UsageSummary } from "@/lib/api/schemas";
import { useI18n } from "@/lib/i18n";
import {
  buildModelDetectPayload,
  detectAppliedLabels,
  imageCapabilityChip,
  interfaceChipsWithImage,
  summarizeDetectResult,
} from "@/lib/interfaces";
import {
  buildProviderLink,
  formatCount,
  formatDateTime,
  formatRateAvg,
  formatTokenCount,
  normalizeAnalyticsWindow,
  setOrDeleteParam,
} from "@/lib/monitor";
import { useWriteMutation } from "@/lib/mutations";
import { ModelFacts } from "./ModelFacts";
import { protocolsFromChannels } from "./protocols";
import type { ModelChannel } from "./types";

type Translate = (key: string, values?: Record<string, unknown>) => string;

/*
 * The model detail page, on the new console's card/panel language: the facts
 * panel, the channel-coverage table, the derived protocol badges and the Codex
 * configuration cards share one panel geometry, and the usage tab keeps its
 * summary, trend chart and per-channel table.
 *
 * Every legacy class token that the smoke and channels suites query stays on its
 * element - `shell-detail`, `topbar`, `detail-*`, `panel-head`,
 * `channel-model-row`, `model-config-card`, `model-facts-*` - and every write the
 * page offered is still here: the spec lookup and auto-fill, the per-channel
 * config form (display name, enabled, upstream model, context / max output /
 * compact threshold, profile adoption and the four tri-state capability
 * overrides), re-detect, save, and the channel coverage / channel usage rows.
 * The new protocol panel only adds a read of the interfaces the channels
 * already declare, so nothing the old two-tab page could show was dropped.
 *
 * The two row templates are the same list at two widths: one identity column
 * plus a status chip on a phone, the full row from 1100px. The container is a
 * scroll container as well, so a value that refuses to wrap scrolls the table
 * sideways instead of widening the card it sits in.
 */
const PANEL_TITLE = "m-0 text-base font-semibold text-foreground";
const MUTED = "text-xs leading-relaxed text-muted-foreground";
const LABEL = "text-label font-semibold uppercase tracking-[0.08em] text-faint";
const TABLE = "channel-model-table grid gap-0 overflow-x-auto rounded-lg border border-border-subtle";
const ROW =
  "grid items-center gap-3 rounded-none border-x-0 border-t-0 border-b border-border-subtle bg-transparent px-4 py-3 last:border-0 hover:bg-accent/40";
const SUPPORT_COLUMNS =
  "grid-cols-1 min-[640px]:grid-cols-[minmax(0,1.6fr)_auto] min-[1100px]:grid-cols-[minmax(0,1.4fr)_auto_minmax(0,1fr)_minmax(0,1fr)_auto]";
const USAGE_COLUMNS =
  "grid-cols-1 min-[640px]:grid-cols-[minmax(0,1.6fr)_auto] min-[1100px]:grid-cols-[minmax(0,1.4fr)_auto_minmax(0,1fr)_minmax(0,0.7fr)_minmax(0,0.7fr)_minmax(0,0.9fr)_minmax(0,1.3fr)]";
const ROW_NAME = "grid min-w-0 gap-1";
const ROW_CELL = "min-w-0 text-xs leading-relaxed text-muted-foreground";
const CONFIG_GRID = "model-config-grid grid grid-cols-1 gap-3.5 min-[1100px]:grid-cols-2";
const CONFIG_CARD = "model-config-card grid min-w-0 gap-3.5 rounded-lg border border-border-subtle bg-secondary p-4";
const CONFIG_HEAD = "model-config-card-head flex min-w-0 flex-wrap items-start justify-between gap-3";
const CONFIG_FIELDS = "model-config-fields grid grid-cols-1 gap-2.5 sm:grid-cols-2";
const FIELD = "grid min-w-0 gap-1.5";
const ADVANCED_FIELD = "grid min-w-[9rem] gap-1.5";
const CHIP_ROW = "flex min-w-0 flex-wrap items-center gap-1.5";
const TOGGLES = "model-capability-toggles flex flex-wrap items-center gap-x-3.5 gap-y-2";
const SPINNER =
  "provider-model-test-spinner size-3.5 shrink-0 animate-[page-loading-spin_700ms_linear_infinite] rounded-full border-2 border-border border-t-brand motion-reduce:animate-[page-loading-spin_2.4s_linear_infinite]";

type ModelSpecSuggestion = {
  id?: string;
  name?: string;
  description?: string;
  description_cn?: string;
  summary?: string;
  context_window?: number;
  max_output_tokens?: number;
  supports_chat_completions?: boolean;
  supports_embeddings?: boolean;
};

type ModelSpec = {
  matched?: boolean;
  suggestion?: ModelSpecSuggestion;
};

type CapabilityValue = "on" | "off" | "";

type ModelConfigForm = {
  display_name: string;
  enabled: boolean;
  supports_responses: CapabilityValue;
  supports_chat_completions: CapabilityValue;
  supports_embeddings: CapabilityValue;
  supports_image: CapabilityValue;
  context_window: string;
  max_output_tokens: string;
  compact_history_item_threshold: string;
  upstream_model: string;
  profile_source: string;
  profile_adoption_status: string;
};

export function ModelDetailPage() {
  const { model = "" } = useParams();
  const { language, t } = useI18n();
  const [searchParams, setSearchParams] = useSearchParams();
  const windowValue = normalizeAnalyticsWindow(searchParams.get("window") ?? undefined);
  const tab = searchParams.get("tab") === "usage" ? "usage" : "overview";
  const params = new URLSearchParams();
  params.set("window", windowValue);
  const detail = useJSON<ModelDetail>(apiURL(apiPaths.model(model), params), [model, windowValue], { schema: modelDetailSchema });
  const spec = useJSON<ModelSpec>(apiPaths.modelSpecLookup(model), [model]);
  const modelItem: ModelListItem | undefined = detail.data?.model;
  const summary: UsageSummary | undefined = modelItem?.summary;
  const trends = detail.data?.trends ?? [];
  const channels: ModelChannel[] = detail.data?.channels ?? [];
  const facts = detail.data?.facts ?? null;
  const protocols = protocolsFromChannels(channels);

  const setWindow = (nextWindow: string) => {
    const next = new URLSearchParams(searchParams);
    setOrDeleteParam(next, "window", nextWindow === "today" ? "" : nextWindow);
    setSearchParams(next);
  };
  const setTab = (nextTab: string) => {
    const next = new URLSearchParams(searchParams);
    if (nextTab === "overview") {
      next.delete("tab");
    } else {
      next.set("tab", nextTab);
    }
    if (next.toString() === searchParams.toString()) {
      return;
    }
    setSearchParams(next);
  };

  return (
    <div className="flex w-full flex-col gap-4 px-6 pt-2 pb-12 shell shell-detail">
      <header className="topbar detail-topbar flex flex-wrap items-start justify-between gap-4 rounded-xl border border-border-subtle bg-card px-5 py-4 shadow-[var(--shadow-xs)]">
        <div className="detail-title-block flex min-w-0 flex-col gap-3.5">
          <div className="detail-heading-row flex flex-wrap items-end gap-4">
            <h1 className="m-0 text-xl font-semibold leading-tight tracking-[-0.02em] text-foreground">
              {modelItem?.display_name || model}
            </h1>
            <div className="trace-tag-group detail-tag-group flex flex-wrap items-center gap-1.5 pb-2">
              <InlineTag tone="accent">
                {t("models.availableChannels", { count: formatCount(detail.data?.available_channel_count || 0) })}
              </InlineTag>
              <InlineTag>{t("models.channels", { count: formatCount(modelItem?.channel_count ?? 0) })}</InlineTag>
              {channels.some((item) => imageCapabilityChip(item.supports_image) !== null) ? (
                <InlineTag tone="accent">{t("models.imageBadge")}</InlineTag>
              ) : null}
            </div>
          </div>
          <div className="detail-meta-strip flex flex-wrap items-center gap-2">
            <DetailMetaPill label={t("common.requests")} value={formatCount(summary?.request_count)} />
            <DetailMetaPill label={t("common.tokens")} value={formatCount(summary?.total_tokens)} />
            {summary?.missing_usage_request ? (
              <DetailMetaPill label={t("models.missingUsageShort")} value={formatCount(summary.missing_usage_request)} />
            ) : null}
            <DetailMetaPill label={t("common.failed")} value={formatCount(summary?.failed_request)} />
            <DetailMetaPill label={t("models.lastSeen")} value={formatDateTime(summary?.last_seen)} />
          </div>
        </div>
        <div className="topbar-meta detail-toolbar flex flex-wrap items-center justify-end gap-2">
          <div className="detail-toolbar-actions flex flex-wrap items-center justify-end gap-2">
            <Button asChild variant="default" size="icon">
              <Link to="/models" title={t("models.back")} aria-label={t("models.back")}>
                <Home size={16} aria-hidden="true" />
              </Link>
            </Button>
          </div>
          <WindowToggle value={windowValue} onChange={setWindow} label={t("models.window")} />
        </div>
      </header>

      {detail.error ? <EmptyState title={t("models.detailLoadError")} detail={detail.error} tone="danger" /> : null}
      {detail.loading && !detail.data ? <EmptyState title={t("models.detailLoading")} detail={t("models.detailLoadingDetail")} /> : null}

      {detail.data ? (
        <Tabs value={tab} onValueChange={setTab}>
          <TabStrip
            tabs={[
              { id: "overview", label: t("models.tabOverview") },
              { id: "usage", label: t("models.tabUsage") },
            ]}
            activeId={tab}
            onSelect={setTab}
            label={t("common.pageSections")}
          />
          <TabsContent value="overview" className="page-body flex flex-col gap-4 pt-4">
            <ModelFacts model={model} modelItem={modelItem} facts={facts} channels={channels} language={language} />

            <Panel
              title={
                <div className="min-w-0">
                  <h2 className={PANEL_TITLE}>{t("models.providerCoverage")}</h2>
                  <p className={`trace-subline m-0 mt-1 font-normal ${MUTED}`}>{t("models.channelSupportHint")}</p>
                </div>
              }
            >
              <div className={TABLE}>
                {channels.length ? (
                  channels.map((channel) => (
                    <ModelChannelSupportRow key={channel.channel_id} item={channel} windowValue={windowValue} t={t} />
                  ))
                ) : (
                  <EmptyState className="border-0" title={t("models.noChannels")} detail={t("models.noChannelsDetail")} compact />
                )}
              </div>
            </Panel>

            <Panel title={<h2 className={PANEL_TITLE}>{t("models.protocols")}</h2>}>
              <div className="flex flex-wrap gap-1.5">
                {protocols.length ? (
                  protocols.map((protocol) => <InlineTag key={protocol}>{protocol}</InlineTag>)
                ) : (
                  <span className="text-sm text-muted-foreground">—</span>
                )}
              </div>
            </Panel>

            <Panel
              title={<h2 className={PANEL_TITLE}>{t("models.codexConfig")}</h2>}
              actions={
                spec.data?.suggestion ? (
                  <InlineTag tone={spec.data.matched ? "green" : "accent"}>
                    {spec.data.matched ? t("models.specMatched") : t("models.specCandidate")}
                  </InlineTag>
                ) : null
              }
            >
              {spec.error ? <EmptyState title={t("models.specLoadError")} detail={spec.error} tone="danger" compact /> : null}
              <div className={CONFIG_GRID}>
                {channels.length ? (
                  channels.map((channel) => (
                    <ModelConfigCard
                      key={`${channel.channel_id}-config`}
                      item={channel}
                      model={model}
                      suggestion={spec.data?.suggestion}
                      language={language}
                      t={t}
                    />
                  ))
                ) : (
                  <EmptyState title={t("models.noConfigTargets")} detail={t("models.noChannelsDetail")} compact />
                )}
              </div>
            </Panel>
          </TabsContent>

          <TabsContent value="usage" className="page-body flex flex-col gap-4 pt-4">
            <Panel title={<h2 className={PANEL_TITLE}>{t("models.usage")}</h2>}>
              <StatStrip columns={6} className="hero-grid-compact mb-0">
                <Stat label={t("common.requests")} value={formatCount(summary?.request_count)} />
                <Stat
                  label={t("common.errors")}
                  value={formatCount(summary?.failed_request)}
                  tone={summary?.failed_request ? "danger" : "default"}
                />
                <Stat
                  label={t("common.tokens")}
                  value={formatCount(summary?.total_tokens)}
                  detail={usageCoverageDetail(summary?.missing_usage_request, t)}
                />
                <Stat
                  label={t("models.today")}
                  value={formatCount(modelItem?.today?.total_tokens)}
                  detail={usageCoverageDetail(modelItem?.today?.missing_usage_request, t)}
                />
                <Stat
                  label={t("overview.rpm")}
                  value={formatCount(summary?.current_rpm ?? 0)}
                  detail={t("overview.rateAvgDetail", { avg: formatRateAvg(summary?.avg_rpm ?? 0) })}
                />
                <Stat
                  label={t("overview.tpm")}
                  value={formatCount(summary?.current_tpm ?? 0)}
                  detail={t("overview.rateAvgDetail", { avg: formatRateAvg(summary?.avg_tpm ?? 0) })}
                />
              </StatStrip>
            </Panel>

            <Panel title={<h2 className={PANEL_TITLE}>{t("models.requestsTokens")}</h2>}>
              <SingleUsageCharts items={trends} />
            </Panel>

            <Panel title={<h2 className={PANEL_TITLE}>{t("models.channelUsage")}</h2>}>
              <div className={TABLE}>
                {channels.length ? (
                  channels.map((channel) => <ModelChannelRow key={channel.channel_id} item={channel} windowValue={windowValue} t={t} />)
                ) : (
                  <EmptyState className="border-0" title={t("models.noChannels")} detail={t("models.noChannelsDetail")} compact />
                )}
              </div>
            </Panel>
          </TabsContent>
        </Tabs>
      ) : null}
    </div>
  );
}

function ModelChannelSupportRow({ item, windowValue, t }: { item: ModelChannel; windowValue: string; t: Translate }) {
  const supportState = channelSupportState(item, t);
  return (
    <Link className={`channel-model-row model-support-row ${ROW} ${SUPPORT_COLUMNS}`} to={buildProviderLink(item.channel_id, windowValue)}>
      <div className={ROW_NAME}>
        <strong className="truncate text-sm font-semibold text-foreground">{item.channel_name || item.channel_id}</strong>
        <span className="truncate text-xs text-muted-foreground">
          {item.channel_id}
          {item.source ? ` ${item.source}` : ""}
        </span>
      </div>
      <InlineTag tone={supportState.tone}>{supportState.label}</InlineTag>
      <span className={`channel-interface-chips-compact ${ROW_CELL} [overflow-wrap:anywhere]`}>
        {interfaceChipsWithImage(item.interfaces, item.supports_image)
          .map((chip) => t(chip.labelKey))
          .join(" · ")}
      </span>
      <span className={`${ROW_CELL} [overflow-wrap:anywhere]`} title={item.upstream_model || ""}>
        {item.upstream_model || item.model}
      </span>
      <span className={`${ROW_CELL} [overflow-wrap:anywhere]`}>
        {item.context_window ? formatTokenCount(item.context_window) : t("models.squareUnknown")}
      </span>
    </Link>
  );
}

function channelSupportState(item: ModelChannel, t: Translate): { label: string; tone: InlineTagTone } {
  if (item.source === "trace") {
    return { label: t("channelDetail.historyOnlyTag"), tone: "default" };
  }
  if (!item.channel_enabled) {
    return { label: t("models.channelDisabled"), tone: "danger" };
  }
  // The detail's support list answers "can this channel serve the model", not
  // "has the last sync verified it" - the channel page owns the sync state. A
  // manual, unverified model is routable and therefore callable here.
  switch (item.state) {
    case "removed":
      return { label: t("channelDetail.stateRemoved"), tone: "danger" };
    case "disabled":
      return { label: t("channelDetail.stateDisabled"), tone: "default" };
    default:
      // The support list keeps the square's historical "Callable" wording so
      // the row still reads the same as it did before the layout change (and
      // the real-server smoke test still finds it).
      return item.available
        ? { label: t("models.squareAvailable"), tone: "green" }
        : { label: t("models.squareUnavailable"), tone: "default" };
  }
}

function ModelChannelRow({ item, windowValue, t }: { item: ModelChannel; windowValue: string; t: Translate }) {
  const supportState = channelSupportState(item, t);
  const summary = item.summary;
  return (
    <Link className={`channel-model-row ${ROW} ${USAGE_COLUMNS}`} to={buildProviderLink(item.channel_id, windowValue)}>
      <div className={ROW_NAME}>
        <strong className="truncate text-sm font-semibold text-foreground">{item.channel_id}</strong>
        <span className="truncate text-xs text-muted-foreground">{item.source || "unknown"}</span>
      </div>
      <InlineTag tone={supportState.tone}>{supportState.label}</InlineTag>
      <span className={`channel-interface-chips-compact ${ROW_CELL} [overflow-wrap:anywhere]`}>
        {interfaceChipsWithImage(item.interfaces, item.supports_image)
          .map((chip) => t(chip.labelKey))
          .join(" · ")}
      </span>
      <span className={ROW_CELL}>{t("models.reqShort", { count: formatCount(summary?.request_count) })}</span>
      <span className={ROW_CELL}>{t("models.errShort", { count: formatCount(summary?.failed_request) })}</span>
      <span className={`${ROW_CELL} [overflow-wrap:anywhere]`}>
        {t("models.tokShort", { count: formatCount(summary?.total_tokens) })}
        {summary?.missing_usage_request ? ` · ${usageCoverageDetail(summary?.missing_usage_request, t)}` : ""}
      </span>
      <span className={`${ROW_CELL} [overflow-wrap:anywhere]`}>
        {t("overview.rpm")}: {formatCount(summary?.current_rpm ?? 0)} · {t("overview.tpm")}: {formatCount(summary?.current_tpm ?? 0)}
      </span>
    </Link>
  );
}

function ModelConfigCard({
  item,
  model,
  suggestion,
  language,
  t,
}: {
  item: ModelChannel;
  model: string;
  suggestion?: ModelSpecSuggestion;
  language: string;
  t: Translate;
}) {
  const refresh = useRefresh();
  const [form, setForm] = useState(() => modelConfigFormFromItem(item));
  const [advancedOpen, setAdvancedOpen] = useState(false);
  const [detectResult, setDetectResult] = useState(null);

  // biome-ignore lint/correctness/useExhaustiveDependencies: the form follows these scalar columns, not the row identity
  useEffect(() => {
    setForm(modelConfigFormFromItem(item));
  }, [
    item.channel_id,
    item.context_window,
    item.max_output_tokens,
    item.compact_history_item_threshold,
    item.upstream_model,
    item.profile_adoption_status,
    item.supports_responses,
    item.supports_chat_completions,
    item.supports_embeddings,
    item.supports_image,
  ]);

  const update = <K extends keyof ModelConfigForm>(key: K, value: ModelConfigForm[K]) => {
    setForm((current) => ({ ...current, [key]: value }));
  };

  const applySuggestion = () => {
    if (!suggestion) {
      return;
    }
    setForm((current) => ({
      ...current,
      display_name: current.display_name || suggestion.name || suggestion.id || model,
      context_window: suggestion.context_window ? String(suggestion.context_window) : current.context_window,
      max_output_tokens: suggestion.max_output_tokens ? String(suggestion.max_output_tokens) : current.max_output_tokens,
      compact_history_item_threshold: current.compact_history_item_threshold || "20",
      supports_chat_completions: suggestion.supports_chat_completions ? "on" : "off",
      supports_embeddings: suggestion.supports_embeddings ? "on" : "off",
      profile_source: "go-llm-specs",
      profile_adoption_status: current.profile_adoption_status || "adopted",
    }));
    toast.success(t("models.specApplied"));
  };

  // The form takes the server's copy of the row rather than assuming its own,
  // which is why the write keeps an onSuccess of its own.
  const save = useWriteMutation({
    mutationFn: () => patchJSON(apiPaths.providerModel(item.channel_id, model), modelConfigPayload(form)),
    success: "models.saved",
    error: "models.saveFailed",
    onSuccess: (updated) => {
      setForm(modelConfigFormFromItem({ ...item, ...updated }));
      // The header badge and the channel-row chips read the model detail
      // query, not this card's local form, so refresh the reads after a save.
      refresh();
    },
  });

  // Re-detect this model's interfaces on this channel. The response also updates
  // the row's interfaces, which the detail read refetches.
  const detect = useWriteMutation({
    mutationFn: () =>
      postJSON(apiPaths.providerModelDetect, buildModelDetectPayload({ channelID: item.channel_id, model, overwrite: true })),
    success: (result) => t("channels.detectApplied", { count: formatCount(summarizeDetectResult(result).appliedCount) }),
    error: "channels.detectFailed",
    onSuccess: (result) => {
      setDetectResult(result);
      refresh();
    },
  });

  const detected = detectResult ? summarizeDetectResult(detectResult) : null;
  const detectedItem = detected?.items[0] || {};
  const detectedLabels = detectAppliedLabels(detectedItem);
  const skippedReason = typeof detectedItem.skipped_reason === "string" ? detectedItem.skipped_reason.trim() : "";

  return (
    <form
      className={CONFIG_CARD}
      onSubmit={(event) => {
        event.preventDefault();
        save.mutate();
      }}
    >
      <div className={CONFIG_HEAD}>
        <div className={ROW_NAME}>
          <strong className="truncate text-sm font-semibold text-foreground">{item.channel_id}</strong>
          <span className="truncate text-xs text-muted-foreground">{item.source || t("providers.providerFallback")}</span>
        </div>
        <div className="action-group flex flex-wrap items-center gap-2">
          <Button
            variant="default"
            size="icon"
            type="button"
            onClick={() => detect.mutate()}
            disabled={detect.isPending}
            title={detect.isPending ? t("channels.autoDetecting") : t("channels.detectReDetect")}
            aria-label={`${t("channels.detectReDetect")} ${item.channel_id}`}
          >
            {detect.isPending ? <span className={SPINNER} aria-hidden="true" /> : <ScanSearch size={16} aria-hidden="true" />}
          </Button>
          <Button variant="ghost" type="button" onClick={applySuggestion} disabled={!suggestion}>
            {t("models.applySpec")}
          </Button>
          <Button variant="primary" type="submit" disabled={save.isPending}>
            {save.isPending ? t("common.saving") : t("common.save")}
          </Button>
        </div>
      </div>
      <div className={`channel-interface-chips ${CHIP_ROW}`}>
        {interfaceChipsWithImage(item.interfaces, item.supports_image).map((chip) => (
          <InlineTag key={chip.key} tone={chip.tone}>
            {t(chip.labelKey)}
          </InlineTag>
        ))}
      </div>
      {detected ? (
        <div
          className="provider-model-detect-result grid gap-2 rounded-lg border border-border-subtle bg-input p-3"
          role="status"
          aria-live="polite"
        >
          <div className="provider-model-test-head flex min-w-0 flex-wrap items-center gap-2">
            <span className={`provider-model-test-title ${MUTED}`}>{t("channels.detectResultTitle")}</span>
            <InlineTag tone={detectedLabels.length ? "green" : "gold"}>
              {detectedLabels.length
                ? t("channels.detectApplied", { count: formatCount(detectedLabels.length) })
                : t("channels.interfaceUnknown")}
            </InlineTag>
            <span className="channel-detect-mode text-label leading-[1.4] text-faint">{t("channels.detectOverwrite")}</span>
          </div>
          {detectedLabels.length ? (
            <div className={`channel-interface-chips ${CHIP_ROW}`}>
              {detectedLabels.map((labelKey) => (
                <InlineTag key={labelKey} tone="green">
                  {t(labelKey)}
                </InlineTag>
              ))}
            </div>
          ) : null}
          {skippedReason ? (
            <p className={`channel-detect-skipped m-0 ${MUTED} [overflow-wrap:anywhere]`}>
              {t("channels.detectSkipped", { reason: skippedReason })}
            </p>
          ) : null}
        </div>
      ) : null}
      {suggestion ? (
        <div className="model-spec-summary grid min-w-0 gap-1 rounded-lg border border-brand-border bg-brand-soft p-3">
          <strong className="truncate text-sm font-semibold text-foreground">{suggestion.name || suggestion.id}</strong>
          <span className="text-xs leading-relaxed text-muted-foreground">
            {language === "zh-CN" ? suggestion.description_cn || suggestion.summary : suggestion.description || suggestion.summary}
          </span>
        </div>
      ) : null}
      <div className={CONFIG_FIELDS}>
        <label className={FIELD} htmlFor="model-display-name">
          <span className={LABEL}>{t("models.displayName")}</span>
          <Input id="model-display-name" value={form.display_name} onChange={(event) => update("display_name", event.target.value)} />
        </label>
        <label className={FIELD} htmlFor="model-upstream-model">
          <span className={LABEL}>{t("models.upstreamModel")}</span>
          <Input
            id="model-upstream-model"
            value={form.upstream_model}
            onChange={(event) => update("upstream_model", event.target.value)}
            placeholder={model}
          />
        </label>
        <label className={FIELD} htmlFor="model-context-window">
          <span className={LABEL}>{t("models.contextWindow")}</span>
          <Input
            id="model-context-window"
            type="number"
            min="0"
            value={form.context_window}
            onChange={(event) => update("context_window", event.target.value)}
          />
        </label>
        <label className={FIELD} htmlFor="model-max-output">
          <span className={LABEL}>{t("models.maxOutput")}</span>
          <Input
            id="model-max-output"
            type="number"
            min="0"
            value={form.max_output_tokens}
            onChange={(event) => update("max_output_tokens", event.target.value)}
          />
        </label>
        <label className={FIELD} htmlFor="model-compact-threshold">
          <span className={LABEL}>{t("models.compactThreshold")}</span>
          <Input
            id="model-compact-threshold"
            type="number"
            min="0"
            value={form.compact_history_item_threshold}
            onChange={(event) => update("compact_history_item_threshold", event.target.value)}
          />
        </label>
        <div className={FIELD}>
          <span className={LABEL}>{t("models.adoption")}</span>
          <Select value={form.profile_adoption_status} onValueChange={(next) => update("profile_adoption_status", next)}>
            <SelectTrigger aria-label={t("models.adoption")} className="w-full">
              <SelectValue placeholder={t("models.reportOnly")} />
            </SelectTrigger>
            <SelectContent>
              <SelectItem value="">{t("models.reportOnly")}</SelectItem>
              <SelectItem value="adopted">{t("models.adopted")}</SelectItem>
            </SelectContent>
          </Select>
        </div>
      </div>
      <div className={TOGGLES}>
        <label className="inline-flex cursor-pointer items-center gap-2 text-sm text-foreground">
          <input
            className="size-4 cursor-pointer accent-brand"
            type="checkbox"
            checked={form.enabled}
            onChange={(event) => update("enabled", event.target.checked)}
          />
          {t("overview.enabled")}
        </label>
      </div>
      <Button
        variant="ghost"
        type="button"
        className="channel-advanced-toggle justify-self-start"
        onClick={() => setAdvancedOpen((open) => !open)}
      >
        {advancedOpen ? t("providers.hideAdvanced") : t("channels.advancedOverrides")}
      </Button>
      {advancedOpen ? (
        <>
          <p className={`trace-subline m-0 ${MUTED}`}>{t("channels.advancedOverridesHint")}</p>
          <div className={TOGGLES}>
            <div className={ADVANCED_FIELD}>
              <span className={LABEL}>Responses</span>
              <Select value={form.supports_responses} onValueChange={(next) => update("supports_responses", next as CapabilityValue)}>
                <SelectTrigger aria-label="Responses" className="w-full">
                  <SelectValue placeholder={t("models.capabilityInherit")} />
                </SelectTrigger>
                <SelectContent>
                  <SelectItem value="">{t("models.capabilityInherit")}</SelectItem>
                  <SelectItem value="on">{t("models.capabilitySupported")}</SelectItem>
                  <SelectItem value="off">{t("models.capabilityUnsupported")}</SelectItem>
                </SelectContent>
              </Select>
            </div>
            <div className={ADVANCED_FIELD}>
              <span className={LABEL}>Chat Completions</span>
              <Select
                value={form.supports_chat_completions}
                onValueChange={(next) => update("supports_chat_completions", next as CapabilityValue)}
              >
                <SelectTrigger aria-label="Chat Completions" className="w-full">
                  <SelectValue placeholder={t("models.capabilityInherit")} />
                </SelectTrigger>
                <SelectContent>
                  <SelectItem value="">{t("models.capabilityInherit")}</SelectItem>
                  <SelectItem value="on">{t("models.capabilitySupported")}</SelectItem>
                  <SelectItem value="off">{t("models.capabilityUnsupported")}</SelectItem>
                </SelectContent>
              </Select>
            </div>
            <div className={ADVANCED_FIELD}>
              <span className={LABEL}>Embeddings</span>
              <Select value={form.supports_embeddings} onValueChange={(next) => update("supports_embeddings", next as CapabilityValue)}>
                <SelectTrigger aria-label="Embeddings" className="w-full">
                  <SelectValue placeholder={t("models.capabilityInherit")} />
                </SelectTrigger>
                <SelectContent>
                  <SelectItem value="">{t("models.capabilityInherit")}</SelectItem>
                  <SelectItem value="on">{t("models.capabilitySupported")}</SelectItem>
                  <SelectItem value="off">{t("models.capabilityUnsupported")}</SelectItem>
                </SelectContent>
              </Select>
            </div>
            <div className={ADVANCED_FIELD}>
              <span className={LABEL}>{t("models.imageInput")}</span>
              <Select value={form.supports_image} onValueChange={(next) => update("supports_image", next as CapabilityValue)}>
                <SelectTrigger aria-label={t("models.imageInput")} className="w-full">
                  <SelectValue placeholder={t("models.imageAuto")} />
                </SelectTrigger>
                <SelectContent>
                  <SelectItem value="">{t("models.imageAuto")}</SelectItem>
                  <SelectItem value="on">{t("models.capabilitySupported")}</SelectItem>
                  <SelectItem value="off">{t("models.capabilityUnsupported")}</SelectItem>
                </SelectContent>
              </Select>
            </div>
          </div>
        </>
      ) : null}
    </form>
  );
}

function modelConfigFormFromItem(item: Partial<ModelChannel>): ModelConfigForm {
  return {
    display_name: item.display_name || "",
    enabled: Boolean(item.enabled),
    supports_responses: capabilityFormValue(item.supports_responses),
    supports_chat_completions: capabilityFormValue(item.supports_chat_completions),
    supports_embeddings: capabilityFormValue(item.supports_embeddings),
    supports_image: capabilityFormValue(item.supports_image),
    context_window: item.context_window ? String(item.context_window) : "",
    max_output_tokens: item.max_output_tokens ? String(item.max_output_tokens) : "",
    compact_history_item_threshold: item.compact_history_item_threshold ? String(item.compact_history_item_threshold) : "",
    upstream_model: item.upstream_model || "",
    profile_source: item.profile_source || "manual",
    profile_adoption_status: item.profile_adoption_status || "",
  };
}

function modelConfigPayload(form: ModelConfigForm) {
  return {
    display_name: form.display_name,
    enabled: form.enabled,
    supports_responses: capabilityPayloadValue(form.supports_responses),
    supports_chat_completions: capabilityPayloadValue(form.supports_chat_completions),
    supports_embeddings: capabilityPayloadValue(form.supports_embeddings),
    supports_image: capabilityPayloadValue(form.supports_image),
    context_window: intOrZero(form.context_window),
    max_output_tokens: intOrZero(form.max_output_tokens),
    compact_history_item_threshold: intOrZero(form.compact_history_item_threshold),
    upstream_model: form.upstream_model,
    profile_source: form.profile_source || "manual",
    profile_adoption_status: form.profile_adoption_status,
  };
}

// The per-model capability columns are tri-state: unset means "inherit the
// channel-level capabilities", so the form keeps an explicit "inherit" option
// instead of defaulting an unset column to a boolean and pinning it on save.
function capabilityFormValue(value: unknown): CapabilityValue {
  if (value === true) {
    return "on";
  }
  if (value === false) {
    return "off";
  }
  return "";
}

function capabilityPayloadValue(value: CapabilityValue): boolean | null {
  if (value === "on") {
    return true;
  }
  if (value === "off") {
    return false;
  }
  return null;
}

function intOrZero(value: string | number): number {
  const parsed = Number.parseInt(String(value), 10);
  return Number.isFinite(parsed) && parsed > 0 ? parsed : 0;
}

function usageCoverageDetail(missing: number | undefined, t: Translate): string {
  const count = Number(missing || 0);
  return count > 0 ? t("providers.missingUsage", { count: formatCount(count) }) : "";
}
