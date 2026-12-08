import React, { useEffect, useId, useMemo, useState } from "react";
import { Link, useParams, useSearchParams } from "react-router-dom";
import { ArrowLeft, ChevronDown, ExternalLink } from "lucide-react";
import { toast } from "sonner";
import { Badge } from "../components/ui/badge";
import { Button } from "../components/ui/button";
import { DataTable } from "../components/ui/data-table";
import { FormField } from "../components/ui/form-field";
import { Input } from "../components/ui/input";
import { MetricTile } from "../components/ui/metric-tile";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "../components/ui/select";
import { Skeleton } from "../components/ui/skeleton";
import { ErrorRegion } from "../components/ui/states";
import { Switch } from "../components/ui/switch";
import { Panel } from "../components/ui/surface";
import { DetectIcon } from "../components/common/Badges";
import { SingleUsageCharts } from "../components/common/Charts";
import { EmptyState } from "../components/common/EmptyState";
import { PageHeader } from "../components/common/PageHeader";
import { TabStrip, Tabs, TabsContent, WindowToggle } from "../components/common/Tabs";
import { useJSON } from "../hooks/useJSON";
import { useRefresh } from "../hooks/useRefresh";
import { apiPaths, apiURL, patchJSON, postJSON } from "../lib/api";
import { useI18n } from "../lib/i18n";
import { useWriteMutation } from "../lib/mutations";
import { cn } from "../lib/utils";
import {
  buildModelDetectPayload,
  detectAppliedLabels,
  interfaceChipsOrUnknown,
  summarizeDetectResult,
} from "../lib/interfaces";
import {
  channelAvailability,
  modelBehaviorChips,
  modelContextWindow,
  modelDescription,
  modelDisplayName,
  modelFactsLinks,
  modelMaxOutput,
  modelModalityChips,
  modelVendorLabel,
} from "../lib/modelFacts";
import { ModelAliasesPanel } from "./RoutingPage";
import {
  buildProviderLink,
  formatCount,
  formatRateAvg,
  formatTokenCount,
  normalizeAnalyticsWindow,
  setOrDeleteParam,
} from "../lib/monitor";

/**
 * The per-model detail page.
 *
 * Overview is the model's identity and its reach: the catalogue facts, the
 * channels that can actually serve it (and why the others cannot), and the
 * write surface that makes a channel serve it correctly. Usage is the windowed
 * traffic view. Both live on one address so a card click keeps its model.
 */
export function ModelDetailPage() {
  const { model = "" } = useParams();
  const { language, t } = useI18n();
  const refresh = useRefresh();
  const [searchParams, setSearchParams] = useSearchParams();
  const windowValue = normalizeAnalyticsWindow(searchParams.get("window"));
  const tab = searchParams.get("tab") === "usage" ? "usage" : "overview";
  const params = new URLSearchParams();
  params.set("window", windowValue);
  const detail = useJSON(apiURL(apiPaths.model(model), params), [model, windowValue]);
  const spec = useJSON(apiPaths.modelSpecLookup(model), [model]);
  const modelItem = detail.data?.model || {};
  const summary = modelItem.summary || {};
  const trends = detail.data?.trends || [];
  const channels = detail.data?.channels || [];
  const facts = detail.data?.facts || null;
  const availableChannelCount = Number(detail.data?.available_channel_count || 0);
  const channelCount = Number(modelItem.channel_count || 0);
  const title = modelDisplayName({ model, display_name: modelItem.display_name }, facts);
  const suggestion = spec.data?.suggestion || null;

  const setWindow = (nextWindow) => {
    const next = new URLSearchParams(searchParams);
    setOrDeleteParam(next, "window", nextWindow === "today" ? "" : nextWindow);
    setSearchParams(next);
  };
  const setTab = (nextTab) => {
    const next = new URLSearchParams(searchParams);
    if (nextTab === "overview") {
      next.delete("tab");
    } else {
      next.set("tab", nextTab);
    }
    setSearchParams(next);
  };

  return (
    <div className="w-full px-[var(--page-pad-x)] pb-10">
      <PageHeader
        title={title}
        actions={
          <>
            <Button asChild variant="ghost" size="sm">
              <Link to="/models" aria-label={t("models.back")}>
                <ArrowLeft size={14} aria-hidden="true" />
                {t("models.back")}
              </Link>
            </Button>
            <WindowToggle value={windowValue} onChange={setWindow} label={t("models.window")} />
          </>
        }
      />

      {detail.error ? (
        <ErrorRegion
          title={t("models.detailLoadError")}
          detail={detail.error}
          onRetry={refresh}
          retryLabel={t("models.retry")}
        />
      ) : detail.loading && !detail.data ? (
        <DetailSkeleton />
      ) : detail.data ? (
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
          <TabsContent value="overview" className="flex flex-col gap-4">
            <FactsPanel model={model} facts={facts} channels={channels} language={language} vendor={modelVendorLabel({ channels }, facts)} />
            <ChannelPanel
              channels={channels}
              model={model}
              suggestion={suggestion}
              specError={spec.error}
              language={language}
              windowValue={windowValue}
              availableChannelCount={availableChannelCount}
              channelCount={channelCount}
            />
            <Panel header={t("models.aliasesTitle")}>
              <p className="mb-3 text-xs text-faint">{t("models.aliasesHint")}</p>
              <ModelAliasesPanel />
            </Panel>
          </TabsContent>
          <TabsContent value="usage" className="flex flex-col gap-4">
            <UsageStats summary={summary} today={modelItem.today || {}} />
            <Panel header={t("models.requestsTokens")}>
              <SingleUsageCharts items={trends} />
            </Panel>
            <ChannelUsagePanel channels={channels} />
          </TabsContent>
        </Tabs>
      ) : null}
    </div>
  );
}

