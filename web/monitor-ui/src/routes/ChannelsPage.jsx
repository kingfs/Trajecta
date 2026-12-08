import React, { useMemo } from "react";
import { toast } from "sonner";
import { Link2, Plus, Search, Trash2, Radar } from "lucide-react";
import { Link, useNavigate, useSearchParams } from "react-router-dom";
import { Badge } from "../components/ui/badge";
import { Button } from "../components/ui/button";
import { Input } from "../components/ui/input";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "../components/ui/select";
import { FormField } from "../components/ui/form-field";
import { SegmentedControl, SegmentedControlItem } from "../components/ui/segmented-control";
import { Skeleton } from "../components/ui/skeleton";
import { EmptyRegion, ErrorRegion } from "../components/ui/states";
import { Tooltip } from "../components/ui/tooltip";
import { Dialog, DialogClose, DialogContent, DialogFooter, DialogHeader, DialogTitle } from "../components/ui/dialog";
import { PageHeader } from "../components/common/PageHeader";
import { WindowToggle } from "../components/common/Tabs";
import { Switch as CommonSwitch } from "../components/common/Controls";
import { PluginDetailDrawer } from "../components/monitor/PluginDetailDrawer";
import { useJSON } from "../hooks/useJSON";
import { useRefresh } from "../hooks/useRefresh";
import { apiPaths, apiURL, deleteJSON, patchJSON, postJSON } from "../lib/api";
import { useI18n } from "../lib/i18n";
import { useWriteMutation } from "../lib/mutations";
import {
  buildProviderLink,
  formatCount,
  formatDateTime,
  formatDuration,
  formatRatio,
  normalizeAnalyticsWindow,
  setOrDeleteParam,
} from "../lib/monitor";
import { localizedName, planDisplayName, projectPlan, planKeyPlaceholder, pluginDrawerFacts } from "../lib/plugins";
import { channelCardHealth, channelCardMetrics, channelModelChips, channelProtocols, liveTargetsForChannel } from "../lib/channelPages";
import { cn } from "../lib/utils";

/*
 * 渠道 — the card grid.
 *
 * A channel used to be a row of KPI tiles plus two trend charts plus cards, so
 * the page answered "how much traffic" before "which channel is in trouble".
 * The grid puts one object per card: its routing health, the protocols its
 * models serve, the models themselves, the live latency/error rate the router is
 * acting on, and one way in.
 *
 * Two payloads are read. `GET /api/channels` owns configuration, models and the
 * window's usage summary. The router's live health is published only through
 * `GET /api/upstreams`, whose rows are keyed `<channelID>:<credential>`; the
 * channel list does not carry the router snapshot. That endpoint has no
 * `apiPaths` entry (`lib/api.js` is frozen for this lane), hence the literal
 * path - it is exactly the URL `lib/realtime.js` already subscribes to.
 */

const CARD_EDGE_TONE = {
  success: "bg-success",
  warning: "bg-warning",
  danger: "bg-danger",
  default: "bg-border-subtle",
};

// The router's live view is a separate read; a channel with no live target (the
// router has not reloaded it, or it has never been enabled) still renders.
const LIVE_TARGETS_PATH = "/api/upstreams";

export function ProvidersPage() {
  const refresh = useRefresh();
  const navigate = useNavigate();
  const { t, language } = useI18n();
  const [searchParams, setSearchParams] = useSearchParams();
  const windowValue = normalizeAnalyticsWindow(searchParams.get("window"));
  const query = searchParams.get("q") || "";
  const creationOpen = searchParams.get("new") === "1";
  const pluginID = searchParams.get("plugin") || "";
  const params = new URLSearchParams();
  params.set("window", windowValue);
  const providers = useJSON(apiURL(apiPaths.providers, params), [windowValue]);
  const liveTargets = useJSON(LIVE_TARGETS_PATH, []);
  const presets = useJSON(apiPaths.providerPresets, []);
  const catalog = useJSON(apiPaths.providerCatalog, []);
  const items = useMemo(() => (Array.isArray(providers.data?.items) ? providers.data.items : []), [providers.data]);
  const enabledCount = items.filter((item) => item.enabled).length;

  const setParam = (key, value) => {
    const next = new URLSearchParams(searchParams);
    if (value) {
      next.set(key, value);
    } else {
      next.delete(key);
    }
    setSearchParams(next, { replace: true });
  };
  const setWindow = (nextWindow) => {
    const next = new URLSearchParams(searchParams);
    setOrDeleteParam(next, "window", nextWindow === "today" ? "" : nextWindow);
    setSearchParams(next, { replace: true });
  };

  const filtered = useMemo(() => {
    const needle = query.trim().toLowerCase();
    if (!needle) {
      return items;
    }
    return items.filter((item) => {
      const haystack = [
        item.name,
        item.id,
        item.base_url,
        item.provider_preset,
        item.plan_name,
        item.plan_name_zh,
        ...(item.models_usage || []).map((model) => model.model),
      ].join(" ").toLowerCase();
      return haystack.includes(needle);
    });
  }, [items, query]);

  const upstreamItems = Array.isArray(liveTargets.data?.items) ? liveTargets.data.items : [];
  const pluginFacts = useMemo(() => {
    if (!pluginID) {
      return null;
    }
    const catalogItem = (Array.isArray(catalog.data?.items) ? catalog.data.items : []).find((item) => item.id === pluginID);
    return catalogItem ? pluginDrawerFacts(catalogItem, { fromCatalog: true }) : null;
  }, [pluginID, catalog.data]);

  return (
    <div className="pb-10" style={{ "--page-pad-x": "1.5rem" }}>
      <div className="px-6">
        <PageHeader
          title={t("providers.title")}
          actions={
            <>
              <span className="text-xs text-muted-foreground tabular-nums">
                {t("providers.summaryLine", { total: formatCount(items.length), enabled: formatCount(enabledCount) })}
              </span>
              <WindowToggle value={windowValue} onChange={setWindow} label={t("providers.analyticsWindow")} />
              <Button variant="primary" size="sm" type="button" onClick={() => setParam("new", "1")}>
                <Plus size={14} aria-hidden="true" />
                {t("providers.new")}
              </Button>
            </>
          }
        />

        <div className="flex flex-col gap-4">
          <div className="flex flex-wrap items-center gap-3">
            <div className="relative min-w-[220px] max-w-sm flex-1">
              <Search size={14} aria-hidden="true" className="pointer-events-none absolute top-1/2 left-3 -translate-y-1/2 text-faint" />
              <Input
                type="search"
                className="w-full pl-8"
                value={query}
                onChange={(event) => setParam("q", event.target.value)}
                placeholder={t("providers.searchPlaceholder")}
                aria-label={t("providers.searchPlaceholder")}
              />
            </div>
            {query ? (
              <Button variant="ghost" size="sm" type="button" onClick={() => setParam("q", "")}>
                {t("providers.clearSearch")}
              </Button>
            ) : null}
            {liveTargets.error ? <span className="text-xs text-warning">{t("channels.liveUnavailable")}</span> : null}
          </div>

          {providers.error ? (
            <ErrorRegion title={t("providers.loadError")} detail={providers.error} onRetry={refresh} retryLabel={t("common.refresh")} />
          ) : providers.loading && !providers.data ? (
            <div aria-busy="true" aria-label={t("providers.loading")} className="grid gap-4 md:grid-cols-2 xl:grid-cols-3">
              {Array.from({ length: 6 }, (_, index) => (
                <Skeleton key={index} className="h-[212px] w-full rounded-lg" />
              ))}
            </div>
          ) : !items.length ? (
            <EmptyRegion
              title={t("providers.none")}
              detail={t("providers.noneDetail")}
              action={
                <Button variant="primary" size="sm" type="button" onClick={() => setParam("new", "1")}>
                  <Plus size={14} aria-hidden="true" />
                  {t("providers.new")}
                </Button>
              }
            />
          ) : !filtered.length ? (
            <EmptyRegion
              title={t("providers.noMatch")}
              detail={t("providers.noMatchDetail", { query })}
              action={<Button variant="ghost" size="sm" type="button" onClick={() => setParam("q", "")}>{t("providers.clearSearch")}</Button>}
            />
          ) : (
            <div className="grid gap-4 md:grid-cols-2 2xl:grid-cols-3" aria-label={t("providers.cards")}>
              {filtered.map((item) => (
                <ChannelCard
                  key={item.id}
                  item={item}
                  liveTargets={liveTargetsForChannel(upstreamItems, item.id)}
                  windowValue={windowValue}
                  onRefresh={refresh}
                  onOpenPlugin={(preset) => setParam("plugin", preset)}
                />
              ))}
            </div>
          )}
        </div>
      </div>

      {creationOpen ? (
        <CreateProviderDialog
          presetData={presets.data}
          catalog={catalog}
          onClose={() => setParam("new", "")}
          onCreated={(item) => {
            setParam("new", "");
            refresh();
            if (item?.id) {
              navigate(buildProviderLink(item.id, windowValue));
            }
          }}
        />
      ) : null}
      <PluginDetailDrawer facts={pluginFacts} open={Boolean(pluginFacts)} onClose={() => setParam("plugin", "")} />
    </div>
  );
}

