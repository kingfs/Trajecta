import { FlaskConical, Home, Pencil, Radar, ScanSearch, Trash2 } from "lucide-react";
import { type FormEvent, type ReactNode, useEffect, useState } from "react";
import { Link, useNavigate, useParams, useSearchParams } from "react-router-dom";
import { DetailMetaPill, InlineTag, type InlineTagTone } from "@/components/patterns/badges";
import { SingleUsageCharts } from "@/components/patterns/charts";
import { useConfirm } from "@/components/patterns/confirm-dialog";
import { EmptyState } from "@/components/patterns/empty-state";
import { Stat, StatStrip } from "@/components/patterns/stat-strip";
import { Switch } from "@/components/patterns/switch-control";
import { WindowToggle } from "@/components/patterns/window-toggle";
import { Button } from "../components/ui/button";
import { Card } from "../components/ui/card";
import { Dialog, DialogClose, DialogContent, DialogFooter, DialogHeader, DialogTitle, DialogTrigger } from "../components/ui/dialog";
import { Input } from "../components/ui/input";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "../components/ui/select";
import { useJSON } from "../hooks/useJSON";
import { useRefresh } from "../hooks/useRefresh";
import { apiPaths, apiURL, deleteJSON, patchJSON, postJSON } from "../lib/api";
import {
  type Channel,
  type ChannelCapabilities,
  type ChannelFailure,
  type ChannelModel,
  type ChannelModelProtocol,
  type ChannelProbeRun,
  channelSchema,
  type UsageSummary,
  type UsageTrend,
} from "../lib/api/schemas";
import { type ModelDetectInput, modelDetectInputSchema, modelEnableInputSchema, modelProtocolsInputSchema } from "../lib/api/writeSchemas";
import { useI18n } from "../lib/i18n";
import {
  buildModelDetectPayload,
  channelInterfaceUnion,
  detectAppliedLabels,
  detectProtocolChips,
  interfaceChipsWithImage,
  summarizeDetectResult,
} from "../lib/interfaces";
import {
  applyResponsesDisabled,
  buildModelTestPayload,
  disableResponsesPayload,
  disableResponsesSuggestion,
  summarizeModelTest,
  testLatencyText,
} from "../lib/modelTest";
import {
  buildTraceLink,
  formatCount,
  formatDateTime,
  formatDuration,
  formatRateAvg,
  normalizeAnalyticsWindow,
  setOrDeleteParam,
} from "../lib/monitor";
import { useWriteMutation } from "../lib/mutations";
import { cn } from "../lib/utils";
import {
  buildPresetState,
  capabilitiesFromInterfaces,
  deriveCustomChannelRouting,
  INTERFACE_OPTIONS,
  interfacesFromCapabilities,
  normalizePresetSelection,
  ProviderAdvancedFields,
} from "./ChannelsPage";

/*
 * Local types for the channel detail page.
 *
 * The provider detail payload is the typed `GET /api/channels/{id}` row; the
 * page works from a partial copy of it so every read stays safe before the
 * first response lands. Everything below is a request/response shape the page
 * owns locally, either because the endpoint has no schema (the presets read) or
 * because it is a write payload that never travels as a typed read.
 */

type Translate = (key: string, values?: Record<string, unknown>) => string;

/** The four protocol checkboxes of a custom channel (not the stored capability flags). */
type ChannelInterfaceFlags = {
  chat_completions: boolean;
  responses: boolean;
  messages: boolean;
  gemini: boolean;
};

/** One entry of the provider-preset catalog used to build the edit form's options. */
type ProviderPreset = {
  id: string;
  name?: string;
  protocol_family?: string;
  routing_profile?: string;
  allowed_profiles?: string[];
  endpoints?: Record<string, string>;
};

/** `GET /api/provider-presets`: the payload `buildPresetState` reads. */
type ProviderPresetsResponse = {
  items?: string[];
  presets?: ProviderPreset[];
  defaults?: {
    protocol_families?: string[];
    routing_profiles?: string[];
  };
};

/**
 * What `buildPresetState` reports about the selected preset, in the shape
 * `ProviderAdvancedFields` reads. The helper is still untyped in `ChannelsPage`,
 * so its result is given this type at the one call site that needs it.
 */
type PresetState = {
  options: string[];
  labels: Record<string, string>;
  spec: Partial<ProviderPreset>;
  protocolOptions: string[];
  routingOptions: string[];
  needsAPIVersion: boolean;
  needsDeployment: boolean;
  needsProject: boolean;
  needsLocation: boolean;
  needsModelResource: boolean;
  apiVersionPlaceholder: string;
};

/** The edit form's own state; numbers stay strings while the operator types. */
type ProviderForm = {
  name: string;
  base_url: string;
  provider_preset: string;
  api_type: string;
  protocol_family: string;
  routing_profile: string;
  api_version: string;
  deployment: string;
  project: string;
  location: string;
  model_resource: string;
  api_key: string;
  priority: number | string;
  weight: number | string;
  capacity_hint: number | string;
  headers_text: string;
  proxy_enabled: boolean;
  proxy_http: string;
  proxy_https: string;
  proxy_no_proxy: string;
  endpoints: Record<string, string>;
  interfaces: ChannelInterfaceFlags;
  interfaces_dirty?: boolean;
  capability_seed: ChannelCapabilities;
};

/** `PATCH /api/channels/{id}`: the channel write body assembled from the form. */
type ParsedHeaders = Record<string, string | { keep: true }>;

type ChannelWritePayload = {
  name: string;
  base_url: string;
  provider_preset: string;
  api_type: string;
  protocol_family: string;
  routing_profile: string;
  api_version: string;
  deployment: string;
  project: string;
  location: string;
  model_resource: string;
  priority: number;
  weight: number;
  capacity_hint: number;
  endpoints: Record<string, string>;
  headers: ParsedHeaders;
  proxy: {
    enabled: boolean;
    http_proxy: string;
    https_proxy: string;
    no_proxy: string;
  };
  api_key?: string;
  capabilities?: ChannelCapabilities;
};

/** `POST /api/channels/{id}/probe`: the report the suggestion panel renders. */
type ProviderProbeReport = {
  status?: string;
  suggested_api_type?: string;
  suggested_protocol_family?: string;
  capabilities?: string[];
  confidence?: number;
  warnings?: string[];
};

type ChannelProbeResponse = {
  channel_id?: string;
  status?: string;
  failure_reason?: string;
  retry_hint?: string;
  discovered_count?: number;
  enabled_count?: number;
  added_count?: number;
  removed_count?: number;
  endpoint?: string;
  error_text?: string;
  provider_probe?: ProviderProbeReport;
};

/** The error `requestJSON` throws: a message plus the server's JSON payload. */
type ProbeActionError = {
  message?: string;
  payload?: {
    failure_reason?: string;
    error_text?: string;
    retry_hint?: string;
    provider_probe?: ProviderProbeReport;
  };
};

/** `POST /api/provider-model-test`: one per-model connectivity result. */
type ChannelModelTestEntry = {
  protocol?: string;
  status?: string;
  http_status?: number | null;
  latency_ms?: number | null;
  method?: string;
  path?: string;
  error?: string;
  hint?: string;
};

type ChannelModelTestSuggestion = {
  kind?: string;
  capability?: string;
  scope?: string;
  message?: string;
};

type ChannelModelTestResult = {
  status?: string;
  duration_ms?: number | null;
  results?: ChannelModelTestEntry[];
  warnings?: string[];
  declared?: Record<string, boolean>;
  suggestions?: ChannelModelTestSuggestion[];
  responses_disabled?: boolean;
};

/** `POST /api/provider-model-detect`: one per-model detection result. */
type ChannelDetectProtocol = {
  protocol?: string;
  status?: string;
  http_status?: number | null;
  latency_ms?: number | null;
};

type ChannelDetectItem = {
  applied?: {
    supports_chat_completions?: boolean;
    supports_responses?: boolean;
  };
  protocols?: ChannelDetectProtocol[];
  skipped_reason?: string;
};

type ChannelDetectResult = {
  items?: ChannelDetectItem[];
  overwrite?: boolean;
  duration_ms?: number | null;
  warnings?: string[];
};

/** The protocol row chips shared by the channel header and each model card. */
type InterfaceChip = {
  key: string;
  labelKey: string;
  tone: string;
};

/** One protocol chip of a connectivity test or detection result (lib/modelTest, lib/interfaces). */
type ModelTestChip = {
  protocol: string;
  label: string;
  status: string;
  tone: string;
  marker: string;
  labelKey: string | null;
  latencyMs: number | null;
  httpStatus: number | null;
  title?: string;
};

type InterfaceChipRowProps = {
  chips?: InterfaceChip[];
  label?: string;
};

type MetricProps = {
  label: string;
  value: ReactNode;
  detail?: ReactNode;
  danger?: boolean;
};

type ProbeRunCardProps = {
  item: ChannelProbeRun;
};

type ProviderProbeSuggestionPanelProps = {
  report: ProviderProbeReport;
  busy: boolean;
  onApply: () => void;
};