/**
 * The catalogue facts card: what the static model registry knows about this
 * name. An unmatched model is not an error - it is a model the registry has no
 * record of - so the card explains that instead of showing empty fields.
 */
function FactsPanel({ model, facts, channels, language, vendor }) {
  const { t } = useI18n();
  const description = modelDescription(facts, language);
  const contextWindow = modelContextWindow(facts, channels);
  const maxOutput = modelMaxOutput(facts, channels);
  const modalities = modelModalityChips(facts, t);
  const capabilities = modelBehaviorChips(facts, t);
  const links = modelFactsLinks(facts);
  const family = String(facts?.family || "").trim();
  const series = String(facts?.series || "").trim();
  return (
    <Panel
      header={t("models.factsTitle")}
      actions={
        facts ? (
          <Badge tone="success">{t("models.factsMatched")}</Badge>
        ) : (
          <Badge tone="warning">{t("models.factsUnmatched")}</Badge>
        )
      }
    >
      <div className="flex flex-col gap-4">
        <div className="flex flex-wrap items-start justify-between gap-3">
          <div className="min-w-0">
            <span className="block truncate text-label font-semibold tracking-[0.08em] text-faint uppercase">
              {vendor || facts?.developer || t("models.squareConfigured")}
            </span>
            <code className="mt-1 block truncate font-mono text-sm text-foreground">{model}</code>
            {facts?.id && facts.id !== model ? (
              <span className="mt-1 block truncate text-xs text-faint">
                {t("models.factsCanonical", { id: facts.id })}
              </span>
            ) : null}
          </div>
          {links.official || links.modelCard ? (
            <div className="flex flex-wrap items-center gap-3">
              {links.official ? <ExternalLinkItem href={links.official} label={t("models.squareOfficial")} /> : null}
              {links.modelCard ? <ExternalLinkItem href={links.modelCard} label={t("models.squareModelCard")} /> : null}
            </div>
          ) : null}
        </div>

        {description ? (
          <p className="max-w-4xl text-sm text-muted-foreground">{description}</p>
        ) : facts ? (
          <p className="text-xs text-faint">{t("models.factsNoDescription")}</p>
        ) : (
          <p className="text-xs text-faint">{t("models.factsUnmatchedDetail")}</p>
        )}

        <dl className="grid grid-cols-2 gap-3 border-t border-border-subtle pt-3 sm:grid-cols-4">
          <FactCell
            label={t("models.squareContext")}
            value={contextWindow ? formatTokenCount(contextWindow) : t("models.squareUnknown")}
          />
          <FactCell
            label={t("models.squareMaxOutput")}
            value={maxOutput ? formatTokenCount(maxOutput) : t("models.squareUnknown")}
          />
          {family ? <FactCell label={t("models.factsFamily")} value={family} /> : null}
          {series && series.toLowerCase() !== family.toLowerCase() ? (
            <FactCell label={t("models.factsSeries")} value={series} />
          ) : null}
        </dl>

        <ChipGroup label={t("models.factsModalities")} chips={modalities} tone="accent" />
        <ChipGroup label={t("models.factsCapabilities")} chips={capabilities} />
        <ChipGroup label={t("models.factsTags")} chips={(facts?.tags || []).slice(0, 16)} mono />
        <ChipGroup label={t("models.factsAliases")} chips={(facts?.aliases || []).slice(0, 12)} mono />
      </div>
    </Panel>
  );
}

