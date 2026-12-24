import { ChevronDown, Link2, Plus } from "lucide-react";
import { type FormEvent, type ReactNode, useEffect, useMemo, useRef, useState } from "react";
import { Link, useNavigate, useSearchParams } from "react-router-dom";
import { PluginDetailDrawer } from "@/components/monitor/PluginDetailDrawer";
import { InlineTag } from "@/components/patterns/badges";
import { MultiLineChart } from "@/components/patterns/charts";
import { EmptyState } from "@/components/patterns/empty-state";
import { Panel } from "@/components/patterns/panel";
import { Stat, StatStrip } from "@/components/patterns/stat-strip";
import { Switch } from "@/components/patterns/switch-control";
import { TabbedPage } from "@/components/patterns/tabbed-page";
import { WindowToggle } from "@/components/patterns/window-toggle";
import { Button } from "@/components/ui/button";
import { Dialog, DialogClose, DialogContent, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { toast } from "@/components/ui/sonner";
import { useJSON } from "@/hooks/useJSON";
import { useRefresh } from "@/hooks/useRefresh";
import { apiPaths, apiURL, postJSON } from "@/lib/api";
import { type Channel, type ChannelProxy, channelListSchema, type UsageSummary, type UsageTrend } from "@/lib/api/schemas";
import { useI18n } from "@/lib/i18n";
import { buildProviderLink, formatCount, formatDateTime, formatRateAvg, normalizeAnalyticsWindow, setOrDeleteParam } from "@/lib/monitor";
import { useWriteMutation } from "@/lib/mutations";
import { localizedName, planDisplayName, planKeyPlaceholder, pluginDrawerFacts, projectPlan } from "@/lib/plugins";
import { cn } from "@/lib/utils";
import { TileMetric } from "./ChannelMetric";
import { ChannelsFilters } from "./ChannelsFilters";
import { ChannelsTable } from "./ChannelsTable";

/* ------------------------------------------------------------------ types */

/*
 * The page's local types. The channel list read is parsed with the schema that
 * already existed for it; the preset catalog, the probe report and the write
 * bodies had no schema, so their shapes are spelled out here instead of
 * arriving as `any`. Nothing in this block adds runtime validation.
 */

/** The dictionary function; lib/i18n is still JavaScript. */
type Translate = (key: string, values?: Record<string, unknown>) => string;

/** The four wire protocols the channel form can enable. */
type ProtocolName = "chat_completions" | "responses" | "messages" | "gemini";

/** A channel's protocol surface, as the interface checkboxes keep it. */
type ChannelInterfaces = {
  chat_completions: boolean;
  responses: boolean;
  messages: boolean;
  gemini: boolean;
};

/** `capabilities.endpoints`: an optional base-URL override per protocol. */
type ProtocolEndpoints = Partial<Record<ProtocolName, string>>;

/** The capability block the create form writes. */
type ChannelCapabilityPayload = {
  chat_completions: boolean;
  responses: boolean;
  messages: boolean;
  gemini_generate_content: boolean;
};

/** The three fields `deriveCustomChannelRouting` projects. */
type ChannelRoutingProjection = {
  api_type: string;
  protocol_family: string;
  routing_profile: string;
};

/**
 * The five fields `normalizePresetSelection` rewrites. The form type stays
 * generic so a caller with extra edit-page fields keeps them in the result.
 */
type PresetFormFields = {
  provider_preset: string;
  api_type: string;
  protocol_family: string;
  routing_profile: string;
  base_url: string;
};

/**
 * The create form's state. `priority`, `weight` and `capacity_hint` start as
 * numbers but a text input writes strings back, so both are accepted and the
 * payload converts them. `models` and `headers_text` are form-only textareas;
 * `interfaces` is derived from the protocol checkboxes, never posted as-is.
 */
type ChannelForm = PresetFormFields & {
  name: string;
  plan: string;
  api_version: string;
  deployment: string;
  project: string;
  location: string;
  model_resource: string;
  api_key: string;
  enabled: boolean;
  priority: string | number;
  weight: string | number;
  capacity_hint: string | number;
  proxy_enabled: boolean;
  proxy_http: string;
  proxy_https: string;
  proxy_no_proxy: string;
  endpoints: ProtocolEndpoints;
  models?: string;
  /** Only rendered when `includeHeaders` is set (the edit form). */
  headers_text?: string;
  interfaces?: ChannelInterfaces;
};

/**
 * One field edit. It carries the field's own type, so `onChange("enabled", …)`
 * only accepts a boolean and a Select's string cannot land in it by accident.
 */
type ChannelFormChange = <K extends keyof ChannelForm>(key: K, value: ChannelForm[K]) => void;

/** One preset of `GET /api/provider-presets`. */
type ProviderPresetItem = {
  id: string;
  name?: string;
  protocol_family?: string;
  routing_profile?: string;
  support_level?: string;
  allowed_profiles?: string[];
  endpoints?: ProtocolEndpoints;
  protocols?: string[];
  notes?: string;
  no_list?: boolean;
};

/** `GET /api/provider-presets`. */
type ProviderPresetPayload = {
  items?: string[];
  presets?: ProviderPresetItem[];
  defaults?: {
    protocol_families?: string[];
    routing_profiles?: string[];
    model_discovery?: string[];
  };
};

/** What `buildPresetState` reports about the selected preset. */
type PresetState = {
  options: string[];
  labels: Record<string, string>;
  spec: Partial<ProviderPresetItem>;
  protocolOptions: string[];
  routingOptions: string[];
  needsAPIVersion: boolean;
  needsDeployment: boolean;
  needsProject: boolean;
  needsLocation: boolean;
  needsModelResource: boolean;
  apiVersionPlaceholder: string;
};

/** One billing plan of a catalog card (`providerCatalogPlan`). */
type ProviderCatalogPlan = {
  id: string;
  name?: string;
  name_zh?: string;
  description?: string;
  description_zh?: string;
  endpoints?: ProtocolEndpoints;
  key_prefix?: string;
  no_list?: boolean;
};

/** One card of `GET /api/catalog/providers`. */
type ProviderCatalogItem = {
  id: string;
  name: string;
  name_zh?: string;
  kind?: string;
  region?: string;
  endpoints?: ProtocolEndpoints;
  protocols?: string[];
  plans?: ProviderCatalogPlan[];
  notes?: string;
  notes_zh?: string;
  docs_url?: string;
  keys_url?: string;
};

/** `GET /api/catalog/providers`. */
type ProviderCatalogPayload = { items?: ProviderCatalogItem[] };

/** The projection `projectPlan` returns (lib/plugins is still JavaScript). */
type ProjectedPlan = {
  endpoints: ProtocolEndpoints;
  protocols: string[];
  plan: ProviderCatalogPlan | null;
  noList: boolean;
};

/** `providerprobe.Report`: one endpoint-discovery result. */
export type ProviderProbeReport = {
  target_source?: string;
  provider_id?: string;
  base_url?: string;
  specified_api_type?: string;
  specified_protocol_family?: string;
  status?: string;
  error?: string;
  warnings?: string[];
  capabilities?: string[];
  confidence?: number;
  suggested_api_type?: string;
  suggested_protocol_family?: string;
};

/** `POST /api/provider-probe` body. */
type ProviderProbePreviewPayload = {
  provider_id: string;
  base_url: string;
  api_key: string;
  api_type: string;
  protocol_family: string;
  proxy: ChannelProxy;
};

/**
 * The write payload names its fields instead of spreading the form: a payload
 * that spread the form would keep re-sending the retired channel-level fields.
 */
type ChannelCreatePayload = {
  name: string;
  base_url: string;
  provider_preset: string;
  plan: string;
  api_type: string;
  protocol_family: string;
  routing_profile: string;
  api_version: string;
  deployment: string;
  project: string;
  location: string;
  model_resource: string;
  api_key: string;
  enabled: boolean;
  priority: number;
  weight: number;
  capacity_hint: number;
  endpoints: ProtocolEndpoints;
  proxy: ChannelProxy;
  capabilities: ChannelCapabilityPayload;
  models: string[];
  model_discovery?: string;
};

/** The channel-total counters on the usage tab. */
type ProviderTotals = { enabled: number; requests: number; failed: number; tokens: number; missing: number };

/** One trend bucket carrying a per-channel series map, as the chart reads it. */
type ProviderTrendPoint = { time: string; series: Record<string, UsageTrend> };

// The create form asks only for what a channel actually needs. Interface
// capabilities are detected per model now, so the legacy channel-level
// capability, mode and discovery fields are not part of the form or the write.
const DEFAULT_FORM: ChannelForm = {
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

/*
 * The utility strings this page repeats. The legacy class tokens stay on every
 * element that already carried them - they are what the Playwright suite
 * queries - and the utilities are what actually draw the page once the legacy
 * sheet is gone.
 */
const UPPER_LABEL = "m-0 text-label font-semibold uppercase tracking-[0.08em] text-faint";
const MUTED_COPY = "m-0 text-xs leading-relaxed text-muted-foreground";
const TAG_ROW = "flex flex-wrap items-center gap-1.5";
const FORM_GRID = "grid grid-cols-1 gap-3 sm:grid-cols-2";
const FIELD_LABEL = "flex min-w-0 flex-col gap-1.5 text-label font-semibold uppercase tracking-[0.08em] text-faint";
const FIELD_WIDE = "sm:col-span-2";
const FIELD_WIDE_LABEL = `${FIELD_LABEL} ${FIELD_WIDE}`;
const SWITCH_LABEL =
  "flex min-w-0 items-center justify-between gap-3 rounded-lg border border-border-subtle bg-secondary px-3 py-2 text-sm font-medium text-foreground sm:col-span-2";
const TEXTAREA =
  "min-h-[112px] w-full resize-y rounded-md border border-border bg-secondary px-3 py-2 font-mono text-xs leading-relaxed text-foreground outline-none placeholder:text-faint focus:border-brand focus:ring-2 focus:ring-ring";
const PROBE_CARD = "flex min-w-0 flex-col gap-3 rounded-lg border border-border-subtle bg-secondary p-4";

const USAGE_GRID = "channel-usage-grid grid grid-cols-1 items-start gap-4 md:grid-cols-2 xl:grid-cols-3";
const USAGE_CARD =
  "channel-usage-card grid min-w-0 gap-4 overflow-hidden rounded-xl border border-border-subtle bg-card p-5 shadow-[var(--shadow-xs)] transition-[border-color,transform] hover:-translate-y-px hover:border-border-strong";
const USAGE_CARD_HEAD = "flex min-w-0 flex-wrap items-start justify-between gap-3";
const USAGE_METRICS = "grid grid-cols-2 gap-2.5 sm:grid-cols-3";
const USAGE_CARD_FOOTER = "flex min-w-0 flex-wrap items-center justify-between gap-3 text-xs leading-relaxed text-muted-foreground";
const DISABLED_HEADER =
  "flex w-full cursor-pointer flex-wrap items-center justify-between gap-3 rounded-lg border border-border-subtle bg-card px-4 py-3 text-left text-foreground transition-colors hover:bg-accent/40";

export function ProvidersPage() {
  const { t } = useI18n();
  return (
    <TabbedPage
      title={t("providers.title")}
      defaultTab="config"
      tabs={[
        { id: "config", label: t("providers.tabConfig"), element: <ChannelConfigPanel /> },
        { id: "usage", label: t("providers.tabUsage"), element: <ChannelUsagePanel />, actions: <ChannelUsageWindowControl /> },
      ]}
    />
  );
}

function ChannelUsageWindowControl() {
  const { t } = useI18n();
  const [searchParams, setSearchParams] = useSearchParams();
  const windowValue = normalizeAnalyticsWindow(searchParams.get("window") ?? undefined);
  const setWindow = (nextWindow: string) => {
    const next = new URLSearchParams(searchParams);
    setOrDeleteParam(next, "window", nextWindow === "today" ? "" : nextWindow);
    setSearchParams(next);
  };
  return <WindowToggle value={windowValue} onChange={setWindow} label={t("providers.analyticsWindow")} />;
}

/*
 * The default tab: channel configuration only. The list is read with
 * include_usage=0 and stays off the traffic realtime topics, so traffic
 * signals do not refetch it; usage lives on the separate usage tab.
 */
function ChannelConfigPanel() {
  const refresh = useRefresh();
  const navigate = useNavigate();
  const { t } = useI18n();
  const [searchParams, setSearchParams] = useSearchParams();
  const [formOpen, setFormOpen] = useState(false);
  const [disabledOpen, setDisabledOpen] = useState(false);
  const previousQuery = useRef("");
  const params = new URLSearchParams();
  params.set("include_usage", "0");
  // The channel list has a schema, so the read is parsed instead of asserted.
  const providers = useJSON(apiURL(apiPaths.providers, params), [], { schema: channelListSchema, realtime: false });
  const items = providers.data?.items || [];
  const rawQuery = searchParams.get("q") || "";
  const query = rawQuery.trim().toLowerCase();
  const activeItems = items.filter((item) => item.enabled === true);
  const disabledItems = items.filter((item) => item.enabled === false);
  const filteredActive = activeItems.filter((item) => matchesChannelQuery(item, query));
  const filteredDisabled = disabledItems.filter((item) => matchesChannelQuery(item, query));
  const visibleCount = filteredActive.length + filteredDisabled.length;
  const showDisabled = disabledItems.length > 0 && (!query || filteredDisabled.length > 0);

  // A matching search expands the disabled section so matching disabled
  // channels cannot silently vanish; clearing the search returns it to the
  // operator's collapsed default.
  useEffect(() => {
    if (query && filteredDisabled.length > 0) {
      setDisabledOpen(true);
    } else if (!query && previousQuery.current) {
      setDisabledOpen(false);
    }
    previousQuery.current = query;
  }, [query, filteredDisabled.length]);

  const setQuery = (value: string) => {
    const next = new URLSearchParams(searchParams);
    if (value) next.set("q", value);
    else next.delete("q");
    setSearchParams(next, { replace: true });
  };

  const clearFilters = () => {
    const next = new URLSearchParams(searchParams);
    next.delete("q");
    next.delete("status");
    setSearchParams(next, { replace: true });
  };

  let emptyActive: ReactNode;
  if (items.length === 0) {
    emptyActive = <EmptyState title={t("providers.none")} detail={t("providers.noneDetail")} className="m-5" />;
  } else if (filteredActive.length === 0 && query) {
    if (filteredDisabled.length > 0) {
      emptyActive = (
        <EmptyState
          title={t("providers.noMatchActive")}
          detail={t("providers.noMatchActiveDetail")}
          action={
            <Button variant="ghost" size="sm" type="button" onClick={clearFilters}>
              {t("providers.clearSearch")}
            </Button>
          }
          className="m-5"
        />
      );
    } else {
      emptyActive = (
        <EmptyState
          title={t("providers.noMatch")}
          detail={rawQuery.trim() ? t("providers.noMatchDetail", { query: rawQuery.trim() }) : undefined}
          action={
            <Button variant="ghost" size="sm" type="button" onClick={clearFilters}>
              {t("providers.clearSearch")}
            </Button>
          }
          className="m-5"
        />
      );
    }
  } else if (filteredActive.length === 0 && disabledItems.length > 0) {
    emptyActive = <EmptyState title={t("providers.noEnabledChannels")} detail={t("providers.noEnabledChannelsDetail")} className="m-5" />;
  }

  return (
    <>
      {providers.error ? <EmptyState title={t("providers.loadError")} detail={providers.error} tone="danger" /> : null}
      {providers.loading && !providers.data ? <EmptyState title={t("providers.loading")} detail={t("providers.loadingDetail")} /> : null}
      {providers.data ? <ChannelsFilters query={rawQuery} total={items.length} visible={visibleCount} onQuery={setQuery} /> : null}
      {providers.data ? (
        <Panel
          className="overflow-hidden"
          title={<h2 className="m-0 text-base font-semibold text-foreground">{t("providers.cards")}</h2>}
          actions={
            <div className={TAG_ROW}>
              <Button variant="primary" className="icon-text-button" type="button" onClick={() => setFormOpen(true)}>
                <Plus size={16} aria-hidden="true" />
                <span>{t("providers.new")}</span>
              </Button>
            </div>
          }
          bodyClassName="gap-0 p-0"
        >
          <ChannelsTable items={filteredActive} onRefresh={refresh} empty={emptyActive} />
        </Panel>
      ) : null}
      {providers.data && showDisabled ? (
        <section data-slot="channels-disabled" className="flex min-w-0 flex-col gap-3">
          <button
            type="button"
            aria-expanded={disabledOpen}
            aria-controls="channels-disabled-body"
            onClick={() => setDisabledOpen((open) => !open)}
            className={DISABLED_HEADER}
          >
            <span className="flex min-w-0 items-center gap-2">
              <ChevronDown
                className={cn("size-4 text-muted-foreground transition-transform", !disabledOpen && "-rotate-90")}
                aria-hidden="true"
              />
              <strong className="text-sm font-semibold text-foreground">
                {t("providers.disabledChannels", { count: formatCount(filteredDisabled.length) })}
              </strong>
            </span>
            <span className="text-xs text-faint">{disabledOpen ? t("common.hide") : t("common.show")}</span>
          </button>
          {disabledOpen ? (
            <div id="channels-disabled-body">
              <Panel className="overflow-hidden" bodyClassName="gap-0 p-0">
                <ChannelsTable slot="channels-disabled-table" items={filteredDisabled} onRefresh={refresh} />
              </Panel>
            </div>
          ) : null}
        </section>
      ) : null}
      {formOpen ? (
        <CreateProviderDialog
          onClose={() => setFormOpen(false)}
          onCreated={(item) => {
            setFormOpen(false);
            refresh();
            if (item?.id) navigate(buildProviderLink(item.id));
          }}
        />
      ) : null}
    </>
  );
}

/*
 * The usage tab: full GET /api/channels?window=... (summary + trends). The
 * window toggle is rendered in the page header by the tab's actions slot, so
 * it only exists while this tab is mounted.
 */
function ChannelUsagePanel() {
  const { t } = useI18n();
  const [searchParams] = useSearchParams();
  const windowValue = normalizeAnalyticsWindow(searchParams.get("window") ?? undefined);
  const params = new URLSearchParams();
  params.set("window", windowValue);
  const channels = useJSON(apiURL(apiPaths.providers, params), [windowValue], { schema: channelListSchema });
  const items = channels.data?.items || [];
  const sortedItems = useMemo(() => sortUsageChannels(items), [items]);
  const totals = useMemo(() => summarizeProviders(items), [items]);
  const chartItems = useMemo(() => buildProviderTrendItems(items), [items]);
  const chartSeries = useMemo(() => usageChartSeries(items), [items]);
  const hasTrends = chartItems.length > 0 && chartSeries.length > 0;

  return (
    <>
      <StatStrip columns={5} className="mb-0" aria-label={t("providers.usageTotals")}>
        <Stat label={t("providers.title")} value={formatCount(items.length)} />
        <Stat label={t("providers.enabled")} value={formatCount(totals.enabled)} />
        <Stat label={t("overview.requests")} value={formatCount(totals.requests)} />
        <Stat label={t("common.failed")} value={formatCount(totals.failed)} tone={totals.failed ? "danger" : "default"} />
        <Stat label={t("overview.tokens")} value={formatCount(totals.tokens)} detail={usageCoverageDetail(totals.missing, t)} />
      </StatStrip>
      {channels.error ? <EmptyState title={t("providers.loadError")} detail={channels.error} tone="danger" /> : null}
      {channels.loading && !channels.data ? <EmptyState title={t("providers.loading")} detail={t("providers.loadingDetail")} /> : null}
      {channels.data ? (
        items.length ? (
          <>
            <Panel
              title={<h2 className="m-0 text-base font-semibold text-foreground">{t("channelDetail.providerUsage")}</h2>}
              bodyClassName="gap-4"
            >
              <section className={USAGE_GRID} aria-label={t("channelDetail.providerUsage")}>
                {sortedItems.map((channel) => (
                  <ChannelUsageCard key={channel.id} channel={channel} windowValue={windowValue} />
                ))}
              </section>
            </Panel>
            <Panel title={<h2 className="m-0 text-base font-semibold text-foreground">{t("overview.trend")}</h2>} bodyClassName="gap-4">
              {hasTrends ? (
                <div className="grid grid-cols-1 gap-4 sm:grid-cols-2 usage-chart-grid chart-grid-two">
                  <section className="flex min-w-0 flex-col gap-3 rounded-lg border border-border-subtle bg-secondary p-4 usage-chart-panel">
                    <div className={cn(UPPER_LABEL, "breakdown-title")}>{t("providers.requestsByProvider")}</div>
                    <MultiLineChart items={chartItems} series={chartSeries} metric="request_count" />
                  </section>
                  <section className="flex min-w-0 flex-col gap-3 rounded-lg border border-border-subtle bg-secondary p-4 usage-chart-panel">
                    <div className={cn(UPPER_LABEL, "breakdown-title")}>{t("providers.tokensByProvider")}</div>
                    <MultiLineChart items={chartItems} series={chartSeries} metric="total_tokens" />
                  </section>
                </div>
              ) : (
                <EmptyState compact title={t("common.noTrend")} />
              )}
            </Panel>
          </>
        ) : (
          <EmptyState title={t("providers.none")} detail={t("providers.noneDetail")} />
        )
      ) : null}
    </>
  );
}

function ChannelUsageCard({ channel, windowValue }: { channel: Channel; windowValue: string }) {
  const { t, language } = useI18n();
  const summary: Partial<UsageSummary> = channel.summary || {};
  const planLabel = language === "en" ? channel.plan_name : channel.plan_name_zh || channel.plan_name;
  const failed = Number(summary.failed_request || 0);
  return (
    <Link data-slot="channel-usage-card" className={USAGE_CARD} to={buildProviderLink(channel.id, windowValue)}>
      <div className={USAGE_CARD_HEAD}>
        <div className="min-w-0">
          <p className="eyebrow m-0 text-label font-semibold uppercase tracking-[0.08em] text-faint">{t("providers.title")}</p>
          <h3 className="m-0 text-lg leading-[1.2] font-semibold text-foreground [overflow-wrap:anywhere]">{channel.name || channel.id}</h3>
        </div>
        <div className="trace-tag-group flex flex-wrap items-center gap-1.5">
          <InlineTag tone={channel.enabled ? "green" : "default"}>{channel.enabled ? t("common.enabled") : t("common.disabled")}</InlineTag>
          {planLabel ? <InlineTag tone="accent">{planLabel}</InlineTag> : null}
          {channel.provider_preset && channel.plugin_enabled === false ? (
            <InlineTag tone="danger">{t("providers.pluginDisabled")}</InlineTag>
          ) : null}
        </div>
      </div>
      <div className={USAGE_METRICS}>
        <TileMetric label={t("common.requests")} value={formatCount(summary.request_count)} />
        <TileMetric label={t("common.failed")} value={formatCount(failed)} danger={failed > 0} />
        <TileMetric
          label={t("common.tokens")}
          value={formatCount(summary.total_tokens)}
          detail={usageCoverageDetail(summary.missing_usage_request, t)}
        />
        <TileMetric
          label={t("overview.rpm")}
          value={formatCount(summary.current_rpm ?? 0)}
          detail={t("overview.rateAvgDetail", { avg: formatRateAvg(summary.avg_rpm ?? 0) })}
        />
        <TileMetric
          label={t("overview.tpm")}
          value={formatCount(summary.current_tpm ?? 0)}
          detail={t("overview.rateAvgDetail", { avg: formatRateAvg(summary.avg_tpm ?? 0) })}
        />
        <TileMetric
          label={t("providers.models")}
          value={`${formatCount(channel.enabled_model_count)} / ${formatCount(channel.model_count)}`}
          detail={channel.enabled_model_count === 0 ? t("channels.noEnabledModels") : undefined}
        />
      </div>
      <div className={USAGE_CARD_FOOTER}>
        <span className="min-w-0 truncate">{channel.provider_preset || channel.base_url}</span>
        <span className="whitespace-nowrap text-faint">{formatDateTime(summary.last_seen)}</span>
      </div>
    </Link>
  );
}

const OPENAI_INTERFACES: ChannelInterfaces = { chat_completions: true, responses: false, messages: false, gemini: false };

const FAMILY_INTERFACES: Record<string, ChannelInterfaces> = {
  openai_compatible: OPENAI_INTERFACES,
  anthropic_messages: { chat_completions: false, responses: false, messages: true, gemini: false },
  google_genai: { chat_completions: false, responses: false, messages: false, gemini: true },
  vertex_native: { chat_completions: false, responses: false, messages: false, gemini: true },
};

/** The OpenAI-compatible routing profile; also the create form's default. */
const OPENAI_ROUTING_PROFILE = "openai_default";

const FAMILY_ROUTING: Record<string, string> = {
  openai_compatible: OPENAI_ROUTING_PROFILE,
  anthropic_messages: "anthropic_default",
  google_genai: "google_ai_studio",
  vertex_native: "vertex_express",
};

export const INTERFACE_OPTIONS: readonly [ProtocolName, string][] = [
  ["chat_completions", "providers.interfaceChat"],
  ["responses", "providers.interfaceResponses"],
  ["messages", "providers.interfaceMessages"],
  ["gemini", "providers.interfaceGemini"],
];

function protocolLabels(protocols: readonly string[] | undefined, t: Translate): string[] {
  const labels: Record<string, string> = {
    chat_completions: t("providers.interfaceChat"),
    responses: t("providers.interfaceResponses"),
    messages: t("providers.interfaceMessages"),
    gemini: t("providers.interfaceGemini"),
  };
  return (protocols || []).map((protocol) => labels[protocol] || protocol);
}

function emptyInterfaces(): ChannelInterfaces {
  return { chat_completions: false, responses: false, messages: false, gemini: false };
}

function familyInterfaces(family: string): ChannelInterfaces {
  return { ...(FAMILY_INTERFACES[family] ?? OPENAI_INTERFACES) };
}

function primaryAPIType(interfaces: Partial<ChannelInterfaces> | null | undefined): string {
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
export function familyForInterfaces(interfaces: Partial<ChannelInterfaces> | null | undefined, fallback = "openai_compatible"): string {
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
export function deriveCustomChannelRouting(
  interfaces: Partial<ChannelInterfaces> | null | undefined,
  current: Partial<ChannelRoutingProjection> = {},
): ChannelRoutingProjection {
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

export function interfacesFromCapabilities(capabilities: unknown): ChannelInterfaces {
  const out = emptyInterfaces();
  if (!capabilities || typeof capabilities !== "object") return out;
  const source = capabilities as Partial<Record<string, unknown>>;
  out.chat_completions = source.chat_completions === true;
  out.responses = source.responses === true;
  out.messages = source.messages === true;
  out.gemini = source.gemini_generate_content === true;
  return out;
}

function isProtocolName(value: string): value is ProtocolName {
  return value === "chat_completions" || value === "responses" || value === "messages" || value === "gemini";
}

function interfacesFromProtocols(protocols: readonly string[] | undefined): ChannelInterfaces {
  const out = emptyInterfaces();
  for (const protocol of protocols || []) {
    if (isProtocolName(protocol)) out[protocol] = true;
  }
  return out;
}

export function capabilitiesFromInterfaces(interfaces: Partial<ChannelInterfaces> = {}): ChannelCapabilityPayload {
  return {
    chat_completions: Boolean(interfaces.chat_completions),
    responses: Boolean(interfaces.responses),
    messages: Boolean(interfaces.messages),
    gemini_generate_content: Boolean(interfaces.gemini),
  };
}

function splitModelList(value: unknown): string[] {
  const seen = new Set<string>();
  const out: string[] = [];
  for (const raw of String(value || "").split(/[\n,]/)) {
    const model = raw.trim();
    if (!model || seen.has(model.toLowerCase())) continue;
    seen.add(model.toLowerCase());
    out.push(model);
  }
  return out;
}

type CreateProviderDialogProps = {
  onClose: () => void;
  onCreated: (item: Channel) => void;
};

function CreateProviderDialog({ onClose, onCreated }: CreateProviderDialogProps) {
  const { t, language } = useI18n();
  // The dialog is only mounted while the form is open, so the preset catalogue
  // and the provider catalogue load when the reader opens it rather than with
  // the channel list.
  const presets = useJSON<ProviderPresetPayload>(apiPaths.providerPresets, []);
  const catalog = useJSON<ProviderCatalogPayload>(apiPaths.providerCatalog, []);
  const presetData = presets.data;
  const [mode, setMode] = useState("official");
  const [form, setForm] = useState<ChannelForm>(() => ({ ...DEFAULT_FORM, interfaces: familyInterfaces("openai_compatible") }));
  const [selectedCatalogID, setSelectedCatalogID] = useState("");
  const [catalogQuery, setCatalogQuery] = useState("");
  const [advancedOpen, setAdvancedOpen] = useState(false);
  const [probeReport, setProbeReport] = useState<ProviderProbeReport | null>(null);
  // The plugin detail drawer opened from the link icon; read-only here so the
  // form behind it keeps its state.
  const [pluginDetail, setPluginDetail] = useState<ProviderCatalogItem | null>(null);

  const presetsByID = useMemo(() => {
    const map = new Map<string, ProviderPresetItem>();
    for (const preset of presetData?.presets || []) {
      map.set(preset.id, preset);
    }
    return map;
  }, [presetData]);
  const catalogItems = useMemo<ProviderCatalogItem[]>(() => (Array.isArray(catalog.data?.items) ? catalog.data.items : []), [catalog.data]);
  const filteredCatalog = useMemo(() => {
    const query = catalogQuery.trim().toLowerCase();
    if (!query) return catalogItems;
    return catalogItems.filter((item) => {
      const text = [item.id, item.name, ...(item.protocols || [])].join(" ").toLowerCase();
      return text.includes(query);
    });
  }, [catalogItems, catalogQuery]);
  const selectedCatalogItem = catalogItems.find((item) => item.id === selectedCatalogID) || null;
  const selectedProjection = selectedCatalogItem ? (projectPlan(selectedCatalogItem, form.plan) as ProjectedPlan) : null;
  const selectedPlan = selectedProjection?.plan || null;
  const presetState = buildPresetState(presetData, form.provider_preset, form.routing_profile);
  const customRoutingState: PresetState = {
    ...presetState,
    routingOptions: [FAMILY_ROUTING[form.protocol_family] || "", ...presetState.routingOptions].filter(
      (value, index, all) => value && all.indexOf(value) === index,
    ),
  };

  const updateForm: ChannelFormChange = (key, value) => {
    setForm((current) => normalizePresetSelection({ ...current, [key]: value }, presetData, key));
  };

  const toggleInterface = (key: ProtocolName, checked: boolean) => {
    setForm((current) => {
      const interfaces: ChannelInterfaces = { ...(current.interfaces ?? emptyInterfaces()), [key]: checked };
      return { ...current, interfaces, ...deriveCustomChannelRouting(interfaces, current) };
    });
  };

  const changeMode = (next: string) => {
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
        routing_profile: OPENAI_ROUTING_PROFILE,
        interfaces: familyInterfaces("openai_compatible"),
      }));
      return;
    }
    setForm((current) => ({ ...current, provider_preset: "", plan: "", base_url: "", endpoints: {} }));
  };

  const applyCatalogPreset = (item: ProviderCatalogItem, planId = "") => {
    const spec: Partial<ProviderPresetItem> = presetsByID.get(item.id) || {};
    // The selected plan's endpoints override the preset defaults; one channel
    // carries every protocol surface (OpenAI /v1 and Anthropic /apps/anthropic,
    // for example) with a single key.
    const projected = projectPlan(item, planId) as ProjectedPlan;
    const protocols = projected.protocols.length ? projected.protocols : spec.protocols || [];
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
    const family =
      spec.protocol_family ||
      (primaryProtocol === "messages" ? "anthropic_messages" : primaryProtocol === "gemini" ? "google_genai" : "openai_compatible");
    const apiType =
      primaryProtocol === "messages"
        ? "messages"
        : primaryProtocol === "gemini"
          ? "gemini_generate_content"
          : primaryProtocol === "responses"
            ? "responses"
            : "chat_completions";
    const baseURL =
      endpoints[primaryProtocol] || endpoints.chat_completions || endpoints.responses || endpoints.messages || endpoints.gemini || "";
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
      routing_profile:
        spec.routing_profile ||
        (Array.isArray(spec.allowed_profiles) ? spec.allowed_profiles[0] : "") ||
        FAMILY_ROUTING[family] ||
        current.routing_profile,
      base_url: baseURL,
      endpoints: { ...endpoints },
      model_resource: family === "vertex_native" && !current.model_resource ? "publishers/google/models" : current.model_resource,
      interfaces,
    }));
  };

  const detectProvider = useWriteMutation({
    mutationFn: () => postJSON(apiPaths.providerProbePreview, providerProbePreviewPayload(form)),
    error: "providers.probeFailed",
    onSuccess: (report: ProviderProbeReport) => {
      setProbeReport(report);
      setAdvancedOpen(true);
    },
    onError: (err: { payload?: ProviderProbeReport }) => {
      if (err.payload?.status) {
        setProbeReport(err.payload);
      }
    },
  });
  const applyProbeSuggestions = () => {
    const report: Partial<ProviderProbeReport> = probeReport || {};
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
    onSuccess: (result: Channel) => onCreated(result),
  });

  const anyInterface = Object.values(form.interfaces || {}).some(Boolean);
  const canCreate =
    mode === "official"
      ? Boolean(selectedCatalogID && form.name.trim() && form.base_url.trim())
      : Boolean(form.name.trim() && form.base_url.trim() && anyInterface);

  const submit = (event: FormEvent<HTMLFormElement>) => {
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
          if (next) return;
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
        <DialogContent
          className={cn(
            "flex max-h-[86vh] w-[620px] max-w-[92vw] flex-col gap-4 overflow-y-auto rounded-xl border border-border-subtle bg-card p-5 text-foreground shadow-lg",
            "provider-create-modal",
          )}
        >
          <form className="flex flex-col gap-4" onSubmit={submit}>
            <DialogHeader className="mb-0">
              <div>
                <p className={cn(UPPER_LABEL, "eyebrow")}>{t("providers.configuration")}</p>
                <DialogTitle>{t("providers.create")}</DialogTitle>
              </div>
              <DialogClose asChild>
                <Button variant="default" size="icon" type="button" aria-label={t("common.close")}>
                  x
                </Button>
              </DialogClose>
            </DialogHeader>
            <div
              className="flex gap-1 rounded-lg border border-border-subtle bg-secondary p-1 provider-mode-tabs"
              role="tablist"
              aria-label={t("providers.create")}
            >
              <button
                type="button"
                role="tab"
                aria-selected={mode === "official"}
                className={cn(
                  "min-h-8 flex-1 cursor-pointer rounded-md border border-transparent bg-transparent px-3 text-sm font-medium text-muted-foreground transition-colors outline-none hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring",
                  mode === "official" && "border-border-subtle bg-card font-semibold text-foreground",
                  "provider-mode-tab",
                  mode === "official" && "is-active",
                )}
                onClick={() => changeMode("official")}
              >
                {t("providers.modeOfficial")}
              </button>
              <button
                type="button"
                role="tab"
                aria-selected={mode === "custom"}
                className={cn(
                  "min-h-8 flex-1 cursor-pointer rounded-md border border-transparent bg-transparent px-3 text-sm font-medium text-muted-foreground transition-colors outline-none hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring",
                  mode === "custom" && "border-border-subtle bg-card font-semibold text-foreground",
                  "provider-mode-tab",
                  mode === "custom" && "is-active",
                )}
                onClick={() => changeMode("custom")}
              >
                {t("providers.modeCustom")}
              </button>
            </div>
            {mode === "official" ? (
              <div className={cn(FORM_GRID, "provider-form provider-form-modal")}>
                <label className={FIELD_LABEL} htmlFor="provider-name">
                  {t("providers.name")}
                  <Input
                    id="provider-name"
                    required
                    value={form.name}
                    onChange={(event) => updateForm("name", event.target.value)}
                    placeholder="OpenAI Primary"
                  />
                </label>
                <label className={FIELD_LABEL} htmlFor="provider-api-key">
                  {t("providers.apiKey")}
                  <Input
                    id="provider-api-key"
                    type="password"
                    value={form.api_key}
                    onChange={(event) => updateForm("api_key", event.target.value)}
                    placeholder={planKeyPlaceholder(selectedPlan)}
                  />
                </label>
                <div
                  className={cn(
                    "flex min-w-0 flex-col gap-2.5 rounded-lg border border-border-subtle bg-secondary p-3",
                    FIELD_WIDE,
                    "provider-form-wide provider-catalog-panel",
                  )}
                >
                  <div className="flex flex-wrap items-end justify-between gap-3 provider-catalog-head">
                    <div>
                      <strong className="text-sm font-semibold text-foreground">{t("providers.selectProvider")}</strong>
                    </div>
                    {catalogItems.length >= 9 ? (
                      <Input
                        type="search"
                        value={catalogQuery}
                        onChange={(event) => setCatalogQuery(event.target.value)}
                        placeholder={t("providers.searchProviders")}
                        aria-label={t("providers.searchProviders")}
                        className="w-full max-w-[280px]"
                      />
                    ) : null}
                  </div>
                  <div className="max-h-[320px] overflow-y-auto pr-0.5 provider-catalog-scroll">
                    <div className="grid grid-cols-2 items-start gap-2 p-0.5 max-[420px]:grid-cols-1 provider-catalog-grid">
                      {filteredCatalog.map((item) => (
                        <button
                          key={item.id}
                          type="button"
                          aria-pressed={selectedCatalogID === item.id}
                          className={cn(
                            "grid min-h-[66px] w-full min-w-0 content-start gap-1 rounded-md border border-border bg-card px-2.5 py-2 text-left text-xs text-foreground transition-colors outline-none hover:border-brand focus-visible:ring-2 focus-visible:ring-ring",
                            selectedCatalogID === item.id && "border-brand ring-1 ring-brand",
                            "provider-catalog-card",
                            selectedCatalogID === item.id && "is-selected",
                          )}
                          onClick={() => applyCatalogPreset(item)}
                        >
                          <strong className="text-sm font-semibold text-foreground">{localizedName(item, language)}</strong>
                          <span className="break-words text-muted-foreground">{protocolLabels(item.protocols, t).join(" · ") || "—"}</span>
                          {item.plans?.length ? (
                            <span className={cn("break-words text-xs text-muted-foreground", "trace-subline")}>
                              {item.plans.map((plan) => planDisplayName(plan, language)).join(" / ")}
                            </span>
                          ) : null}
                        </button>
                      ))}
                      {!filteredCatalog.length ? (
                        catalog.loading && !catalog.data ? (
                          <p className={cn(MUTED_COPY, "provider-form-wide trace-subline col-span-full")}>{t("common.loading")}</p>
                        ) : catalogItems.length === 0 ? (
                          <p className={cn(MUTED_COPY, "provider-form-wide trace-subline col-span-full")}>
                            {t("providers.catalogNoPlugins")}{" "}
                            <Link className="text-brand underline-offset-2 hover:underline" to="/plugins" onClick={onClose}>
                              {t("providers.catalogNoPluginsLink")}
                            </Link>
                          </p>
                        ) : (
                          <p className={cn(MUTED_COPY, "provider-form-wide trace-subline col-span-full")}>{t("providers.catalogEmpty")}</p>
                        )
                      ) : null}
                    </div>
                  </div>
                </div>
                {selectedCatalogItem ? (
                  <div
                    className={cn(
                      "flex min-w-0 flex-wrap items-center justify-between gap-2 rounded-lg border border-border-subtle bg-card px-3 py-2 text-sm",
                      FIELD_WIDE,
                      "provider-form-wide provider-selected-row",
                    )}
                  >
                    <strong className="min-w-0 font-semibold break-words text-foreground">
                      {localizedName(selectedCatalogItem, language)}
                    </strong>
                    <Button
                      variant="ghost"
                      size="icon"
                      type="button"
                      className="provider-plugin-link"
                      title={t("providers.viewPlugin")}
                      aria-label={t("providers.viewPlugin")}
                      onClick={() => setPluginDetail(selectedCatalogItem)}
                    >
                      <Link2 size={14} aria-hidden="true" />
                    </Button>
                  </div>
                ) : null}
                {selectedCatalogItem?.plans?.length ? (
                  <label className={cn(FIELD_WIDE_LABEL, "provider-form-wide")} htmlFor="provider-plan">
                    {t("providers.plan")}
                    <Select
                      value={form.plan || "__default"}
                      onValueChange={(value) => applyCatalogPreset(selectedCatalogItem, value === "__default" ? "" : value)}
                    >
                      <SelectTrigger id="provider-plan">
                        <SelectValue />
                      </SelectTrigger>
                      <SelectContent>
                        <SelectItem value="__default">{t("providers.planDefault")}</SelectItem>
                        {selectedCatalogItem.plans.map((plan) => (
                          <SelectItem key={plan.id} value={plan.id}>
                            {planDisplayName(plan, language)}
                          </SelectItem>
                        ))}
                      </SelectContent>
                    </Select>
                  </label>
                ) : null}
                <label className={cn(FIELD_WIDE_LABEL, "provider-form-wide")}>
                  {t("providers.models")}
                  <textarea
                    className={TEXTAREA}
                    value={form.models}
                    onChange={(event) => updateForm("models", event.target.value)}
                    placeholder={t("providers.modelsHint")}
                    spellCheck={false}
                  />
                </label>
                {/* biome-ignore lint/a11y/noLabelWithoutControl: the Switch renders its own labelled Radix button (the `label` prop is its aria-label); this wrapper only carries the form-check class */}
                <label className={cn(SWITCH_LABEL, "provider-form-check provider-form-wide")}>
                  {t("providers.enabled")}
                  <Switch
                    checked={Boolean(form.enabled)}
                    onChange={(enabled) => updateForm("enabled", enabled)}
                    label={t("providers.enabled")}
                  />
                </label>
              </div>
            ) : (
              <div className={cn(FORM_GRID, "provider-form provider-form-modal")}>
                <label className={FIELD_LABEL} htmlFor="provider-custom-name">
                  {t("providers.name")}
                  <Input
                    id="provider-custom-name"
                    required
                    value={form.name}
                    onChange={(event) => updateForm("name", event.target.value)}
                    placeholder="My provider"
                  />
                </label>
                <label className={FIELD_LABEL} htmlFor="provider-custom-base-url">
                  {t("providers.baseURL")}
                  <Input
                    id="provider-custom-base-url"
                    required
                    value={form.base_url}
                    onChange={(event) => updateForm("base_url", event.target.value)}
                    placeholder="https://api.example.com/v1"
                    spellCheck={false}
                  />
                </label>
                <label className={FIELD_LABEL} htmlFor="provider-custom-api-key">
                  {t("providers.apiKey")}
                  <Input
                    id="provider-custom-api-key"
                    type="password"
                    value={form.api_key}
                    onChange={(event) => updateForm("api_key", event.target.value)}
                    placeholder={t("providers.optional")}
                  />
                </label>
                <fieldset
                  className={cn(
                    "min-w-0 rounded-lg border border-border-subtle bg-secondary p-3",
                    FIELD_WIDE,
                    "provider-interface-fieldset provider-form-wide",
                  )}
                >
                  <legend className="px-1 text-label font-semibold uppercase tracking-[0.08em] text-faint">
                    {t("providers.supportedInterfaces")}
                  </legend>
                  <div className="flex flex-wrap gap-x-4 gap-y-2 provider-interface-grid">
                    {INTERFACE_OPTIONS.map(([key, labelKey]) => (
                      <label className="flex items-center gap-2 text-sm text-foreground checkbox-row" key={key}>
                        <input
                          className="size-4 accent-brand"
                          type="checkbox"
                          checked={Boolean(form.interfaces?.[key])}
                          onChange={(event) => toggleInterface(key, event.target.checked)}
                        />
                        {t(labelKey)}
                      </label>
                    ))}
                  </div>
                </fieldset>
                <label className={cn(FIELD_WIDE_LABEL, "provider-form-wide")}>
                  {t("providers.models")}
                  <textarea
                    className={TEXTAREA}
                    value={form.models}
                    onChange={(event) => updateForm("models", event.target.value)}
                    placeholder={t("providers.modelsHint")}
                    spellCheck={false}
                  />
                </label>
                {/* biome-ignore lint/a11y/noLabelWithoutControl: the Switch renders its own labelled Radix button (the `label` prop is its aria-label); this wrapper only carries the form-check class */}
                <label className={cn(SWITCH_LABEL, "provider-form-check provider-form-wide")}>
                  {t("providers.enabled")}
                  <Switch
                    checked={Boolean(form.enabled)}
                    onChange={(enabled) => updateForm("enabled", enabled)}
                    label={t("providers.enabled")}
                  />
                </label>
              </div>
            )}
            <div className="flex flex-wrap items-center gap-2.5 provider-form-actions">
              <Button
                variant="ghost"
                type="button"
                onClick={() => detectProvider.mutate()}
                disabled={detectProvider.isPending || !form.base_url.trim()}
              >
                {detectProvider.isPending ? t("providers.detecting") : t("providers.detect")}
              </Button>
              <Button variant="ghost" type="button" onClick={() => setAdvancedOpen((open) => !open)}>
                {advancedOpen ? t("providers.hideAdvanced") : t("providers.advanced")}
              </Button>
            </div>
            {probeReport ? <ProviderProbeSuggestionPanel report={probeReport} onApply={applyProbeSuggestions} /> : null}
            {advancedOpen ? (
              <div className={cn(FORM_GRID, "provider-form provider-form-modal")}>
                {mode === "official" ? (
                  <label className={cn(FIELD_WIDE_LABEL, "provider-form-wide")} htmlFor="provider-advanced-base-url">
                    {t("providers.baseURL")}
                    <Input
                      id="provider-advanced-base-url"
                      value={form.base_url}
                      onChange={(event) => updateForm("base_url", event.target.value)}
                      placeholder={t("providers.baseURLHint")}
                      spellCheck={false}
                    />
                  </label>
                ) : null}
                <ProviderAdvancedFields
                  form={form}
                  presetState={customRoutingState}
                  onChange={updateForm}
                  includeHeaders={false}
                  showProtocolSelectors={mode === "official"}
                />
              </div>
            ) : null}
            <DialogFooter className="mt-0 flex flex-wrap justify-end gap-2">
              <Button variant="ghost" type="button" onClick={onClose}>
                {t("providers.cancel")}
              </Button>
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

function createChannelPayload(form: ChannelForm, mode: string, selectedCatalogID: string): ChannelCreatePayload {
  return {
    name: form.name,
    base_url: form.base_url,
    provider_preset: mode === "official" ? selectedCatalogID : "",
    plan: mode === "official" ? form.plan || "" : "",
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

function buildProviderTrendItems(items: readonly Channel[]): ProviderTrendPoint[] {
  const times: string[] = [];
  const byTime = new Map<string, ProviderTrendPoint>();
  for (const provider of items) {
    for (const trend of provider.trends || []) {
      const key = trend.time;
      if (!byTime.has(key)) {
        times.push(key);
        byTime.set(key, { time: key, series: {} });
      }
      const bucket = byTime.get(key);
      if (bucket) {
        bucket.series[provider.id] = trend;
      }
    }
  }
  times.sort();
  return times.map((time) => byTime.get(time)).filter((point): point is ProviderTrendPoint => point !== undefined);
}

type MetricProps = {
  label: ReactNode;
  value: ReactNode;
  detail?: ReactNode;
};

function Metric({ label, value, detail = "" }: MetricProps) {
  return (
    <span className="detail-meta-pill flex min-w-0 flex-col items-start gap-0.5 rounded-lg border border-border-subtle bg-card px-3 py-2 whitespace-normal">
      <span className="detail-meta-label text-label font-semibold uppercase tracking-[0.08em] text-faint">{label}</span>
      <strong className="text-sm font-semibold break-words tabular-nums text-foreground">{value}</strong>
      {detail ? <small className="text-xs leading-relaxed text-muted-foreground">{detail}</small> : null}
    </span>
  );
}

const ENDPOINT_PROTOCOLS: readonly ProtocolName[] = ["chat_completions", "responses", "messages", "gemini"];

type ProviderAdvancedFieldsProps = {
  form: Partial<ChannelForm>;
  presetState: PresetState;
  onChange: ChannelFormChange;
  includeHeaders?: boolean;
  showProtocolSelectors?: boolean;
};

export function ProviderAdvancedFields({
  form,
  presetState,
  onChange,
  includeHeaders = false,
  showProtocolSelectors = true,
}: ProviderAdvancedFieldsProps) {
  const { t } = useI18n();
  return (
    <>
      {showProtocolSelectors ? (
        <>
          <label className={FIELD_LABEL} htmlFor="provider-api-type">
            {t("providers.apiType")}
            <Select value={form.api_type || "chat_completions"} onValueChange={(next) => onChange("api_type", next)}>
              <SelectTrigger id="provider-api-type" aria-label={t("providers.apiType")} className="w-full">
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                {API_TYPE_OPTIONS.map((item) => (
                  <SelectItem key={item.value} value={item.value}>
                    {item.label}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          </label>
          <label className={FIELD_LABEL} htmlFor="provider-protocol-family">
            {t("providers.protocol")}
            <Select value={form.protocol_family || ""} onValueChange={(next) => onChange("protocol_family", next)}>
              <SelectTrigger id="provider-protocol-family" aria-label={t("providers.protocol")} className="w-full">
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                {presetState.protocolOptions.map((item) => (
                  <SelectItem key={item} value={item}>
                    {item}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          </label>
        </>
      ) : null}
      <label className={FIELD_LABEL} htmlFor="provider-routing-profile">
        {t("providers.routingProfile")}
        <Select value={form.routing_profile || ""} onValueChange={(next) => onChange("routing_profile", next)}>
          <SelectTrigger id="provider-routing-profile" aria-label={t("providers.routingProfile")} className="w-full">
            <SelectValue />
          </SelectTrigger>
          <SelectContent>
            {presetState.routingOptions.map((item) => (
              <SelectItem key={item} value={item}>
                {item}
              </SelectItem>
            ))}
          </SelectContent>
        </Select>
      </label>
      {presetState.needsAPIVersion ? (
        <label className={FIELD_LABEL} htmlFor="provider-api-version">
          {t("providers.apiVersion")}
          <Input
            id="provider-api-version"
            value={form.api_version || ""}
            onChange={(event) => onChange("api_version", event.target.value)}
            placeholder={presetState.apiVersionPlaceholder}
          />
        </label>
      ) : null}
      {presetState.needsDeployment ? (
        <label className={FIELD_LABEL} htmlFor="provider-deployment">
          {t("providers.deployment")}
          <Input
            id="provider-deployment"
            value={form.deployment || ""}
            onChange={(event) => onChange("deployment", event.target.value)}
            placeholder="gpt-4o-mini"
          />
        </label>
      ) : null}
      {presetState.needsProject ? (
        <label className={FIELD_LABEL} htmlFor="provider-project">
          {t("providers.project")}
          <Input
            id="provider-project"
            value={form.project || ""}
            onChange={(event) => onChange("project", event.target.value)}
            placeholder="my-gcp-project"
          />
        </label>
      ) : null}
      {presetState.needsLocation ? (
        <label className={FIELD_LABEL} htmlFor="provider-location">
          {t("providers.location")}
          <Input
            id="provider-location"
            value={form.location || ""}
            onChange={(event) => onChange("location", event.target.value)}
            placeholder="us-central1"
          />
        </label>
      ) : null}
      {presetState.needsModelResource ? (
        <label className={cn(FIELD_WIDE_LABEL, "provider-form-wide")} htmlFor="provider-model-resource">
          {t("providers.modelResource")}
          <Input
            id="provider-model-resource"
            value={form.model_resource || ""}
            onChange={(event) => onChange("model_resource", event.target.value)}
            placeholder="publishers/google/models/gemini-2.5-flash"
          />
        </label>
      ) : null}
      <p className={cn(MUTED_COPY, FIELD_WIDE, "provider-form-wide trace-subline")}>{t("providers.endpointsHint")}</p>
      {ENDPOINT_PROTOCOLS.map((protocol) => (
        <label className={FIELD_LABEL} key={protocol} htmlFor={`provider-endpoint-${protocol}`}>
          {t(`providers.endpoint.${protocol}`)}
          <Input
            id={`provider-endpoint-${protocol}`}
            value={form.endpoints?.[protocol] || ""}
            onChange={(event) => onChange("endpoints", { ...(form.endpoints || {}), [protocol]: event.target.value })}
            placeholder="https://..."
            spellCheck={false}
          />
        </label>
      ))}
      <label className={FIELD_LABEL} htmlFor="provider-priority">
        {t("providers.priority")}
        <Input id="provider-priority" type="number" value={form.priority} onChange={(event) => onChange("priority", event.target.value)} />
      </label>
      <label className={FIELD_LABEL} htmlFor="provider-weight">
        {t("providers.weight")}
        <Input
          id="provider-weight"
          type="number"
          step="0.1"
          value={form.weight}
          onChange={(event) => onChange("weight", event.target.value)}
        />
      </label>
      <label className={FIELD_LABEL} htmlFor="provider-capacity">
        {t("providers.capacity")}
        <Input
          id="provider-capacity"
          type="number"
          step="0.1"
          value={form.capacity_hint}
          onChange={(event) => onChange("capacity_hint", event.target.value)}
        />
      </label>
      {/* biome-ignore lint/a11y/noLabelWithoutControl: the Switch renders its own labelled Radix button (the `label` prop is its aria-label); this wrapper only carries the form-check class */}
      <label className={cn(SWITCH_LABEL, "provider-form-check provider-form-wide")}>
        {t("providers.networkProxy")}
        <Switch
          checked={Boolean(form.proxy_enabled)}
          onChange={(enabled) => onChange("proxy_enabled", enabled)}
          label={t("providers.networkProxy")}
        />
      </label>
      <p className={cn(MUTED_COPY, FIELD_WIDE, "provider-form-wide trace-subline")}>{t("providers.networkProxyHint")}</p>
      {form.proxy_enabled ? (
        <>
          <label className={FIELD_LABEL} htmlFor="provider-proxy-http">
            {t("providers.proxyHTTP")}
            <Input
              id="provider-proxy-http"
              value={form.proxy_http || ""}
              onChange={(event) => onChange("proxy_http", event.target.value)}
              placeholder="http://127.0.0.1:7890"
              spellCheck={false}
            />
          </label>
          <label className={FIELD_LABEL} htmlFor="provider-proxy-https">
            {t("providers.proxyHTTPS")}
            <Input
              id="provider-proxy-https"
              value={form.proxy_https || ""}
              onChange={(event) => onChange("proxy_https", event.target.value)}
              placeholder={form.proxy_http || "http://127.0.0.1:7890"}
              spellCheck={false}
            />
          </label>
          <label className={cn(FIELD_WIDE_LABEL, "provider-form-wide")} htmlFor="provider-proxy-no-proxy">
            {t("providers.proxyNoProxy")}
            <Input
              id="provider-proxy-no-proxy"
              value={form.proxy_no_proxy || ""}
              onChange={(event) => onChange("proxy_no_proxy", event.target.value)}
              placeholder="localhost, .internal.example.com, 10.0.0.0/8"
              spellCheck={false}
            />
          </label>
        </>
      ) : null}
      {includeHeaders ? (
        <label className={cn(FIELD_WIDE_LABEL, "provider-form-wide")}>
          {t("providers.headers")}
          <textarea
            className={TEXTAREA}
            value={form.headers_text}
            onChange={(event) => onChange("headers_text", event.target.value)}
            spellCheck={false}
          />
        </label>
      ) : null}
    </>
  );
}

type ProviderProbeSuggestionPanelProps = {
  report: ProviderProbeReport;
  onApply: () => void;
};

function ProviderProbeSuggestionPanel({ report, onApply }: ProviderProbeSuggestionPanelProps) {
  const { t } = useI18n();
  const capabilities = Array.isArray(report.capabilities) ? report.capabilities : [];
  const warnings = Array.isArray(report.warnings) ? report.warnings : [];
  return (
    <div className={cn(PROBE_CARD, "provider-probe-card")}>
      <div className="flex min-w-0 flex-wrap items-start justify-between gap-3 provider-probe-card-head">
        <div>
          <p className={cn(UPPER_LABEL, "eyebrow")}>{t("providers.detection")}</p>
          <h3 className="m-0 text-sm font-semibold text-foreground">{t("providers.probeSuggestions")}</h3>
        </div>
        <div className={cn(TAG_ROW, "trace-tag-group")}>
          <InlineTag tone={report.status === "detected" ? "green" : report.status === "error" ? "danger" : "gold"}>
            {report.status || "unknown"}
          </InlineTag>
          {report.confidence ? <InlineTag tone="accent">{Math.round(Number(report.confidence) * 100)}%</InlineTag> : null}
        </div>
      </div>
      <div className="grid grid-cols-1 gap-2 sm:grid-cols-3 detail-meta-strip">
        <Metric label={t("providers.apiType")} value={report.suggested_api_type || "-"} />
        <Metric label={t("providers.protocol")} value={report.suggested_protocol_family || "-"} />
        <Metric label={t("providers.capabilities")} value={capabilities.length ? capabilities.join(", ") : "-"} />
      </div>
      {warnings.length ? <p className={cn(MUTED_COPY, "trace-subline")}>{warnings.join(" · ")}</p> : null}
      <div className="flex flex-wrap items-center gap-2.5 provider-form-actions">
        <Button variant="primary" type="button" onClick={onApply} disabled={report.status !== "detected"}>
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

export function buildPresetState(
  presetData: ProviderPresetPayload | null | undefined,
  providerPreset: string,
  routingProfile: string,
): PresetState {
  const payload = presetData ?? {};
  const presets: ProviderPresetItem[] = Array.isArray(payload.presets) ? payload.presets : [];
  const byID = new Map<string, ProviderPresetItem>(presets.map((item): [string, ProviderPresetItem] => [item.id, item]));
  const fallbackOptions = ["openai", "openrouter", "anthropic", "google_genai", "azure_openai", "vertex", "vllm"];
  const options = (Array.isArray(payload.items) && payload.items.length ? payload.items : fallbackOptions).slice().sort();
  const labels = Object.fromEntries(presets.map((item): [string, string] => [item.id, item.name || item.id]));
  const spec: Partial<ProviderPresetItem> = byID.get(providerPreset) || {};
  const defaultProtocolOptions: string[] = payload.defaults?.protocol_families || [
    "openai_compatible",
    "anthropic_messages",
    "google_genai",
    "vertex_native",
  ];
  const defaultRoutingOptions: string[] = payload.defaults?.routing_profiles || [
    "openai_default",
    "azure_openai_v1",
    "azure_openai_deployment",
    "vllm_openai",
    "anthropic_default",
    "google_ai_studio",
    "vertex_express",
    "vertex_project_location",
  ];
  const protocolOptions = uniqueSorted([spec.protocol_family, ...defaultProtocolOptions].filter(isPresent));
  const allowedProfiles =
    Array.isArray(spec.allowed_profiles) && spec.allowed_profiles.length ? spec.allowed_profiles : defaultRoutingOptions;
  const routingOptions = uniqueSorted([routingProfile, spec.routing_profile, ...allowedProfiles].filter(isPresent));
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

export function normalizePresetSelection<T extends PresetFormFields>(
  form: T,
  presetData: ProviderPresetPayload | null | undefined,
  changedKey: string,
): T {
  if (changedKey !== "provider_preset") {
    return form;
  }
  const spec: Partial<ProviderPresetItem> = (presetData?.presets || []).find((item) => item.id === form.provider_preset) || {};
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

function presetEndpointForAPIType(endpoints: unknown, apiType: string): string {
  if (!endpoints || typeof endpoints !== "object") {
    return "";
  }
  const protocolEndpoints = endpoints as ProtocolEndpoints;
  switch (apiType) {
    case "responses":
    case "responses_native":
      return protocolEndpoints.responses || protocolEndpoints.chat_completions || "";
    case "messages":
      return protocolEndpoints.messages || "";
    case "gemini_generate_content":
      return protocolEndpoints.gemini || "";
    default:
      return protocolEndpoints.chat_completions || protocolEndpoints.responses || "";
  }
}

function defaultAPITypeForProtocolFamily(protocolFamily: string): string {
  switch (protocolFamily) {
    case "anthropic_messages":
      return "messages";
    case "google_genai":
    case "vertex_native":
      return "gemini_generate_content";
    default:
      return "chat_completions";
  }
}

function isPresent(value: string | undefined): value is string {
  return Boolean(value);
}

function uniqueSorted(values: readonly string[]): string[] {
  return Array.from(new Set(values.filter(Boolean))).sort();
}

// The write payload names its fields instead of spreading the form: a payload
// that spread the form would keep re-sending the retired channel-level fields.
function normalizedEndpoints(value: ProtocolEndpoints | undefined): ProtocolEndpoints {
  const out: ProtocolEndpoints = {};
  for (const protocol of ENDPOINT_PROTOCOLS) {
    const endpoint = String(value?.[protocol] || "").trim();
    if (endpoint) {
      out[protocol] = endpoint;
    }
  }
  return out;
}

function channelProxyPayload(form: Partial<ChannelForm> = {}): ChannelProxy {
  return {
    enabled: Boolean(form.proxy_enabled),
    http_proxy: String(form.proxy_http || "").trim(),
    https_proxy: String(form.proxy_https || "").trim(),
    no_proxy: String(form.proxy_no_proxy || "").trim(),
  };
}

function providerProbePreviewPayload(form: ChannelForm): ProviderProbePreviewPayload {
  return {
    provider_id: form.name || form.provider_preset || "new-channel",
    base_url: form.base_url,
    api_key: form.api_key,
    api_type: form.api_type,
    protocol_family: form.protocol_family,
    proxy: channelProxyPayload(form),
  };
}

function matchesChannelQuery(item: Channel, query: string): boolean {
  if (!query) return true;
  return [
    item.id,
    item.name,
    item.base_url,
    item.provider_preset,
    item.plan_name,
    item.plan_name_zh,
    item.api_type,
    item.protocol_family,
    item.description,
    ...(item.models_usage || []).map((model) => model.model),
  ]
    .filter(Boolean)
    .join(" ")
    .toLowerCase()
    .includes(query);
}

function sortUsageChannels(items: readonly Channel[]): Channel[] {
  return items.slice().sort((left, right) => {
    const leftRequests = Number(left.summary?.request_count || 0);
    const rightRequests = Number(right.summary?.request_count || 0);
    if (leftRequests !== rightRequests) return rightRequests - leftRequests;
    const leftTokens = Number(left.summary?.total_tokens || 0);
    const rightTokens = Number(right.summary?.total_tokens || 0);
    if (leftTokens !== rightTokens) return rightTokens - leftTokens;
    return String(left.name || left.id).localeCompare(String(right.name || right.id));
  });
}

function usageChartSeries(items: readonly Channel[]) {
  return items
    .filter((item) => (item.trends || []).some((trend) => Number(trend.request_count || 0) > 0 || Number(trend.total_tokens || 0) > 0))
    .map((item) => ({ key: item.id, name: item.name || item.id }));
}

function summarizeProviders(items: readonly Channel[]): ProviderTotals {
  return items.reduce<ProviderTotals>(
    (state, item) => {
      const summary: Partial<UsageSummary> = item.summary || {};
      if (item.enabled) {
        state.enabled += 1;
      }
      state.requests += Number(summary.request_count || 0);
      state.failed += Number(summary.failed_request || 0);
      state.missing += Number(summary.missing_usage_request || 0);
      state.tokens += Number(summary.total_tokens || 0);
      return state;
    },
    { enabled: 0, requests: 0, failed: 0, tokens: 0, missing: 0 },
  );
}

function usageCoverageDetail(
  missing: number | undefined,
  t: Translate = (_key, values) => `${String(values?.count || 0)} missing usage`,
): string {
  const count = Number(missing || 0);
  return count > 0 ? t("providers.missingUsage", { count: formatCount(count) }) : "";
}
