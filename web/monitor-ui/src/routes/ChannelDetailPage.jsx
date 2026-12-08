import React, { useEffect, useMemo, useRef, useState } from "react";
import { Link, useNavigate, useParams, useSearchParams } from "react-router-dom";
import { ArrowLeft, ChevronRight, CircleAlert, Pencil, PlugZap, Radar, ScanSearch, Trash2 } from "lucide-react";
import { Badge } from "../components/ui/badge";
import { Button } from "../components/ui/button";
import { DataTable } from "../components/ui/data-table";
import { Dialog, DialogClose, DialogContent, DialogFooter, DialogHeader, DialogTitle } from "../components/ui/dialog";
import { FormField } from "../components/ui/form-field";
import { Input } from "../components/ui/input";
import { Skeleton } from "../components/ui/skeleton";
import { EmptyRegion, ErrorRegion, LoadingRegion } from "../components/ui/states";
import { Panel } from "../components/ui/surface";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "../components/ui/tabs";
import { Tooltip } from "../components/ui/tooltip";
import { Sheet, SheetContent, SheetSection, SheetSectionTitle } from "../components/ui/sheet";
import { Switch as CommonSwitch } from "../components/common/Controls";
import { PageHeader } from "../components/common/PageHeader";
import { WindowToggle } from "../components/common/Tabs";
import { ChannelRoutingPanels } from "../components/monitor/ChannelRoutingPanels";
import { useJSON } from "../hooks/useJSON";
import { useRefresh } from "../hooks/useRefresh";
import { apiPaths, apiURL, deleteJSON, patchJSON, postJSON } from "../lib/api";
import { useI18n } from "../lib/i18n";
import { useWriteMutation } from "../lib/mutations";
import {
  buildTraceLink,
  formatCount,
  formatDateTime,
  formatDuration,
  formatRatio,
  normalizeAnalyticsWindow,
  setOrDeleteParam,
} from "../lib/monitor";
import { buildPresetState, capabilitiesFromInterfaces, deriveCustomChannelRouting, INTERFACE_OPTIONS, interfacesFromCapabilities, normalizePresetSelection, ProviderAdvancedFields } from "./ChannelsPage";
import { applyResponsesDisabled, buildModelTestPayload, disableResponsesPayload, disableResponsesSuggestion, summarizeModelTest, testLatencyText } from "../lib/modelTest";
import { buildModelDetectPayload, detectAppliedLabels, detectProtocolChips, interfaceChipsOrUnknown, summarizeDetectResult } from "../lib/interfaces";
import { channelCardHealth, liveTargetsForChannel, thresholdSignals } from "../lib/channelPages";
import { cn } from "../lib/utils";

/*
 * 渠道详情 — one channel opened up.
 *
 * The page answers four questions in that order: is this channel serving right
 * now (the live strip), which models does it route (models table), why did its
 * last probes answer the way they did (probes), and what would the router do
 * with a request (routing tab, which owns the dry-run Explain funnel). The
 * routing controls used to live at the bottom of the channel list; a routing
 * question is about one channel, so they belong here.
 *
 * Live state is read from `GET /api/upstreams/{id}`: the channel list carries
 * configuration and usage, not the router's snapshot. That endpoint also
 * exposes the health thresholds the router actually compares, which is what
 * lets the strip draw a measured value against a real threshold instead of a
 * hard-coded "good/bad" line.
 */

const LIVE_TARGETS_PATH = "/api/upstreams";
const DETAIL_TABS = ["models", "probes", "routing"];

function normalizeDetailTab(value) {
  return DETAIL_TABS.includes(value) ? value : "models";
}

