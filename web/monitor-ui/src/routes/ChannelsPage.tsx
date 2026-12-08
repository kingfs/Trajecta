import { Link2, Plus, Trash2 } from "lucide-react";
import { type FormEvent, type MouseEvent as ReactMouseEvent, type ReactNode, useEffect, useMemo, useState } from "react";
import { Link, useNavigate, useSearchParams } from "react-router-dom";
import { toast } from "sonner";
import { InlineTag } from "@/components/patterns/badges";
import { MultiLineChart } from "@/components/patterns/charts";
import { useConfirm } from "@/components/patterns/confirm-dialog";
import { EmptyState } from "@/components/patterns/empty-state";
import { PageHeader } from "@/components/patterns/page-header";
import { Stat, StatStrip } from "@/components/patterns/stat-strip";
import { Switch } from "@/components/patterns/switch-control";
import { WindowToggle } from "@/components/patterns/window-toggle";
import { ChannelRoutingPanels } from "../components/monitor/ChannelRoutingPanels";
import { PluginDetailDrawer } from "../components/monitor/PluginDetailDrawer";
import { Button } from "../components/ui/button";
import { Card } from "../components/ui/card";
import { Dialog, DialogClose, DialogContent, DialogFooter, DialogHeader, DialogTitle } from "../components/ui/dialog";
import { Input } from "../components/ui/input";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "../components/ui/select";
import { useJSON } from "../hooks/useJSON";
import { useRefresh } from "../hooks/useRefresh";
import { apiPaths, apiURL, deleteJSON, patchJSON, postJSON } from "../lib/api";
import { type Channel, type ChannelProxy, channelListSchema, type UsageSummary, type UsageTrend } from "../lib/api/schemas";
import { useI18n } from "../lib/i18n";
import { buildProviderLink, formatCount, formatDateTime, formatRateAvg, normalizeAnalyticsWindow, setOrDeleteParam } from "../lib/monitor";
import { useWriteMutation } from "../lib/mutations";
import { localizedName, planDisplayName, planKeyPlaceholder, pluginDrawerFacts, projectPlan } from "../lib/plugins";
import { cn } from "../lib/utils";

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

/** The subset of `useJSON`'s result the create dialog reads. */
type ProviderCatalogResult = {
  loading: boolean;
  data: ProviderCatalogPayload | null;
  error: string;
};

/** The projection `projectPlan` returns (lib/plugins is still JavaScript). */
type ProjectedPlan = {
  endpoints: ProtocolEndpoints;
  protocols: string[];
  plan: ProviderCatalogPlan | null;
  noList: boolean;
};

