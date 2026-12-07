import { ExternalLink, Home, ScanSearch } from "lucide-react";
import { useEffect, useState } from "react";
import { Link, useParams, useSearchParams } from "react-router-dom";
import { toast } from "sonner";
import { DetailMetaPill, InlineTag, type InlineTagTone } from "@/components/patterns/badges";
import { SingleUsageCharts } from "@/components/patterns/charts";
import { StatCard } from "@/components/patterns/display";
import { EmptyState } from "@/components/patterns/empty-state";
import { TabStrip, Tabs, TabsContent } from "@/components/patterns/tabbed-page";
import { WindowToggle } from "@/components/patterns/window-toggle";
import { Button } from "@/components/ui/button";
import { Card } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { useJSON } from "@/hooks/useJSON";
import { useRefresh } from "@/hooks/useRefresh";
import { apiPaths, apiURL, patchJSON, postJSON } from "@/lib/api";
import { type ModelDetail, type ModelFacts, type ModelListItem, modelDetailSchema, type UsageSummary } from "@/lib/api/schemas";
import { useI18n } from "@/lib/i18n";
import { buildModelDetectPayload, detectAppliedLabels, interfaceChipsOrUnknown, summarizeDetectResult } from "@/lib/interfaces";
import { modelCapabilityChips, modelContextWindow, modelDescription, modelMaxOutput, safeExternalURL } from "@/lib/modelFacts";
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

type Translate = (key: string, values?: Record<string, unknown>) => string;

type ModelChannel = NonNullable<ModelDetail["channels"]>[number] & {
  compact_history_item_threshold?: number;
  profile_adoption_status?: string;
  profile_source?: string;
  supports_embeddings?: boolean | null;
};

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
  const facts: ModelFacts | null = detail.data?.facts ?? null;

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
    setSearchParams(next);
  };

  return (
    <div className="shell shell-detail">
      <header className="topbar detail-topbar">
        <div className="detail-title-block">
          <div className="detail-heading-row">
            <h1>{modelItem?.display_name || model}</h1>
            <div className="trace-tag-group detail-tag-group">
              <InlineTag tone="accent">
                {t("models.availableChannels", { count: formatCount(detail.data?.available_channel_count || 0) })}
              </InlineTag>
              <InlineTag>{t("models.channels", { count: formatCount(modelItem?.channel_count ?? 0) })}</InlineTag>
            </div>
          </div>
          <div className="detail-meta-strip">
            <DetailMetaPill label={t("common.requests")} value={formatCount(summary?.request_count)} />
            <DetailMetaPill label={t("common.tokens")} value={formatCount(summary?.total_tokens)} />
            {summary?.missing_usage_request ? (
              <DetailMetaPill label={t("models.missingUsageShort")} value={formatCount(summary.missing_usage_request)} />
            ) : null}
            <DetailMetaPill label={t("common.failed")} value={formatCount(summary?.failed_request)} />
            <DetailMetaPill label={t("models.lastSeen")} value={formatDateTime(summary?.last_seen)} />
          </div>
        </div>
        <div className="topbar-meta detail-toolbar">
          <div className="detail-toolbar-actions">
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
          <TabsContent value="overview" className="page-body">
            <ModelFactsCard model={model} facts={facts} channels={channels} language={language} />

            <Card as="section">
              <div className="panel-head">
                <div>
                  <h2>{t("models.providerCoverage")}</h2>
                  <p className="trace-subline">{t("models.channelSupportHint")}</p>
                </div>
              </div>
              <div className="channel-model-table">
                {channels.length ? (
                  channels.map((channel) => (
                    <ModelChannelSupportRow key={channel.channel_id} item={channel} windowValue={windowValue} t={t} />
                  ))
                ) : (
                  <EmptyState title={t("models.noChannels")} detail={t("models.noChannelsDetail")} compact />
                )}
              </div>
            </Card>

            <Card as="section">
              <div className="panel-head">
                <div>
                  <h2>{t("models.codexConfig")}</h2>
                </div>
                {spec.data?.suggestion ? (
                  <InlineTag tone={spec.data.matched ? "green" : "accent"}>
                    {spec.data.matched ? t("models.specMatched") : t("models.specCandidate")}
                  </InlineTag>
                ) : null}
              </div>
              {spec.error ? <EmptyState title={t("models.specLoadError")} detail={spec.error} tone="danger" compact /> : null}
              <div className="model-config-grid">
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
            </Card>
          </TabsContent>

          <TabsContent value="usage" className="page-body">
            <Card as="section">
              <div className="panel-head">
                <div>
                  <h2>{t("models.usage")}</h2>
                </div>
              </div>
              <div className="hero-grid hero-grid-compact">
                <StatCard label={t("common.requests")} value={formatCount(summary?.request_count)} />
                <StatCard
                  label={t("common.errors")}
                  value={formatCount(summary?.failed_request)}
                  accent={summary?.failed_request ? "accent-red" : ""}
                />
                <StatCard
                  label={t("common.tokens")}
                  value={formatCount(summary?.total_tokens)}
                  detail={usageCoverageDetail(summary?.missing_usage_request, t)}
                />
                <StatCard
                  label={t("models.today")}
                  value={formatCount(modelItem?.today?.total_tokens)}
                  detail={usageCoverageDetail(modelItem?.today?.missing_usage_request, t)}
                />
                <StatCard
                  label={t("overview.rpm")}
                  value={formatCount(summary?.current_rpm ?? 0)}
                  detail={t("overview.rateAvgDetail", { avg: formatRateAvg(summary?.avg_rpm ?? 0) })}
                />
                <StatCard
                  label={t("overview.tpm")}
                  value={formatCount(summary?.current_tpm ?? 0)}
                  detail={t("overview.rateAvgDetail", { avg: formatRateAvg(summary?.avg_tpm ?? 0) })}
                />
              </div>
            </Card>

            <Card as="section">
              <div className="panel-head">
                <div>
                  <h2>{t("models.requestsTokens")}</h2>
                </div>
              </div>
              <SingleUsageCharts items={trends} />
            </Card>

            <Card as="section">
              <div className="panel-head">
                <div>
                  <h2>{t("models.channelUsage")}</h2>
                </div>
              </div>
              <div className="channel-model-table">
                {channels.length ? (
                  channels.map((channel) => <ModelChannelRow key={channel.channel_id} item={channel} windowValue={windowValue} t={t} />)
                ) : (
                  <EmptyState title={t("models.noChannels")} detail={t("models.noChannelsDetail")} compact />
                )}
              </div>
            </Card>
          </TabsContent>
        </Tabs>
      ) : null}
    </div>
  );
}