export function ProviderDetailPage() {
  const refresh = useRefresh();
  const { providerID = "", channelID = "" } = useParams();
  const effectiveProviderID = providerID || channelID;
  const navigate = useNavigate();
  const { t } = useI18n();
  const [searchParams, setSearchParams] = useSearchParams();
  const windowValue = normalizeAnalyticsWindow(searchParams.get("window"));
  const tab = normalizeDetailTab(searchParams.get("tab"));
  const openModel = searchParams.get("model") || "";
  const [modelDraft, setModelDraft] = useState("");
  // The quick connectivity test and interface detection are per model, so are
  // their pending/result maps: one test in flight must not disable another row.
  const [testResults, setTestResults] = useState({});
  const [testingModels, setTestingModels] = useState({});
  const [detectResults, setDetectResults] = useState({});
  const [detectingModels, setDetectingModels] = useState({});
  const [editOpen, setEditOpen] = useState(false);
  const [editForm, setEditForm] = useState(() => emptyEditForm());
  // The edit dialog is opened imperatively rather than through a Radix trigger,
  // so it has to be told where focus goes when it closes.
  const editTriggerRef = useRef(null);
  const [lastProbe, setLastProbe] = useState(null);

  const params = new URLSearchParams();
  params.set("window", windowValue);
  const detail = useJSON(apiURL(apiPaths.provider(effectiveProviderID), params), [effectiveProviderID, windowValue]);
  const presets = useJSON(apiPaths.providerPresets, []);
  const liveList = useJSON(LIVE_TARGETS_PATH, []);
  const provider = detail.data || {};
  const liveTargets = liveTargetsForChannel(liveList.data?.items, effectiveProviderID);
  const liveTargetID = liveTargets[0]?.id || "";
  const liveDetail = useJSON(liveTargetID ? apiURL(apiPaths.upstream(liveTargetID), { window: windowValue }) : null, [liveTargetID, windowValue]);
  const summary = provider.summary || {};
  const modelsUsage = useMemo(() => sortProviderModels(provider.models_usage || []), [provider.models_usage]);
  const discoveredDisabledModels = modelsUsage.filter((model) => model.source === "discovered" && !model.enabled && model.state !== "removed").map((model) => model.model);
  const failures = provider.recent_failures || [];
  const probeRuns = provider.recent_probe_runs || [];
  const selectedModel = modelsUsage.find((model) => model.model === openModel) || null;
  const health = channelCardHealth(provider, liveTargets);

  useEffect(() => {
    if (!detail.data) {
      return;
    }
    setEditForm(editFormFromProvider(detail.data));
  }, [detail.data]);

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

  const probe = useWriteMutation({
    mutationFn: () => postJSON(apiPaths.providerProbe(effectiveProviderID), { enable_discovered: false, detect_provider: true }),
    error: (err) => formatProbeActionError(err, t),
    onSuccess: (result) => {
      setLastProbe(result);
      refresh();
    },
    onError: (err) => {
      // A failed probe can still carry a report worth showing.
      if (err.payload?.provider_probe) {
        setLastProbe(err.payload);
      }
      refresh();
    },
  });
  const applyProbeSuggestions = useWriteMutation({
    mutationFn: (report) => patchJSON(apiPaths.provider(effectiveProviderID), providerProbeSuggestionPayload(provider, report)),
    error: "channelDetail.applyProbeError",
    onSuccess: () => {
      setLastProbe(null);
      refresh();
    },
  });
  const setProviderEnabled = useWriteMutation({
    mutationFn: (enabled) => patchJSON(apiPaths.provider(effectiveProviderID), { enabled }),
    error: "channelDetail.updateProviderError",
    onSuccess: refresh,
  });
  const saveProvider = useWriteMutation({
    mutationFn: () => patchJSON(apiPaths.provider(effectiveProviderID), providerPayloadFromForm(editForm)),
    error: "channelDetail.saveProviderError",
    onSuccess: () => {
      setEditOpen(false);
      refresh();
    },
  });
  // Enabling a model now also asks the backend to fill in its unset interfaces
  // (`overwrite: false`): a model that was just switched on is usually one the
  // operator has not probed yet. The detection request carries no credential.
  const detectOnEnable = useWriteMutation({
    mutationFn: ({ model }) => postJSON(apiPaths.providerModelDetect, buildModelDetectPayload({ channelID: effectiveProviderID, model, overwrite: false })),
    error: "channels.detectFailed",
    onSuccess: refresh,
  });
  const setModelEnabled = useWriteMutation({
    mutationFn: ({ model, enabled }) => patchJSON(apiPaths.providerModel(effectiveProviderID, model), { enabled }),
    error: "channelDetail.updateModelError",
    onSuccess: (_data, variables) => {
      refresh();
      if (variables?.enabled && variables.model) {
        detectOnEnable.mutate({ model: variables.model });
      }
    },
  });
  const saveModelProtocols = useWriteMutation({
    mutationFn: ({ model, protocols }) => patchJSON(apiPaths.providerModel(effectiveProviderID, model), { protocols }),
    success: "channelDetail.testSaved",
    error: "channelDetail.updateModelError",
    onSuccess: refresh,
  });
  const detectModel = useWriteMutation({
    mutationFn: ({ model }) => postJSON(apiPaths.providerModelDetect, buildModelDetectPayload({ channelID: effectiveProviderID, model, overwrite: true })),
    success: (result) => t("channelDetail.detectApplied", { count: formatCount(summarizeDetectResult(result).appliedCount) }),
    error: "channels.detectFailed",
    onSuccess: (result, variables) => {
      const model = variables?.model;
      if (!model) {
        return;
      }
      setDetectResults((current) => ({ ...current, [model]: result }));
      setDetectingModels((current) => removingKey(current, model));
      refresh();
    },
    onError: (_err, variables) => {
      const model = variables?.model;
      if (model) {
        setDetectingModels((current) => removingKey(current, model));
      }
    },
  });
  const detectAll = useWriteMutation({
    mutationFn: () => postJSON(apiPaths.providerModelDetect, buildModelDetectPayload({ channelID: effectiveProviderID })),
    success: (result) => {
      const summaryResult = summarizeDetectResult(result);
      return `${t("channels.detected")} · ${t("channels.detectApplied", { count: formatCount(summaryResult.appliedCount) })}`;
    },
    error: "channels.detectFailed",
    onSuccess: refresh,
  });
  const deleteProvider = useWriteMutation({
    mutationFn: () => deleteJSON(apiPaths.provider(effectiveProviderID)),
    error: "channelDetail.deleteProviderError",
    onSuccess: () => navigate("/channels"),
  });
  const deleteModel = useWriteMutation({
    mutationFn: ({ model }) => deleteJSON(apiPaths.providerModel(effectiveProviderID, model)),
    error: "channelDetail.deleteModelError",
    onSuccess: refresh,
  });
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
      refresh();
    },
  });
  const addModel = useWriteMutation({
    mutationFn: ({ model }) => postJSON(apiPaths.providerModels(effectiveProviderID), { model, display_name: model, enabled: true }),
    error: "channelDetail.addModelError",
    onSuccess: () => {
      setModelDraft("");
      refresh();
    },
  });
  const setModelsEnabled = useWriteMutation({
    mutationFn: ({ models, enabled }) => patchJSON(apiPaths.providerModelsBatch(effectiveProviderID), { models, enabled }),
    error: "channelDetail.updateModelsError",
    onSuccess: refresh,
  });

  const runModelTest = (model) => {
    if (!model || testingModels[model]) {
      return;
    }
    setParam("model", model);
    setTestingModels((current) => ({ ...current, [model]: true }));
    testModel.mutate({ model });
  };
  const runModelDetect = (model) => {
    if (!model || detectingModels[model]) {
      return;
    }
    setParam("model", model);
    setDetectingModels((current) => ({ ...current, [model]: true }));
    detectModel.mutate({ model });
  };
  const confirmDeleteProvider = () => {
    if (window.confirm(t("providers.deleteConfirm", { name: provider.name || effectiveProviderID }))) {
      deleteProvider.mutate();
    }
  };
  const confirmDeleteModel = (model) => {
    if (window.confirm(t("channelDetail.deleteModelConfirm", { model }))) {
      deleteModel.mutate({ model });
    }
  };
  const submitAddModel = (event) => {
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
  const toggleModels = (models, enabled) => {
    if (models.length) {
      setModelsEnabled.mutate({ models, enabled });
    }
  };

  const modelColumns = useMemo(
    () => buildModelColumns({
      t,
      providerEnabled: Boolean(provider.enabled),
      testingModels,
      detectingModels,
      onOpen: (model) => setParam("model", model),
      onTest: runModelTest,
      onDetect: runModelDetect,
      onToggle: (model, enabled) => setModelEnabled.mutate({ model, enabled }),
      busy: (model) => setModelEnabled.isPending && setModelEnabled.variables?.model === model,
    }),
    // The handlers close over the current mutation objects; rebuild with the
    // row state that the cells actually read.
    [t, provider.enabled, testingModels, detectingModels, setModelEnabled.isPending, setModelEnabled.variables, searchParams],
  );

  if (detail.error) {
    return (
      <div className="pb-10" style={{ "--page-pad-x": "1.5rem" }}>
        <PageHeader title={t("channelDetail.loadError")} actions={<BackToChannels windowValue={windowValue} />} />
        <div className="px-6">
          <ErrorRegion title={t("channelDetail.loadError")} detail={detail.error} onRetry={refresh} retryLabel={t("common.refresh")} />
        </div>
      </div>
    );
  }

  return (
    <div className="pb-10" style={{ "--page-pad-x": "1.5rem" }}>
      <div className="px-6">
        <PageHeader
          title={provider.name || effectiveProviderID}
          actions={
            <>
              <BackToChannels windowValue={windowValue} />
              <WindowToggle value={windowValue} onChange={setWindow} label={t("channelDetail.windowLabel")} />
              <Tooltip content={t("channelDetail.probeProvider")}>
                <Button variant="default" size="icon" type="button" onClick={() => probe.mutate()} disabled={probe.isPending} aria-label={t("channelDetail.probeProvider")}>
                  <Radar size={15} aria-hidden="true" />
                </Button>
              </Tooltip>
              <Tooltip content={t("channels.detectAll")}>
                <Button variant="default" size="icon" type="button" onClick={() => detectAll.mutate()} disabled={detectAll.isPending || !provider.enabled_model_count} aria-label={t("channels.detectAll")}>
                  <ScanSearch size={15} aria-hidden="true" />
                </Button>
              </Tooltip>
              <Tooltip content={t("channelDetail.editProvider")}>
                <Button
                  ref={editTriggerRef}
                  variant="default"
                  size="icon"
                  type="button"
                  onClick={() => setEditOpen(true)}
                  aria-label={t("channelDetail.editProvider")}
                >
                  <Pencil size={15} aria-hidden="true" />
                </Button>
              </Tooltip>
              <Tooltip content={t("providers.deleteTitle")}>
                <Button variant="default" size="icon" type="button" onClick={confirmDeleteProvider} disabled={deleteProvider.isPending} aria-label={t("providers.deleteTitle")}>
                  <Trash2 size={15} aria-hidden="true" />
                </Button>
              </Tooltip>
              <Tooltip content={t("channelDetail.providerEnabled")}>
                <CommonSwitch
                  checked={Boolean(provider.enabled)}
                  onChange={(enabled) => setProviderEnabled.mutate(enabled)}
                  disabled={setProviderEnabled.isPending}
                  label={t("channelDetail.providerEnabled")}
                />
              </Tooltip>
            </>
          }
        />

        <div className="flex flex-col gap-4">
          {detail.loading && !detail.data ? (
            <Panel flush>
              <div className="p-4"><Skeleton className="h-24 w-full" /></div>
            </Panel>
          ) : (
            <LiveStrip
              provider={provider}
              summary={summary}
              health={health}
              liveDetail={liveDetail.data}
              liveLoading={liveDetail.loading}
              liveError={liveDetail.error || liveList.error}
              windowValue={windowValue}
            />
          )}
          {provider.secret_storage_mode === "plaintext-local" ? (
            <ErrorRegion
              compact
              title={t("channelDetail.plaintextStorage")}
              detail={t("channelDetail.plaintextStorageDetail")}
            />
          ) : null}
          {lastProbe?.provider_probe ? (
            <Panel
              header={<span className="flex items-center gap-2"><CircleAlert size={14} aria-hidden="true" className="text-warning" />{t("providers.probeSuggestions")}</span>}
              actions={
                <Button variant="primary" size="sm" type="button" onClick={applyProbe} disabled={applyProbeSuggestions.isPending || lastProbe.provider_probe.status !== "detected"}>
                  {applyProbeSuggestions.isPending ? t("providers.applying") : t("providers.applySuggestions")}
                </Button>
              }
            >
              <ProbeSuggestionReport report={lastProbe.provider_probe} />
            </Panel>
          ) : null}

          {detail.loading && !detail.data ? (
            <Panel>
              <LoadingRegion label={t("channelDetail.loading")} rows={6} columns={4} rowHeight={36} />
            </Panel>
          ) : (
          <Tabs
            value={tab}
            onValueChange={(next) => {
              const normalized = normalizeDetailTab(next);
              const nextParams = new URLSearchParams(searchParams);
              setOrDeleteParam(nextParams, "tab", normalized === "models" ? "" : normalized);
              setSearchParams(nextParams, { replace: true });
            }}
          >
            <TabsList aria-label={t("channelDetail.tabsLabel")}>
              <TabsTrigger value="models" active={tab === "models"}>{t("channelDetail.tabModels")}</TabsTrigger>
              <TabsTrigger value="probes" active={tab === "probes"}>{t("channelDetail.tabProbes")}</TabsTrigger>
              <TabsTrigger value="routing" active={tab === "routing"}>{t("channelDetail.tabRouting")}</TabsTrigger>
            </TabsList>

            <TabsContent value="models">
              <div className="flex flex-col gap-3">
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <div className="min-w-0">
                    <h2 className="text-label font-semibold tracking-[0.08em] text-faint uppercase">{t("channelDetail.modelRoutingUsage")}</h2>
                    <p className="text-xs text-faint">
                      {t("channelDetail.enableHint")} {t("channelDetail.autoDetectOnEnable")}
                    </p>
                  </div>
                  <div className="flex flex-wrap items-center gap-2">
                    <Badge>{t("channelDetail.models")}: {formatCount(provider.enabled_model_count)} / {formatCount(provider.model_count)}</Badge>
                    <Button variant="ghost" size="sm" type="button" onClick={() => toggleModels(discoveredDisabledModels, true)} disabled={!discoveredDisabledModels.length || setModelsEnabled.isPending}>
                      {t("channelDetail.enableDiscovered", { count: formatCount(discoveredDisabledModels.length) })}
                    </Button>
                    <Button variant="ghost" size="sm" type="button" onClick={() => probe.mutate()} disabled={probe.isPending}>
                      {probe.isPending ? t("channelDetail.syncing") : t("channelDetail.syncModels")}
                    </Button>
                  </div>
                </div>
                <form className="flex flex-wrap items-center gap-2" onSubmit={submitAddModel}>
                  <Input className="min-w-[240px] flex-1" type="search" value={modelDraft} onChange={(event) => setModelDraft(event.target.value)} placeholder={t("channelDetail.addModelPlaceholder")} aria-label={t("channelDetail.addModelPlaceholder")} />
                  <Button variant="primary" size="sm" type="submit" disabled={addModel.isPending || !modelDraft.trim()}>
                    {addModel.isPending ? t("channelDetail.adding") : t("channelDetail.addModel")}
                  </Button>
                </form>
                {lastProbe?.status === "success" ? (
                  <p className="text-xs text-muted-foreground">
                    {t("channelDetail.syncSummary", { added: formatCount(lastProbe.added_count || 0), removed: formatCount(lastProbe.removed_count || 0), total: formatCount(lastProbe.discovered_count || 0) })}
                  </p>
                ) : null}
                {!provider.enabled ? <p className="text-xs text-warning">{t("channelDetail.providerDisabledHint")}</p> : null}
                {modelsUsage.length ? (
                  <DataTable
                    className="h-[calc(100dvh-380px)] min-h-[260px]"
                    ariaLabel={t("channelDetail.modelRoutingUsage")}
                    columns={modelColumns}
                    rows={modelsUsage}
                    getRowId={(row) => row.model}
                    selectedId={openModel || null}
                    onRowClick={(row) => setParam("model", row.model)}
                    empty={<EmptyRegion compact title={t("channelDetail.noModels")} detail={t("channelDetail.noModelsDetail")} />}
                  />
                ) : (
                  <EmptyRegion compact title={t("channelDetail.noModels")} detail={t("channelDetail.noModelsDetail")} />
                )}
              </div>
            </TabsContent>

            <TabsContent value="probes">
              <div className="flex flex-col gap-4">
                <Panel header={t("channelDetail.recentProbes")}>
                  {probeRuns.length ? (
                    <ul className="flex flex-col divide-y divide-border-subtle">
                      {probeRuns.map((run) => <ProbeRunRow key={run.id} item={run} />)}
                    </ul>
                  ) : (
                    <EmptyRegion compact title={t("channelDetail.noProbeRuns")} detail={t("channelDetail.noProbeRunsDetail")} />
                  )}
                </Panel>
                <Panel header={t("channelDetail.recentFailedTraces")}>
                  {failures.length ? (
                    <ul className="flex flex-col divide-y divide-border-subtle">
                      {failures.map((failure) => (
                        <li key={failure.trace_id} className="min-w-0">
                          <Link
                            to={buildTraceLink(failure.trace_id, "providers", "", "", "failure")}
                            className="flex min-w-0 flex-col gap-1 px-3 py-2 outline-none hover:bg-accent focus-visible:ring-2 focus-visible:ring-ring"
                          >
                            <span className="flex flex-wrap items-center gap-1.5">
                              <Badge tone="danger">{failure.status_code}</Badge>
                              {failure.reason ? <Badge>{failure.reason}</Badge> : null}
                              <strong className="truncate font-mono text-sm text-foreground">{failure.model || t("channelDetail.unknownModel")}</strong>
                              <span className="ml-auto text-xs text-faint">{formatDateTime(failure.recorded_at)}</span>
                            </span>
                            {failure.error_text ? <span className="truncate font-mono text-xs text-muted-foreground">{failure.error_text}</span> : null}
                          </Link>
                        </li>
                      ))}
                    </ul>
                  ) : (
                    <EmptyRegion compact title={t("channelDetail.noRecentFailures")} detail={t("channelDetail.noRecentFailuresDetail")} />
                  )}
                </Panel>
              </div>
            </TabsContent>

            <TabsContent value="routing">
              <ChannelRoutingPanels />
            </TabsContent>

          </Tabs>
          )}
        </div>
      </div>

      {detail.data && editOpen ? (
        <EditProviderDialog
          provider={provider}
          form={editForm}
          presetData={presets.data}
          saving={saveProvider.isPending}
          onChange={setEditForm}
          onReset={() => setEditForm(editFormFromProvider(provider))}
          onClose={() => setEditOpen(false)}
          returnFocusTo={editTriggerRef}
          onSave={() => saveProvider.mutate()}
        />
      ) : null}

      <ModelInspectorSheet
        item={selectedModel}
        providerEnabled={Boolean(provider.enabled)}
        testing={selectedModel ? Boolean(testingModels[selectedModel.model]) : false}
        testResult={selectedModel ? testResults[selectedModel.model] || null : null}
        detecting={selectedModel ? Boolean(detectingModels[selectedModel.model]) : false}
        detectResult={selectedModel ? detectResults[selectedModel.model] || null : null}
        disablingResponses={Boolean(disableResponses.isPending && disableResponses.variables?.model === selectedModel?.model)}
        savingProtocols={saveModelProtocols.isPending}
        onClose={() => setParam("model", "")}
        onTest={() => selectedModel && runModelTest(selectedModel.model)}
        onDetect={() => selectedModel && runModelDetect(selectedModel.model)}
        onDisableResponses={() => selectedModel && disableResponses.mutate({ model: selectedModel.model })}
        onSaveProtocols={(protocols) => selectedModel && saveModelProtocols.mutate({ model: selectedModel.model, protocols })}
        onToggle={(enabled) => selectedModel && setModelEnabled.mutate({ model: selectedModel.model, enabled })}
        onDelete={() => selectedModel && confirmDeleteModel(selectedModel.model)}
      />
    </div>
  );
}