type ProviderModelRowProps = {
  item: ChannelModel;
  providerEnabled: boolean;
  busy: boolean;
  deleting: boolean;
  testing: boolean;
  testResult: ChannelModelTestResult | null;
  disablingResponses: boolean;
  detecting: boolean;
  detectResult: ChannelDetectResult | null;
  onToggle: () => void;
  onTest: () => void;
  onDetect: () => void;
  onDisableResponses: () => void;
  onDelete: () => void;
  onSaveProtocols: (protocols: ModelProtocols) => void;
  savingProtocols: boolean;
};

type ModelProtocols = Record<string, ChannelModelProtocol>;

type ModelProtocolEditorProps = {
  item: ChannelModel;
  onSave: (protocols: ModelProtocols) => void;
  saving: boolean;
};

type ModelTestResultProps = {
  result: ChannelModelTestResult;
  disabling: boolean;
  onDisableResponses: () => void;
};

type ModelDetectResultProps = {
  result: ChannelDetectResult;
};

type EditProviderDialogProps = {
  provider: Partial<Channel>;
  form: ProviderForm;
  presetData: ProviderPresetsResponse | null;
  saving: boolean;
  onChange: (updater: (current: ProviderForm) => ProviderForm) => void;
  onReset: () => void;
  onClose: () => void;
  onSave: () => void;
};

/*
 * The panel surface every section of this page shares: one frame, one header
 * rule, one body gutter.
 *
 * `Card` already supplies the frame, so the three strings below are overrides -
 * `p-0` turns its uniform 20px padding into a header/body split, and the header
 * and body carry the padding themselves. The legacy tokens (`panel-head`,
 * `provider-model-card`, ...) stay on their elements: they are the Playwright
 * hooks, and the smoke suite queries them.
 */
const PANEL = "overflow-hidden rounded-xl p-0 shadow-[var(--shadow-xs)]";
const PANEL_HEAD = "panel-head flex flex-wrap items-start justify-between gap-3 border-b border-border-subtle px-5 py-4";
const PANEL_BODY = "flex flex-col gap-4 p-5";
const PANEL_TITLE = "m-0 text-base font-semibold text-foreground";

/*
 * The per-protocol connectivity chip. The tone fill is additive only: the
 * ✓/✗/– marker and the status words inside carry the outcome, so the chip is
 * still readable without colour or in a monochrome screenshot.
 */
const TEST_CHIP_TONE: Record<string, string> = {
  green: "border-success-border bg-success-soft",
  danger: "border-danger-border bg-danger-soft",
  gold: "border-warning-border bg-warning-soft",
};

const TEST_MARK_TONE: Record<string, string> = {
  green: "text-success",
  danger: "text-danger",
  gold: "text-warning",
};