function ExternalLinkItem({ href, label }) {
  return (
    <a
      className="flex items-center gap-1 rounded-sm text-xs text-brand outline-none hover:underline focus-visible:ring-2 focus-visible:ring-ring"
      href={href}
      target="_blank"
      rel="noreferrer"
    >
      <ExternalLink size={12} aria-hidden="true" />
      {label}
    </a>
  );
}

function FactCell({ label, value }) {
  return (
    <div className="min-w-0">
      <dt className="text-label font-semibold tracking-[0.08em] text-faint uppercase">{label}</dt>
      <dd className="truncate text-sm tabular-nums text-foreground">{value}</dd>
    </div>
  );
}

function ChipGroup({ label, chips, mono = false, tone = "default" }) {
  if (!chips?.length) {
    return null;
  }
  return (
    <div className="flex flex-col gap-2">
      <span className="text-label font-semibold tracking-[0.08em] text-faint uppercase">{label}</span>
      <div className="flex flex-wrap gap-1">
        {chips.map((chip) => (
          <Badge key={chip} tone={tone} className={mono ? "font-mono" : undefined}>
            {chip}
          </Badge>
        ))}
      </div>
    </div>
  );
}

/**
 * The channels that declare this model. Each row states whether the channel can
 * serve it right now and, when it cannot, the reason - the same reason the
 * square card's count is derived from. The row expands into the per-model write
 * surface, because the fix for "cannot serve" is almost always a setting on this
 * exact channel-model pair.
 */
function ChannelPanel({ channels, model, suggestion, specError, language, windowValue, availableChannelCount, channelCount }) {
  const { t } = useI18n();
  return (
    <Panel
      header={t("models.channelAvailabilityTitle")}
      actions={
        <>
          <Badge tone={availableChannelCount > 0 ? "success" : "default"} dot>
            {t("models.availableChannels", { count: formatCount(availableChannelCount) })}
          </Badge>
          <Badge>{t("models.channels", { count: formatCount(channelCount) })}</Badge>
        </>
      }
      flush
    >
      {specError ? <p className="px-4 pt-3 text-xs text-danger">{t("models.specLoadError")}</p> : null}
      {channels.length ? (
        <ul className="mt-1 divide-y divide-border-subtle">
          {channels.map((channel) => (
            <ChannelRow
              key={channel.channel_id}
              item={channel}
              model={model}
              suggestion={suggestion}
              language={language}
              windowValue={windowValue}
            />
          ))}
        </ul>
      ) : (
        <EmptyState title={t("models.noChannels")} detail={t("models.channelAvailabilityEmpty")} compact />
      )}
    </Panel>
  );
}

function ChannelRow({ item, model, suggestion, language, windowValue }) {
  const { t } = useI18n();
  const [open, setOpen] = useState(false);
  const configId = useId();
  const status = channelAvailability(item);
  const interfaces = interfaceChipsOrUnknown(item.interfaces);
  const upstreamModel = String(item.upstream_model || "").trim();
  return (
    <li className="flex min-w-0 flex-col">
      <div className="flex flex-wrap items-center gap-x-3 gap-y-2 px-4 py-2">
        <div className="min-w-0 flex-1">
          <Link
            to={buildProviderLink(item.channel_id, windowValue)}
            className="block truncate rounded-sm text-sm font-medium text-foreground outline-none hover:underline focus-visible:ring-2 focus-visible:ring-ring"
          >
            {item.channel_name || item.channel_id}
          </Link>
          <span className="flex min-w-0 items-center gap-2 text-xs text-faint">
            <span className="truncate font-mono">{item.channel_id}</span>
            {upstreamModel && upstreamModel !== model ? <span className="truncate">→ {upstreamModel}</span> : null}
          </span>
        </div>
        <div className="flex min-w-0 flex-wrap items-center gap-2">
          <Badge tone={status.available ? "success" : "default"} dot>
            {status.available ? t("models.squareAvailable") : t("models.squareUnavailable")}
          </Badge>
          {interfaces.map((chip) => (
            <Badge key={chip.key} tone={chip.active ? "accent" : "default"}>
              {t(chip.labelKey)}
            </Badge>
          ))}
        </div>
        {status.reasonKey ? <span className="text-xs text-warning">{t(status.reasonKey)}</span> : null}
        <Button
          variant="ghost"
          size="sm"
          type="button"
          onClick={() => setOpen((value) => !value)}
          aria-expanded={open}
          aria-controls={open ? configId : undefined}
        >
          {t("models.configure")}
          <ChevronDown size={13} aria-hidden="true" className={cn(open && "rotate-180")} />
        </Button>
      </div>
      {open ? (
        <ModelChannelConfig
          id={configId}
          item={item}
          model={model}
          suggestion={suggestion}
          language={language}
        />
      ) : null}
    </li>
  );
}