function BackToChannels({ windowValue }) {
  const { t } = useI18n();
  return (
    <Button asChild variant="default" size="icon">
      <Link to={buildProviderListLink(windowValue)} aria-label={t("channelDetail.backToProviders")} title={t("channelDetail.backToProviders")}>
        <ArrowLeft size={15} aria-hidden="true" />
      </Link>
    </Button>
  );
}

function buildProviderListLink(windowValue) {
  return windowValue && windowValue !== "today" ? `/channels?window=${encodeURIComponent(windowValue)}` : "/channels";
}

/*
 * The live strip: the router's current verdict plus the measured values the
 * verdict is compared against. A threshold the payload does not carry is never
 * drawn - the bullets come straight from `/api/upstreams/{id}`.
 */
function LiveStrip({ provider, summary, health, liveDetail, liveLoading, liveError, windowValue }) {
  const { t } = useI18n();
  const target = liveDetail?.target || null;
  const signals = liveDetail ? thresholdSignals(liveDetail) : [];
  const meta = [
    { label: t("channelDetail.baseUrl"), value: provider.base_url || "-", mono: true },
    { label: t("providers.apiType"), value: provider.api_type || "-", mono: true },
    { label: t("providers.preset"), value: provider.provider_preset || t("providers.customPreset"), mono: true },
    { label: t("providers.priority"), value: formatCount(provider.priority ?? 0) },
    { label: t("providers.plan"), value: provider.plan_name ? (provider.plan_name_zh || provider.plan_name) : "-" },
    { label: t("channelDetail.configSource"), value: providerSourceLabel(t, provider.source) },
    { label: t("channelDetail.models"), value: `${formatCount(provider.enabled_model_count)} / ${formatCount(provider.model_count)}` },
    { label: t("channelDetail.secret"), value: provider.secret_storage_mode || "-" },
  ];
  return (
    <Panel flush className="overflow-hidden">
      <div className="flex flex-col gap-4 p-4">
        <div className="flex flex-wrap items-center gap-x-4 gap-y-2">
          <span className="text-label font-semibold tracking-[0.08em] text-faint uppercase">{t("channelDetail.liveHealth")}</span>
          <Badge tone={health.tone} dot>{health.labelKey ? t(health.labelKey) : health.state}</Badge>
          {provider.last_probe_status ? (
            <Badge tone={provider.last_probe_status === "success" ? "success" : "warning"}>
              {t("channelDetail.probeVerdict", { status: provider.last_probe_status })}
            </Badge>
          ) : null}
          {target ? (
            <>
              <span className="text-xs text-muted-foreground">{t("channels.metricInflight")}: <strong className="text-foreground tabular-nums">{formatCount(target.inflight ?? 0)}</strong></span>
              <span className="text-xs text-muted-foreground">
                {t("channels.metricLatency")}: {Number(target.latency_fast_ms || 0) > 0 ? formatDuration(target.latency_fast_ms) : "-"}
                {" · "}
                {t("metric.ttft")}: {Number(target.ttft_fast_ms || 0) > 0 ? formatDuration(target.ttft_fast_ms) : "-"}
              </span>
            </>
          ) : liveLoading ? (
            <Skeleton className="h-4 w-40" />
          ) : (
            <span className="text-xs text-faint">{liveError ? t("channels.liveUnavailable") : t("channelDetail.noLiveTarget")}</span>
          )}
          {target ? (
            <Link to={`/upstreams/${encodeURIComponent(target.id)}?window=${encodeURIComponent(windowValue)}`} className="ml-auto inline-flex items-center gap-1 text-xs text-brand outline-none hover:underline focus-visible:ring-2 focus-visible:ring-ring">
              {t("channelDetail.openLiveDetail")}
              <ChevronRight size={12} aria-hidden="true" />
            </Link>
          ) : null}
        </div>

        {target && signals.length ? (
          <div className="grid grid-cols-1 gap-4 border-t border-border-subtle pt-3 sm:grid-cols-3">
            <ThresholdBullet
              label={t("channelDetail.errorRateBullet")}
              value={signals[0].value}
              degraded={signals[0].degraded}
              open={signals[0].open}
              format={(input) => formatRatio(input)}
            />
            <ThresholdBullet
              label={t("channelDetail.timeoutRateBullet")}
              value={signals[1].value}
              degraded={signals[1].degraded}
              open={signals[1].open}
              format={(input) => formatRatio(input)}
            />
            <ThresholdBullet
              label={t("channelDetail.ttftRatioBullet")}
              value={signals[2].value}
              degraded={signals[2].degraded}
              open={0}
              format={(input) => `${Number(input || 0).toFixed(2)}x`}
              note={t("channelDetail.ttftRatioNote", { fast: formatDuration(target.ttft_fast_ms ?? 0), slow: formatDuration(target.ttft_slow_ms ?? 0) })}
            />
          </div>
        ) : null}

        <dl className="grid grid-cols-2 gap-x-6 gap-y-2 border-t border-border-subtle pt-3 sm:grid-cols-4">
          {meta.map((entry) => (
            <div key={entry.label} className="flex min-w-0 flex-col gap-0.5">
              <dt className="truncate text-label font-semibold tracking-[0.06em] text-faint uppercase">{entry.label}</dt>
              <dd className={cn("truncate text-sm text-foreground", entry.mono && "font-mono")} title={String(entry.value)}>{entry.value}</dd>
            </div>
          ))}
        </dl>

        {/* The window aggregates used to be a separate usage tab with two trend
            charts. The channel API carries one bucket series but no latency
            series, so the tab was mostly a second rendering of these six
            numbers; they belong beside the live state they contextualise. */}
        <dl className="grid grid-cols-2 gap-x-6 gap-y-2 border-t border-border-subtle pt-3 sm:grid-cols-6">
          <StripMetric label={t("common.requests")} value={formatCount(summary.request_count)} />
          <StripMetric label={t("common.errors")} value={formatCount(summary.failed_request)} />
          <StripMetric label={t("common.tokens")} value={formatCount(summary.total_tokens)} />
          <StripMetric label={t("common.success")} value={`${Number(summary.success_rate || 0).toFixed(1)}%`} />
          <StripMetric label={t("overview.rpm")} value={formatCount(summary.current_rpm ?? 0)} />
          <StripMetric label={t("overview.tpm")} value={formatCount(summary.current_tpm ?? 0)} />
        </dl>
      </div>
    </Panel>
  );
}