function ChannelCard({ item, liveTargets, windowValue, onRefresh, onOpenPlugin }) {
  const { t, language } = useI18n();
  const health = channelCardHealth(item, liveTargets);
  const metrics = channelCardMetrics(item, liveTargets);
  const models = channelModelChips(item);
  const protocols = channelProtocols(item);
  const detailLink = buildProviderLink(item.id, windowValue);

  // Bubble suppression lives in the shared Switch, which is the only place that
  // knows it is nested inside a clickable card.
  const setEnabled = useWriteMutation({
    mutationFn: (enabled) => patchJSON(apiPaths.provider(item.id), { enabled }),
    error: "common.actionFailed",
    onSuccess: () => onRefresh?.(),
  });
  const removeProvider = useWriteMutation({
    mutationFn: () => deleteJSON(apiPaths.provider(item.id)),
    error: "common.actionFailed",
    onSuccess: () => onRefresh?.(),
  });
  const saving = setEnabled.isPending || removeProvider.isPending;
  const deleteProvider = () => {
    if (window.confirm(t("providers.deleteConfirm", { name: item.name || item.id }))) {
      removeProvider.mutate();
    }
  };

  return (
    <article className="group relative flex min-w-0 flex-col gap-3 overflow-hidden rounded-lg border border-border-subtle bg-card p-4 pl-5 transition-colors hover:border-border-strong">
      {/* The card's left edge is the health tone; the badge below is the words.
          Colour is never the only carrier (see the contract's state rule). */}
      <span aria-hidden="true" className={cn("absolute inset-y-0 left-0 w-0.5", CARD_EDGE_TONE[health.tone] || CARD_EDGE_TONE.default)} />
      {/* The whole card opens the detail page, but it is not a second tab stop:
          the visible action in the footer is the keyboard path. Controls above
          it stop propagation themselves. */}
      <Link to={detailLink} aria-hidden="true" tabIndex={-1} className="absolute inset-0 z-0 rounded-lg" />

      <div className="pointer-events-none relative z-10 flex min-w-0 items-start justify-between gap-3">
        <div className="min-w-0">
          <p className="truncate text-xs text-faint">{item.provider_preset || t("providers.customPreset")}</p>
          <h2 className="truncate text-base leading-tight font-semibold text-foreground">{item.name || item.id}</h2>
        </div>
        <div className="pointer-events-auto flex shrink-0 items-center gap-1.5">
          <Tooltip content={t("channelDetail.providerEnabled")}>
            <CommonSwitch
              checked={Boolean(item.enabled)}
              onChange={(enabled) => setEnabled.mutate(enabled)}
              disabled={saving}
              label={t("channelDetail.providerEnabled")}
            />
          </Tooltip>
          <Tooltip content={t("providers.deleteTitle")}>
            <Button variant="default" size="icon-sm" type="button" onClick={deleteProvider} disabled={saving} aria-label={t("providers.deleteConfirm", { name: item.name || item.id })}>
              <Trash2 size={13} aria-hidden="true" />
            </Button>
          </Tooltip>
          {item.provider_preset ? (
            <Tooltip content={t("providers.viewPlugin")}>
              <Button variant="default" size="icon-sm" type="button" onClick={() => onOpenPlugin(item.provider_preset)} aria-label={t("providers.viewPlugin")}>
                <Link2 size={13} aria-hidden="true" />
              </Button>
            </Tooltip>
          ) : null}
        </div>
      </div>

      <div className="pointer-events-none relative z-10 flex flex-wrap items-center gap-1.5">
        <Badge tone={health.tone} dot>
          {health.labelKey ? t(health.labelKey) : health.state}
        </Badge>
        {item.plan_name ? <Badge tone="accent">{language === "en" ? item.plan_name : (item.plan_name_zh || item.plan_name)}</Badge> : null}
        {item.provider_preset && item.plugin_enabled === false ? <Badge tone="danger">{t("providers.pluginDisabled")}</Badge> : null}
        {item.source ? <Badge tone={item.source === "bootstrap" ? "warning" : "success"}>{providerSourceLabel(t, item.source)}</Badge> : null}
        {item.secret_storage_mode ? (
          <Badge tone={item.secret_storage_mode === "plaintext-local" ? "warning" : "success"}>{item.secret_storage_mode}</Badge>
        ) : null}
      </div>

      {protocols.length ? (
        <div className="pointer-events-none relative z-10 flex flex-wrap items-center gap-1.5" aria-label={t("channels.protocols")}>
          {protocols.map((protocol) => (
            <Badge key={protocol.id} tone="default">{t(protocol.labelKey)}</Badge>
          ))}
        </div>
      ) : null}

      <div className="pointer-events-none relative z-10 flex min-w-0 flex-wrap items-center gap-1.5" aria-label={t("providers.models")}>
        {models.chips.length ? (
          models.chips.map((model) => (
            <span key={model.id} className="max-w-[9rem] truncate rounded-pill border border-border-subtle bg-secondary px-2 py-0.5 font-mono text-xs text-muted-foreground">
              {model.name}
            </span>
          ))
        ) : (
          <span className="text-xs text-faint">{t("channels.noEnabledModels")}</span>
        )}
        {models.extra.length ? (
          <Tooltip content={models.extra.join("\n")}>
            <span className="rounded-pill border border-border-subtle bg-secondary px-2 py-0.5 text-xs text-muted-foreground tabular-nums">
              +{formatCount(models.extra.length)}
            </span>
          </Tooltip>
        ) : null}
        {models.total ? <span className="text-xs text-faint tabular-nums">{t("channels.modelCount", { count: formatCount(models.total) })}</span> : null}
      </div>

      <dl className="pointer-events-none relative z-10 grid grid-cols-2 gap-x-4 gap-y-2 text-sm sm:grid-cols-4">
        <CardMetric
          label={t("channels.metricLatency")}
          value={metrics.latency.value === null ? "-" : formatDuration(metrics.latency.value)}
          hint={metrics.latency.sourceKey ? t(metrics.latency.sourceKey) : ""}
        />
        <CardMetric
          label={t("channels.metricErrorRate")}
          value={metrics.errorRate.value === null ? "-" : formatRatio(metrics.errorRate.value)}
          hint={metrics.errorRate.sourceKey ? t(metrics.errorRate.sourceKey) : ""}
        />
        {metrics.inflight !== null ? (
          <CardMetric label={t("channels.metricInflight")} value={formatCount(metrics.inflight)} hint={t("channels.metricSourceLive")} />
        ) : (
          <CardMetric label={t("providers.priority")} value={formatCount(metrics.priority)} hint="" />
        )}
        <CardMetric
          label={t("common.requests")}
          value={formatCount(metrics.requests)}
          hint={t("channels.metricSourceWindow")}
        />
      </dl>

      <div className="pointer-events-none relative z-10 flex min-w-0 items-center justify-between gap-3 border-t border-border-subtle pt-2.5">
        <div className="flex min-w-0 flex-col gap-0.5">
          <span className="truncate font-mono text-xs text-muted-foreground" title={item.base_url}>{item.base_url || "-"}</span>
          <span className="text-label text-faint">{formatDateTime(item.last_probe_at || item.updated_at)}</span>
        </div>
        <Button asChild variant="primary" size="sm" className="pointer-events-auto shrink-0">
          <Link to={detailLink}>{t("channels.openChannel")}</Link>
        </Button>
      </div>
    </article>
  );
}