const CAPABILITY_OVERRIDES = [
  { key: "supports_responses", label: "Responses" },
  { key: "supports_chat_completions", label: "Chat Completions" },
  { key: "supports_embeddings", label: "Embeddings" },
];

/**
 * The per-model settings for one channel-model pair.
 *
 * The form takes the server's copy of the row rather than assuming its own,
 * which is why every write keeps the response as the new draft. Save writes
 * through the configuration transaction; the capability overrides are tri-state
 * (unset means "inherit the channel") and stay behind a disclosure because they
 * exist to correct a bad detection, not to be filled in on every visit.
 */
function ModelChannelConfig({ id, item, model, suggestion, language }) {
  const { t } = useI18n();
  const refresh = useRefresh();
  const [form, setForm] = useState(() => modelConfigFormFromItem(item));
  const [advancedOpen, setAdvancedOpen] = useState(false);
  const [detectResult, setDetectResult] = useState(null);

  useEffect(() => {
    setForm(modelConfigFormFromItem(item));
  }, [
    item.channel_id,
    item.enabled,
    item.context_window,
    item.max_output_tokens,
    item.compact_history_item_threshold,
    item.upstream_model,
    item.display_name,
    item.profile_adoption_status,
    item.supports_responses,
    item.supports_chat_completions,
    item.supports_embeddings,
  ]);

  const update = (key, value) => {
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
      id={id}
      className="flex flex-col gap-3 border-t border-border-subtle bg-secondary/40 px-4 py-3"
      onSubmit={(event) => {
        event.preventDefault();
        save.mutate();
      }}
    >
      <div className="flex flex-wrap items-center justify-between gap-2">
        <p className="min-w-0 text-xs text-faint">{t("models.configHint")}</p>
        <div className="flex flex-wrap items-center gap-2">
          <Button
            variant="ghost"
            size="sm"
            type="button"
            onClick={() => detect.mutate()}
            disabled={detect.isPending}
            aria-label={`${t("channels.detectReDetect")} ${item.channel_id}`}
          >
            <DetectIcon />
            {t("channels.detectReDetect")}
          </Button>
          <Button variant="ghost" size="sm" type="button" onClick={applySuggestion} disabled={!suggestion}>
            {t("models.applySpec")}
          </Button>
          <Button variant="primary" size="sm" type="submit" disabled={save.isPending}>
            {save.isPending ? t("common.saving") : t("common.save")}
          </Button>
        </div>
      </div>

      {suggestion ? (
        <p className="text-xs text-muted-foreground">
          <strong className="font-medium text-foreground">{suggestion.name || suggestion.id}</strong>
          {" · "}
          {language === "zh-CN" ? suggestion.description_cn || suggestion.summary : suggestion.description || suggestion.summary}
        </p>
      ) : null}

      <div className="grid grid-cols-1 gap-3 sm:grid-cols-2 xl:grid-cols-3">
        <FormField label={t("models.displayName")}>
          <Input value={form.display_name} onChange={(event) => update("display_name", event.target.value)} />
        </FormField>
        <FormField label={t("models.upstreamModel")}>
          <Input
            value={form.upstream_model}
            onChange={(event) => update("upstream_model", event.target.value)}
            placeholder={model}
          />
        </FormField>
        <FormField label={t("models.contextWindow")}>
          <Input
            type="number"
            min="0"
            value={form.context_window}
            onChange={(event) => update("context_window", event.target.value)}
          />
        </FormField>
        <FormField label={t("models.maxOutput")}>
          <Input
            type="number"
            min="0"
            value={form.max_output_tokens}
            onChange={(event) => update("max_output_tokens", event.target.value)}
          />
        </FormField>
        <FormField label={t("models.compactThreshold")}>
          <Input
            type="number"
            min="0"
            value={form.compact_history_item_threshold}
            onChange={(event) => update("compact_history_item_threshold", event.target.value)}
          />
        </FormField>
        <FormField label={t("models.adoption")}>
          {(field) => (
            <Select value={form.profile_adoption_status} onValueChange={(next) => update("profile_adoption_status", next)}>
              <SelectTrigger {...field} className="w-full">
                <SelectValue placeholder={t("models.reportOnly")} />
              </SelectTrigger>
              <SelectContent>
                <SelectItem value="">{t("models.reportOnly")}</SelectItem>
                <SelectItem value="adopted">{t("models.adopted")}</SelectItem>
              </SelectContent>
            </Select>
          )}
        </FormField>
      </div>

      <div className="flex items-center gap-2">
        <Switch
          id={`${id}-enabled`}
          checked={form.enabled}
          onCheckedChange={(checked) => update("enabled", checked)}
          aria-label={`${item.channel_id} ${t("common.enabled")}`}
        />
        <label htmlFor={`${id}-enabled`} className="text-xs text-muted-foreground">
          {t("common.enabled")}
        </label>
      </div>

      <Button
        variant="ghost"
        size="sm"
        type="button"
        className="self-start"
        onClick={() => setAdvancedOpen((open) => !open)}
        aria-expanded={advancedOpen}
      >
        {advancedOpen ? t("providers.hideAdvanced") : t("channels.advancedOverrides")}
        <ChevronDown size={13} aria-hidden="true" className={cn(advancedOpen && "rotate-180")} />
      </Button>
      {advancedOpen ? (
        <div className="flex flex-col gap-2">
          <p className="text-xs text-faint">{t("channels.advancedOverridesHint")}</p>
          <div className="grid grid-cols-1 gap-3 sm:grid-cols-3">
            {CAPABILITY_OVERRIDES.map((override) => (
              <FormField key={override.key} label={override.label}>
                {(field) => (
                  <Select value={form[override.key]} onValueChange={(next) => update(override.key, next)}>
                    <SelectTrigger {...field} className="w-full">
                      <SelectValue placeholder={t("models.capabilityInherit")} />
                    </SelectTrigger>
                    <SelectContent>
                      <SelectItem value="">{t("models.capabilityInherit")}</SelectItem>
                      <SelectItem value="on">{t("models.capabilitySupported")}</SelectItem>
                      <SelectItem value="off">{t("models.capabilityUnsupported")}</SelectItem>
                    </SelectContent>
                  </Select>
                )}
              </FormField>
            ))}
          </div>
        </div>
      ) : null}

      {detected ? (
        <div role="status" aria-live="polite" className="flex flex-col gap-2 rounded-md border border-border-subtle bg-card px-3 py-2">
          <div className="flex flex-wrap items-center gap-2">
            <span className="text-xs font-medium text-foreground">{t("channels.detectResultTitle")}</span>
            <Badge tone={detectedLabels.length ? "success" : "warning"}>
              {detectedLabels.length
                ? t("channels.detectApplied", { count: formatCount(detectedLabels.length) })
                : t("channels.interfaceUnknown")}
            </Badge>
            <span className="text-xs text-faint">{t("channels.detectOverwrite")}</span>
          </div>
          {detectedLabels.length ? (
            <div className="flex flex-wrap gap-1">
              {detectedLabels.map((labelKey) => (
                <Badge key={labelKey} tone="success">
                  {t(labelKey)}
                </Badge>
              ))}
            </div>
          ) : null}
          {skippedReason ? <p className="text-xs text-warning">{t("channels.detectSkipped", { reason: skippedReason })}</p> : null}
        </div>
      ) : null}
    </form>
  );
}