function StripMetric({ label, value }) {
  return (
    <div className="flex min-w-0 flex-col gap-0.5">
      <dt className="truncate text-label font-semibold tracking-[0.06em] text-faint uppercase">{label}</dt>
      <dd className="truncate text-sm text-foreground tabular-nums">{value}</dd>
    </div>
  );
}

/*
 * One measured value against the router's own thresholds. The track's full
 * width is the open threshold when one exists, otherwise twice the degraded
 * threshold, so the tick always sits at a meaningful place; the segmented fill
 * is the value itself. The number beside it is the readout, not a second copy
 * of the colour.
 */
function ThresholdBullet({ label, value, degraded, open, format, note = "" }) {
  const { t } = useI18n();
  const max = open > 0 ? open : Math.max(degraded * 2, value * 1.2, 0.0001);
  const valueWidth = Math.min(100, Math.max(0, (value / max) * 100));
  const degradedAt = degraded > 0 ? Math.min(100, (degraded / max) * 100) : 0;
  const openAt = open > 0 ? Math.min(100, (open / max) * 100) : 0;
  const tone = open > 0 && value >= open ? "bg-danger" : degraded > 0 && value >= degraded ? "bg-warning" : "bg-success";
  return (
    <div className="flex min-w-0 flex-col gap-1">
      <div className="flex items-baseline justify-between gap-2">
        <span className="truncate text-xs text-muted-foreground">{label}</span>
        <span className="shrink-0 text-xs text-foreground tabular-nums">{format(value)}</span>
      </div>
      <div
        role="img"
        aria-label={`${label}: ${format(value)} / ${t("channelDetail.degradedAt", { value: format(degraded) })}${open > 0 ? ` / ${t("channelDetail.openAt", { value: format(open) })}` : ""}`}
        className="relative h-1.5 overflow-hidden rounded-pill bg-secondary"
      >
        <span className={cn("absolute inset-y-0 left-0 rounded-pill", tone)} style={{ width: `${valueWidth}%` }} />
        {degradedAt > 0 ? <span aria-hidden="true" className="absolute inset-y-0 w-px bg-warning-strong" style={{ left: `${degradedAt}%` }} /> : null}
        {openAt > 0 ? <span aria-hidden="true" className="absolute inset-y-0 w-px bg-danger-strong" style={{ left: `${openAt}%` }} /> : null}
      </div>
      <div className="flex justify-between gap-2 text-label text-faint">
        <span>{t("channelDetail.degradedAt", { value: format(degraded) })}</span>
        {open > 0 ? <span>{t("channelDetail.openAt", { value: format(open) })}</span> : null}
      </div>
      {note ? <span className="truncate text-label text-faint">{note}</span> : null}
    </div>
  );
}