function CardMetric({ label, value, hint }) {
  return (
    <div className="flex min-w-0 flex-col gap-0.5">
      <dt className="truncate text-label font-semibold tracking-[0.06em] text-faint uppercase">{label}</dt>
      <dd className="truncate font-sans text-sm font-semibold tabular-nums text-foreground">
        {value}
        {hint ? <span className="ml-1 font-sans text-label font-normal text-faint">{hint}</span> : null}
      </dd>
    </div>
  );
}

/*
 * The create form asks only for what a channel actually needs. Interface
 * capabilities are detected per model now, so the legacy channel-level
 * capability, mode and discovery fields are not part of the form or the write.
 */
const DEFAULT_FORM = {
  name: "",
  base_url: "",
  provider_preset: "openai",
  plan: "",
  api_type: "chat_completions",
  protocol_family: "openai_compatible",
  routing_profile: "openai_default",
  api_version: "",
  deployment: "",
  project: "",
  location: "",
  model_resource: "",
  api_key: "",
  models: "",
  enabled: true,
  priority: 100,
  weight: 1,
  capacity_hint: 1,
  proxy_enabled: false,
  proxy_http: "",
  proxy_https: "",
  proxy_no_proxy: "",
  endpoints: {},
};

function CreateProviderDialog({ presetData, catalog, onClose, onCreated }) {
  const { t, language } = useI18n();
  const [mode, setMode] = React.useState("official");
  const [form, setForm] = React.useState(() => ({ ...DEFAULT_FORM, interfaces: familyInterfaces("openai_compatible") }));
  const [selectedCatalogID, setSelectedCatalogID] = React.useState("");
  const [catalogQuery, setCatalogQuery] = React.useState("");
  const [advancedOpen, setAdvancedOpen] = React.useState(false);
  const [probeReport, setProbeReport] = React.useState(null);
  // The plugin detail drawer opened from the link icon; read-only here so the
  // form behind it keeps its state.
  const [pluginDetail, setPluginDetail] = React.useState(null);

  const presetsByID = useMemo(() => {
    const map = new Map();
    for (const preset of presetData?.presets || []) {
      map.set(preset.id, preset);
    }
    return map;
  }, [presetData]);
  const catalogItems = useMemo(() => (Array.isArray(catalog?.data?.items) ? catalog.data.items : []), [catalog]);
  const filteredCatalog = useMemo(() => {
    const query = catalogQuery.trim().toLowerCase();
    if (!query) {
      return catalogItems;
    }
    return catalogItems.filter((item) => {
      const text = [item.id, item.name, ...(item.protocols || [])].join(" ").toLowerCase();
      return text.includes(query);
    });
  }, [catalogItems, catalogQuery]);
  const selectedCatalogItem = catalogItems.find((item) => item.id === selectedCatalogID) || null;
  const selectedProjection = selectedCatalogItem ? projectPlan(selectedCatalogItem, form.plan) : null;
  const selectedPlan = selectedProjection?.plan || null;
  const presetState = buildPresetState(presetData, form.provider_preset, form.routing_profile);
  const customRoutingState = {
    ...presetState,
    routingOptions: [FAMILY_ROUTING[form.protocol_family] || "", ...presetState.routingOptions].filter((value, index, all) => value && all.indexOf(value) === index),
  };

  const updateForm = (key, value) => {
    setForm((current) => normalizePresetSelection({ ...current, [key]: value }, presetData, key));
  };

  const toggleInterface = (key, checked) => {
    setForm((current) => {
      const interfaces = { ...(current.interfaces || {}), [key]: checked };
      return { ...current, interfaces, ...deriveCustomChannelRouting(interfaces, current) };
    });
  };

  const changeMode = (next) => {
    setMode(next);
    setProbeReport(null);
    if (next === "custom") {
      setSelectedCatalogID("");
      setForm((current) => ({
        ...current,
        provider_preset: "",
        plan: "",
        base_url: "",
        endpoints: {},
        api_type: "chat_completions",
        protocol_family: "openai_compatible",
        routing_profile: FAMILY_ROUTING.openai_compatible,
        interfaces: familyInterfaces("openai_compatible"),
      }));
      return;
    }
    setForm((current) => ({ ...current, provider_preset: "", plan: "", base_url: "", endpoints: {} }));
  };

  const applyCatalogPreset = (item, planId = "") => {
    const spec = presetsByID.get(item.id) || {};
    // The selected plan's endpoints override the preset defaults; one channel
    // carries every protocol surface (OpenAI /v1 and Anthropic /apps/anthropic,
    // for example) with a single key.
    const projected = projectPlan(item, planId);
    const protocols = projected.protocols.length ? projected.protocols : (spec.protocols || []);
    const endpoints = projected.endpoints;
    const primaryProtocol = protocols.includes("chat_completions")
      ? "chat_completions"
      : protocols.includes("responses")
        ? "responses"
        : protocols.includes("messages")
          ? "messages"
          : protocols.includes("gemini")
            ? "gemini"
            : "chat_completions";
    const family = spec.protocol_family
      || (primaryProtocol === "messages" ? "anthropic_messages" : primaryProtocol === "gemini" ? "google_genai" : "openai_compatible");
    const apiType = primaryProtocol === "messages"
      ? "messages"
      : primaryProtocol === "gemini"
        ? "gemini_generate_content"
        : primaryProtocol === "responses"
          ? "responses"
          : "chat_completions";
    const baseURL = endpoints[primaryProtocol] || endpoints.chat_completions || endpoints.responses || endpoints.messages || endpoints.gemini || "";
    const interfaces = interfacesFromProtocols(protocols);
    setSelectedCatalogID(item.id);
    setProbeReport(null);
    setForm((current) => ({
      ...current,
      name: localizedName(item, language),
      provider_preset: item.id,
      plan: planId,
      api_type: apiType,
      protocol_family: family,
      routing_profile: spec.routing_profile || (Array.isArray(spec.allowed_profiles) ? spec.allowed_profiles[0] : "") || FAMILY_ROUTING[family] || current.routing_profile,
      base_url: baseURL,
      endpoints: { ...endpoints },
      model_resource: family === "vertex_native" && !current.model_resource ? "publishers/google/models" : current.model_resource,
      interfaces,
    }));
  };

  const detectProvider = useWriteMutation({
    mutationFn: () => postJSON(apiPaths.providerProbePreview, providerProbePreviewPayload(form)),
    error: "providers.probeFailed",
    onSuccess: (report) => {
      setProbeReport(report);
      setAdvancedOpen(true);
    },
    onError: (err) => {
      if (err.payload?.status) {
        setProbeReport(err.payload);
      }
    },
  });
  const applyProbeSuggestions = () => {
    const report = probeReport || {};
    setForm((current) => {
      const capabilities = Array.isArray(report.capabilities) ? report.capabilities : [];
      const interfaces = capabilities.length
        ? {
            chat_completions: capabilities.includes("chat_completions"),
            responses: capabilities.includes("responses"),
            messages: capabilities.includes("messages"),
            gemini: capabilities.includes("gemini") || capabilities.includes("generate_content"),
          }
        : current.interfaces;
      return {
        ...current,
        api_type: report.suggested_api_type || current.api_type,
        protocol_family: report.suggested_protocol_family || current.protocol_family,
        interfaces,
      };
    });
  };

  const createProvider = useWriteMutation({
    mutationFn: () => postJSON(apiPaths.providers, createChannelPayload(form, mode, selectedCatalogID)),
    error: "providers.createFailed",
    onSuccess: (result) => onCreated(result),
  });

  const anyInterface = Object.values(form.interfaces || {}).some(Boolean);
  const canCreate = mode === "official"
    ? Boolean(selectedCatalogID && form.name.trim() && form.base_url.trim())
    : Boolean(form.name.trim() && form.base_url.trim() && anyInterface);

  const submit = (event) => {
    event.preventDefault();
    if (!canCreate) {
      toast.warning(t("providers.createMissingFields"));
      return;
    }
    createProvider.mutate();
  };

  return (
    <>
      <Dialog
        open
        onOpenChange={(next) => {
          if (next) {
            return;
          }
          // While the plugin drawer is open it owns Escape. Radix only lets the
          // topmost layer dismiss, but in the mount race window this dialog can
          // receive the close instead; redirect it to the drawer so one Escape
          // always closes exactly the topmost layer and never the form.
          if (pluginDetail) {
            setPluginDetail(null);
            return;
          }
          onClose();
        }}
      >
        <DialogContent className="max-h-[88vh] w-[min(920px,94vw)] overflow-auto">
          <form className="flex flex-col gap-4" onSubmit={submit}>
            <DialogHeader>
              <div>
                <p className="m-0 text-label font-semibold tracking-[0.08em] text-faint uppercase">{t("providers.configuration")}</p>
                <DialogTitle>{t("providers.create")}</DialogTitle>
              </div>
              <DialogClose asChild>
                <Button variant="default" size="icon" type="button" aria-label={t("common.close")}>×</Button>
              </DialogClose>
            </DialogHeader>

            <SegmentedControl value={mode} onValueChange={changeMode} aria-label={t("providers.create")} className="w-fit">
              <SegmentedControlItem value="official" active={mode === "official"}>{t("providers.modeOfficial")}</SegmentedControlItem>
              <SegmentedControlItem value="custom" active={mode === "custom"}>{t("providers.modeCustom")}</SegmentedControlItem>
            </SegmentedControl>

            {mode === "official" ? (
              <div className="grid gap-3 sm:grid-cols-2">
                <FormField label={t("providers.name")} required>
                  <Input required value={form.name} onChange={(event) => updateForm("name", event.target.value)} placeholder="OpenAI Primary" />
                </FormField>
                <FormField label={t("providers.apiKey")}>
                  <Input type="password" value={form.api_key} onChange={(event) => updateForm("api_key", event.target.value)} placeholder={planKeyPlaceholder(selectedPlan)} />
                </FormField>
                <div className="flex flex-col gap-2 sm:col-span-2">
                  <div className="flex flex-wrap items-center justify-between gap-2">
                    <h3 className="text-sm font-semibold text-foreground">{t("providers.selectProvider")}</h3>
                    {catalogItems.length >= 9 ? (
                      <Input type="search" className="w-56" value={catalogQuery} onChange={(event) => setCatalogQuery(event.target.value)} placeholder={t("providers.searchProviders")} aria-label={t("providers.searchProviders")} />
                    ) : null}
                  </div>
                  <div className="max-h-64 overflow-auto rounded-md border border-border-subtle p-2">
                    <div className="grid gap-2 sm:grid-cols-2 xl:grid-cols-3">
                      {filteredCatalog.map((item) => (
                        <button
                          key={item.id}
                          type="button"
                          aria-pressed={selectedCatalogID === item.id}
                          className={cn(
                            "flex cursor-pointer flex-col items-start gap-1 rounded-md border px-3 py-2 text-left outline-none transition-colors focus-visible:ring-2 focus-visible:ring-ring",
                            selectedCatalogID === item.id ? "border-brand-border bg-brand-soft" : "border-border-subtle bg-secondary hover:border-border-strong",
                          )}
                          onClick={() => applyCatalogPreset(item)}
                        >
                          <strong className="text-sm text-foreground">{localizedName(item, language)}</strong>
                          <span className="text-xs text-muted-foreground">{protocolLabels(item.protocols, t).join(" · ") || "-"}</span>
                          {item.plans?.length ? (
                            <span className="text-label text-faint">{item.plans.map((plan) => planDisplayName(plan, language)).join(" / ")}</span>
                          ) : null}
                        </button>
                      ))}
                    </div>
                    {!filteredCatalog.length ? (
                      catalogItems.length === 0 ? (
                        <p className="p-2 text-xs text-muted-foreground">
                          {t("providers.catalogNoPlugins")}{" "}
                          <Link to="/plugins" onClick={onClose} className="text-brand underline-offset-2 hover:underline">{t("providers.catalogNoPluginsLink")}</Link>
                        </p>
                      ) : <p className="p-2 text-xs text-muted-foreground">{t("providers.catalogEmpty")}</p>
                    ) : null}
                  </div>
                </div>
                {selectedCatalogItem ? (
                  <div className="flex items-center justify-between gap-2 rounded-md border border-border-subtle bg-secondary px-3 py-2 sm:col-span-2">
                    <strong className="truncate text-sm text-foreground">{localizedName(selectedCatalogItem, language)}</strong>
                    <Button
                      variant="ghost"
                      size="sm"
                      type="button"
                      onClick={() => setPluginDetail(selectedCatalogItem)}
                      aria-label={t("providers.viewPlugin")}
                    >
                      <Link2 size={13} aria-hidden="true" />
                      {t("providers.viewPlugin")}
                    </Button>
                  </div>
                ) : null}
                {selectedCatalogItem?.plans?.length ? (
                  <FormField label={t("providers.plan")} className="sm:col-span-2">
                    <Select
                      value={form.plan || "__default"}
                      onValueChange={(value) => applyCatalogPreset(selectedCatalogItem, value === "__default" ? "" : value)}
                    >
                      <SelectTrigger aria-label={t("providers.plan")}><SelectValue /></SelectTrigger>
                      <SelectContent>
                        <SelectItem value="__default">{t("providers.planDefault")}</SelectItem>
                        {selectedCatalogItem.plans.map((plan) => (
                          <SelectItem key={plan.id} value={plan.id}>{planDisplayName(plan, language)}</SelectItem>
                        ))}
                      </SelectContent>
                    </Select>
                  </FormField>
                ) : null}
                <FormField label={t("providers.models")} hint={t("providers.modelsHint")} className="sm:col-span-2">
                  <textarea
                    className="min-h-20 w-full resize-y rounded-md border border-border bg-secondary p-3 font-mono text-xs leading-relaxed text-foreground outline-none placeholder:text-faint focus-visible:ring-2 focus-visible:ring-ring"
                    value={form.models}
                    onChange={(event) => updateForm("models", event.target.value)}
                    spellCheck={false}
                  />
                </FormField>
                <div className="flex items-center gap-2 sm:col-span-2">
                  <CommonSwitch checked={Boolean(form.enabled)} onChange={(enabled) => updateForm("enabled", enabled)} label={t("providers.enabled")} />
                  <span className="text-sm text-muted-foreground">{t("providers.enabled")}</span>
                </div>
              </div>
            ) : (
              <div className="grid gap-3 sm:grid-cols-2">
                <FormField label={t("providers.name")} required>
                  <Input required value={form.name} onChange={(event) => updateForm("name", event.target.value)} placeholder="My provider" />
                </FormField>
                <FormField label={t("providers.baseURL")} required>
                  <Input required value={form.base_url} onChange={(event) => updateForm("base_url", event.target.value)} placeholder="https://api.example.com/v1" spellCheck={false} />
                </FormField>
                <FormField label={t("providers.apiKey")}>
                  <Input type="password" value={form.api_key} onChange={(event) => updateForm("api_key", event.target.value)} placeholder={t("providers.optional")} />
                </FormField>
                <fieldset className="min-w-0 rounded-md border border-border-subtle p-3 sm:col-span-2">
                  <legend className="px-1 text-xs font-medium text-muted-foreground">{t("providers.supportedInterfaces")}</legend>
                  <div className="grid grid-cols-2 gap-2 sm:grid-cols-4">
                    {INTERFACE_OPTIONS.map(([key, labelKey]) => (
                      <label key={key} className="flex cursor-pointer items-center gap-2 text-sm text-foreground">
                        <input
                          type="checkbox"
                          className="size-4 accent-[var(--accent-solid)]"
                          checked={Boolean(form.interfaces?.[key])}
                          onChange={(event) => toggleInterface(key, event.target.checked)}
                        />
                        {t(labelKey)}
                      </label>
                    ))}
                  </div>
                </fieldset>
                <FormField label={t("providers.models")} hint={t("providers.modelsHint")} className="sm:col-span-2">
                  <textarea
                    className="min-h-20 w-full resize-y rounded-md border border-border bg-secondary p-3 font-mono text-xs leading-relaxed text-foreground outline-none placeholder:text-faint focus-visible:ring-2 focus-visible:ring-ring"
                    value={form.models}
                    onChange={(event) => updateForm("models", event.target.value)}
                    spellCheck={false}
                  />
                </FormField>
                <div className="flex items-center gap-2 sm:col-span-2">
                  <CommonSwitch checked={Boolean(form.enabled)} onChange={(enabled) => updateForm("enabled", enabled)} label={t("providers.enabled")} />
                  <span className="text-sm text-muted-foreground">{t("providers.enabled")}</span>
                </div>
              </div>
            )}

            <div className="flex flex-wrap items-center gap-2">
              <Button variant="ghost" size="sm" type="button" onClick={() => detectProvider.mutate()} disabled={detectProvider.isPending || !form.base_url.trim()}>
                <Radar size={13} aria-hidden="true" />
                {detectProvider.isPending ? t("providers.detecting") : t("providers.detect")}
              </Button>
              <Button variant="ghost" size="sm" type="button" onClick={() => setAdvancedOpen((open) => !open)}>
                {advancedOpen ? t("providers.hideAdvanced") : t("providers.advanced")}
              </Button>
            </div>
            {probeReport ? <ProviderProbeSuggestionPanel report={probeReport} onApply={applyProbeSuggestions} /> : null}
            {advancedOpen ? (
              <div className="grid gap-3 rounded-md border border-border-subtle p-3 sm:grid-cols-2">
                {mode === "official" ? (
                  <FormField label={t("providers.baseURL")} hint={t("providers.baseURLHint")} className="sm:col-span-2">
                    <Input value={form.base_url} onChange={(event) => updateForm("base_url", event.target.value)} placeholder="https://api.example.com/v1" spellCheck={false} />
                  </FormField>
                ) : null}
                <ProviderAdvancedFields form={form} presetState={customRoutingState} onChange={updateForm} includeHeaders={false} showProtocolSelectors={mode === "official"} />
              </div>
            ) : null}

            <DialogFooter>
              <Button variant="ghost" type="button" onClick={onClose}>{t("providers.cancel")}</Button>
              <Button variant="primary" type="submit" disabled={createProvider.isPending || !canCreate}>
                {createProvider.isPending ? t("providers.creating") : t("providers.create")}
              </Button>
            </DialogFooter>
          </form>
        </DialogContent>
      </Dialog>
      <PluginDetailDrawer
        facts={pluginDrawerFacts(pluginDetail, { fromCatalog: true })}
        open={Boolean(pluginDetail)}
        onClose={() => setPluginDetail(null)}
      />
    </>
  );
}