function UsageStats({ summary, today }) {
  const { t } = useI18n();
  const missing = Number(summary.missing_usage_request || 0);
  const failed = Number(summary.failed_request || 0);
  const hasTraffic = Number(summary.request_count || 0) > 0;
  return (
    <section className="flex flex-col gap-2" aria-label={t("models.usage")}>
      <div className="grid grid-cols-2 gap-3 lg:grid-cols-3 xl:grid-cols-6">
        <MetricTile label={t("common.requests")} value={formatCount(summary.request_count ?? 0)} />
        <MetricTile label={t("common.failed")} value={formatCount(failed)} tone={failed > 0 ? "danger" : "default"} />
        <MetricTile
          label={t("common.tokens")}
          value={formatCount(summary.total_tokens ?? 0)}
          detail={missing > 0 ? t("providers.missingUsage", { count: formatCount(missing) }) : undefined}
        />
        <MetricTile label={t("models.today")} value={formatCount(today.total_tokens ?? 0)} />
        <MetricTile
          label={t("models.rpm")}
          value={formatCount(summary.current_rpm ?? 0)}
          detail={t("models.rateAvg", { avg: formatRateAvg(summary.avg_rpm ?? 0) })}
        />
        <MetricTile
          label={t("models.tpm")}
          value={formatCount(summary.current_tpm ?? 0)}
          detail={t("models.rateAvg", { avg: formatRateAvg(summary.avg_tpm ?? 0) })}
        />
      </div>
      {hasTraffic ? null : <p className="text-xs text-faint">{t("models.noTrafficWindow")}</p>}
    </section>
  );
}