function buildModelColumns({ t, providerEnabled, testingModels, detectingModels, onOpen, onTest, onDetect, onToggle, busy }) {
  return [
    {
      id: "model",
      header: t("common.model"),
      width: "minmax(0, 2fr)",
      cell: (row) => (
        <span className="flex min-w-0 flex-col">
          <strong className="truncate font-mono text-sm text-foreground">{row.model}</strong>
          <span className="truncate text-label text-faint">{modelSourceLabel(t, row.source)}</span>
        </span>
      ),
    },
    {
      id: "state",
      header: t("common.status"),
      width: "120px",
      cell: (row) => <ModelStateBadge item={row} providerEnabled={providerEnabled} />,
    },
    {
      id: "interfaces",
      header: t("channels.interfaceSummary"),
      width: "minmax(0, 1.6fr)",
      cell: (row) => (
        <span className="flex min-w-0 flex-wrap items-center gap-1">
          {interfaceChipsOrUnknown(row.interfaces).map((chip) => (
            <Badge key={chip.key} tone={interfaceTone(chip.tone)}>{t(chip.labelKey)}</Badge>
          ))}
        </span>
      ),
    },
    {
      id: "requests",
      header: t("common.requests"),
      width: "90px",
      align: "right",
      cell: (row) => <span className="tabular-nums">{formatCount(row.summary?.request_count || 0)}</span>,
    },
    {
      id: "errors",
      header: t("common.errors"),
      width: "80px",
      align: "right",
      cell: (row) => (
        <span className={cn("tabular-nums", Number(row.summary?.failed_request || 0) > 0 && "text-danger")}>
          {formatCount(row.summary?.failed_request || 0)}
        </span>
      ),
    },
    {
      id: "actions",
      header: t("common.actions"),
      width: "128px",
      align: "right",
      cell: (row) => (
        <span className="flex items-center justify-end gap-1" onClick={(event) => event.stopPropagation()}>
          <Tooltip content={t("channelDetail.modelEnabled", { model: row.model })}>
            <CommonSwitch
              checked={Boolean(row.enabled)}
              onChange={(enabled) => onToggle(row.model, enabled)}
              disabled={busy(row.model) || row.source === "trace"}
              label={t("channelDetail.modelEnabled", { model: row.model })}
            />
          </Tooltip>
          <Tooltip content={t("channelDetail.testModel")}>
            <Button variant="ghost" size="icon-sm" type="button" onClick={() => onTest(row.model)} disabled={testingModels[row.model] || row.source === "trace"} aria-label={t("channelDetail.testModelAria", { model: row.model })}>
              <PlugZap size={13} aria-hidden="true" />
            </Button>
          </Tooltip>
          <Tooltip content={t("channelDetail.detectInterfaces")}>
            <Button variant="ghost" size="icon-sm" type="button" onClick={() => onDetect(row.model)} disabled={detectingModels[row.model] || row.source === "trace"} aria-label={t("channelDetail.detectInterfaceAria", { model: row.model })}>
              <ScanSearch size={13} aria-hidden="true" />
            </Button>
          </Tooltip>
          <Tooltip content={t("channelDetail.openModel", { model: row.model })}>
            <Button variant="default" size="icon-sm" type="button" onClick={() => onOpen(row.model)} aria-label={t("channelDetail.openModel", { model: row.model })}>
              <ChevronRight size={13} aria-hidden="true" />
            </Button>
          </Tooltip>
        </span>
      ),
    },
  ];
}

const INTERFACE_TONES = { accent: "accent", green: "success", gold: "warning", default: "default" };

function interfaceTone(tone) {
  return INTERFACE_TONES[tone] || "default";
}

function ModelStateBadge({ item, providerEnabled }) {
  const { t } = useI18n();
  if (item.source === "trace") {
    return <Badge>{t("channelDetail.historyOnlyTag")}</Badge>;
  }
  const state = item.state || (item.enabled ? "enabled" : "disabled");
  const labelKey = {
    enabled: "channelDetail.stateEnabled",
    disabled: "channelDetail.stateDisabled",
    removed: "channelDetail.stateRemoved",
    unverified: "channelDetail.stateUnverified",
  }[state];
  const tone = state === "removed" ? "danger" : state === "unverified" ? "warning" : item.enabled ? "success" : "default";
  return (
    <span className="flex flex-wrap items-center gap-1">
      <Badge tone={tone}>{labelKey ? t(labelKey) : state}</Badge>
      {item.enabled && !providerEnabled ? <Badge tone="warning">{t("channelDetail.blockedProviderDisabled")}</Badge> : null}
    </span>
  );
}