const FAMILY_INTERFACES = {
  openai_compatible: { chat_completions: true, responses: false, messages: false, gemini: false },
  anthropic_messages: { chat_completions: false, responses: false, messages: true, gemini: false },
  google_genai: { chat_completions: false, responses: false, messages: false, gemini: true },
  vertex_native: { chat_completions: false, responses: false, messages: false, gemini: true },
};

const FAMILY_ROUTING = {
  openai_compatible: "openai_default",
  anthropic_messages: "anthropic_default",
  google_genai: "google_ai_studio",
  vertex_native: "vertex_express",
};

export const INTERFACE_OPTIONS = [
  ["chat_completions", "providers.interfaceChat"],
  ["responses", "providers.interfaceResponses"],
  ["messages", "providers.interfaceMessages"],
  ["gemini", "providers.interfaceGemini"],
];

function protocolLabels(protocols, t) {
  const labels = {
    chat_completions: t("providers.interfaceChat"),
    responses: t("providers.interfaceResponses"),
    messages: t("providers.interfaceMessages"),
    gemini: t("providers.interfaceGemini"),
  };
  return (protocols || []).map((protocol) => labels[protocol] || protocol);
}

function familyInterfaces(family) {
  return { ...(FAMILY_INTERFACES[family] || FAMILY_INTERFACES.openai_compatible) };
}