export function ProviderDetailPage() {
  const refresh = useRefresh();
  const { providerID = "", channelID = "" } = useParams();
  const effectiveProviderID = providerID || channelID;
  const navigate = useNavigate();
  const { t } = useI18n();
  const confirm = useConfirm();
  const [searchParams, setSearchParams] = useSearchParams();
  const windowValue = normalizeAnalyticsWindow(searchParams.get("window") ?? undefined);
  const [modelDraft, setModelDraft] = useState("");
  // The quick connectivity test is per model, and so is its state: a test in
  // flight on one card must not disable the toolbar or another card's button.
  // The result map keeps the last outcome after the page refetches.
  const [testResults, setTestResults] = useState<Record<string, ChannelModelTestResult>>({});
  const [testingModels, setTestingModels] = useState<Record<string, boolean>>({});
  // Interface detection has the same per-model shape: one result and one busy
  // flag per card, because the button is on the card.
  const [detectResults, setDetectResults] = useState<Record<string, ChannelDetectResult>>({});
  const [detectingModels, setDetectingModels] = useState<Record<string, boolean>>({});
  const [editOpen, setEditOpen] = useState(false);
  const [editForm, setEditForm] = useState<ProviderForm>(() => emptyEditForm());
  const [lastProbe, setLastProbe] = useState<ChannelProbeResponse | null>(null);
  const params = new URLSearchParams();
  params.set("window", windowValue);
  const detail = useJSON<Channel>(apiURL(apiPaths.provider(effectiveProviderID), params), [effectiveProviderID, windowValue], {
    schema: channelSchema,
  });
  const presets = useJSON<ProviderPresetsResponse>(apiPaths.providerPresets, []);
  const provider: Partial<Channel> = detail.data || {};
  const summary: Partial<UsageSummary> = provider.summary || {};
  const modelsUsage = sortProviderModels(provider.models_usage || []);
  const discoveredDisabledModels = modelsUsage
    .filter((model) => model.source === "discovered" && !model.enabled && model.state !== "removed")
    .map((model) => model.model);
  const failures: ChannelFailure[] = provider.recent_failures || [];
  const probeRuns: ChannelProbeRun[] = provider.recent_probe_runs || [];
  const trends: UsageTrend[] = provider.trends || [];

  useEffect(() => {
    if (!detail.data) {
      return;
    }
    setEditForm(editFormFromProvider(detail.data));
  }, [detail.data]);

  const setWindow = (nextWindow: string) => {
    const next = new URLSearchParams(searchParams);
    setOrDeleteParam(next, "window", nextWindow === "today" ? "" : nextWindow);
    setSearchParams(next);
  };
  const reload = () => refresh();
  // The page keeps one busy slot for its toolbar, exactly as before, but each
  // action owns its pending state instead of sharing a string with eight others.
  // The action name is the mutation's own variable, so a command that names what
  // it operates on - a model toggle, a model delete - still reports which row it
  // is working on while it is in flight.
  const probe = useWriteMutation({
    mutationFn: () => postJSON(apiPaths.providerProbe(effectiveProviderID), { enable_discovered: false, detect_provider: true }),
    error: (err) => formatProbeActionError(err, t),
    onSuccess: (result) => {
      setLastProbe(result);
      reload();
    },
    onError: (err) => {
      // A failed probe can still carry a report worth showing.
      if (err.payload?.provider_probe) {
        setLastProbe(err.payload);
      }
      reload();
    },
  });

  const applyProbeSuggestions = useWriteMutation({
    mutationFn: (report) => patchJSON(apiPaths.provider(effectiveProviderID), providerProbeSuggestionPayload(provider, report)),
    error: "channelDetail.applyProbeError",
    onSuccess: () => {
      setLastProbe(null);
      reload();
    },
  });

  const setProviderEnabled = useWriteMutation({
    mutationFn: (enabled) => patchJSON(apiPaths.provider(effectiveProviderID), { enabled }),
    error: "channelDetail.updateProviderError",
    onSuccess: reload,
  });

  const saveProvider = useWriteMutation({
    mutationFn: () => patchJSON(apiPaths.provider(effectiveProviderID), providerPayloadFromForm(editForm)),
    error: "channelDetail.saveProviderError",
    onSuccess: () => {
      setEditOpen(false);
      reload();
    },
  });

  // Enabling a model now also asks the backend to fill in its unset interfaces
  // (`overwrite: false`): a model that was just switched on is usually one the
  // operator has not probed yet. The detection request carries no credential.
  const detectOnEnable = useWriteMutation({
    mutationFn: ({ channel_id, model, overwrite }: ModelDetectInput) =>
      postJSON(apiPaths.providerModelDetect, buildModelDetectPayload({ channelID: channel_id, model, overwrite })),
    inputSchema: modelDetectInputSchema,
    error: "channels.detectFailed",
    onSuccess: reload,
  });

  const setModelEnabled = useWriteMutation({
    mutationFn: ({ model, enabled }) => patchJSON(apiPaths.providerModel(effectiveProviderID, model), { enabled }),
    inputSchema: modelEnableInputSchema,
    error: "channelDetail.updateModelError",
    onSuccess: (_data, variables) => {
      reload();
      if (variables?.enabled && variables.model) {
        detectOnEnable.mutate({ channel_id: effectiveProviderID, model: variables.model, overwrite: false });
      }
    },
  });

  const saveModelProtocols = useWriteMutation({
    mutationFn: ({ model, protocols }) => patchJSON(apiPaths.providerModel(effectiveProviderID, model), { protocols }),
    inputSchema: modelProtocolsInputSchema,
    success: "channelDetail.testSaved",
    error: "channelDetail.updateModelError",
    onSuccess: reload,
  });

  // The explicit per-model detect button overwrites the stored interfaces.
  const detectModel = useWriteMutation({
    mutationFn: ({ channel_id, model, overwrite }: ModelDetectInput) =>
      postJSON(apiPaths.providerModelDetect, buildModelDetectPayload({ channelID: channel_id, model, overwrite })),
    inputSchema: modelDetectInputSchema,
    success: (result) => t("channelDetail.detectApplied", { count: formatCount(summarizeDetectResult(result).appliedCount) }),
    error: "channels.detectFailed",
    onSuccess: (result, variables) => {
      const model = variables?.model;
      if (!model) {
        return;
      }
      setDetectResults((current) => ({ ...current, [model]: result }));
      setDetectingModels((current) => removingKey(current, model));
      reload();
    },
    onError: (_err, variables) => {
      const model = variables?.model;
      if (model) {
        setDetectingModels((current) => removingKey(current, model));
      }
    },
  });

  // The toolbar action detects every enabled model at once: the body is only the
  // channel id, so the backend picks the models.
  const detectAll = useWriteMutation({
    mutationFn: () => postJSON(apiPaths.providerModelDetect, buildModelDetectPayload({ channelID: effectiveProviderID })),
    success: (result) => {
      const summary = summarizeDetectResult(result);
      return `${t("channels.detected")} · ${t("channels.detectApplied", { count: formatCount(summary.appliedCount) })}`;
    },
    error: "channels.detectFailed",
    onSuccess: reload,
  });

  const deleteProvider = useWriteMutation({
    mutationFn: () => deleteJSON(apiPaths.provider(effectiveProviderID)),
    error: "channelDetail.deleteProviderError",
    onSuccess: () => navigate("/channels"),
  });

  const deleteModel = useWriteMutation({
    mutationFn: ({ model }) => deleteJSON(apiPaths.providerModel(effectiveProviderID, model)),
    error: "channelDetail.deleteModelError",
    onSuccess: reload,
  });

  // The quick connectivity test reports inline rather than through the page's
  // shared `busy` string, so its pending state is tracked per model. The request
  // body carries no credential: the channel already stores the API key.
  const testModel = useWriteMutation({
    mutationFn: ({ model }) => postJSON(apiPaths.providerModelTest, buildModelTestPayload({ channelID: effectiveProviderID, model })),
    error: "channelDetail.testError",
    onSuccess: (result, variables) => {
      const model = variables?.model;
      if (!model) {
        return;
      }
      setTestResults((current) => ({ ...current, [model]: result }));
      setTestingModels((current) => removingKey(current, model));
    },
    onError: (_err, variables) => {
      const model = variables?.model;
      if (model) {
        setTestingModels((current) => removingKey(current, model));
      }
    },
  });

  // The one-click fix for "chat works, /v1/responses does not": turn Responses
  // off for this model. The result keeps its observation but loses the action,
  // so a second click cannot be offered against an already-applied suggestion.
  const disableResponses = useWriteMutation({
    mutationFn: ({ model }) => patchJSON(apiPaths.providerModel(effectiveProviderID, model), disableResponsesPayload()),
    success: "channelDetail.testSaved",
    error: "channelDetail.updateModelError",
    onSuccess: (_payload, variables) => {
      const model = variables?.model;
      if (model) {
        setTestResults((current) => (current[model] ? { ...current, [model]: applyResponsesDisabled(current[model]) } : current));
      }
      reload();
    },
  });

  const addModel = useWriteMutation({
    mutationFn: ({ model }) => postJSON(apiPaths.providerModels(effectiveProviderID), { model, display_name: model, enabled: true }),
    error: "channelDetail.addModelError",
    onSuccess: () => {
      setModelDraft("");
      reload();
    },
  });

  const setModelsEnabled = useWriteMutation({
    mutationFn: ({ models, enabled }) => patchJSON(apiPaths.providerModelsBatch(effectiveProviderID), { models, enabled }),
    error: "channelDetail.updateModelsError",
    onSuccess: reload,
  });

  const busy =
    (probe.isPending && "probe") ||
    (applyProbeSuggestions.isPending && "apply-probe") ||
    (setProviderEnabled.isPending && "provider") ||
    (saveProvider.isPending && "save-provider") ||
    (setModelEnabled.isPending && setModelEnabled.variables?.model) ||
    (deleteProvider.isPending && "delete-provider") ||
    (deleteModel.isPending && `delete:${deleteModel.variables?.model}`) ||
    (addModel.isPending && "add-model") ||
    (setModelsEnabled.isPending && (setModelsEnabled.variables?.enabled ? "models-enable" : "models-disable")) ||
    "";

  const confirmDeleteProvider = async () => {
    if (!(await confirm({ title: t("providers.deleteConfirm", { name: provider.name || effectiveProviderID }), tone: "danger" }))) return;
    deleteProvider.mutate();
  };

  const confirmDeleteModel = async (model: string) => {
    if (!(await confirm({ title: t("channelDetail.deleteModelConfirm", { model }), tone: "danger" }))) return;
    deleteModel.mutate({ model });
  };

  const runModelTest = (model: string) => {
    if (!model || testingModels[model]) {
      return;
    }
    setTestingModels((current) => ({ ...current, [model]: true }));
    testModel.mutate({ model });
  };

  const runDisableResponses = (model: string) => {
    if (model) {
      disableResponses.mutate({ model });
    }
  };

  const runModelDetect = (model: string) => {
    if (!model || detectingModels[model]) {
      return;
    }
    setDetectingModels((current) => ({ ...current, [model]: true }));
    detectModel.mutate({ channel_id: effectiveProviderID, model, overwrite: true });
  };

  const submitAddModel = (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    const model = modelDraft.trim();
    if (model) {
      addModel.mutate({ model });
    }
  };

  const applyProbe = () => {
    const report = lastProbe?.provider_probe;
    if (report) {
      applyProbeSuggestions.mutate(report);
    }
  };

  const toggleModels = (models: string[], enabled: boolean) => {
    if (models.length) {
      setModelsEnabled.mutate({ models, enabled });
    }
  };

  return (
    <Dialog open={editOpen} onOpenChange={setEditOpen}>
      <div className="flex w-full flex-col gap-4 px-6 pb-12 pt-2 shell shell-detail">
        <header className="topbar detail-topbar flex flex-wrap items-start justify-between gap-4 rounded-xl border border-border-subtle bg-card px-5 py-4 shadow-[var(--shadow-xs)]">
          <div className="detail-title-block flex min-w-0 flex-col gap-3.5">
            <div className="detail-heading-row flex flex-wrap items-end gap-4">
              <h1 className="m-0 text-xl font-semibold leading-tight tracking-[-0.02em] text-foreground">
                {provider.name || effectiveProviderID}
              </h1>
              <div className="trace-tag-group detail-tag-group flex flex-wrap items-center gap-1.5 pb-2">
                <InlineTag tone={provider.enabled ? "green" : "default"}>
                  {provider.enabled ? t("audit.enabled") : t("audit.disabled")}
                </InlineTag>
                <InlineTag tone={provider.source === "bootstrap" ? "gold" : "green"}>{providerSourceLabel(provider.source)}</InlineTag>
                <InlineTag tone="accent">{provider.provider_preset || "custom"}</InlineTag>
                {provider.secret_storage_mode ? (
                  <InlineTag tone={provider.secret_storage_mode === "plaintext-local" ? "gold" : "green"}>
                    {provider.secret_storage_mode}
                  </InlineTag>
                ) : null}
                {provider.last_probe_status ? (
                  <InlineTag tone={provider.last_probe_status === "success" ? "green" : "danger"}>{provider.last_probe_status}</InlineTag>
                ) : null}
              </div>
            </div>
            <div className="detail-meta-strip flex flex-wrap items-center gap-2">
              <DetailMetaPill label={t("channelDetail.configSource")} value={providerSourceLabel(provider.source)} />
              <DetailMetaPill label={t("providers.apiType")} value={provider.api_type || "-"} />
              <DetailMetaPill label={t("channelDetail.baseUrl")} value={provider.base_url || "-"} mono />
              <DetailMetaPill
                label={t("channelDetail.models")}
                value={`${formatCount(provider.enabled_model_count)} / ${formatCount(provider.model_count)}`}
              />
              <DetailMetaPill label={t("common.requests")} value={formatCount(summary.request_count)} />
              <DetailMetaPill label={t("common.tokens")} value={formatCount(summary.total_tokens)} />
              {summary.missing_usage_request ? (
                <DetailMetaPill label={t("channelDetail.missingUsage")} value={formatCount(summary.missing_usage_request)} />
              ) : null}
            </div>
            <InterfaceChipRow label={t("channels.interfaceSummary")} chips={channelInterfaceUnion(modelsUsage)} />
          </div>
          <div className="topbar-meta detail-toolbar flex flex-wrap items-center justify-end gap-2">
            <div className="detail-toolbar-actions flex flex-wrap items-center justify-end gap-2">
              <Button asChild variant="default" size="icon">
                <Link to="/channels" title={t("channelDetail.backToProviders")} aria-label={t("channelDetail.backToProviders")}>
                  <Home size={16} aria-hidden="true" />
                </Link>
              </Button>
              <Button
                variant="default"
                size="icon"
                type="button"
                onClick={() => detectAll.mutate()}
                disabled={detectAll.isPending || !provider.enabled_model_count}
                title={detectAll.isPending ? t("channels.detectingAll") : t("channels.detectAll")}
                aria-label={t("channels.detectAll")}
              >
                {detectAll.isPending ? (
                  <span
                    className="provider-model-test-spinner size-3.5 shrink-0 animate-[page-loading-spin_700ms_linear_infinite] rounded-full border-2 border-border border-t-brand motion-reduce:animate-[page-loading-spin_2.4s_linear_infinite]"
                    aria-hidden="true"
                  />
                ) : (
                  <ScanSearch size={16} aria-hidden="true" />
                )}
              </Button>
              <Button
                variant="default"
                size="icon"
                type="button"
                onClick={() => probe.mutate()}
                disabled={busy === "probe"}
                title={t("channelDetail.probeProvider")}
                aria-label={t("channelDetail.probeProvider")}
              >
                <Radar size={16} aria-hidden="true" />
              </Button>
              <DialogTrigger asChild>
                <Button
                  variant="default"
                  size="icon"
                  type="button"
                  title={t("channelDetail.editProvider")}
                  aria-label={t("channelDetail.editProvider")}
                >
                  <Pencil size={16} aria-hidden="true" />
                </Button>
              </DialogTrigger>
              <Button
                variant="default"
                size="icon"
                type="button"
                onClick={() => {
                  void confirmDeleteProvider();
                }}
                disabled={busy === "delete-provider"}
                title={t("providers.deleteTitle")}
                aria-label={t("providers.deleteTitle")}
              >
                <Trash2 size={16} aria-hidden="true" />
              </Button>
              <Switch
                checked={Boolean(provider.enabled)}
                onChange={(enabled) => setProviderEnabled.mutate(enabled)}
                disabled={busy === "provider"}
                label={t("channelDetail.providerEnabled")}
              />
            </div>
            <WindowToggle value={windowValue} onChange={setWindow} label={t("channelDetail.windowLabel")} />
          </div>
        </header>

        <Card as="section" className={PANEL}>
          <div className={PANEL_HEAD}>
            <div>
              <h2 className={PANEL_TITLE}>{t("channelDetail.providerUsage")}</h2>
            </div>
          </div>
          <StatStrip columns={6} className="hero-grid-compact mb-0 px-5">
            <Stat label={t("common.requests")} value={formatCount(summary.request_count)} />
            <Stat
              label={t("common.errors")}
              value={formatCount(summary.failed_request)}
              tone={summary.failed_request ? "danger" : "default"}
            />
            <Stat
              label={t("common.tokens")}
              value={formatCount(summary.total_tokens)}
              detail={usageCoverageDetail(summary.missing_usage_request, t)}
            />
            <Stat label={t("common.success")} value={`${Number(summary.success_rate || 0).toFixed(1)}%`} />
            <Stat
              label={t("overview.rpm")}
              value={formatCount(summary.current_rpm ?? 0)}
              detail={t("overview.rateAvgDetail", { avg: formatRateAvg(summary.avg_rpm ?? 0) })}
            />
            <Stat
              label={t("overview.tpm")}
              value={formatCount(summary.current_tpm ?? 0)}
              detail={t("overview.rateAvgDetail", { avg: formatRateAvg(summary.avg_tpm ?? 0) })}
            />
          </StatStrip>
        </Card>

        {detail.error ? <EmptyState title={t("channelDetail.loadError")} detail={detail.error} tone="danger" /> : null}
        {detail.loading && !detail.data ? (
          <EmptyState title={t("channelDetail.loading")} detail={t("channelDetail.loadingDetail")} />
        ) : null}
        {detail.data?.secret_storage_mode === "plaintext-local" ? (
          <EmptyState title={t("channelDetail.plaintextStorage")} detail={t("channelDetail.plaintextStorageDetail")} tone="danger" />
        ) : null}
        {lastProbe?.provider_probe ? (
          <ProviderProbeSuggestionPanel report={lastProbe.provider_probe} busy={busy === "apply-probe"} onApply={applyProbe} />
        ) : null}

        {detail.data && editOpen ? (
          <EditProviderDialog
            provider={provider}
            form={editForm}
            presetData={presets.data}
            saving={busy === "save-provider"}
            onChange={setEditForm}
            onReset={() => setEditForm(editFormFromProvider(provider))}
            onClose={() => setEditOpen(false)}
            onSave={() => saveProvider.mutate()}
          />
        ) : null}

        {detail.data ? (
          <>
            <Card as="section" className={PANEL}>
              <div className={PANEL_HEAD}>
                <div>
                  <h2 className={PANEL_TITLE}>{t("channelDetail.tokenRequestBuckets")}</h2>
                </div>
              </div>
              <div className={PANEL_BODY}>
                <SingleUsageCharts items={trends} />
              </div>
            </Card>

            <Card as="section" className={PANEL}>
              <div className={PANEL_HEAD}>
                <div>
                  <h2 className={PANEL_TITLE}>{t("channelDetail.modelRoutingUsage")}</h2>
                  <p className="trace-subline mt-1 text-xs leading-relaxed text-muted-foreground">{t("channelDetail.enableHint")}</p>
                  <p className="trace-subline mt-1 text-xs leading-relaxed text-muted-foreground">
                    {t("channelDetail.autoDetectOnEnable")}
                  </p>
                  {!provider.enabled ? (
                    <p className="trace-subline mt-1 text-xs leading-relaxed text-muted-foreground">
                      {t("channelDetail.providerDisabledHint")}
                    </p>
                  ) : null}
                </div>
              </div>
              <div className={PANEL_BODY}>
                <form
                  className="filter-bar flex flex-wrap items-center gap-2 rounded-lg border border-border-subtle bg-secondary p-3"
                  onSubmit={submitAddModel}
                >
                  <Input
                    className="min-w-[220px] flex-1"
                    type="search"
                    value={modelDraft}
                    onChange={(event) => setModelDraft(event.target.value)}
                    placeholder={t("channelDetail.addModelPlaceholder")}
                  />
                  <Button variant="primary" type="submit" disabled={busy === "add-model"}>
                    {busy === "add-model" ? t("channelDetail.adding") : t("channelDetail.addModel")}
                  </Button>
                  <Button
                    variant="ghost"
                    type="button"
                    onClick={() => toggleModels(discoveredDisabledModels, true)}
                    disabled={!discoveredDisabledModels.length || busy === "models-enable"}
                  >
                    {busy === "models-enable"
                      ? t("channelDetail.enabling")
                      : t("channelDetail.enableDiscovered", { count: formatCount(discoveredDisabledModels.length) })}
                  </Button>
                  <Button variant="ghost" type="button" onClick={() => probe.mutate()} disabled={busy === "probe"}>
                    {busy === "probe" ? t("channelDetail.syncing") : t("channelDetail.syncModels")}
                  </Button>
                </form>
                {lastProbe?.status === "success" ? (
                  <p className="trace-subline mt-1 text-xs leading-relaxed text-muted-foreground">
                    {t("channelDetail.syncSummary", {
                      added: formatCount(lastProbe.added_count || 0),
                      removed: formatCount(lastProbe.removed_count || 0),
                      total: formatCount(lastProbe.discovered_count || 0),
                    })}
                  </p>
                ) : null}
                <div className="provider-model-card-grid grid grid-cols-1 gap-3 min-[1100px]:grid-cols-2">
                  {modelsUsage.length ? (
                    modelsUsage.map((model) => (
                      <ProviderModelRow
                        key={model.model}
                        item={model}
                        providerEnabled={Boolean(provider.enabled)}
                        busy={busy === model.model}
                        deleting={busy === `delete:${model.model}`}
                        testing={Boolean(testingModels[model.model])}
                        testResult={testResults[model.model] || null}
                        disablingResponses={Boolean(disableResponses.isPending && disableResponses.variables?.model === model.model)}
                        detecting={Boolean(detectingModels[model.model])}
                        detectResult={detectResults[model.model] || null}
                        onToggle={() => setModelEnabled.mutate({ model: model.model, enabled: !model.enabled })}
                        onTest={() => runModelTest(model.model)}
                        onDetect={() => runModelDetect(model.model)}
                        onDisableResponses={() => runDisableResponses(model.model)}
                        onDelete={() => {
                          void confirmDeleteModel(model.model);
                        }}
                        onSaveProtocols={(protocols) => saveModelProtocols.mutate({ model: model.model, protocols })}
                        savingProtocols={saveModelProtocols.isPending}
                      />
                    ))
                  ) : (
                    <EmptyState title={t("channelDetail.noModels")} detail={t("channelDetail.noModelsDetail")} compact />
                  )}
                </div>
              </div>
            </Card>

            <Card as="section" className={PANEL}>
              <div className={PANEL_HEAD}>
                <div>
                  <h2 className={PANEL_TITLE}>{t("channelDetail.recentProbes")}</h2>
                </div>
              </div>
              <div className={PANEL_BODY}>
                {probeRuns.length ? (
                  <div className="provider-probe-list grid gap-2.5">
                    {probeRuns.map((run) => (
                      <ProbeRunCard key={run.id} item={run} />
                    ))}
                  </div>
                ) : (
                  <EmptyState title={t("channelDetail.noProbeRuns")} detail={t("channelDetail.noProbeRunsDetail")} />
                )}
              </div>
            </Card>

            <Card as="section" className={PANEL}>
              <div className={PANEL_HEAD}>
                <div>
                  <h2 className={PANEL_TITLE}>{t("channelDetail.recentFailedTraces")}</h2>
                </div>
              </div>
              <div className={PANEL_BODY}>
                {failures.length ? (
                  <div className="upstream-failure-list upstream-failure-list-detail grid grid-cols-1 gap-2.5 min-[1100px]:grid-cols-2">
                    {failures.map((failure) => (
                      <Link
                        key={failure.trace_id}
                        className="upstream-failure-card grid gap-2 rounded-lg border border-border-subtle bg-secondary p-3 transition-colors hover:border-border-strong hover:bg-accent/40"
                        to={buildTraceLink(failure.trace_id, "providers", "", "", "failure")}
                      >
                        <div className="trace-tag-group flex flex-wrap items-center gap-1.5">
                          <InlineTag tone="danger">{failure.status_code}</InlineTag>
                          {failure.reason ? <InlineTag>{failure.reason}</InlineTag> : null}
                        </div>
                        <strong className="text-xs font-semibold leading-tight text-foreground">
                          {failure.model || t("channelDetail.unknownModel")}
                        </strong>
                        <span className="text-xs leading-relaxed text-muted-foreground">{formatDateTime(failure.recorded_at)}</span>
                        {failure.error_text ? (
                          <div className="upstream-failure-detail text-xs leading-relaxed text-danger">{failure.error_text}</div>
                        ) : null}
                      </Link>
                    ))}
                  </div>
                ) : (
                  <EmptyState title={t("channelDetail.noRecentFailures")} detail={t("channelDetail.noRecentFailuresDetail")} />
                )}
              </div>
            </Card>
          </>
        ) : null}
      </div>
    </Dialog>
  );
}