function ProbeRunRow({ item }) {
  const { t } = useI18n();
  const failed = item.status !== "success";
  return (
    <li className="flex min-w-0 flex-col gap-1.5 px-3 py-2.5">
      <div className="flex flex-wrap items-center gap-1.5">
        <Badge tone={failed ? "danger" : "success"}>{item.status || "unknown"}</Badge>
        {item.failure_reason ? <Badge tone="warning">{item.failure_reason}</Badge> : null}
        {item.status_code ? <Badge>{item.status_code}</Badge> : null}
        <span className="ml-auto text-xs text-faint">{formatDateTime(item.completed_at || item.started_at)}</span>
      </div>
      <div className="flex flex-wrap items-center gap-x-4 gap-y-1 text-xs text-muted-foreground">
        <span>{t("channelDetail.discoveredCount", { count: formatCount(item.discovered_count) })}</span>
        <span>{t("channelDetail.enabledCount", { count: formatCount(item.enabled_count) })}</span>
        <span className="tabular-nums">{formatDuration(item.duration_ms)}</span>
        {item.endpoint ? <span className="truncate font-mono text-label">{item.endpoint}</span> : null}
      </div>
      {item.error_text ? <p className="truncate text-xs text-danger">{item.error_text}</p> : null}
      {item.retry_hint ? <p className="text-xs text-faint">{item.retry_hint}</p> : null}
    </li>
  );
}

function ProbeSuggestionReport({ report }) {
  const { t } = useI18n();
  const capabilities = Array.isArray(report.capabilities) ? report.capabilities : [];
  const warnings = Array.isArray(report.warnings) ? report.warnings : [];
  return (
    <div className="flex flex-col gap-2">
      <div className="flex flex-wrap items-center gap-1.5">
        <Badge tone={report.status === "detected" ? "success" : report.status === "error" ? "danger" : "warning"}>{report.status || "unknown"}</Badge>
        {report.confidence ? <Badge tone="accent">{Math.round(Number(report.confidence) * 100)}%</Badge> : null}
      </div>
      <dl className="grid grid-cols-1 gap-2 text-sm sm:grid-cols-3">
        <div className="flex flex-col gap-0.5"><dt className="text-label tracking-[0.06em] text-faint uppercase">{t("providers.apiType")}</dt><dd className="font-mono text-foreground">{report.suggested_api_type || "-"}</dd></div>
        <div className="flex flex-col gap-0.5"><dt className="text-label tracking-[0.06em] text-faint uppercase">{t("providers.protocol")}</dt><dd className="font-mono text-foreground">{report.suggested_protocol_family || "-"}</dd></div>
        <div className="flex flex-col gap-0.5"><dt className="text-label tracking-[0.06em] text-faint uppercase">{t("providers.capabilities")}</dt><dd className="text-foreground">{capabilities.length ? capabilities.join(", ") : "-"}</dd></div>
      </dl>
      {warnings.length ? <p className="text-xs text-warning">{warnings.join(" · ")}</p> : null}
    </div>
  );
}

/*
 * The per-model inspector. Row click on the models table opens this drawer
 * instead of navigating: the test/detect actions and their results belong next
 * to the model, and the URL keeps the open model so the view is shareable.
 */
function ModelInspectorSheet({
  item,
  providerEnabled,
  testing,
  testResult,
  detecting,
  detectResult,
  disablingResponses,
  savingProtocols,
  onClose,
  onTest,
  onDetect,
  onDisableResponses,
  onSaveProtocols,
  onToggle,
  onDelete,
}) {
  const { t } = useI18n();
  return (
    <Sheet open={Boolean(item)} onOpenChange={(open) => (open ? undefined : onClose())}>
      {item ? (
        <SheetContent title={item.model}>
          <SheetSection>
            <SheetSectionTitle>{t("channelDetail.modelFacts")}</SheetSectionTitle>
            <dl className="grid grid-cols-2 gap-x-4 gap-y-2 text-sm">
              <Fact label={t("common.source")} value={modelSourceLabel(t, item.source)} />
              <Fact label={t("common.status")} value={<ModelStateBadge item={item} providerEnabled={providerEnabled} />} />
              <Fact label={t("channelDetail.upstreamNameHint")} value={<span className="font-mono">{item.upstream_model || item.model}</span>} />
              <Fact label={t("channelDetail.modelRequests")} value={formatCount(item.summary?.request_count || 0)} />
              <Fact label={t("channelDetail.modelErrors")} value={formatCount(item.summary?.failed_request || 0)} danger={Number(item.summary?.failed_request || 0) > 0} />
              <Fact label={t("channelDetail.modelTokens")} value={formatCount(item.summary?.total_tokens || 0)} />
            </dl>
            <div className="mt-3 flex flex-wrap items-center gap-1">
              {interfaceChipsOrUnknown(item.interfaces).map((chip) => (
                <Badge key={chip.key} tone={interfaceTone(chip.tone)}>{t(chip.labelKey)}</Badge>
              ))}
            </div>
          </SheetSection>

          <SheetSection>
            <SheetSectionTitle>{t("common.actions")}</SheetSectionTitle>
            <div className="flex flex-wrap items-center gap-2">
              <Button variant="ghost" size="sm" type="button" onClick={onTest} disabled={testing || item.source === "trace"}>
                <PlugZap size={13} aria-hidden="true" />
                {testing ? t("channelDetail.testing") : t("channelDetail.testModel")}
              </Button>
              <Button variant="ghost" size="sm" type="button" onClick={onDetect} disabled={item.source === "trace"}>
                <ScanSearch size={13} aria-hidden="true" />
                {t("channelDetail.detectInterfaces")}
              </Button>
              <div className="flex items-center gap-2">
                <CommonSwitch checked={Boolean(item.enabled)} onChange={onToggle} disabled={item.source === "trace"} label={t("channelDetail.modelEnabled", { model: item.model })} />
                <span className="text-xs text-muted-foreground">{t("channelDetail.stateEnabled")}</span>
              </div>
              {item.source !== "trace" ? (
                <Button variant="ghost" size="sm" type="button" onClick={onDelete} className="ml-auto text-danger">
                  <Trash2 size={13} aria-hidden="true" />
                  {t("channelDetail.deleteModel")}
                </Button>
              ) : null}
            </div>
            {item.source === "trace" ? <p className="mt-2 text-xs text-faint">{t("channelDetail.historyOnly")}</p> : null}
          </SheetSection>

          <SheetSection>
            <SheetSectionTitle>{t("channelDetail.protocols")}</SheetSectionTitle>
            <ModelProtocolEditor item={item} onSave={onSaveProtocols} saving={savingProtocols} />
          </SheetSection>

          {detecting ? (
            <SheetSection>
              <SheetSectionTitle>{t("channels.detectResultTitle")}</SheetSectionTitle>
              <LoadingRegion label={t("channelDetail.detecting")} rows={2} columns={2} rowHeight={32} />
            </SheetSection>
          ) : detectResult ? (
            <SheetSection>
              <SheetSectionTitle>{t("channels.detectResultTitle")}</SheetSectionTitle>
              <ModelDetectResult result={detectResult} />
            </SheetSection>
          ) : null}

          {testing ? (
            <SheetSection>
              <SheetSectionTitle>{t("channelDetail.testResultTitle")}</SheetSectionTitle>
              <LoadingRegion label={t("channelDetail.testing")} rows={2} columns={2} rowHeight={32} />
            </SheetSection>
          ) : testResult ? (
            <SheetSection>
              <SheetSectionTitle>{t("channelDetail.testResultTitle")}</SheetSectionTitle>
              <ModelTestResult result={testResult} disabling={disablingResponses} onDisableResponses={onDisableResponses} />
            </SheetSection>
          ) : null}
        </SheetContent>
      ) : null}
    </Sheet>
  );
}