function primaryAPIType(interfaces) {
  if (interfaces?.chat_completions) return "chat_completions";
  if (interfaces?.responses) return "responses";
  if (interfaces?.messages) return "messages";
  if (interfaces?.gemini) return "gemini_generate_content";
  return "";
}

// The custom-channel protocol vocabulary is the four wire protocols the
// operator checks. The stored protocol_family/routing_profile are an internal
// projection of that selection, not a separate user-facing choice: Chat
// Completions and Responses are the OpenAI-compatible surface, Messages is
// anthropic_messages, and generateContent is google_genai. Cross-family
// leftovers (a chat-capable channel that also serves Messages) keep working
// through the capability declaration instead of a family.
export function familyForInterfaces(interfaces, fallback = "openai_compatible") {
  if (!interfaces) return fallback;
  if (interfaces.chat_completions || interfaces.responses) return "openai_compatible";
  if (interfaces.messages) return "anthropic_messages";
  if (interfaces.gemini) return "google_genai";
  return fallback;
}

// deriveCustomChannelRouting projects a checkbox selection onto the stored
// api_type/protocol_family/routing_profile. The routing profile is only
// re-derived when the family changes, so an explicitly chosen profile (e.g.
// azure) survives edits that keep the family.
export function deriveCustomChannelRouting(interfaces, current = {}) {
  const currentFamily = current.protocol_family || "openai_compatible";
  const protocolFamily = familyForInterfaces(interfaces, currentFamily);
  return {
    api_type: primaryAPIType(interfaces) || current.api_type || "chat_completions",
    protocol_family: protocolFamily,
    routing_profile:
      protocolFamily !== currentFamily
        ? FAMILY_ROUTING[protocolFamily] || current.routing_profile || ""
        : current.routing_profile || FAMILY_ROUTING[protocolFamily] || "",
  };
}