/** `providerprobe.Report`: one endpoint-discovery result. */
type ProviderProbeReport = {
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

/** `providerprobe.BatchReport`: what `POST /api/provider-probe/report` returns. */
type ProviderProbeBatchReport = { reports?: ProviderProbeReport[] };

/** One row of the probe summary: a report flattened against its channel. */
type ProbeBatchRow = {
  providerID: string;
  providerName: string;
  baseURL: string;
  status: string;
  warnings: string[];
  capabilities: string[];
  fillableCapabilities: string[];
  fillableCount: number;
  currentAPIType: string;
  currentProtocolFamily: string;
  suggestedAPIType: string;
  suggestedProtocolFamily: string;
  apiTypeFillable: boolean;
  protocolFillable: boolean;
};

/** The probe batch, counted and split into applyable rows. */
type ProbeBatchSummary = {
  rows: ProbeBatchRow[];
  detected: number;
  unknown: number;
  errors: number;
  applyable: ProbeBatchRow[];
};

/** `channel.ProviderProbeApplyItem`: one channel the apply tried to update. */
type ProviderProbeApplyItem = {
  channel_id?: string;
  status?: string;
  applied?: boolean;
  applied_fields?: string[];
  skipped_reason?: string;
};

/** `POST /api/provider-probe/report/apply`. */
type ProviderProbeApplyResult = {
  applied?: ProviderProbeApplyItem[];
  status?: string;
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

/** The channel-total counters above the list. */
type ProviderTotals = { enabled: number; requests: number; tokens: number; missing: number };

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
const PANEL = "rounded-xl border border-border-subtle bg-card shadow-[0_1px_2px_rgba(0,0,0,0.04)]";
const PANEL_HEAD = "flex flex-wrap items-start justify-between gap-3 border-b border-border-subtle px-5 py-4";
const PANEL_TITLE = "m-0 text-base font-semibold text-foreground";
const UPPER_LABEL = "m-0 text-[11px] font-semibold uppercase tracking-[0.08em] text-faint";
const MUTED_COPY = "m-0 text-xs leading-relaxed text-muted-foreground";
const TAG_ROW = "flex flex-wrap items-center gap-1.5";
const FORM_GRID = "grid grid-cols-1 gap-3 sm:grid-cols-2";
const FIELD_LABEL = "flex min-w-0 flex-col gap-1.5 text-[11px] font-semibold uppercase tracking-[0.08em] text-faint";
const FIELD_WIDE = "sm:col-span-2";
const FIELD_WIDE_LABEL = `${FIELD_LABEL} ${FIELD_WIDE}`;
const SWITCH_LABEL =
  "flex min-w-0 items-center justify-between gap-3 rounded-lg border border-border-subtle bg-secondary px-3 py-2 text-sm font-medium text-foreground sm:col-span-2";
const TEXTAREA =
  "min-h-[112px] w-full resize-y rounded-md border border-border bg-secondary px-3 py-2 font-mono text-xs leading-relaxed text-foreground outline-none placeholder:text-faint focus:border-brand focus:ring-2 focus:ring-ring";
const PROBE_CARD = "flex min-w-0 flex-col gap-3 rounded-lg border border-border-subtle bg-secondary p-4";

export function ProvidersPage() {
  const refresh = useRefresh();
  const navigate = useNavigate();
  const { t } = useI18n();
  const [searchParams, setSearchParams] = useSearchParams();
  const windowValue = normalizeAnalyticsWindow(searchParams.get("window") ?? undefined);
  const [formOpen, setFormOpen] = useState(false);
  const params = new URLSearchParams();
  params.set("window", windowValue);
  // The channel list has a schema, so the read is parsed instead of asserted.
  const providers = useJSON(apiURL(apiPaths.providers, params), [windowValue], { schema: channelListSchema });
  const presets = useJSON<ProviderPresetPayload>(apiPaths.providerPresets, []);
  const catalog = useJSON<ProviderCatalogPayload>(apiPaths.providerCatalog, []);
  const items = providers.data?.items || [];
  const totals = useMemo(() => summarizeProviders(items), [items]);
  const chartItems = useMemo(() => buildProviderTrendItems(items), [items]);
  const chartSeries = useMemo(() => items.map((item) => ({ key: item.id, name: item.name || item.id })), [items]);

  const setWindow = (nextWindow: string) => {
    const next = new URLSearchParams(searchParams);
    setOrDeleteParam(next, "window", nextWindow === "today" ? "" : nextWindow);
    setSearchParams(next);
  };

  return (
    <div className="mx-auto flex w-full max-w-[1440px] flex-col gap-4 px-6 pb-12 pt-2 shell shell-list">
      <PageHeader
        title={t("providers.title")}
        actions={<WindowToggle value={windowValue} onChange={setWindow} label={t("providers.analyticsWindow")} />}
      />

      <StatStrip columns={4} className="mb-0" aria-label={t("providers.managed")}>
        <Stat label={t("providers.title")} value={formatCount(items.length)} />
        <Stat label={t("providers.enabled")} value={formatCount(totals.enabled)} />
        <Stat label={t("overview.requests")} value={formatCount(totals.requests)} />
        <Stat label={t("overview.tokens")} value={formatCount(totals.tokens)} detail={usageCoverageDetail(totals.missing, t)} />
      </StatStrip>

      <Card as="section" className={cn(PANEL, "overflow-hidden p-0")}>
        <div className={cn(PANEL_HEAD, "panel-head")}>
          <div>
            <h2 className={PANEL_TITLE}>{t("providers.managed")}</h2>
          </div>
        </div>
        <div className="grid grid-cols-1 gap-4 p-5 sm:grid-cols-2 usage-chart-grid chart-grid-two">
          <section className="flex min-w-0 flex-col gap-3 rounded-lg border border-border-subtle bg-secondary p-4 usage-chart-panel">
            <div className={cn(UPPER_LABEL, "breakdown-title")}>{t("providers.requestsByProvider")}</div>
            <MultiLineChart items={chartItems} series={chartSeries} metric="request_count" />
          </section>
          <section className="flex min-w-0 flex-col gap-3 rounded-lg border border-border-subtle bg-secondary p-4 usage-chart-panel">
            <div className={cn(UPPER_LABEL, "breakdown-title")}>{t("providers.tokensByProvider")}</div>
            <MultiLineChart items={chartItems} series={chartSeries} metric="total_tokens" />
          </section>
        </div>
      </Card>

      {providers.error ? <EmptyState title={t("providers.loadError")} detail={providers.error} tone="danger" /> : null}
      {providers.loading && !providers.data ? <EmptyState title={t("providers.loading")} detail={t("providers.loadingDetail")} /> : null}
      {providers.data ? (
        <Card as="section" className={cn(PANEL, "overflow-hidden p-0")}>
          <div className={cn(PANEL_HEAD, "panel-head")}>
            <div>
              <h2 className={PANEL_TITLE}>{t("providers.cards")}</h2>
            </div>
            <div className={cn(TAG_ROW, "panel-head-actions")}>
              <Button variant="primary" className="icon-text-button" type="button" onClick={() => setFormOpen(true)}>
                <Plus size={16} aria-hidden="true" />
                <span>{t("providers.new")}</span>
              </Button>
            </div>
          </div>
          <div className="flex flex-col provider-grid">
            {items.length ? (
              items.map((item) => <ProviderCard key={item.id} item={item} windowValue={windowValue} onRefresh={refresh} />)
            ) : (
              <EmptyState title={t("providers.none")} detail={t("providers.noneDetail")} className="m-5" />
            )}
          </div>
        </Card>
      ) : null}
      {formOpen ? (
        <CreateProviderDialog
          presetData={presets.data}
          catalog={catalog}
          onClose={() => setFormOpen(false)}
          onCreated={(item) => {
            setFormOpen(false);
            refresh();
            if (item?.id) navigate(buildProviderLink(item.id, windowValue));
          }}
        />
      ) : null}
      {/* Routing settings and the routing inspector live on the channel page
          now; the standalone /routing route only redirects here. */}
      <ChannelRoutingPanels />
    </div>
  );
}

function ProviderProbeBatchRow({ row }: { row: ProbeBatchRow }) {
  const { t } = useI18n();
  return (
    <div
      className={cn(
        PROBE_CARD,
        row.status === "error" && "border-danger-border bg-danger-soft",
        "provider-probe-card",
        row.status === "error" && "provider-probe-card-failed",
      )}
    >
      <div className="flex min-w-0 flex-wrap items-start justify-between gap-3 provider-probe-card-head">
        <div>
          <p className={cn(UPPER_LABEL, "eyebrow")}>{row.providerID || t("providers.providerFallback")}</p>
          <h3 className="m-0 text-sm font-semibold break-words text-foreground">
            {row.providerName || row.providerID || row.baseURL || t("providers.unnamed")}
          </h3>
        </div>
        <div className={cn(TAG_ROW, "trace-tag-group")}>
          <InlineTag tone={row.status === "detected" ? "green" : row.status === "error" ? "danger" : "gold"}>
            {row.status || "unknown"}
          </InlineTag>
          {row.fillableCount ? <InlineTag tone="accent">{t("providers.fillable", { count: row.fillableCount })}</InlineTag> : null}
        </div>
      </div>
      <div className="grid grid-cols-1 gap-2 sm:grid-cols-3 detail-meta-strip">
        <Metric
          label={t("providers.apiType")}
          value={row.suggestedAPIType || "-"}
          detail={row.apiTypeFillable ? t("providers.missing") : row.currentAPIType ? t("providers.set") : ""}
        />
        <Metric
          label={t("providers.protocol")}
          value={row.suggestedProtocolFamily || "-"}
          detail={row.protocolFillable ? t("providers.missing") : row.currentProtocolFamily ? t("providers.set") : ""}
        />
        <Metric
          label={t("providers.capabilities")}
          value={row.capabilities.length ? row.capabilities.join(", ") : "-"}
          detail={row.fillableCapabilities.length ? t("providers.unset", { count: row.fillableCapabilities.length }) : ""}
        />
      </div>
      {row.warnings.length ? <p className={cn(MUTED_COPY, "trace-subline")}>{row.warnings.join(" · ")}</p> : null}
      {!row.fillableCount && row.status === "detected" ? (
        <p className={cn(MUTED_COPY, "trace-subline")}>{t("providers.suggestionsExplicit")}</p>
      ) : null}
    </div>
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
  presetData: ProviderPresetPayload | null;
  catalog: ProviderCatalogResult;
  onClose: () => void;
  onCreated: (item: Channel) => void;
};

function CreateProviderDialog({ presetData, catalog, onClose, onCreated }: CreateProviderDialogProps) {
  const { t, language } = useI18n();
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
  const catalogItems = useMemo<ProviderCatalogItem[]>(
    () => (Array.isArray(catalog.data?.items) ? (catalog.data?.items ?? []) : []),
    [catalog],
  );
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
                        catalogItems.length === 0 ? (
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
                  <legend className="px-1 text-[11px] font-semibold uppercase tracking-[0.08em] text-faint">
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

type ProviderCardProps = {
  item: Channel;
  windowValue: string;
  onRefresh?: () => void;
};

function ProviderCard({ item, windowValue, onRefresh }: ProviderCardProps) {
  const { t, language } = useI18n();
  const confirm = useConfirm();
  const summary: Partial<UsageSummary> = item.summary || {};
  const [probeOpen, setProbeOpen] = useState(false);
  // Called with the next value only. Bubble suppression lives in the Switch,
  // which is the only place that knows it is nested in a clickable card.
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

  const deleteProvider = async (event: ReactMouseEvent<HTMLButtonElement>) => {
    event.preventDefault();
    event.stopPropagation();
    if (!(await confirm({ title: t("providers.deleteConfirm", { name: item.name || item.id }), tone: "danger" }))) return;
    removeProvider.mutate();
  };

  const saving = setEnabled.isPending || removeProvider.isPending;
  return (
    <Link
      className={cn(
        "grid min-w-0 gap-3 border-t-0 border-b border-border-subtle px-4 py-3 transition-colors last:border-b-0 hover:bg-accent/40",
        "upstream-card",
      )}
      to={buildProviderLink(item.id, windowValue)}
    >
      <div className="flex min-w-0 flex-wrap items-start justify-between gap-3 upstream-card-head">
        <div className="min-w-0">
          <p className={cn(UPPER_LABEL, "eyebrow")}>{item.provider_preset || "custom"}</p>
          <h2 className="m-0 text-base font-semibold break-words text-foreground">{item.name || item.id}</h2>
        </div>
        <div className={cn(TAG_ROW, "trace-tag-group")}>
          {item.plan_name ? (
            <InlineTag tone="accent">{language === "en" ? item.plan_name : item.plan_name_zh || item.plan_name}</InlineTag>
          ) : null}
          {item.provider_preset && item.plugin_enabled === false ? (
            <InlineTag tone="danger">{t("providers.pluginDisabled")}</InlineTag>
          ) : null}
          <Switch
            checked={Boolean(item.enabled)}
            onChange={(enabled) => setEnabled.mutate(enabled)}
            disabled={saving}
            label={`${item.name || item.id} enabled`}
          />
          <Button
            variant="default"
            size="icon"
            type="button"
            onClick={(event) => {
              void deleteProvider(event);
            }}
            disabled={saving}
            title={t("providers.deleteTitle")}
            aria-label={t("providers.deleteConfirm", { name: item.name || item.id })}
          >
            <Trash2 size={16} aria-hidden="true" />
          </Button>
          <Button
            variant="ghost"
            className="provider-card-probe-button"
            type="button"
            onClick={(event) => {
              event.preventDefault();
              event.stopPropagation();
              setProbeOpen(true);
            }}
          >
            {t("providers.probe")}
          </Button>
          <InlineTag tone={item.source === "bootstrap" ? "gold" : "green"}>{providerSourceLabel(item.source)}</InlineTag>
          {item.secret_storage_mode ? (
            <InlineTag tone={item.secret_storage_mode === "plaintext-local" ? "gold" : "green"}>{item.secret_storage_mode}</InlineTag>
          ) : null}
          {item.last_probe_status ? (
            <InlineTag tone={item.last_probe_status === "success" ? "green" : "danger"}>{item.last_probe_status}</InlineTag>
          ) : null}
        </div>
      </div>
      <div className="grid grid-cols-2 gap-2 sm:grid-cols-3 lg:grid-cols-5 upstream-meta-grid">
        <Metric label={t("overview.models")} value={`${formatCount(item.enabled_model_count)} / ${formatCount(item.model_count)}`} />
        <Metric label={t("overview.requests")} value={formatCount(summary.request_count)} />
        <Metric
          label={t("overview.tokens")}
          value={formatCount(summary.total_tokens)}
          detail={usageCoverageDetail(summary.missing_usage_request, t)}
        />
        <Metric
          label={t("overview.rpm")}
          value={formatCount(summary.current_rpm ?? 0)}
          detail={t("overview.rateAvgDetail", { avg: formatRateAvg(summary.avg_rpm ?? 0) })}
        />
        <Metric
          label={t("overview.tpm")}
          value={formatCount(summary.current_tpm ?? 0)}
          detail={t("overview.rateAvgDetail", { avg: formatRateAvg(summary.avg_tpm ?? 0) })}
        />
      </div>
      <p className={cn(MUTED_COPY, "trace-subline")}>
        {!item.enabled
          ? t("providers.routingDisabled")
          : !item.enabled_model_count
            ? t("providers.chooseModels")
            : t("providers.routingEnabled")}
      </p>
      <div className="flex flex-wrap items-center justify-between gap-2 text-xs text-muted-foreground upstream-card-footer">
        <span className="mono min-w-0 font-mono text-xs break-all">{item.base_url}</span>
        <span>{formatDateTime(item.last_probe_at || item.updated_at)}</span>
      </div>
      {probeOpen ? <ProviderProbeDialog provider={item} onClose={() => setProbeOpen(false)} onApplied={onRefresh} /> : null}
    </Link>
  );
}

type ProviderProbeDialogProps = {
  provider: Channel;
  onClose: () => void;
  onApplied?: () => void;
};

function ProviderProbeDialog({ provider, onClose, onApplied }: ProviderProbeDialogProps) {
  const { t } = useI18n();
  const [report, setReport] = useState<ProviderProbeBatchReport | null>(null);
  const [applyResult, setApplyResult] = useState<ProviderProbeApplyResult | null>(null);
  const providerMap = useMemo(() => new Map<string, Channel>([[provider.id, provider]]), [provider]);
  const summary = useMemo(() => summarizeProbeBatchReport(report, providerMap), [report, providerMap]);
  const row = summary.rows[0] || null;

  const previewReport = useWriteMutation({
    mutationFn: () => postJSON(apiPaths.providerProbeReport, providerProbeBatchApplyPayload(provider.id)),
    error: "providers.probeFailed",
    onSuccess: (nextReport: ProviderProbeBatchReport) => {
      setApplyResult(null);
      setReport(nextReport);
    },
  });

  const applyDetected = useWriteMutation({
    mutationFn: () => postJSON(apiPaths.providerProbeApply, providerProbeBatchApplyPayload(provider.id)),
    error: "providers.probeFailed",
    onSuccess: (result: ProviderProbeApplyResult) => {
      setApplyResult(result);
      onApplied?.();
    },
  });

  const busy = previewReport.isPending ? "preview" : applyDetected.isPending ? "apply" : "";

  // biome-ignore lint/correctness/useExhaustiveDependencies: the preview probe is fired once when the dialog opens; `previewReport` is a fresh mutate function on every render, so depending on it would re-probe forever
  useEffect(() => {
    previewReport.mutate();
  }, []);

  return (
    <Dialog open onOpenChange={(next) => (next ? undefined : onClose())}>
      <DialogContent
        className={cn(
          "flex max-h-[86vh] w-[720px] max-w-[92vw] flex-col gap-4 overflow-y-auto rounded-xl border border-border-subtle bg-card p-5 text-foreground shadow-lg",
          "provider-probe-modal",
        )}
        aria-labelledby="provider-probe-title"
      >
        <DialogHeader className="mb-0">
          <div>
            <p className={cn(UPPER_LABEL, "eyebrow")}>{provider.provider_preset || "channel"}</p>
            <DialogTitle id="provider-probe-title">{t("providers.probeTitle")}</DialogTitle>
          </div>
          <DialogClose asChild>
            <Button variant="default" size="icon" type="button" aria-label={t("common.close")}>
              x
            </Button>
          </DialogClose>
        </DialogHeader>
        <div className="grid grid-cols-1 gap-2 sm:grid-cols-3 provider-probe-dialog-summary">
          <Metric label={t("providers.providerFallback")} value={provider.name || provider.id} />
          <Metric label={t("providers.detected")} value={formatCount(summary.detected)} />
          <Metric label={t("providers.applyable")} value={formatCount(summary.applyable.length)} />
        </div>
        {busy === "preview" && !report ? (
          <EmptyState title={t("providers.runningProbe")} detail={t("providers.runningProbeDetail")} compact />
        ) : null}
        {row ? <ProviderProbeBatchRow row={row} /> : null}
        {report && !row ? <EmptyState title={t("providers.noProbe")} detail={t("providers.noProbeDetail")} compact /> : null}
        {applyResult ? (
          <p className={cn(MUTED_COPY, "trace-subline")}>
            {t("providers.applyAccepted", { result: formatProviderProbeApplyResult(applyResult, t) })}
          </p>
        ) : null}
        <DialogFooter className="mt-0 flex flex-wrap justify-end gap-2">
          <Button variant="ghost" type="button" onClick={() => previewReport.mutate()} disabled={busy === "preview"}>
            {busy === "preview" ? t("providers.probing") : t("providers.runAgain")}
          </Button>
          <Button
            variant="primary"
            type="button"
            onClick={() => applyDetected.mutate()}
            disabled={busy === "apply" || !summary.applyable.length}
          >
            {busy === "apply" ? t("providers.applying") : t("providers.applySuggestions")}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

function providerSourceLabel(source: string | undefined): string {
  switch (source) {
    // Legacy compatibility: the bootstrap import was removed, but old
    // databases still carry channels with source="bootstrap".
    case "bootstrap":
      return "bootstrap";
    case "manual":
    case "":
    case undefined:
      return "web-managed";
    default:
      return source;
  }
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
      <span className="detail-meta-label text-[11px] font-semibold uppercase tracking-[0.08em] text-faint">{label}</span>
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

type ProviderProbeApplyPayload = { channel_id?: string };

function providerProbeBatchApplyPayload(channelID = ""): ProviderProbeApplyPayload {
  return channelID ? { channel_id: channelID } : {};
}

function summarizeProbeBatchReport(report: ProviderProbeBatchReport | null, providerMap: Map<string, Channel>): ProbeBatchSummary {
  const rows = (Array.isArray(report?.reports) ? (report?.reports ?? []) : []).map((item) => buildProbeBatchRow(item, providerMap));
  return rows.reduce<ProbeBatchSummary>(
    (state, row) => {
      if (row.status === "detected") {
        state.detected += 1;
      } else if (row.status === "error") {
        state.errors += 1;
      } else {
        state.unknown += 1;
      }
      if (row.status === "detected" && row.fillableCount > 0) {
        state.applyable.push(row);
      }
      state.rows.push(row);
      return state;
    },
    { rows: [], detected: 0, unknown: 0, errors: 0, applyable: [] },
  );
}

function buildProbeBatchRow(report: ProviderProbeReport, providerMap: Map<string, Channel>): ProbeBatchRow {
  const providerID = report.provider_id || "";
  const provider: Partial<Channel> = providerMap.get(providerID) || {};
  const capabilities = Array.isArray(report.capabilities) ? report.capabilities : [];
  const currentCapabilities = normalizeCapabilities(provider.capabilities);
  const fillableCapabilities = capabilities.filter(
    (capability) => BATCH_APPLY_CAPABILITIES.has(capability) && capabilityUnset(currentCapabilities, capability),
  );
  const currentAPIType = provider.api_type || report.specified_api_type || "";
  const currentProtocolFamily = provider.protocol_family || report.specified_protocol_family || "";
  const suggestedAPIType = report.suggested_api_type || "";
  const suggestedProtocolFamily = report.suggested_protocol_family || "";
  const apiTypeFillable = Boolean(suggestedAPIType && !currentAPIType);
  const protocolFillable = Boolean(suggestedProtocolFamily && !currentProtocolFamily);
  const fillableCount = Number(apiTypeFillable) + Number(protocolFillable) + fillableCapabilities.length;
  return {
    providerID,
    providerName: provider.name || "",
    baseURL: report.base_url || provider.base_url || "",
    status: report.status || "unknown",
    warnings: Array.isArray(report.warnings) ? report.warnings : [],
    capabilities,
    fillableCapabilities,
    fillableCount,
    currentAPIType,
    currentProtocolFamily,
    suggestedAPIType,
    suggestedProtocolFamily,
    apiTypeFillable,
    protocolFillable,
  };
}

/** The six capability flags the probe batch can fill. */
const CAPABILITY_KEYS = ["responses", "chat_completions", "tool_calling", "models", "embeddings", "tokenize"] as const;
type CapabilityKey = (typeof CAPABILITY_KEYS)[number];
type CapabilityFlags = Partial<Record<CapabilityKey, boolean>>;

const BATCH_APPLY_CAPABILITIES = new Set<string>(CAPABILITY_KEYS);

/** Whether the catalog flags this capability as missing on the channel. */
function capabilityUnset(current: CapabilityFlags, capability: string): boolean {
  const known = CAPABILITY_KEYS.find((key) => key === capability);
  return known !== undefined && current[known] === undefined;
}

function formatProviderProbeApplyResult(result: ProviderProbeApplyResult = {}, t: Translate = (key) => key): string {
  const applied = Array.isArray(result.applied) ? result.applied : [];
  if (applied.length) {
    const updated = applied.filter((item) => item.applied).length;
    return t("providers.appliedSkipped", { applied: formatCount(updated), skipped: formatCount(applied.length - updated) });
  }
  if (result.status) {
    return result.status;
  }
  return t("providers.backendReceived");
}

function normalizeCapabilities(value: Partial<Record<CapabilityKey, boolean>> | undefined): CapabilityFlags {
  const capabilities: CapabilityFlags = {};
  for (const key of CAPABILITY_KEYS) {
    const flag = value?.[key];
    if (typeof flag === "boolean") {
      capabilities[key] = flag;
    }
  }
  return capabilities;
}

function summarizeProviders(items: readonly Channel[]): ProviderTotals {
  return items.reduce<ProviderTotals>(
    (state, item) => {
      const summary: Partial<UsageSummary> = item.summary || {};
      if (item.enabled) {
        state.enabled += 1;
      }
      state.requests += Number(summary.request_count || 0);
      state.missing += Number(summary.missing_usage_request || 0);
      state.tokens += Number(summary.total_tokens || 0);
      return state;
    },
    { enabled: 0, requests: 0, tokens: 0, missing: 0 },
  );
}

function usageCoverageDetail(
  missing: number | undefined,
  t: Translate = (_key, values) => `${String(values?.count || 0)} missing usage`,
): string {
  const count = Number(missing || 0);
  return count > 0 ? t("providers.missingUsage", { count: formatCount(count) }) : "";
}