function Fact({ label, value, danger = false }) {
  return (
    <div className="flex min-w-0 flex-col gap-0.5">
      <dt className="text-label font-semibold tracking-[0.06em] text-faint uppercase">{label}</dt>
      <dd className={cn("truncate text-sm", danger ? "text-danger" : "text-foreground")}>{value}</dd>
    </div>
  );
}

const MODEL_PROTOCOLS = [
  ["chat_completions", "channels.interfaceChat"],
  ["responses", "channels.interfaceNativeResponses"],
  ["messages", "channels.interfaceMessages"],
  ["gemini", "channels.interfaceGenerate"],
];

function ModelProtocolEditor({ item, onSave, saving }) {
  const { t } = useI18n();
  const [draft, setDraft] = useState(item.protocols || {});
  useEffect(() => setDraft(item.protocols || {}), [item.protocols]);
  const update = (protocol, key, value) => {
    setDraft((current) => {
      const existing = current[protocol] || { enabled: false, wire_model: "" };
      const next = { ...existing, [key]: value };
      // Typing a wire model for an inherited protocol is an explicit opt-in;
      // otherwise the row would save as disabled and silently drop the protocol
      // the operator just configured.
      if (!current[protocol] && key === "wire_model" && String(value).trim() !== "") {
        next.enabled = true;
      }
      return { ...current, [protocol]: next };
    });
  };
  return (
    <div className="flex flex-col gap-2">
      <p className="text-xs text-faint">{t("channelDetail.protocolsHint")}</p>
      {MODEL_PROTOCOLS.map(([protocol, labelKey]) => {
        const entry = draft[protocol] || { enabled: false, wire_model: "" };
        return (
          <div className="grid grid-cols-[minmax(0,1fr)_minmax(0,1.4fr)_auto] items-center gap-2" key={protocol}>
            <span className="truncate text-sm text-foreground">{t(labelKey)}</span>
            <Input value={entry.wire_model || ""} onChange={(event) => update(protocol, "wire_model", event.target.value)} placeholder={t("channelDetail.protocolWireModel")} aria-label={`${t(labelKey)} ${t("channelDetail.protocolWireModel")}`} />
            <CommonSwitch checked={Boolean(entry.enabled)} onChange={(enabled) => update(protocol, "enabled", enabled)} label={`${t(labelKey)} ${t("common.enabled")}`} />
          </div>
        );
      })}
      <div>
        <Button variant="primary" size="sm" type="button" disabled={saving} onClick={() => onSave(draft)}>
          {saving ? t("common.saving") : t("common.save")}
        </Button>
      </div>
    </div>
  );
}

// Markers are characters, not colours: the chip's tone only reinforces what the
// glyph and the words already say. A failing chip prints the HTTP status next to
// the status label.
const TEST_MARKERS = { check: "✓", cross: "✗", skip: "–" };

function ModelTestResult({ result, disabling, onDisableResponses }) {
  const { t } = useI18n();
  const summary = summarizeModelTest(result);
  const suggestion = disableResponsesSuggestion(result);
  const warnings = (Array.isArray(result.warnings) ? result.warnings : []).filter((warning) => typeof warning === "string" && warning.trim());
  const summaryLabel = summary.summaryLabelKey ? t(summary.summaryLabelKey) : summary.status;
  return (
    <div className="flex flex-col gap-2" role="status" aria-live="polite">
      <div className="flex flex-wrap items-center gap-2">
        {summaryLabel ? <Badge tone={summary.tone}>{summaryLabel}</Badge> : null}
        {testLatencyText(t, summary.durationMs) ? <span className="text-xs text-faint tabular-nums">{testLatencyText(t, summary.durationMs)}</span> : null}
      </div>
      {summary.chips.length ? (
        <div className="flex flex-wrap gap-1.5">
          {summary.chips.map((chip) => {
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
              <Badge key={chip.protocol} tone={modelTestTone(chip.tone)} title={chip.title || undefined}>
                <span aria-hidden="true">{TEST_MARKERS[chip.marker] || "–"}</span>
                {parts.join(" · ")}
              </Badge>
            );
          })}
        </div>
      ) : null}
      {suggestion && !result.responses_disabled ? (
        <div className="flex flex-col gap-1.5 rounded-md border border-warning-border bg-warning-soft px-3 py-2">
          <p className="text-xs text-warning-strong">{t("channelDetail.testResponsesSuggest")}</p>
          {suggestion.message ? <p className="text-xs text-muted-foreground">{suggestion.message}</p> : null}
          <div>
            <Button variant="primary" size="sm" type="button" onClick={onDisableResponses} disabled={disabling}>
              {disabling ? t("common.saving") : t("channelDetail.testDisableResponses")}
            </Button>
          </div>
        </div>
      ) : null}
      {result.responses_disabled ? <Badge tone="success">{t("channelDetail.testResponsesDisabled")}</Badge> : null}
      {warnings.length ? (
        <ul className="list-inside list-disc text-xs text-muted-foreground">
          {warnings.map((warning) => <li key={warning}>{warning}</li>)}
        </ul>
      ) : null}
    </div>
  );
}

function ModelDetectResult({ result }) {
  const { t } = useI18n();
  const summary = summarizeDetectResult(result);
  const item = summary.items[0] || {};
  const appliedLabels = detectAppliedLabels(item);
  const protocols = detectProtocolChips(item);
  const skipped = typeof item.skipped_reason === "string" ? item.skipped_reason.trim() : "";
  const duration = testLatencyText(t, summary.durationMs);
  return (
    <div className="flex flex-col gap-2" role="status" aria-live="polite">
      <div className="flex flex-wrap items-center gap-2">
        <Badge tone={appliedLabels.length ? "success" : skipped ? "warning" : "default"}>
          {appliedLabels.length
            ? t("channels.detectApplied", { count: formatCount(appliedLabels.length) })
            : skipped
              ? t("channels.interfaceUnknown")
              : t("channels.detectFailed")}
        </Badge>
        <Badge>{summary.overwrite ? t("channels.detectOverwrite") : t("channels.detectFillOnly")}</Badge>
        {duration ? <span className="text-xs text-faint tabular-nums">{duration}</span> : null}
      </div>
      {appliedLabels.length ? (
        <div className="flex flex-wrap gap-1.5">
          {appliedLabels.map((labelKey) => <Badge key={labelKey} tone="success">{t(labelKey)}</Badge>)}
        </div>
      ) : null}
      {protocols.length ? (
        <div className="flex flex-wrap gap-1.5">
          {protocols.map((chip) => {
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
              <Badge key={chip.protocol} tone={modelTestTone(chip.tone)}>
                <span aria-hidden="true">{TEST_MARKERS[chip.marker] || "–"}</span>
                {parts.join(" · ")}
              </Badge>
            );
          })}
        </div>
      ) : null}
      {skipped ? <p className="text-xs text-warning">{t("channels.detectSkipped", { reason: skipped })}</p> : null}
      {summary.warnings.length ? (
        <ul className="list-inside list-disc text-xs text-muted-foreground">
          {summary.warnings.map((warning) => <li key={warning}>{warning}</li>)}
        </ul>
      ) : null}
    </div>
  );
}