export function interfacesFromCapabilities(capabilities) {
  const out = { chat_completions: false, responses: false, messages: false, gemini: false };
  if (!capabilities || typeof capabilities !== "object") return out;
  out.chat_completions = capabilities.chat_completions === true;
  out.responses = capabilities.responses === true;
  out.messages = capabilities.messages === true;
  out.gemini = capabilities.gemini_generate_content === true;
  return out;
}

function interfacesFromProtocols(protocols) {
  const out = { chat_completions: false, responses: false, messages: false, gemini: false };
  for (const protocol of protocols || []) {
    if (protocol in out) out[protocol] = true;
  }
  return out;
}

export function capabilitiesFromInterfaces(interfaces = {}) {
  return {
    chat_completions: Boolean(interfaces.chat_completions),
    responses: Boolean(interfaces.responses),
    messages: Boolean(interfaces.messages),
    gemini_generate_content: Boolean(interfaces.gemini),
  };
}

function splitModelList(value) {
  const seen = new Set();
  const out = [];
  for (const raw of String(value || "").split(/[\n,]/)) {
    const model = raw.trim();
    if (!model || seen.has(model.toLowerCase())) continue;
    seen.add(model.toLowerCase());
    out.push(model);
  }
  return out;
}

function createChannelPayload(form, mode, selectedCatalogID) {
  return {
    name: form.name,
    base_url: form.base_url,
    provider_preset: mode === "official" ? selectedCatalogID : "",
    plan: mode === "official" ? (form.plan || "") : "",
    api_type: form.api_type,
    protocol_family: form.protocol_family,
    routing_profile: form.routing_profile,
    api_version: form.api_version,
    deployment: form.deployment,
    project: form.project,
    location: form.location,
    model_resource: form.model_resource,
    api_key: form.api_key,
    enabled: form.enabled,
    priority: Number(form.priority || 0),
    weight: Number(form.weight || 1),
    capacity_hint: Number(form.capacity_hint || 1),
    endpoints: normalizedEndpoints(form.endpoints),
    proxy: channelProxyPayload(form),
    capabilities: capabilitiesFromInterfaces(form.interfaces),
    models: splitModelList(form.models),
    model_discovery: mode === "custom" ? "disabled" : undefined,
  };
}