function ModelFactsCard({
  model,
  facts,
  channels,
  language,
}: {
  model: string;
  facts: ModelFacts | null;
  channels: ModelChannel[];
  language: string;
}) {
  const { t } = useI18n();
  const description = modelDescription(facts, language);
  const contextWindow = modelContextWindow(facts, channels);
  const maxOutput = modelMaxOutput(facts, channels);
  const capabilities = modelCapabilityChips(facts, t);
  const officialURL = safeExternalURL(facts?.official_url);
  const modelCardURL = safeExternalURL(facts?.model_card_url);
  return (
    <Card as="section">
      <div className="panel-head">
        <div>
          <h2>{t("models.factsTitle")}</h2>
        </div>
        {facts ? (
          <InlineTag tone="green">{t("models.factsMatched")}</InlineTag>
        ) : (
          <InlineTag tone="gold">{t("models.factsUnmatched")}</InlineTag>
        )}
      </div>
      <div className="model-facts-head">
        <div className="model-facts-identity">
          {facts ? <p className="eyebrow">{facts.provider}</p> : null}
          <code title={model}>{model}</code>
          {facts?.id && facts.id !== model ? <span className="trace-subline">{t("models.factsCanonical", { id: facts.id })}</span> : null}
        </div>
        <div className="model-facts-links">
          {officialURL ? (
            <a className="model-facts-link" href={officialURL} target="_blank" rel="noreferrer">
              <ExternalLink size={13} aria-hidden="true" />
              {t("models.squareOfficial")}
            </a>
          ) : null}
          {modelCardURL ? (
            <a className="model-facts-link" href={modelCardURL} target="_blank" rel="noreferrer">
              <ExternalLink size={13} aria-hidden="true" />
              {t("models.squareModelCard")}
            </a>
          ) : null}
        </div>
      </div>
      <p className={description ? "model-facts-description" : "model-facts-description model-facts-description-empty"}>
        {description || t("models.factsNoDescription")}
      </p>
      <div className="model-facts-metrics">
        <DetailMetaPill
          label={t("models.squareContext")}
          value={contextWindow ? formatTokenCount(contextWindow) : t("models.squareUnknown")}
        />
        <DetailMetaPill label={t("models.squareMaxOutput")} value={maxOutput ? formatTokenCount(maxOutput) : t("models.squareUnknown")} />
        {facts?.family ? <DetailMetaPill label={t("models.factsFamily")} value={facts.family} /> : null}
        {facts?.series && facts.series.toLowerCase() !== String(facts.family || "").toLowerCase() ? (
          <DetailMetaPill label={t("models.factsSeries")} value={facts.series} />
        ) : null}
      </div>
      {capabilities.length ? (
        <div className="model-facts-chips">
          {capabilities.map((chip: string) => (
            <InlineTag key={chip} tone="default">
              {chip}
            </InlineTag>
          ))}
        </div>
      ) : null}
      {facts?.tags?.length ? (
        <div className="model-facts-tags">
          {facts.tags.slice(0, 16).map((tag) => (
            <span key={tag}>{tag}</span>
          ))}
        </div>
      ) : null}
      {!facts ? <p className="trace-subline">{t("models.factsUnmatchedDetail")}</p> : null}
    </Card>
  );
}