const MODEL_TEST_TONES = { green: "success", gold: "warning", danger: "danger", default: "default" };

function modelTestTone(tone) {
  return MODEL_TEST_TONES[tone] || "default";
}

function EditProviderDialog({ provider, form, presetData, saving, onChange, onReset, onClose, onSave, returnFocusTo }) {
  const { t } = useI18n();
  const [advancedOpen, setAdvancedOpen] = useState(false);
  const presetState = buildPresetState(presetData, form.provider_preset, form.routing_profile);
  const isCustom = !form.provider_preset;
  const updateForm = (key, value) => {
    onChange((current) => normalizePresetSelection({ ...current, [key]: value }, presetData, key));
  };
  const toggleInterface = (key, checked) => {
    onChange((current) => {
      const interfaces = { ...(current.interfaces || {}), [key]: checked };
      return { ...current, interfaces, interfaces_dirty: true, ...deriveCustomChannelRouting(interfaces, current) };
    });
  };
  return (
    <Dialog open onOpenChange={(next) => (next ? undefined : onClose())}>
      <DialogContent
        className="max-h-[88vh] w-[min(820px,94vw)] overflow-auto"
        onCloseAutoFocus={(event) => {
          // Radix restores focus itself only when it opened the dialog from a
          // trigger; here the caller owns that, so the keyboard must not be
          // dropped on <body>.
          if (!returnFocusTo?.current) return;
          event.preventDefault();
          returnFocusTo.current.focus();
        }}
      >
        <form className="flex flex-col gap-4" onSubmit={(event) => { event.preventDefault(); onSave(); }}>
          <DialogHeader>
            <div>
              <p className="m-0 text-label font-semibold tracking-[0.08em] text-faint uppercase">{t("providers.configuration")}</p>
              <DialogTitle>{t("channelDetail.editProvider")}</DialogTitle>
            </div>
            <DialogClose asChild>
              <Button variant="default" size="icon" type="button" aria-label={t("common.close")}>×</Button>
            </DialogClose>
          </DialogHeader>
          <div className="grid gap-3 sm:grid-cols-2">
            <FormField label={t("providers.name")} required>
              <Input required value={form.name} onChange={(event) => updateForm("name", event.target.value)} />
            </FormField>
            <FormField label={t("providers.preset")}>
              <select
                className="h-8 min-w-0 rounded-md border border-border bg-secondary px-3 font-sans text-sm text-foreground outline-none focus-visible:ring-2 focus-visible:ring-ring"
                value={form.provider_preset}
                onChange={(event) => updateForm("provider_preset", event.target.value)}
                aria-label={t("providers.preset")}
              >
                <option value="">{t("providers.modeCustom")}</option>
                {presetState.options.map((preset) => <option key={preset} value={preset}>{preset}</option>)}
              </select>
            </FormField>
            <FormField label={t("providers.baseURL")} required className="sm:col-span-2">
              <Input required value={form.base_url} onChange={(event) => updateForm("base_url", event.target.value)} spellCheck={false} />
            </FormField>
            <FormField label={t("providers.apiKey")} className="sm:col-span-2">
              <Input type="password" value={form.api_key} onChange={(event) => updateForm("api_key", event.target.value)} placeholder={provider.api_key_hint ? t("channelDetail.keepApiKey", { hint: provider.api_key_hint }) : t("channelDetail.unchanged")} />
            </FormField>
            {isCustom ? (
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
            ) : null}
          </div>
          <p className="text-xs text-faint"><strong className="text-muted-foreground">{t("channels.autoDetect")}</strong> · {t("channels.autoDetectHint")}</p>
          <div>
            <Button variant="ghost" size="sm" type="button" onClick={() => setAdvancedOpen((open) => !open)}>
              {advancedOpen ? t("providers.hideAdvanced") : t("providers.advanced")}
            </Button>
          </div>
          {advancedOpen ? (
            <div className="grid gap-3 rounded-md border border-border-subtle p-3 sm:grid-cols-2">
              <ProviderAdvancedFields form={form} presetState={presetState} onChange={updateForm} includeHeaders showProtocolSelectors={!isCustom} />
            </div>
          ) : null}
          <DialogFooter>
            <Button variant="ghost" type="button" onClick={onReset}>{t("common.reset")}</Button>
            <Button variant="ghost" type="button" onClick={onClose}>{t("providers.cancel")}</Button>
            <Button variant="primary" type="submit" disabled={saving}>{saving ? t("common.saving") : t("channelDetail.saveChanges")}</Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}

function removingKey(record, key) {
  const next = { ...record };
  delete next[key];
  return next;
}

function sortProviderModels(items) {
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

// Source labels are the backend's vocabulary, translated where a translation
// exists; an unknown value is shown as sent because it is data, not copy.
const PROVIDER_SOURCE_KEYS = {
  bootstrap: "channels.source.bootstrap",
  manual: "channels.source.webManaged",
  "": "channels.source.webManaged",
  undefined: "channels.source.webManaged",
};

const MODEL_SOURCE_KEYS = {
  manual: "channels.source.manual",
  static: "channels.source.static",
  discovered: "channels.source.discovered",
  trace: "channels.source.trace",
};

function providerSourceLabel(t, source) {
  const key = PROVIDER_SOURCE_KEYS[source];
  return key ? t(key) : source;
}

function modelSourceLabel(t, source) {
  const key = MODEL_SOURCE_KEYS[source];
  return key ? t(key) : source || t("channels.source.unknown");
}

function formatProbeActionError(err, t = (key) => key) {
  const payload = err?.payload || {};
  const parts = [];
  if (payload.failure_reason) {
    parts.push(payload.failure_reason);
  }
  if (payload.error_text || err?.message) {
    parts.push(payload.error_text || err.message);
  }
  if (payload.retry_hint) {
    parts.push(payload.retry_hint);
  }
  return parts.join(" · ") || t("channelDetail.probeFailed");
}

function emptyEditForm() {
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

function editFormFromProvider(provider = {}) {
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
    headers_text: Object.keys(headers).sort().map((key) => `${key}: ${headers[key]}`).join("\n"),
    proxy_enabled: Boolean(provider.proxy?.enabled),
    proxy_http: provider.proxy?.http_proxy || "",
    proxy_https: provider.proxy?.https_proxy || "",
    proxy_no_proxy: provider.proxy?.no_proxy || "",
    endpoints: provider.capabilities?.endpoints || provider.endpoints || {},
    interfaces: interfacesFromCapabilities(provider.capabilities),
    capability_seed: provider.capabilities && typeof provider.capabilities === "object" ? { ...provider.capabilities } : {},
  };
}

function providerPayloadFromForm(form) {
  const payload = {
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

function providerProbeSuggestionPayload(_provider = {}, report = {}) {
  // Only the channel-level API surface is a suggestion now: interface support is
  // detected per model and written to the model rows, not to the channel.
  const payload = {};
  if (report.suggested_api_type) {
    payload.api_type = report.suggested_api_type;
  }
  if (report.suggested_protocol_family) {
    payload.protocol_family = report.suggested_protocol_family;
  }
  return payload;
}

function parseHeadersText(value) {
  const headers = {};
  String(value || "").split(/\r?\n/).forEach((line) => {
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