function EditProviderDialog({ provider, form, presetData, saving, onChange, onReset, onClose, onSave }: EditProviderDialogProps) {
  const { t } = useI18n();
  const [advancedOpen, setAdvancedOpen] = useState(false);
  const presetState = buildPresetState(presetData, form.provider_preset, form.routing_profile) as PresetState;
  const isCustom = !form.provider_preset;
  const updateForm = (key: string, value: unknown) => {
    onChange((current) => normalizePresetSelection({ ...current, [key]: value }, presetData, key));
  };
  const toggleInterface = (key: string, checked: boolean) => {
    onChange((current) => {
      const interfaces = { ...(current.interfaces || {}), [key]: checked };
      return { ...current, interfaces, interfaces_dirty: true, ...deriveCustomChannelRouting(interfaces, current) };
    });
  };
  const submit = (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    onSave();
  };

  return (
    <DialogContent className="provider-edit-modal w-[min(720px,100%)]">
      <form className="grid gap-4" onSubmit={submit}>
        <DialogHeader className="mb-0 flex items-start justify-between gap-3">
          <div>
            <p className="eyebrow m-0 mb-1 text-label font-semibold uppercase tracking-[0.08em] text-faint">
              {t("providers.configuration")}
            </p>
            <DialogTitle>{t("channelDetail.editProvider")}</DialogTitle>
          </div>
          <DialogClose asChild>
            <Button variant="default" size="icon" type="button" aria-label={t("common.close")}>
              x
            </Button>
          </DialogClose>
        </DialogHeader>
        <div className="provider-form provider-form-modal grid grid-cols-1 gap-3.5 sm:grid-cols-2">
          <label className="grid gap-2 text-xs leading-relaxed text-muted-foreground" htmlFor="provider-name">
            {t("providers.name")}
            <Input id="provider-name" required value={form.name} onChange={(event) => updateForm("name", event.target.value)} />
          </label>
          <label className="grid gap-2 text-xs leading-relaxed text-muted-foreground" htmlFor="provider-preset">
            {t("providers.preset")}
            <Select value={form.provider_preset} onValueChange={(next) => updateForm("provider_preset", next)}>
              <SelectTrigger id="provider-preset" aria-label={t("providers.preset")} className="w-full">
                <SelectValue placeholder={presetState.options[0] || ""} />
              </SelectTrigger>
              <SelectContent>
                {presetState.options.map((preset: string) => (
                  <SelectItem key={preset} value={preset}>
                    {preset}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          </label>
          <label
            className="provider-form-wide col-span-full grid gap-2 text-xs leading-relaxed text-muted-foreground"
            htmlFor="provider-base-url"
          >
            {t("providers.baseURL")}
            <Input id="provider-base-url" required value={form.base_url} onChange={(event) => updateForm("base_url", event.target.value)} />
          </label>
          <label
            className="provider-form-wide col-span-full grid gap-2 text-xs leading-relaxed text-muted-foreground"
            htmlFor="provider-api-key"
          >
            {t("providers.apiKey")}
            <Input
              id="provider-api-key"
              type="password"
              value={form.api_key}
              onChange={(event) => updateForm("api_key", event.target.value)}
              placeholder={
                provider.api_key_hint ? t("channelDetail.keepApiKey", { hint: provider.api_key_hint }) : t("channelDetail.unchanged")
              }
            />
          </label>
          {isCustom ? (
            <fieldset className="provider-interface-fieldset provider-form-wide col-span-full m-0 rounded-lg border border-border-subtle px-3 py-2.5">
              <legend className="px-1.5 text-xs text-muted-foreground">{t("providers.supportedInterfaces")}</legend>
              <div className="provider-interface-grid flex flex-wrap gap-x-[18px] gap-y-2">
                {INTERFACE_OPTIONS.map((option) => {
                  const key = option[0] ?? "";
                  const labelKey = option[1] ?? "";
                  return (
                    <label className="checkbox-row flex items-center gap-2 text-xs text-foreground" key={key}>
                      <input
                        type="checkbox"
                        checked={Boolean(form.interfaces?.[key])}
                        onChange={(event) => toggleInterface(key, event.target.checked)}
                      />
                      {t(labelKey)}
                    </label>
                  );
                })}
              </div>
            </fieldset>
          ) : null}
        </div>
        <p className="trace-subline mt-1 text-xs leading-relaxed text-muted-foreground">
          <strong>{t("channels.autoDetect")}</strong> · {t("channels.autoDetectHint")}
        </p>
        <Button variant="ghost" type="button" className="justify-self-start" onClick={() => setAdvancedOpen((open) => !open)}>
          {advancedOpen ? t("providers.hideAdvanced") : t("providers.advanced")}
        </Button>
        {advancedOpen ? (
          <div className="provider-form provider-form-modal grid grid-cols-1 gap-3.5 sm:grid-cols-2">
            <ProviderAdvancedFields
              form={form}
              presetState={presetState}
              onChange={updateForm}
              includeHeaders
              showProtocolSelectors={!isCustom}
            />
          </div>
        ) : null}
        <DialogFooter className="mt-0 flex flex-wrap justify-end gap-2">
          <Button variant="ghost" type="button" onClick={onReset}>
            {t("common.reset")}
          </Button>
          <Button variant="ghost" type="button" onClick={onClose}>
            {t("providers.cancel")}
          </Button>
          <Button variant="primary" type="submit" disabled={saving}>
            {saving ? t("common.saving") : t("channelDetail.saveChanges")}
          </Button>
        </DialogFooter>
      </form>
    </DialogContent>
  );
}

function ProbeRunCard({ item }: ProbeRunCardProps) {
  const { t } = useI18n();
  const failed = item.status !== "success";
  return (
    <div
      className={cn(
        "provider-probe-card grid gap-2 rounded-lg border border-border-subtle bg-secondary px-3.5 py-3",
        failed && "provider-probe-card-failed border-danger-border bg-danger-soft",
      )}
    >
      <div className="provider-probe-card-head flex min-w-0 items-center justify-between gap-2.5">
        <div className="trace-tag-group flex flex-wrap items-center gap-1.5">
          <InlineTag tone={failed ? "danger" : "green"}>{item.status || "unknown"}</InlineTag>
          {item.failure_reason ? <InlineTag tone="accent">{item.failure_reason}</InlineTag> : null}
          {item.status_code ? <InlineTag>{item.status_code}</InlineTag> : null}
        </div>
        <span className="text-xs text-muted-foreground">{formatDateTime(item.completed_at || item.started_at)}</span>
      </div>
      <div className="provider-probe-meta flex min-w-0 flex-wrap items-center gap-2.5">
        <span className="text-xs text-muted-foreground">
          {t("channelDetail.discoveredCount", { count: formatCount(item.discovered_count) })}
        </span>
        <span className="text-xs text-muted-foreground">{t("channelDetail.enabledCount", { count: formatCount(item.enabled_count) })}</span>
        <span className="text-xs text-muted-foreground">{formatDuration(item.duration_ms)}</span>
      </div>
      {item.endpoint ? (
        <div className="provider-probe-endpoint min-w-0 break-words text-xs text-muted-foreground">{item.endpoint}</div>
      ) : null}
      {item.error_text ? <div className="upstream-failure-detail text-xs leading-relaxed text-danger">{item.error_text}</div> : null}
      {item.retry_hint ? <div className="provider-probe-hint min-w-0 break-words text-xs text-foreground">{item.retry_hint}</div> : null}
    </div>
  );
}

function ProviderProbeSuggestionPanel({ report, busy, onApply }: ProviderProbeSuggestionPanelProps) {
  const { t } = useI18n();
  const capabilities = Array.isArray(report.capabilities) ? report.capabilities : [];
  const warnings = Array.isArray(report.warnings) ? report.warnings : [];
  return (
    <Card as="section" className={PANEL}>
      <div className={PANEL_HEAD}>
        <div>
          <h2 className={PANEL_TITLE}>{t("providers.probeSuggestions")}</h2>
        </div>
        <div className="trace-tag-group flex flex-wrap items-center gap-1.5">
          <InlineTag tone={report.status === "detected" ? "green" : report.status === "error" ? "danger" : "gold"}>
            {report.status || "unknown"}
          </InlineTag>
          {report.confidence ? <InlineTag tone="accent">{Math.round(Number(report.confidence) * 100)}%</InlineTag> : null}
        </div>
      </div>
      <div className={PANEL_BODY}>
        <div className="detail-meta-strip flex flex-wrap items-center gap-2">
          <Metric label={t("providers.apiType")} value={report.suggested_api_type || "-"} />
          <Metric label={t("providers.protocol")} value={report.suggested_protocol_family || "-"} />
          <Metric label={t("providers.capabilities")} value={capabilities.length ? capabilities.join(", ") : "-"} />
        </div>
        {warnings.length ? (
          <p className="trace-subline mt-1 text-xs leading-relaxed text-muted-foreground">{warnings.join(" · ")}</p>
        ) : null}
        <div className="provider-form-actions flex flex-wrap items-center gap-2">
          <Button variant="primary" type="button" onClick={onApply} disabled={busy || report.status !== "detected"}>
            {busy ? t("providers.applying") : t("providers.applySuggestions")}
          </Button>
        </div>
      </div>
    </Card>
  );
}

function ProviderModelRow({
  item,
  providerEnabled,
  busy,
  deleting,
  testing,
  testResult,
  disablingResponses,
  detecting,
  detectResult,
  onToggle,
  onTest,
  onDetect,
  onDisableResponses,
  onDelete,
  onSaveProtocols,
  savingProtocols,
}: ProviderModelRowProps) {
  const { t } = useI18n();
  const summary: Partial<UsageSummary> = item.summary || {};
  const state = item.state || (item.enabled ? "enabled" : "disabled");
  // A trace-discovered model is a history row, not a configured route: there is
  // nothing to test until it has been added, and no card action is offered.
  const testable = item.source !== "trace";
  const canDelete = testable;
  const testLabel = testing ? t("channelDetail.testing") : t("channelDetail.testModel");
  const stateLabels: Record<string, string> = {
    enabled: t("channelDetail.stateEnabled"),
    disabled: t("channelDetail.stateDisabled"),
    removed: t("channelDetail.stateRemoved"),
    unverified: t("channelDetail.stateUnverified"),
  };
  const stateLabel = stateLabels[state] || state;
  const stateTone = state === "removed" ? "danger" : state === "unverified" ? "gold" : item.enabled ? "green" : "default";
  return (
    <div className="provider-model-card grid min-w-0 gap-3 rounded-lg border border-border-subtle bg-secondary p-3.5">
      <div className="provider-model-card-head flex min-w-0 items-start justify-between gap-3">
        <div className="grid min-w-0 gap-1">
          <strong className="min-w-0 truncate text-sm font-semibold text-foreground">{item.model}</strong>
          <span className="text-xs text-muted-foreground">{modelSourceLabel(item.source)}</span>
        </div>
        <div className="action-group flex flex-wrap items-center justify-end gap-2">
          {item.source !== "trace" ? (
            <Switch
              checked={Boolean(item.enabled)}
              onChange={onToggle}
              disabled={busy}
              label={t("channelDetail.modelEnabled", { model: item.model })}
            />
          ) : (
            <span className="text-xs text-muted-foreground">{t("channelDetail.historyOnly")}</span>
          )}
          {testable ? (
            <Button
              variant="default"
              size="icon"
              type="button"
              onClick={onDetect}
              disabled={detecting}
              title={detecting ? t("channelDetail.detecting") : t("channelDetail.detectInterfaces")}
              aria-label={t("channelDetail.detectInterfaceAria", { model: item.model })}
            >
              {detecting ? (
                <span
                  className="provider-model-test-spinner size-3.5 shrink-0 animate-[page-loading-spin_700ms_linear_infinite] rounded-full border-2 border-border border-t-brand motion-reduce:animate-[page-loading-spin_2.4s_linear_infinite]"
                  aria-hidden="true"
                />
              ) : (
                <ScanSearch size={16} aria-hidden="true" />
              )}
            </Button>
          ) : null}
          {testable ? (
            <Button
              variant="default"
              size="icon"
              type="button"
              onClick={onTest}
              disabled={testing}
              title={testLabel}
              aria-label={t("channelDetail.testModelAria", { model: item.model })}
            >
              {testing ? (
                <span
                  className="provider-model-test-spinner size-3.5 shrink-0 animate-[page-loading-spin_700ms_linear_infinite] rounded-full border-2 border-border border-t-brand motion-reduce:animate-[page-loading-spin_2.4s_linear_infinite]"
                  aria-hidden="true"
                />
              ) : (
                <FlaskConical size={16} aria-hidden="true" />
              )}
            </Button>
          ) : null}
          {canDelete ? (
            <Button
              variant="default"
              size="icon"
              type="button"
              onClick={onDelete}
              disabled={deleting}
              title={t("channelDetail.deleteModel")}
              aria-label={t("channelDetail.deleteModelAria", { model: item.model })}
            >
              <Trash2 size={16} aria-hidden="true" />
            </Button>
          ) : null}
        </div>
      </div>
      <div className="trace-tag-group flex flex-wrap items-center gap-1.5">
        <InlineTag tone={item.source === "trace" ? "default" : stateTone}>
          {item.source === "trace" ? t("channelDetail.historyOnlyTag") : stateLabel}
        </InlineTag>
        {item.upstream_model ? <InlineTag title={t("channelDetail.upstreamNameHint")}>{`→ ${item.upstream_model}`}</InlineTag> : null}
        {state === "removed" ? <InlineTag tone="danger">{t("channelDetail.removedHint")}</InlineTag> : null}
        {state === "unverified" ? <InlineTag tone="gold">{t("channelDetail.upstreamNameHint")}</InlineTag> : null}
        {item.enabled && !providerEnabled ? <InlineTag tone="gold">{t("channelDetail.blockedProviderDisabled")}</InlineTag> : null}
      </div>
      <InterfaceChipRow chips={interfaceChipsWithImage(item.interfaces, item.supports_image)} />
      <ModelProtocolEditor item={item} onSave={onSaveProtocols} saving={savingProtocols} />
      {detecting ? (
        <ModelTestPending labelKey="channelDetail.detecting" />
      ) : detectResult ? (
        <ModelDetectResult result={detectResult} />
      ) : null}
      {testing ? (
        <ModelTestPending />
      ) : testResult ? (
        <ModelTestResult result={testResult} disabling={disablingResponses} onDisableResponses={onDisableResponses} />
      ) : null}
      <div className="model-market-metrics model-market-metrics-compact grid grid-cols-3 gap-2.5 max-[720px]:grid-cols-1">
        <Metric label="req" value={formatCount(summary.request_count)} />
        <Metric label="err" value={formatCount(summary.failed_request)} danger={Number(summary.failed_request || 0) > 0} />
        <Metric label="tok" value={formatCount(summary.total_tokens)} detail={usageCoverageDetail(summary.missing_usage_request, t)} />
        <Metric
          label="rpm"
          value={formatCount(summary.current_rpm ?? 0)}
          detail={t("overview.rateAvgDetail", { avg: formatRateAvg(summary.avg_rpm ?? 0) })}
        />
        <Metric
          label="tpm"
          value={formatCount(summary.current_tpm ?? 0)}
          detail={t("overview.rateAvgDetail", { avg: formatRateAvg(summary.avg_tpm ?? 0) })}
        />
      </div>
    </div>
  );
}

const MODEL_PROTOCOLS: ReadonlyArray<readonly [string, string]> = [
  ["chat_completions", "channels.interfaceChat"],
  ["responses", "channels.interfaceNativeResponses"],
  ["messages", "channels.interfaceMessages"],
  ["gemini", "channels.interfaceGenerate"],
];

function ModelProtocolEditor({ item, onSave, saving }: ModelProtocolEditorProps) {
  const { t } = useI18n();
  const [open, setOpen] = useState(false);
  const [draft, setDraft] = useState<ModelProtocols>(item.protocols || {});
  useEffect(() => setDraft(item.protocols || {}), [item.protocols]);
  const update = <K extends keyof ChannelModelProtocol>(protocol: string, key: K, value: ChannelModelProtocol[K]) => {
    setDraft((current) => {
      const existing = current[protocol] || { enabled: false, wire_model: "" };
      const next: ChannelModelProtocol = { ...existing };
      next[key] = value;
      // Typing a wire model for an inherited protocol is an explicit opt-in;
      // otherwise the row would save as disabled and silently drop the
      // protocol the operator just configured.
      if (!current[protocol] && key === "wire_model" && String(value).trim() !== "") {
        next.enabled = true;
      }
      return { ...current, [protocol]: next };
    });
  };
  return (
    <div className="provider-model-protocols grid gap-2">
      <Button variant="ghost" size="sm" type="button" onClick={() => setOpen((value) => !value)}>
        {open ? t("common.hide") : t("channelDetail.protocols")}
      </Button>
      {open ? (
        <div className="provider-form grid grid-cols-1 gap-3.5 sm:grid-cols-2">
          <p className="trace-subline provider-form-wide col-span-full mt-1 text-xs leading-relaxed text-muted-foreground">
            {t("channelDetail.protocolsHint")}
          </p>
          {MODEL_PROTOCOLS.map(([protocol, labelKey]) => {
            const entry = draft[protocol] || { enabled: false, wire_model: "" };
            return (
              <div className="provider-form-wide col-span-full grid grid-cols-[1fr_1.4fr_auto] items-center gap-2" key={protocol}>
                <span className="text-xs text-muted-foreground">{t(labelKey)}</span>
                <Input
                  value={entry.wire_model || ""}
                  onChange={(event) => update(protocol, "wire_model", event.target.value)}
                  placeholder={t("channelDetail.protocolWireModel")}
                />
                <Switch
                  checked={Boolean(entry.enabled)}
                  onChange={(enabled) => update(protocol, "enabled", enabled)}
                  label={`${t(labelKey)} enabled`}
                />
              </div>
            );
          })}
          <div className="provider-form-actions provider-form-wide col-span-full flex flex-wrap items-center gap-2">
            <Button variant="primary" type="button" disabled={saving} onClick={() => onSave(draft)}>
              {saving ? t("common.saving") : t("common.save")}
            </Button>
          </div>
        </div>
      ) : null}
    </div>
  );
}

function ModelTestPending({ labelKey = "channelDetail.testing" }: { labelKey?: string }) {
  const { t } = useI18n();
  return (
    <div
      className="provider-model-test-result provider-model-test-result-pending grid grid-cols-[auto_minmax(0,1fr)] items-center gap-2 rounded-lg border border-border-subtle bg-input p-3 text-xs text-muted-foreground"
      role="status"
      aria-live="polite"
    >
      <span
        className="provider-model-test-spinner size-3.5 shrink-0 animate-[page-loading-spin_700ms_linear_infinite] rounded-full border-2 border-border border-t-brand motion-reduce:animate-[page-loading-spin_2.4s_linear_infinite]"
        aria-hidden="true"
      />
      <span>{t(labelKey)}</span>
    </div>
  );
}

// Markers are characters, not colours: the chip's tone only reinforces what
// the glyph and the words already say. That is also why the failing chips print
// the HTTP status next to the status label.
const TEST_MARKERS: Record<string, string> = {
  check: "✓",
  cross: "✗",
  skip: "–",
};

function ModelTestResult({ result, disabling, onDisableResponses }: ModelTestResultProps) {
  const { t } = useI18n();
  const summary = summarizeModelTest(result);
  const suggestion = disableResponsesSuggestion(result);
  const warnings = (Array.isArray(result.warnings) ? result.warnings : []).filter(
    (warning) => typeof warning === "string" && warning.trim(),
  );
  const summaryLabel = summary.summaryLabelKey ? t(summary.summaryLabelKey) : summary.status;
  return (
    <div
      className="provider-model-test-result grid gap-2 rounded-lg border border-border-subtle bg-input p-3"
      role="status"
      aria-live="polite"
    >
      <div className="provider-model-test-head flex min-w-0 flex-wrap items-center gap-2">
        <span className="provider-model-test-title text-label font-semibold uppercase tracking-[0.08em] text-faint">
          {t("channelDetail.testResultTitle")}
        </span>
        {summaryLabel ? <InlineTag tone={summary.tone as InlineTagTone}>{summaryLabel}</InlineTag> : null}
        {testLatencyText(t, summary.durationMs) ? (
          <span className="provider-model-test-duration font-mono text-xs text-muted-foreground">
            {testLatencyText(t, summary.durationMs)}
          </span>
        ) : null}
      </div>
      {summary.chips.length ? (
        <div className="provider-model-test-chips flex min-w-0 flex-wrap gap-1.5">
          {summary.chips.map((chip: ModelTestChip) => {
            const parts = [chip.label || chip.protocol];
            const latencyText = testLatencyText(t, chip.latencyMs);
            if (latencyText) {
              parts.push(latencyText);
            }
            // The success chip is the bare protocol and its latency, as in
            // "✓ Chat Completions · 314 ms": repeating "ok" adds no information.
            // A failing or skipped one names the outcome after the status code.
            if (chip.marker !== "check") {
              const statusText = chip.labelKey ? t(chip.labelKey) : chip.status;
              parts.push(chip.httpStatus ? `${chip.httpStatus} ${statusText}` : statusText);
            }
            return (
              <span
                key={chip.protocol}
                className={cn(
                  "provider-model-test-chip inline-flex min-h-[24px] items-center gap-1.5 rounded-pill border border-border bg-secondary px-2 py-0.5 text-xs leading-tight break-words text-foreground",
                  `provider-model-test-chip-${chip.tone}`,
                  TEST_CHIP_TONE[chip.tone],
                )}
                title={chip.title || undefined}
              >
                {/* The marker is decorative here because the text beside it
                    already states the outcome; the trailing space keeps the
                    chip's text content readable as one string. */}
                <span className={cn("provider-model-test-mark font-bold", TEST_MARK_TONE[chip.tone])} aria-hidden="true">
                  {`${TEST_MARKERS[chip.marker] || "–"} `}
                </span>
                <span>{parts.join(" · ")}</span>
              </span>
            );
          })}
        </div>
      ) : null}
      {suggestion && !result.responses_disabled ? (
        <div className="provider-model-test-suggestion grid gap-1.5">
          <p className="provider-model-test-suggest m-0 text-xs leading-relaxed text-foreground">
            {t("channelDetail.testResponsesSuggest")}
          </p>
          {suggestion.message ? (
            <p className="provider-model-test-suggest-detail m-0 break-words text-xs leading-relaxed text-muted-foreground">
              {suggestion.message}
            </p>
          ) : null}
          <div className="provider-model-test-actions flex flex-wrap gap-2">
            <Button variant="primary" size="sm" type="button" onClick={onDisableResponses} disabled={disabling}>
              {disabling ? t("common.saving") : t("channelDetail.testDisableResponses")}
            </Button>
          </div>
        </div>
      ) : null}
      {result.responses_disabled ? (
        <div className="provider-model-test-applied flex">
          <InlineTag tone="green">{t("channelDetail.testResponsesDisabled")}</InlineTag>
        </div>
      ) : null}
      {warnings.length ? (
        <ul className="provider-model-test-warnings m-0 grid gap-1 pl-4 text-xs leading-relaxed text-muted-foreground">
          {warnings.map((warning) => (
            <li key={warning}>{warning}</li>
          ))}
        </ul>
      ) : null}
    </div>
  );
}

// The chip row is shared by the channel header (union over enabled models) and
// each model card (that model's interfaces). The unknown chip keeps an
// undetected model from looking like a model with no interfaces at all.
function InterfaceChipRow({ chips, label = "" }: InterfaceChipRowProps) {
  const { t } = useI18n();
  if (!chips?.length) {
    return null;
  }
  return (
    // biome-ignore lint/a11y/useSemanticElements: the chip row is a div/span pair the legacy sheet styles; a list element would change the box every rule is written against.
    <div className="channel-interface-chips flex min-w-0 flex-wrap items-center gap-1.5" role="list" aria-label={label || undefined}>
      {chips.map((chip) => {
        return (
          // biome-ignore lint/a11y/useSemanticElements: one chip is a span the legacy sheet styles; an <li> would change the box.
          <span key={chip.key} role="listitem">
            <InlineTag tone={chip.tone as InlineTagTone}>{t(chip.labelKey)}</InlineTag>
          </span>
        );
      })}
    </div>
  );
}

// The inline result of one detect action. It says what was written, which
// protocols were probed and how they answered, whether the action overwrote the
// previous flags, and the skip reason when the detector found nothing.
function ModelDetectResult({ result }: ModelDetectResultProps) {
  const { t } = useI18n();
  const summary = summarizeDetectResult(result);
  const item = summary.items[0] || {};
  const appliedLabels = detectAppliedLabels(item);
  const protocols = detectProtocolChips(item);
  const skipped = typeof item.skipped_reason === "string" ? item.skipped_reason.trim() : "";
  const duration = testLatencyText(t, summary.durationMs);
  return (
    <div
      className="provider-model-detect-result grid gap-2 rounded-lg border border-border-subtle bg-input p-3"
      role="status"
      aria-live="polite"
    >
      <div className="provider-model-test-head flex min-w-0 flex-wrap items-center gap-2">
        <span className="provider-model-test-title text-label font-semibold uppercase tracking-[0.08em] text-faint">
          {t("channels.detectResultTitle")}
        </span>
        <InlineTag tone={appliedLabels.length ? "green" : skipped ? "gold" : "default"}>
          {appliedLabels.length
            ? t("channels.detectApplied", { count: formatCount(appliedLabels.length) })
            : skipped
              ? t("channels.interfaceUnknown")
              : t("channels.detectFailed")}
        </InlineTag>
        <span className="channel-detect-mode text-xs text-muted-foreground">
          {summary.overwrite ? t("channels.detectOverwrite") : t("channels.detectFillOnly")}
        </span>
        {duration ? <span className="provider-model-test-duration font-mono text-xs text-muted-foreground">{duration}</span> : null}
      </div>
      {appliedLabels.length ? (
        <div className="channel-interface-chips flex min-w-0 flex-wrap items-center gap-1.5">
          {appliedLabels.map((labelKey: string) => (
            <InlineTag key={labelKey} tone="green">
              {t(labelKey)}
            </InlineTag>
          ))}
        </div>
      ) : null}
      {protocols.length ? (
        <div className="provider-model-test-chips flex min-w-0 flex-wrap gap-1.5">
          {protocols.map((chip: ModelTestChip) => {
            const parts = [chip.label || chip.protocol];
            const latencyText = testLatencyText(t, chip.latencyMs);
            if (latencyText) {
              parts.push(latencyText);
            }
            if (chip.marker !== "check") {
              const statusText = chip.labelKey ? t(chip.labelKey) : chip.status;
              parts.push(chip.httpStatus ? `${chip.httpStatus} ${statusText}` : statusText);
            }
            return (
              <span
                key={chip.protocol}
                className={cn(
                  "provider-model-test-chip inline-flex min-h-[24px] items-center gap-1.5 rounded-pill border border-border bg-secondary px-2 py-0.5 text-xs leading-tight break-words text-foreground",
                  `provider-model-test-chip-${chip.tone}`,
                  TEST_CHIP_TONE[chip.tone],
                )}
              >
                <span className={cn("provider-model-test-mark font-bold", TEST_MARK_TONE[chip.tone])} aria-hidden="true">
                  {`${TEST_MARKERS[chip.marker] || "–"} `}
                </span>
                <span>{parts.join(" · ")}</span>
              </span>
            );
          })}
        </div>
      ) : null}
      {skipped ? (
        <p className="channel-detect-skipped m-0 break-words text-xs leading-relaxed text-muted-foreground">
          {t("channels.detectSkipped", { reason: skipped })}
        </p>
      ) : null}
      {summary.warnings.length ? (
        <ul className="provider-model-test-warnings m-0 grid gap-1 pl-4 text-xs leading-relaxed text-muted-foreground">
          {summary.warnings.map((warning: string) => (
            <li key={warning}>{warning}</li>
          ))}
        </ul>
      ) : null}
    </div>
  );
}

function removingKey<T>(record: Record<string, T>, key: string): Record<string, T> {
  const next = { ...record };
  delete next[key];
  return next;
}

function sortProviderModels(items: ChannelModel[]): ChannelModel[] {
  return items.slice().sort((left, right) => {
    if (Boolean(left.enabled) !== Boolean(right.enabled)) {
      return left.enabled ? -1 : 1;
    }
    const leftRequests = Number(left.summary?.request_count || 0);
    const rightRequests = Number(right.summary?.request_count || 0);
    if (leftRequests !== rightRequests) {
      return rightRequests - leftRequests;
    }
    return String(left.model || "").localeCompare(String(right.model || ""));
  });
}

function providerSourceLabel(source?: string): string {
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

function modelSourceLabel(source?: string): string {
  switch (source) {
    case "manual":
      return "manual";
    case "static":
      return "static";
    case "discovered":
      return "probe discovered";
    case "trace":
      return "seen in trace";
    default:
      return source || "unknown";
  }
}

function Metric({ label, value, detail = "", danger = false }: MetricProps) {
  return (
    <span
      className={cn(
        "model-market-metric grid min-w-0 gap-1.5 rounded-md border border-border-subtle bg-secondary px-3 py-2.5",
        danger && "model-market-metric-danger",
      )}
    >
      <span className="text-xs leading-relaxed text-muted-foreground">{label}</span>
      <strong className={cn("text-md font-semibold leading-tight", danger ? "text-danger" : "text-foreground")}>{value}</strong>
      {detail ? <small className="text-xs leading-relaxed text-faint">{detail}</small> : null}
    </span>
  );
}

function usageCoverageDetail(missing: number | undefined, t: Translate = (_key, values) => `${values?.count || 0} missing usage`): string {
  const count = Number(missing || 0);
  return count > 0 ? t("providers.missingUsage", { count: formatCount(count) }) : "";
}

function formatProbeActionError(err: ProbeActionError | null | undefined, t: Translate = (key) => key): string {
  const payload = err?.payload || {};
  const parts: string[] = [];
  if (payload.failure_reason) {
    parts.push(payload.failure_reason);
  }
  const message = payload.error_text || err?.message;
  if (message) {
    parts.push(message);
  }
  if (payload.retry_hint) {
    parts.push(payload.retry_hint);
  }
  return parts.join(" · ") || t("channelDetail.probeFailed");
}

function emptyEditForm(): ProviderForm {
  return {
    name: "",
    base_url: "",
    provider_preset: "",
    api_type: "chat_completions",
    protocol_family: "",
    routing_profile: "",
    api_version: "",
    deployment: "",
    project: "",
    location: "",
    model_resource: "",
    api_key: "",
    priority: 0,
    weight: 1,
    capacity_hint: 1,
    headers_text: "",
    proxy_enabled: false,
    proxy_http: "",
    proxy_https: "",
    proxy_no_proxy: "",
    endpoints: {},
    // The four checked wire protocols of a custom channel; official channels
    // keep the protocol selectors instead.
    interfaces: { chat_completions: false, responses: false, messages: false, gemini: false },
    // Unedited capability keys (tool_calling, embeddings, ...) ride along so
    // an edit never narrows the stored declaration.
    capability_seed: {},
  };
}

function editFormFromProvider(provider: Partial<Channel> = {}): ProviderForm {
  const headers = provider.headers || {};
  return {
    name: provider.name || "",
    base_url: provider.base_url || "",
    provider_preset: provider.provider_preset || "",
    api_type: provider.api_type || "chat_completions",
    protocol_family: provider.protocol_family || "",
    routing_profile: provider.routing_profile || "",
    api_version: provider.api_version || "",
    deployment: provider.deployment || "",
    project: provider.project || "",
    location: provider.location || "",
    model_resource: provider.model_resource || "",
    api_key: "",
    priority: provider.priority ?? 0,
    weight: provider.weight ?? 1,
    capacity_hint: provider.capacity_hint ?? 1,
    headers_text: Object.keys(headers)
      .sort()
      .map((key) => `${key}: ${headers[key] ?? ""}`)
      .join("\n"),
    proxy_enabled: Boolean(provider.proxy?.enabled),
    proxy_http: provider.proxy?.http_proxy || "",
    proxy_https: provider.proxy?.https_proxy || "",
    proxy_no_proxy: provider.proxy?.no_proxy || "",
    endpoints: provider.capabilities?.endpoints || provider.endpoints || {},
    interfaces: interfacesFromCapabilities(provider.capabilities),
    capability_seed: provider.capabilities && typeof provider.capabilities === "object" ? { ...provider.capabilities } : {},
  };
}

function providerPayloadFromForm(form: ProviderForm): ChannelWritePayload {
  const payload: ChannelWritePayload = {
    name: form.name,
    base_url: form.base_url,
    provider_preset: form.provider_preset,
    api_type: form.api_type,
    protocol_family: form.protocol_family,
    routing_profile: form.routing_profile,
    api_version: form.api_version,
    deployment: form.deployment,
    project: form.project,
    location: form.location,
    model_resource: form.model_resource,
    priority: Number(form.priority || 0),
    weight: Number(form.weight || 1),
    capacity_hint: Number(form.capacity_hint || 1),
    endpoints: form.endpoints || {},
    headers: parseHeadersText(form.headers_text),
    proxy: {
      enabled: Boolean(form.proxy_enabled),
      http_proxy: String(form.proxy_http || "").trim(),
      https_proxy: String(form.proxy_https || "").trim(),
      no_proxy: String(form.proxy_no_proxy || "").trim(),
    },
  };
  if (form.api_key.trim()) {
    payload.api_key = form.api_key.trim();
  }
  if (!form.provider_preset) {
    // A custom channel is analysed by the protocols the operator checks; the
    // internal family/profile projection is derived, never asked for. The
    // unedited capability keys ride along from the seed so an edit never
    // narrows a stored declaration. capabilities are only rewritten when a box
    // was actually ticked, so a name-only edit of a legacy channel that never
    // declared capabilities does not flip unset keys to false.
    const interfaces = form.interfaces || {};
    Object.assign(payload, deriveCustomChannelRouting(interfaces, payload));
    if (form.interfaces_dirty) {
      payload.capabilities = { ...(form.capability_seed || {}), ...capabilitiesFromInterfaces(interfaces) };
    }
  }
  return payload;
}

function providerProbeSuggestionPayload(
  _provider: Partial<Channel> = {},
  report: ProviderProbeReport = {},
): { api_type?: string; protocol_family?: string } {
  // Only the channel-level API surface is a suggestion now: interface support is
  // detected per model and written to the model rows.
  const payload: { api_type?: string; protocol_family?: string } = {};
  if (report.suggested_api_type) {
    payload.api_type = report.suggested_api_type;
  }
  if (report.suggested_protocol_family) {
    payload.protocol_family = report.suggested_protocol_family;
  }
  return payload;
}

function parseHeadersText(value: string): ParsedHeaders {
  const headers: ParsedHeaders = {};
  String(value || "")
    .split(/\r?\n/)
    .forEach((line) => {
      const trimmed = line.trim();
      if (!trimmed) {
        return;
      }
      const index = trimmed.indexOf(":");
      if (index <= 0) {
        return;
      }
      const key = trimmed.slice(0, index).trim();
      const headerValue = trimmed.slice(index + 1).trim();
      if (!key) {
        return;
      }
      headers[key] = headerValue === "***" ? { keep: true } : headerValue;
    });
  return headers;
}