const PROVIDER_SOURCE_KEYS = {
  // Legacy compatibility: the bootstrap import was removed, but old databases
  // still carry channels with source="bootstrap". An unknown source is shown as
  // the value the backend sent; it is data, not copy.
  bootstrap: "channels.source.bootstrap",
  manual: "channels.source.webManaged",
  "": "channels.source.webManaged",
  undefined: "channels.source.webManaged",
};

function providerSourceLabel(t, source) {
  const key = PROVIDER_SOURCE_KEYS[source];
  return key ? t(key) : source;
}

const ENDPOINT_PROTOCOLS = ["chat_completions", "responses", "messages", "gemini"];

export function ProviderAdvancedFields({ form, presetState, onChange, includeHeaders = false, showProtocolSelectors = true }) {
  const { t } = useI18n();
  return (
    <>
      {showProtocolSelectors ? (
        <>
          <FormField label={t("providers.apiType")}>
            <Select value={form.api_type || "chat_completions"} onValueChange={(next) => onChange("api_type", next)}>
              <SelectTrigger aria-label={t("providers.apiType")}><SelectValue /></SelectTrigger>
              <SelectContent>
                {API_TYPE_OPTIONS.map((item) => <SelectItem key={item.value} value={item.value}>{item.label}</SelectItem>)}
              </SelectContent>
            </Select>
          </FormField>
          <FormField label={t("providers.protocol")}>
            <Select value={form.protocol_family || ""} onValueChange={(next) => onChange("protocol_family", next)}>
              <SelectTrigger aria-label={t("providers.protocol")}><SelectValue /></SelectTrigger>
              <SelectContent>
                {presetState.protocolOptions.map((item) => <SelectItem key={item} value={item}>{item}</SelectItem>)}
              </SelectContent>
            </Select>
          </FormField>
        </>
      ) : null}
      <FormField label={t("providers.routingProfile")}>
        <Select value={form.routing_profile || ""} onValueChange={(next) => onChange("routing_profile", next)}>
          <SelectTrigger aria-label={t("providers.routingProfile")}><SelectValue /></SelectTrigger>
          <SelectContent>
            {presetState.routingOptions.map((item) => <SelectItem key={item} value={item}>{item}</SelectItem>)}
          </SelectContent>
        </Select>
      </FormField>
      {presetState.needsAPIVersion ? <FormField label={t("providers.apiVersion")}><Input value={form.api_version || ""} onChange={(event) => onChange("api_version", event.target.value)} placeholder={presetState.apiVersionPlaceholder} /></FormField> : null}
      {presetState.needsDeployment ? <FormField label={t("providers.deployment")}><Input value={form.deployment || ""} onChange={(event) => onChange("deployment", event.target.value)} placeholder="gpt-4o-mini" /></FormField> : null}
      {presetState.needsProject ? <FormField label={t("providers.project")}><Input value={form.project || ""} onChange={(event) => onChange("project", event.target.value)} placeholder="my-gcp-project" /></FormField> : null}
      {presetState.needsLocation ? <FormField label={t("providers.location")}><Input value={form.location || ""} onChange={(event) => onChange("location", event.target.value)} placeholder="us-central1" /></FormField> : null}
      {presetState.needsModelResource ? <FormField label={t("providers.modelResource")} className="sm:col-span-2"><Input value={form.model_resource || ""} onChange={(event) => onChange("model_resource", event.target.value)} placeholder="publishers/google/models/gemini-2.5-flash" /></FormField> : null}
      <p className="text-xs text-faint sm:col-span-2">{t("providers.endpointsHint")}</p>
      {ENDPOINT_PROTOCOLS.map((protocol) => (
        <FormField key={protocol} label={t(`providers.endpoint.${protocol}`)}>
          <Input
            value={form.endpoints?.[protocol] || ""}
            onChange={(event) => onChange("endpoints", { ...(form.endpoints || {}), [protocol]: event.target.value })}
            placeholder="https://..."
            spellCheck={false}
          />
        </FormField>
      ))}
      <FormField label={t("providers.priority")}>
        <Input type="number" value={form.priority} onChange={(event) => onChange("priority", event.target.value)} />
      </FormField>
      <FormField label={t("providers.weight")}>
        <Input type="number" step="0.1" value={form.weight} onChange={(event) => onChange("weight", event.target.value)} />
      </FormField>
      <FormField label={t("providers.capacity")}>
        <Input type="number" step="0.1" value={form.capacity_hint} onChange={(event) => onChange("capacity_hint", event.target.value)} />
      </FormField>
      <div className="flex items-center gap-2 sm:col-span-2">
        <CommonSwitch checked={Boolean(form.proxy_enabled)} onChange={(enabled) => onChange("proxy_enabled", enabled)} label={t("providers.networkProxy")} />
        <span className="text-sm text-muted-foreground">{t("providers.networkProxy")}</span>
      </div>
      <p className="text-xs text-faint sm:col-span-2">{t("providers.networkProxyHint")}</p>
      {form.proxy_enabled ? (
        <>
          <FormField label={t("providers.proxyHTTP")}>
            <Input value={form.proxy_http || ""} onChange={(event) => onChange("proxy_http", event.target.value)} placeholder="http://127.0.0.1:7890" spellCheck={false} />
          </FormField>
          <FormField label={t("providers.proxyHTTPS")}>
            <Input value={form.proxy_https || ""} onChange={(event) => onChange("proxy_https", event.target.value)} placeholder={form.proxy_http || "http://127.0.0.1:7890"} spellCheck={false} />
          </FormField>
          <FormField label={t("providers.proxyNoProxy")} className="sm:col-span-2">
            <Input value={form.proxy_no_proxy || ""} onChange={(event) => onChange("proxy_no_proxy", event.target.value)} placeholder="localhost, .internal.example.com, 10.0.0.0/8" spellCheck={false} />
          </FormField>
        </>
      ) : null}
      {includeHeaders ? (
        <FormField label={t("providers.headers")} className="sm:col-span-2">
          <textarea
            className="min-h-20 w-full resize-y rounded-md border border-border bg-secondary p-3 font-mono text-xs leading-relaxed text-foreground outline-none focus-visible:ring-2 focus-visible:ring-ring"
            value={form.headers_text}
            onChange={(event) => onChange("headers_text", event.target.value)}
            spellCheck={false}
          />
        </FormField>
      ) : null}
    </>
  );
}