function ChannelUsagePanel({ channels }) {
  const { t } = useI18n();
  const columns = useMemo(
    () => [
      {
        id: "channel",
        width: "minmax(120px,1.4fr)",
        header: t("models.channelAvailabilityTitle"),
        cell: (item) => (
          <span className="flex min-w-0 items-baseline gap-2">
            <strong className="truncate font-medium text-foreground">{item.channel_name || item.channel_id}</strong>
            <span className="truncate font-mono text-xs text-faint">{item.channel_id}</span>
          </span>
        ),
      },
      {
        id: "status",
        width: "110px",
        header: t("common.status"),
        cell: (item) => {
          const status = channelAvailability(item);
          return (
            <Badge tone={status.available ? "success" : "default"} dot>
              {status.available ? t("models.squareAvailable") : t("models.squareUnavailable")}
            </Badge>
          );
        },
      },
      {
        id: "requests",
        width: "90px",
        align: "right",
        header: t("common.requests"),
        cell: (item) => <span className="tabular-nums">{formatCount(item.summary?.request_count ?? 0)}</span>,
      },
      {
        id: "errors",
        width: "80px",
        align: "right",
        header: t("common.errors"),
        cell: (item) => {
          const failed = Number(item.summary?.failed_request || 0);
          return <span className={failed > 0 ? "tabular-nums text-danger" : "tabular-nums text-faint"}>{formatCount(failed)}</span>;
        },
      },
      {
        id: "tokens",
        width: "110px",
        align: "right",
        header: t("common.tokens"),
        cell: (item) => <span className="tabular-nums">{formatCount(item.summary?.total_tokens ?? 0)}</span>,
      },
      {
        id: "rates",
        width: "132px",
        align: "right",
        header: t("models.rpmTpm"),
        cell: (item) => (
          <span className="tabular-nums">
            {formatCount(item.summary?.current_rpm ?? 0)}
            <span aria-hidden="true" className="text-faint"> / </span>
            {formatCount(item.summary?.current_tpm ?? 0)}
          </span>
        ),
      },
    ],
    [t],
  );
  return (
    <Panel header={t("models.channelUsage")} flush>
      <div className="min-h-0" style={{ height: Math.max(2, Math.min(channels.length, 10)) * 36 + 34 }}>
        <DataTable
          ariaLabel={t("models.channelUsage")}
          columns={columns}
          rows={channels}
          getRowId={(item) => item.channel_id}
          className="h-full rounded-none border-0"
          empty={<EmptyState title={t("models.noChannels")} detail={t("models.noChannelsDetail")} compact />}
        />
      </div>
    </Panel>
  );
}

function DetailSkeleton() {
  const { t } = useI18n();
  return (
    <div role="status" aria-busy="true" aria-label={t("models.detailLoading")} className="flex flex-col gap-3">
      <Skeleton className="h-9 w-56" />
      <Skeleton className="h-64" />
      <Skeleton className="h-40" />
    </div>
  );
}

function modelConfigFormFromItem(item) {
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

function modelConfigPayload(form) {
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
function capabilityFormValue(value) {
  if (value === true) {
    return "on";
  }
  if (value === false) {
    return "off";
  }
  return "";
}

function capabilityPayloadValue(value) {
  if (value === "on") {
    return true;
  }
  if (value === "off") {
    return false;
  }
  return null;
}

function intOrZero(value) {
  const parsed = Number.parseInt(value, 10);
  return Number.isFinite(parsed) && parsed > 0 ? parsed : 0;
}