function ModelChannelSupportRow({ item, windowValue, t }: { item: ModelChannel; windowValue: string; t: Translate }) {
  const supportState = channelSupportState(item, t);
  return (
    <Link className="channel-model-row model-support-row" to={buildProviderLink(item.channel_id, windowValue)}>
      <div>
        <strong>{item.channel_name || item.channel_id}</strong>
        <span>
          {item.channel_id}
          {item.source ? ` ${item.source}` : ""}
        </span>
      </div>
      <InlineTag tone={supportState.tone}>{supportState.label}</InlineTag>
      <span className="channel-interface-chips-compact">
        {interfaceChipsOrUnknown(item.interfaces)
          .map((chip) => t(chip.labelKey))
          .join(" · ")}
      </span>
      <span title={item.upstream_model || ""}>{item.upstream_model || item.model}</span>
      <span>{item.context_window ? formatTokenCount(item.context_window) : t("models.squareUnknown")}</span>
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
      return item.available
        ? { label: t("models.squareAvailable"), tone: "green" }
        : { label: t("models.squareUnavailable"), tone: "default" };
  }
}

function ModelChannelRow({ item, windowValue, t }: { item: ModelChannel; windowValue: string; t: Translate }) {
  const supportState = channelSupportState(item, t);
  const summary = item.summary;
  return (
    <Link className="channel-model-row" to={buildProviderLink(item.channel_id, windowValue)}>
      <div>
        <strong>{item.channel_id}</strong>
        <span>{item.source || "unknown"}</span>
      </div>
      <InlineTag tone={supportState.tone}>{supportState.label}</InlineTag>
      <span className="channel-interface-chips-compact">
        {interfaceChipsOrUnknown(item.interfaces)
          .map((chip) => t(chip.labelKey))
          .join(" · ")}
      </span>
      <span>{t("models.reqShort", { count: formatCount(summary?.request_count) })}</span>
      <span>{t("models.errShort", { count: formatCount(summary?.failed_request) })}</span>
      <span>
        {t("models.tokShort", { count: formatCount(summary?.total_tokens) })}
        {summary?.missing_usage_request ? ` · ${usageCoverageDetail(summary?.missing_usage_request, t)}` : ""}
      </span>
      <span>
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
    onSuccess: (updated) => setForm(modelConfigFormFromItem({ ...item, ...updated })),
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
      className="model-config-card"
      onSubmit={(event) => {
        event.preventDefault();
        save.mutate();
      }}
    >
      <div className="model-config-card-head">
        <div>
          <strong>{item.channel_id}</strong>
          <span>{item.source || t("providers.providerFallback")}</span>
        </div>
        <div className="action-group">
          <Button
            variant="default"
            size="icon"
            type="button"
            onClick={() => detect.mutate()}
            disabled={detect.isPending}
            title={detect.isPending ? t("channels.autoDetecting") : t("channels.detectReDetect")}
            aria-label={`${t("channels.detectReDetect")} ${item.channel_id}`}
          >
            {detect.isPending ? (
              <span className="provider-model-test-spinner" aria-hidden="true" />
            ) : (
              <ScanSearch size={16} aria-hidden="true" />
            )}
          </Button>
          <Button variant="ghost" type="button" onClick={applySuggestion} disabled={!suggestion}>
            {t("models.applySpec")}
          </Button>
          <Button variant="primary" type="submit" disabled={save.isPending}>
            {save.isPending ? t("common.saving") : t("common.save")}
          </Button>
        </div>
      </div>
      <div className="channel-interface-chips">
        {interfaceChipsOrUnknown(item.interfaces).map((chip) => (
          <InlineTag key={chip.key} tone={chip.tone}>
            {t(chip.labelKey)}
          </InlineTag>
        ))}
      </div>
      {detected ? (
        <div className="provider-model-detect-result" role="status" aria-live="polite">
          <div className="provider-model-test-head">
            <span className="provider-model-test-title">{t("channels.detectResultTitle")}</span>
            <InlineTag tone={detectedLabels.length ? "green" : "gold"}>
              {detectedLabels.length
                ? t("channels.detectApplied", { count: formatCount(detectedLabels.length) })
                : t("channels.interfaceUnknown")}
            </InlineTag>
            <span className="channel-detect-mode">{t("channels.detectOverwrite")}</span>
          </div>
          {detectedLabels.length ? (
            <div className="channel-interface-chips">
              {detectedLabels.map((labelKey) => (
                <InlineTag key={labelKey} tone="green">
                  {t(labelKey)}
                </InlineTag>
              ))}
            </div>
          ) : null}
          {skippedReason ? <p className="channel-detect-skipped">{t("channels.detectSkipped", { reason: skippedReason })}</p> : null}
        </div>
      ) : null}
      {suggestion ? (
        <div className="model-spec-summary">
          <strong>{suggestion.name || suggestion.id}</strong>
          <span>
            {language === "zh-CN" ? suggestion.description_cn || suggestion.summary : suggestion.description || suggestion.summary}
          </span>
        </div>
      ) : null}
      <div className="model-config-fields">
        <label htmlFor="model-display-name">
          <span>{t("models.displayName")}</span>
          <Input id="model-display-name" value={form.display_name} onChange={(event) => update("display_name", event.target.value)} />
        </label>
        <label htmlFor="model-upstream-model">
          <span>{t("models.upstreamModel")}</span>
          <Input
            id="model-upstream-model"
            value={form.upstream_model}
            onChange={(event) => update("upstream_model", event.target.value)}
            placeholder={model}
          />
        </label>
        <label htmlFor="model-context-window">
          <span>{t("models.contextWindow")}</span>
          <Input
            id="model-context-window"
            type="number"
            min="0"
            value={form.context_window}
            onChange={(event) => update("context_window", event.target.value)}
          />
        </label>
        <label htmlFor="model-max-output">
          <span>{t("models.maxOutput")}</span>
          <Input
            id="model-max-output"
            type="number"
            min="0"
            value={form.max_output_tokens}
            onChange={(event) => update("max_output_tokens", event.target.value)}
          />
        </label>
        <label htmlFor="model-compact-threshold">
          <span>{t("models.compactThreshold")}</span>
          <Input
            id="model-compact-threshold"
            type="number"
            min="0"
            value={form.compact_history_item_threshold}
            onChange={(event) => update("compact_history_item_threshold", event.target.value)}
          />
        </label>
        <div>
          <span>{t("models.adoption")}</span>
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
      <div className="model-capability-toggles">
        <label>
          <input type="checkbox" checked={form.enabled} onChange={(event) => update("enabled", event.target.checked)} />
          {t("overview.enabled")}
        </label>
      </div>
      <Button variant="ghost" type="button" className="channel-advanced-toggle" onClick={() => setAdvancedOpen((open) => !open)}>
        {advancedOpen ? t("providers.hideAdvanced") : t("channels.advancedOverrides")}
      </Button>
      {advancedOpen ? (
        <>
          <p className="trace-subline">{t("channels.advancedOverridesHint")}</p>
          <div className="model-capability-toggles">
            <div>
              <span>Responses</span>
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
            <div>
              <span>Chat Completions</span>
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
            <div>
              <span>Embeddings</span>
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