function ProviderProbeSuggestionPanel({ report, onApply }) {
  const { t } = useI18n();
  const capabilities = Array.isArray(report.capabilities) ? report.capabilities : [];
  const warnings = Array.isArray(report.warnings) ? report.warnings : [];
  return (
    <div className="flex flex-col gap-2 rounded-md border border-border-subtle bg-secondary px-3 py-2.5">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div>
          <p className="m-0 text-label font-semibold tracking-[0.08em] text-faint uppercase">{t("providers.detection")}</p>
          <h3 className="text-sm font-semibold text-foreground">{t("providers.probeSuggestions")}</h3>
        </div>
        <div className="flex flex-wrap items-center gap-1.5">
          <Badge tone={report.status === "detected" ? "success" : report.status === "error" ? "danger" : "warning"}>{report.status || "unknown"}</Badge>
          {report.confidence ? <Badge tone="accent">{Math.round(Number(report.confidence) * 100)}%</Badge> : null}
        </div>
      </div>
      <dl className="grid grid-cols-1 gap-2 text-sm sm:grid-cols-3">
        <div className="flex flex-col gap-0.5"><dt className="text-label tracking-[0.06em] text-faint uppercase">{t("providers.apiType")}</dt><dd className="font-mono text-foreground">{report.suggested_api_type || "-"}</dd></div>
        <div className="flex flex-col gap-0.5"><dt className="text-label tracking-[0.06em] text-faint uppercase">{t("providers.protocol")}</dt><dd className="font-mono text-foreground">{report.suggested_protocol_family || "-"}</dd></div>
        <div className="flex flex-col gap-0.5"><dt className="text-label tracking-[0.06em] text-faint uppercase">{t("providers.capabilities")}</dt><dd className="text-foreground">{capabilities.length ? capabilities.join(", ") : "-"}</dd></div>
      </dl>
      {warnings.length ? <p className="text-xs text-warning">{warnings.join(" · ")}</p> : null}
      <div>
        <Button variant="primary" size="sm" type="button" onClick={onApply} disabled={report.status !== "detected"}>
          {t("providers.applySuggestions")}
        </Button>
      </div>
    </div>
  );
}

const API_TYPE_OPTIONS = [
  { value: "chat_completions", label: "Chat Completions" },
  { value: "responses", label: "Responses" },
  { value: "responses_native", label: "Responses native" },
  { value: "messages", label: "Anthropic messages" },
  { value: "gemini_generate_content", label: "Gemini generateContent" },
];

export function buildPresetState(presetData, providerPreset, routingProfile) {
  const presets = Array.isArray(presetData?.presets) ? presetData.presets : [];
  const byID = new Map(presets.map((item) => [item.id, item]));
  const fallbackOptions = ["openai", "openrouter", "anthropic", "google_genai", "azure_openai", "vertex", "vllm"];
  const options = (Array.isArray(presetData?.items) && presetData.items.length ? presetData.items : fallbackOptions).slice().sort();
  const labels = Object.fromEntries((Array.isArray(presetData?.presets) ? presetData.presets : []).map((item) => [item.id, item.name || item.id]));
  const spec = byID.get(providerPreset) || {};
  const defaultProtocolOptions = presetData?.defaults?.protocol_families || ["openai_compatible", "anthropic_messages", "google_genai", "vertex_native"];
  const defaultRoutingOptions = presetData?.defaults?.routing_profiles || ["openai_default", "azure_openai_v1", "azure_openai_deployment", "vllm_openai", "anthropic_default", "google_ai_studio", "vertex_express", "vertex_project_location"];
  const protocolOptions = uniqueSorted([spec.protocol_family, ...defaultProtocolOptions].filter(Boolean));
  const allowedProfiles = Array.isArray(spec.allowed_profiles) && spec.allowed_profiles.length ? spec.allowed_profiles : defaultRoutingOptions;
  const routingOptions = uniqueSorted([routingProfile, spec.routing_profile, ...allowedProfiles].filter(Boolean));
  const effectiveProfile = routingProfile || spec.routing_profile || routingOptions[0] || "";
  return {
    options,
    labels,
    spec,
    protocolOptions,
    routingOptions,
    needsAPIVersion: effectiveProfile.startsWith("azure_openai") || spec.protocol_family === "anthropic_messages",
    needsDeployment: effectiveProfile === "azure_openai_deployment",
    needsProject: effectiveProfile === "vertex_project_location",
    needsLocation: effectiveProfile === "vertex_project_location",
    needsModelResource: effectiveProfile === "vertex_express" || effectiveProfile === "vertex_project_location",
    apiVersionPlaceholder: spec.protocol_family === "anthropic_messages" ? "2023-06-01" : "preview",
  };
}

export function normalizePresetSelection(form, presetData, changedKey) {
  if (changedKey !== "provider_preset") {
    return form;
  }
  const spec = (presetData?.presets || []).find((item) => item.id === form.provider_preset) || {};
  const allowedProfiles = Array.isArray(spec.allowed_profiles) ? spec.allowed_profiles : [];
  const protocolFamily = spec.protocol_family || form.protocol_family || "";
  const apiType = defaultAPITypeForProtocolFamily(protocolFamily);
  const endpoint = presetEndpointForAPIType(spec.endpoints, apiType);
  return {
    ...form,
    api_type: apiType,
    protocol_family: protocolFamily,
    routing_profile: spec.routing_profile || allowedProfiles[0] || form.routing_profile || "",
    // A catalog-matched preset carries the per-protocol endpoint. Filling it
    // here keeps the create form one click, while an unmatched/custom preset
    // leaves the operator's URL untouched.
    base_url: endpoint || form.base_url,
  };
}

function presetEndpointForAPIType(endpoints, apiType) {
  if (!endpoints || typeof endpoints !== "object") {
    return "";
  }
  switch (apiType) {
    case "responses":
    case "responses_native":
      return endpoints.responses || endpoints.chat_completions || "";
    case "messages":
      return endpoints.messages || "";
    case "gemini_generate_content":
      return endpoints.gemini || "";
    default:
      return endpoints.chat_completions || endpoints.responses || "";
  }
}

function defaultAPITypeForProtocolFamily(protocolFamily) {
  switch (protocolFamily) {
    case "anthropic_messages":
      return "messages";
    case "google_genai":
    case "vertex_native":
      return "gemini_generate_content";
    case "openai_compatible":
    default:
      return "chat_completions";
  }
}

function uniqueSorted(values) {
  return Array.from(new Set(values.filter(Boolean))).sort();
}

// The write payload names its fields instead of spreading the form: a payload
// that spread the form would keep re-sending the retired channel-level fields.
function normalizedEndpoints(value) {
  const out = {};
  for (const protocol of ENDPOINT_PROTOCOLS) {
    const endpoint = String(value?.[protocol] || "").trim();
    if (endpoint) {
      out[protocol] = endpoint;
    }
  }
  return out;
}

function channelProxyPayload(form = {}) {
  return {
    enabled: Boolean(form.proxy_enabled),
    http_proxy: String(form.proxy_http || "").trim(),
    https_proxy: String(form.proxy_https || "").trim(),
    no_proxy: String(form.proxy_no_proxy || "").trim(),
  };
}

function providerProbePreviewPayload(form) {
  return {
    provider_id: form.name || form.provider_preset || "new-channel",
    base_url: form.base_url,
    api_key: form.api_key,
    api_type: form.api_type,
    protocol_family: form.protocol_family,
    proxy: channelProxyPayload(form),
  };
}
