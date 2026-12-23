import { type FormEvent, useEffect, useState } from "react";
import { DetailMetaPill, InlineTag } from "@/components/patterns/badges";
import { EmptyState } from "@/components/patterns/empty-state";
import { Switch } from "@/components/patterns/switch-control";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { toast } from "@/components/ui/sonner";
import {
  groupInspectorCandidates,
  type InspectCandidate,
  type InspectResolvedCandidate,
  type InspectResult,
  inspectorCandidates,
} from "@/features/routing/inspector";
import { useJSON } from "@/hooks/useJSON";
import { useRefresh } from "@/hooks/useRefresh";
import { apiPaths, patchJSON, postJSON, requestJSON } from "@/lib/api";
import { useI18n } from "@/lib/i18n";
import { formatCount, formatDateTime, formatHealthLabel, healthTone } from "@/lib/monitor";
import { useWriteMutation } from "@/lib/mutations";

/*
 * The routing and model-resolution panels.
 *
 * The standalone /routing page is back and mounts the settings strategy, rate
 * alerts and route inspector panels behind its own tab strip; the Models page
 * mounts the alias table in its own tab. The decision list and credential
 * summary of the pre-redesign routing page duplicated what a trace's own request
 * tab already shows, so they stay dropped and the trace remains the source for
 * "which upstream served this call".
 *
 * Each panel renders content only. The caller owns the page and tab shell, and
 * TabbedPage mounts only the active tab, so a reader who never opens a panel
 * never pays for its reads. The APIs behind all three are unchanged.
 */

type RoutingSettings = {
  responses_strategy: string;
  selection_policy: string;
  priority_mode: string;
  plan_engine: string;
};

type RatesSettings = {
  enabled: boolean;
  max_rpm: number | string;
  max_tpm: number | string;
  severity: string;
};

type Alias = {
  id?: string;
  alias?: string;
  target_model?: string;
  channel_id?: string;
  enabled?: boolean;
  description?: string;
  source?: string;
};

type AliasForm = {
  id?: string;
  alias: string;
  target_model: string;
  channel_id: string;
  enabled?: boolean;
  description?: string;
  source?: string;
};

type AliasValidationData = {
  valid?: boolean;
  errors?: string[];
  warnings?: { code: string; message: string }[];
};

type AliasValidation = {
  loading: boolean;
  data: AliasValidationData | null;
  error: string;
};

type AliasList = { items: Alias[] | null };

type InspectForm = { endpoint: string; model: string; stream: boolean; tools: boolean };

export function RoutingSettingsPanel() {
  const { t } = useI18n();
  const [settings, setSettings] = useState<RoutingSettings>({
    responses_strategy: "auto",
    selection_policy: "p2c",
    priority_mode: "compat",
    plan_engine: "legacy",
  });
  const [loadError, setLoadError] = useState("");

  useEffect(() => {
    let cancelled = false;
    requestJSON(apiPaths.routingSettings)
      .then((payload: Partial<RoutingSettings>) => {
        if (!cancelled) {
          setSettings((current) => ({ ...current, ...payload }));
          setLoadError("");
        }
      })
      .catch((error: Error) => {
        if (!cancelled) {
          setLoadError(error.message);
        }
      });
    return () => {
      cancelled = true;
    };
  }, []);

  const update = <K extends keyof RoutingSettings>(key: K, value: RoutingSettings[K]) =>
    setSettings((current) => ({ ...current, [key]: value }));
  // The server's copy wins over the one that was submitted: it is the stored
  // settings, not the echoed request.
  const save = useWriteMutation({
    mutationFn: () => patchJSON(apiPaths.routingSettings, settings),
    success: "routing.saved",
    error: "routing.settingsUnavailable",
    onSuccess: (payload: Partial<RoutingSettings> | null) => setSettings((current) => ({ ...current, ...payload })),
  });

  return (
    <>
      {loadError ? <EmptyState title={t("routing.settingsUnavailable")} detail={loadError} compact /> : null}
      <form
        className="m-0 flex flex-wrap items-end gap-3 border-0 bg-transparent p-0 filter-bar routing-filter-bar"
        onSubmit={(event) => {
          event.preventDefault();
          save.mutate();
        }}
      >
        <div className="flex flex-col gap-1.5 text-label font-semibold tracking-[0.08em] text-faint uppercase filter-label">
          {t("routing.responsesStrategy")}
          <Select value={settings.responses_strategy || "auto"} onValueChange={(next) => update("responses_strategy", next)}>
            <SelectTrigger aria-label={t("routing.responsesStrategy")} className="min-w-[180px]">
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              <SelectItem value="auto">{t("routing.strategyAuto")}</SelectItem>
              <SelectItem value="prefer_native">{t("routing.strategyPreferNative")}</SelectItem>
              <SelectItem value="prefer_local_server">{t("routing.strategyPreferLocalServer")}</SelectItem>
              <SelectItem value="native_only">{t("routing.strategyNativeOnly")}</SelectItem>
              <SelectItem value="local_server_only">{t("routing.strategyLocalServerOnly")}</SelectItem>
            </SelectContent>
          </Select>
        </div>
        <div className="flex flex-col gap-1.5 text-label font-semibold tracking-[0.08em] text-faint uppercase filter-label">
          {t("routing.selectionPolicy")}
          <Select value={settings.selection_policy || "p2c"} onValueChange={(next) => update("selection_policy", next)}>
            <SelectTrigger aria-label={t("routing.selectionPolicy")} className="min-w-[180px]">
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              <SelectItem value="p2c">p2c</SelectItem>
              <SelectItem value="first_available">first_available</SelectItem>
            </SelectContent>
          </Select>
        </div>
        <div className="flex flex-col gap-1.5 text-label font-semibold tracking-[0.08em] text-faint uppercase filter-label">
          {t("routing.priorityMode")}
          <Select value={settings.priority_mode || "compat"} onValueChange={(next) => update("priority_mode", next)}>
            <SelectTrigger aria-label={t("routing.priorityMode")} className="min-w-[180px]">
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              <SelectItem value="compat">{t("routing.priorityCompat")}</SelectItem>
              <SelectItem value="strict">{t("routing.priorityStrict")}</SelectItem>
            </SelectContent>
          </Select>
        </div>
        <div className="flex flex-col gap-1.5 text-label font-semibold tracking-[0.08em] text-faint uppercase filter-label">
          {t("routing.planEngine")}
          <Select value={settings.plan_engine || "legacy"} onValueChange={(next) => update("plan_engine", next)}>
            <SelectTrigger aria-label={t("routing.planEngine")} className="min-w-[180px]">
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              <SelectItem value="legacy">{t("routing.planLegacy")}</SelectItem>
              <SelectItem value="route">{t("routing.planRoute")}</SelectItem>
            </SelectContent>
          </Select>
        </div>
        <Button variant="ghost" type="submit" disabled={save.isPending}>
          {t("common.save")}
        </Button>
        {save.isPending ? <InlineTag tone="gold">{t("common.saving")}</InlineTag> : null}
      </form>
    </>
  );
}

// RatesAlertsPanel is the RPM/TPM threshold form. It used to be a second card
// inside RoutingSettingsPanel; it is exported separately so the Routing page can
// give it its own Limits tab.
export function RatesAlertsPanel() {
  const { t } = useI18n();
  const [settings, setSettings] = useState<RatesSettings>({ enabled: false, max_rpm: 0, max_tpm: 0, severity: "warning" });
  const [loadError, setLoadError] = useState("");

  useEffect(() => {
    let cancelled = false;
    requestJSON(apiPaths.ratesAlertsSettings)
      .then((payload: Partial<RoutingSettings>) => {
        if (!cancelled) {
          setSettings((current) => ({ ...current, ...payload }));
          setLoadError("");
        }
      })
      .catch((error: Error) => {
        if (!cancelled) {
          setLoadError(error.message);
        }
      });
    return () => {
      cancelled = true;
    };
  }, []);

  const update = <K extends keyof RatesSettings>(key: K, value: RatesSettings[K]) =>
    setSettings((current) => ({ ...current, [key]: value }));
  const save = useWriteMutation({
    mutationFn: () =>
      patchJSON(apiPaths.ratesAlertsSettings, {
        enabled: Boolean(settings.enabled),
        max_rpm: Number(settings.max_rpm || 0),
        max_tpm: Number(settings.max_tpm || 0),
        severity: settings.severity,
      }),
    success: "routing.saved",
    error: "routing.ratesUnavailable",
    onSuccess: (payload: Partial<RatesSettings> | null) => setSettings((current) => ({ ...current, ...payload })),
  });

  return (
    <>
      {loadError ? <EmptyState title={t("routing.ratesUnavailable")} detail={loadError} compact /> : null}
      <form
        className="m-0 flex flex-wrap items-end gap-3 border-0 bg-transparent p-0 filter-bar routing-filter-bar"
        onSubmit={(event) => {
          event.preventDefault();
          save.mutate();
        }}
      >
        <Switch checked={Boolean(settings.enabled)} onChange={(enabled) => update("enabled", enabled)} label={t("routing.ratesEnabled")} />
        <label
          className="flex flex-col gap-1.5 text-label font-semibold tracking-[0.08em] text-faint uppercase filter-label"
          htmlFor="rates-max-rpm"
        >
          {t("routing.ratesMaxRpm")}
          <Input
            id="rates-max-rpm"
            className="min-w-[120px]"
            type="number"
            min="0"
            value={settings.max_rpm}
            disabled={!settings.enabled}
            onChange={(event) => update("max_rpm", event.target.value)}
          />
        </label>
        <label
          className="flex flex-col gap-1.5 text-label font-semibold tracking-[0.08em] text-faint uppercase filter-label"
          htmlFor="rates-max-tpm"
        >
          {t("routing.ratesMaxTpm")}
          <Input
            id="rates-max-tpm"
            className="min-w-[120px]"
            type="number"
            min="0"
            value={settings.max_tpm}
            disabled={!settings.enabled}
            onChange={(event) => update("max_tpm", event.target.value)}
          />
        </label>
        <div className="flex flex-col gap-1.5 text-label font-semibold tracking-[0.08em] text-faint uppercase filter-label">
          {t("routing.ratesSeverity")}
          <Select value={settings.severity || "warning"} onValueChange={(next) => update("severity", next)} disabled={!settings.enabled}>
            <SelectTrigger aria-label={t("routing.ratesSeverity")} className="min-w-[120px]">
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              <SelectItem value="warning">warning</SelectItem>
              <SelectItem value="error">error</SelectItem>
              <SelectItem value="critical">critical</SelectItem>
            </SelectContent>
          </Select>
        </div>
        <Button variant="ghost" type="submit" disabled={save.isPending}>
          {t("common.save")}
        </Button>
        {save.isPending ? <InlineTag tone="gold">{t("common.saving")}</InlineTag> : null}
      </form>
    </>
  );
}

export function ModelAliasesPanel() {
  const refresh = useRefresh();
  const { t } = useI18n();
  const aliases = useJSON<AliasList>(apiPaths.modelAliases, []);
  const [form, setForm] = useState<AliasForm>({ alias: "", target_model: "", channel_id: "" });
  const [validation, setValidation] = useState<AliasValidation>(emptyAliasValidationState());
  const [editID, setEditID] = useState("");
  const [editForm, setEditForm] = useState<AliasForm | null>(null);
  const [editValidation, setEditValidation] = useState<AliasValidation>(emptyAliasValidationState());
  const items = Array.isArray(aliases.data?.items) ? aliases.data.items : [];
  const update = <K extends keyof AliasForm>(key: K, value: AliasForm[K]) => setForm((current) => ({ ...current, [key]: value }));
  const updateEdit = <K extends keyof AliasForm>(key: K, value: AliasForm[K]) =>
    setEditForm((current) => (current ? { ...current, [key]: value } : current));

  useEffect(() => {
    let cancelled = false;
    if (!shouldValidateAlias(form)) {
      setValidation(emptyAliasValidationState());
      return () => {
        cancelled = true;
      };
    }
    setValidation((current) => ({ ...current, loading: true, error: "" }));
    const timer = window.setTimeout(() => {
      validateAlias(form)
        .then((data: AliasValidationData) => {
          if (!cancelled) {
            setValidation({ loading: false, data, error: "" });
          }
        })
        .catch((error: Error) => {
          if (!cancelled) {
            setValidation({ loading: false, data: null, error: error.message });
          }
        });
    }, 250);
    return () => {
      cancelled = true;
      window.clearTimeout(timer);
    };
  }, [form]);

  useEffect(() => {
    let cancelled = false;
    if (!editID || !editForm || !shouldValidateAlias(editForm)) {
      setEditValidation(emptyAliasValidationState());
      return () => {
        cancelled = true;
      };
    }
    setEditValidation((current) => ({ ...current, loading: true, error: "" }));
    const timer = window.setTimeout(() => {
      validateAlias(editForm)
        .then((data: AliasValidationData) => {
          if (!cancelled) {
            setEditValidation({ loading: false, data, error: "" });
          }
        })
        .catch((error: Error) => {
          if (!cancelled) {
            setEditValidation({ loading: false, data: null, error: error.message });
          }
        });
    }, 250);
    return () => {
      cancelled = true;
      window.clearTimeout(timer);
    };
  }, [editID, editForm]);

  // Validation runs first and is not part of the write: a form that fails it is
  // never posted, so the warning is raised here rather than by the mutation.
  const createAlias = useWriteMutation({
    mutationFn: () => postJSON(apiPaths.modelAliases, form),
    error: "routing.aliasSaveFailed",
    onSuccess: () => {
      setForm({ alias: "", target_model: "", channel_id: "" });
      setValidation(emptyAliasValidationState());
      refresh();
    },
  });

  const create = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    try {
      const checked = await validateAlias(form);
      setValidation({ loading: false, data: checked, error: "" });
      if (!checked.valid) {
        toast.warning(t("routing.resolveValidationErrors"));
        return;
      }
      createAlias.mutate();
    } catch (error) {
      toast.error((error as Error).message);
    }
  };
  const startEdit = (item: Alias) => {
    setEditID(item.id || "");
    setEditForm({
      id: item.id || "",
      alias: item.alias || "",
      target_model: item.target_model || "",
      channel_id: item.channel_id || "",
      enabled: item.enabled !== false,
      description: item.description || "",
      source: item.source || "",
    } as AliasForm);
  };
  const cancelEdit = () => {
    setEditID("");
    setEditForm(null);
    setEditValidation(emptyAliasValidationState());
  };
  const saveAlias = useWriteMutation({
    mutationFn: () => patchJSON(apiPaths.modelAlias(editID), editForm),
    error: "routing.aliasSaveFailed",
    onSuccess: () => {
      cancelEdit();
      refresh();
    },
  });

  const saveEdit = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    if (!editForm) return;
    try {
      const checked = await validateAlias(editForm);
      setEditValidation({ loading: false, data: checked, error: "" });
      if (!checked.valid) {
        toast.warning(t("routing.resolveValidationErrors"));
        return;
      }
      saveAlias.mutate();
    } catch (error) {
      toast.error((error as Error).message);
    }
  };
  const createDisabled = isAliasSaveDisabled(form, validation);
  const editDisabled = isAliasSaveDisabled(editForm || {}, editValidation);

  return (
    <>
      <div className="flex flex-wrap items-center gap-1.5 trace-tag-group">
        <InlineTag>{t("routing.aliasCount", { count: formatCount(items.length) })}</InlineTag>
      </div>
      {aliases.error ? <EmptyState title={t("routing.aliasesUnavailable")} detail={aliases.error} compact /> : null}
      <form className="m-0 flex flex-wrap items-end gap-3 border-0 bg-transparent p-0 filter-bar routing-filter-bar" onSubmit={create}>
        <Input
          className="min-w-[180px]"
          placeholder={t("routing.aliasPlaceholder")}
          value={form.alias}
          onChange={(event) => update("alias", event.target.value)}
        />
        <Input
          className="min-w-[180px]"
          placeholder={t("routing.targetModelPlaceholder")}
          value={form.target_model}
          onChange={(event) => update("target_model", event.target.value)}
        />
        <Input
          className="min-w-[180px]"
          placeholder={t("routing.optionalChannel")}
          value={form.channel_id}
          onChange={(event) => update("channel_id", event.target.value)}
        />
        <Button variant="ghost" type="submit" disabled={createDisabled}>
          {t("routing.create")}
        </Button>
      </form>
      <AliasValidationMessages state={validation} />
      {items.length ? (
        <div className="grid grid-cols-1 gap-4 sm:grid-cols-2 session-breakdown-grid">
          {items.map((item) => (
            <section
              className="grid min-w-0 gap-2 rounded-xl border border-border-subtle bg-secondary p-4 breakdown-card"
              key={item.id || `${item.alias}:${item.channel_id}:${item.target_model}`}
            >
              {editID === item.id && editForm ? (
                <form className="grid min-w-0 gap-2 routing-summary-stack" onSubmit={saveEdit}>
                  <div className="text-label font-semibold tracking-[0.08em] text-faint mb-0 uppercase breakdown-title">
                    {t("routing.editAlias")}
                  </div>
                  <Input
                    className="min-w-[180px]"
                    placeholder={t("routing.alias")}
                    value={editForm.alias}
                    onChange={(event) => updateEdit("alias", event.target.value)}
                  />
                  <Input
                    className="min-w-[180px]"
                    placeholder={t("routing.targetModel")}
                    value={editForm.target_model}
                    onChange={(event) => updateEdit("target_model", event.target.value)}
                  />
                  <Input
                    className="min-w-[180px]"
                    placeholder={t("routing.optionalChannel")}
                    value={editForm.channel_id}
                    onChange={(event) => updateEdit("channel_id", event.target.value)}
                  />
                  <label className="flex items-center gap-2 text-xs text-foreground checkbox-row">
                    <input
                      type="checkbox"
                      className="size-4 accent-brand"
                      checked={editForm.enabled !== false}
                      onChange={(event) => updateEdit("enabled", event.target.checked)}
                    />{" "}
                    {t("routing.enabled")}
                  </label>
                  <AliasValidationMessages state={editValidation} />
                  <div className="flex flex-wrap items-center gap-1.5 trace-tag-group">
                    <Button variant="ghost" type="submit" disabled={editDisabled}>
                      {t("common.save")}
                    </Button>
                    <Button variant="ghost" type="button" onClick={cancelEdit}>
                      {t("providers.cancel")}
                    </Button>
                  </div>
                </form>
              ) : (
                <div className="grid min-w-0 gap-2 routing-summary-stack">
                  <div className="text-label font-semibold tracking-[0.08em] text-faint mb-0 uppercase breakdown-title">
                    {item.channel_id || t("routing.global")}
                  </div>
                  <strong className="text-sm font-semibold break-words text-foreground trace-model-name">
                    {t("routing.aliasTo", { alias: item.alias, target: item.target_model })}
                  </strong>
                  <div className="flex flex-wrap items-center gap-1.5 trace-tag-group">
                    <InlineTag tone={item.enabled === false ? "gold" : "green"}>
                      {item.enabled === false ? t("routing.disabled") : t("routing.enabled")}
                    </InlineTag>
                    {item.source ? <InlineTag>{item.source}</InlineTag> : null}
                  </div>
                  {item.description ? (
                    <span className="text-xs leading-relaxed break-words text-muted-foreground trace-subline">{item.description}</span>
                  ) : null}
                  <Button variant="ghost" type="button" onClick={() => startEdit(item)}>
                    {t("routing.edit")}
                  </Button>
                </div>
              )}
            </section>
          ))}
        </div>
      ) : !aliases.error ? (
        <EmptyState title={t("routing.noAliases")} detail={t("routing.noAliasesDetail")} compact />
      ) : null}
    </>
  );
}

export function RouteInspectorPanel() {
  const { t } = useI18n();
  const [form, setForm] = useState<InspectForm>({ endpoint: "responses", model: "", stream: false, tools: false });
  const [result, setResult] = useState<InspectResult | null>(null);
  const update = <K extends keyof InspectForm>(key: K, value: InspectForm[K]) => setForm((current) => ({ ...current, [key]: value }));
  const inspect = useWriteMutation({
    mutationFn: () => postJSON(apiPaths.routingInspect, form),
    error: "routing.inspectorUnavailable",
    onSuccess: (payload: InspectResult | null) => setResult(payload),
  });
  const runInspect = (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    setResult(null);
    inspect.mutate();
  };

  return (
    <>
      <form className="m-0 flex flex-wrap items-end gap-3 border-0 bg-transparent p-0 filter-bar routing-filter-bar" onSubmit={runInspect}>
        <Select value={form.endpoint} onValueChange={(next) => update("endpoint", next)}>
          <SelectTrigger aria-label={t("routing.endpoint")} className="min-w-[180px]">
            <SelectValue />
          </SelectTrigger>
          <SelectContent>
            <SelectItem value="chat_completions">chat_completions</SelectItem>
            <SelectItem value="responses">responses</SelectItem>
            <SelectItem value="anthropic_messages">anthropic_messages</SelectItem>
          </SelectContent>
        </Select>
        <Input
          className="min-w-[180px]"
          placeholder={t("routing.model")}
          value={form.model}
          onChange={(event) => update("model", event.target.value)}
        />
        <label className="flex items-center gap-2 text-xs text-foreground checkbox-row">
          <input
            type="checkbox"
            className="size-4 accent-brand"
            checked={form.stream}
            onChange={(event) => update("stream", event.target.checked)}
          />{" "}
          {t("routing.stream")}
        </label>
        <label className="flex items-center gap-2 text-xs text-foreground checkbox-row">
          <input
            type="checkbox"
            className="size-4 accent-brand"
            checked={form.tools}
            onChange={(event) => update("tools", event.target.checked)}
          />{" "}
          {t("routing.tools")}
        </label>
        <Button variant="ghost" type="submit" disabled={inspect.isPending}>
          {t("routing.inspect")}
        </Button>
      </form>
      {result ? <RouteInspectorResult result={result} /> : null}
      {/* The failure is reported by the toast the write already raises, so the
          hint stands only while there is nothing else to read. `error` here used
          to be an undefined identifier, which took the whole route down through
          the error boundary the moment the panel was opened. */}
      {!result && !inspect.isError ? <EmptyState title={t("routing.noDryRun")} detail={t("routing.noDryRunDetail")} compact /> : null}
    </>
  );
}

function RouteInspectorResult({ result }: { result: InspectResult }) {
  const { t } = useI18n();
  const plan = result?.result?.plan || {};
  // The router copies one candidate slice into both result.candidates and
  // plan.fallbacks_considered; the helper picks one list so the page never
  // draws the fallback order twice.
  const candidates = inspectorCandidates(result);
  const hasPlan = Boolean(plan.execution_mode || plan.selected_candidate_id || plan.upstream_endpoint || plan.upstream_model);
  return (
    <div className="grid min-w-0 gap-4 routing-summary-stack">
      {result.error ? <EmptyState title={t("routing.noExecutableRoute")} detail={result.error} tone="danger" compact /> : null}
      <p className="m-0 text-xs leading-relaxed text-muted-foreground trace-subline">{t("routing.disabledChannelsNote")}</p>
      {hasPlan ? (
        <div className="grid grid-cols-1 gap-4 sm:grid-cols-2 session-breakdown-grid">
          <section className="grid min-w-0 gap-2 rounded-xl border border-border-subtle bg-secondary p-4 breakdown-card">
            <div className="text-label font-semibold tracking-[0.08em] text-faint mb-0 uppercase breakdown-title">
              {t("routing.execution")}
            </div>
            <strong className="text-sm font-semibold break-words text-foreground trace-model-name">
              {formatInspectValue(plan.execution_mode)}
            </strong>
            <span className="text-xs leading-relaxed break-words text-muted-foreground trace-subline">
              {formatInspectValue(plan.reason || t("routing.selected"))}
            </span>
            {plan.priority_mode || plan.selected_tier !== undefined ? (
              <div className="flex flex-wrap items-center gap-1.5 detail-meta-strip">
                {plan.priority_mode ? <DetailMetaPill label={t("routing.priorityMode")} value={plan.priority_mode} /> : null}
                {plan.selected_tier !== undefined ? (
                  <DetailMetaPill label={t("routing.selectedTier")} value={formatInspectValue(plan.selected_tier)} />
                ) : null}
              </div>
            ) : null}
          </section>
          <section className="grid min-w-0 gap-2 rounded-xl border border-border-subtle bg-secondary p-4 breakdown-card">
            <div className="text-label font-semibold tracking-[0.08em] text-faint mb-0 uppercase breakdown-title">
              {t("routing.upstream")}
            </div>
            <strong className="text-sm font-semibold break-words text-foreground trace-model-name">
              {formatInspectValue(plan.upstream_endpoint)}
            </strong>
            <span className="font-mono text-xs leading-relaxed break-words text-muted-foreground trace-subline mono">
              {formatInspectValue(plan.upstream_model)}
            </span>
          </section>
          <section className="grid min-w-0 gap-2 rounded-xl border border-border-subtle bg-secondary p-4 breakdown-card">
            <div className="text-label font-semibold tracking-[0.08em] text-faint mb-0 uppercase breakdown-title">
              {t("routing.selectedTarget")}
            </div>
            <strong className="text-sm font-semibold break-words text-foreground trace-model-name">
              {formatInspectValue(plan.selected_route_target_id || plan.selected_candidate_id)}
            </strong>
            <span className="font-mono text-xs leading-relaxed break-words text-muted-foreground trace-subline mono">
              {t("routing.channelLabel", { value: formatInspectValue(plan.selected_channel_id) })}
            </span>
          </section>
          <section className="grid min-w-0 gap-2 rounded-xl border border-border-subtle bg-secondary p-4 breakdown-card">
            <div className="text-label font-semibold tracking-[0.08em] text-faint mb-0 uppercase breakdown-title">
              {t("routing.requestModel")}
            </div>
            <strong className="text-sm font-semibold break-words text-foreground trace-model-name">
              {formatInspectValue(plan.requested_model || result?.request?.model)}
            </strong>
            <span className="text-xs leading-relaxed break-words text-muted-foreground trace-subline">
              {t("routing.resolvedCandidates", { count: formatCount(plan.resolved_model_candidates?.length || 0) })}
            </span>
          </section>
        </div>
      ) : null}
      {plan.resolved_model_candidates?.length ? (
        <section className="grid min-w-0 gap-2 rounded-xl border border-border-subtle bg-secondary p-4 breakdown-card">
          <div className="text-label font-semibold tracking-[0.08em] text-faint mb-0 uppercase breakdown-title">
            {t("routing.resolvedModels")}
          </div>
          <div className="grid grid-cols-1 gap-3 sm:grid-cols-2 routing-candidate-list">
            {plan.resolved_model_candidates.map((candidate: InspectResolvedCandidate, index: number) => (
              <article
                className="grid min-w-0 gap-3 rounded-xl border border-success-border bg-success-soft p-4 routing-candidate-card routing-candidate-card-active"
                // biome-ignore lint/suspicious/noArrayIndexKey: two resolved candidates can repeat model and channel
                key={`${candidate.channel_id || "global"}-${candidate.model}-${index}`}
              >
                <div className="flex min-w-0 flex-wrap items-start justify-between gap-3.5 routing-candidate-head">
                  <div className="min-w-0">
                    <strong className="block text-sm font-semibold break-words text-foreground">
                      {candidate.model || t("routing.unknownModel")}
                    </strong>
                    <span className="font-mono block text-xs leading-relaxed break-words text-muted-foreground trace-subline mono">
                      {candidate.alias
                        ? t("routing.aliasChainTo", {
                            alias: candidate.alias,
                            model: candidate.model || t("routing.unknownModel"),
                          })
                        : candidate.source || "request"}
                    </span>
                  </div>
                  <div className="flex flex-wrap items-center gap-1.5 trace-tag-group">
                    {candidate.channel_id ? (
                      <InlineTag tone="accent">{candidate.channel_id}</InlineTag>
                    ) : (
                      <InlineTag>{t("routing.global")}</InlineTag>
                    )}
                    {candidate.source ? <InlineTag>{candidate.source}</InlineTag> : null}
                  </div>
                </div>
              </article>
            ))}
          </div>
        </section>
      ) : null}
      {candidates.length ? <RouteInspectorCandidates candidates={candidates} selectedID={plan.selected_candidate_id} /> : null}
      <details className="grid min-w-0 gap-2 rounded-xl border border-border-subtle bg-secondary p-4 breakdown-card">
        <summary className="cursor-pointer text-label font-semibold tracking-[0.08em] text-faint mb-0 uppercase breakdown-title">
          {t("routing.rawInspectorResponse")}
        </summary>
        <pre className="trace-json-block m-0 max-h-80 overflow-auto rounded-md border border-border-subtle bg-input p-3 font-mono text-xs leading-relaxed break-words whitespace-pre-wrap text-muted-foreground">
          {JSON.stringify(result, null, 2)}
        </pre>
      </details>
    </div>
  );
}

function RouteInspectorCandidates({ candidates, selectedID }: { candidates: InspectCandidate[]; selectedID?: string }) {
  const { t } = useI18n();
  const groups = groupInspectorCandidates(candidates, selectedID || "");
  const sections = [
    { key: "selected", title: t("routing.selected"), items: groups.selected },
    // Fallback order is the selectable group ordered by rank; the router
    // returns the same slice as `fallbacks_considered`, so it is rendered here
    // once instead of as a second list.
    { key: "selectable", title: t("routing.fallbackOrder"), items: groups.selectable },
    { key: "filtered", title: t("routing.filtered"), items: groups.filtered },
  ].filter((section) => section.items.length > 0);
  if (!sections.length) {
    return null;
  }
  return (
    <section className="grid min-w-0 gap-2 rounded-xl border border-border-subtle bg-secondary p-4 breakdown-card">
      <div className="text-label font-semibold tracking-[0.08em] text-faint mb-0 uppercase breakdown-title">
        {t("routing.candidateReasons")}
      </div>
      <p className="m-0 text-xs leading-relaxed text-muted-foreground trace-subline">{t("routing.sameCandidateListNote")}</p>
      <div className="grid min-w-0 gap-4">
        {sections.map((section) => (
          <div className="grid min-w-0 gap-2" key={section.key}>
            <div className="text-label font-semibold tracking-[0.08em] text-faint mb-0 uppercase breakdown-title">
              {section.title} ({formatCount(section.items.length)})
            </div>
            <div className="grid grid-cols-1 gap-3 sm:grid-cols-2 routing-candidate-list">
              {section.items.map((candidate, index) => (
                <RouteInspectorCandidateCard
                  candidate={candidate}
                  selected={Boolean(candidate.selectable) && candidate.candidate_id === selectedID}
                  // biome-ignore lint/suspicious/noArrayIndexKey: two candidates can share the same target, endpoint and mode
                  key={`${section.key}-${candidate.candidate_id || "candidate"}-${candidate.execution_mode}-${candidate.upstream_endpoint}-${index}`}
                />
              ))}
            </div>
          </div>
        ))}
      </div>
    </section>
  );
}

function RouteInspectorCandidateCard({ candidate, selected }: { candidate: InspectCandidate; selected: boolean }) {
  const { t } = useI18n();
  const selectable = Boolean(candidate.selectable);
  return (
    <article
      className={
        selectable
          ? "grid min-w-0 gap-3 rounded-xl border border-success-border bg-success-soft p-4 routing-candidate-card routing-candidate-card-active"
          : "grid min-w-0 gap-3 rounded-xl border border-border-subtle bg-card p-4 routing-candidate-card"
      }
    >
      <div className="flex min-w-0 flex-wrap items-start justify-between gap-3.5 routing-candidate-head">
        <div className="min-w-0">
          <strong className="block text-sm font-semibold break-words text-foreground">
            {candidate.route_target_id || candidate.candidate_id || t("routing.unknownTarget")}
          </strong>
          <span className="font-mono block text-xs leading-relaxed break-words text-muted-foreground trace-subline mono">
            {t("routing.viaEndpoint", {
              mode: formatInspectValue(candidate.execution_mode),
              endpoint: formatInspectValue(candidate.upstream_endpoint),
            })}
          </span>
        </div>
        <div className="flex flex-wrap items-center gap-1.5 trace-tag-group">
          <InlineTag tone={selectable ? "green" : "gold"}>
            {selected ? t("routing.selected") : selectable ? t("routing.selectable") : t("routing.filtered")}
          </InlineTag>
          <InlineTag>{formatInspectValue(candidate.reason)}</InlineTag>
          {candidate.channel_id ? <InlineTag tone="accent">{candidate.channel_id}</InlineTag> : null}
          {candidate.health_state ? (
            <InlineTag tone={healthTone(candidate.health_state)}>
              {t("routing.health")}: {formatHealthLabel(candidate.health_state)}
            </InlineTag>
          ) : null}
          {candidate.model_health_state ? (
            <InlineTag tone={healthTone(candidate.model_health_state)}>
              {t("routing.modelHealth")}: {formatHealthLabel(candidate.model_health_state)}
            </InlineTag>
          ) : null}
        </div>
      </div>
      <div className="flex flex-wrap items-center gap-1.5 detail-meta-strip">
        <DetailMetaPill label={t("routing.model")} value={candidate.upstream_model || "-"} mono />
        <DetailMetaPill label={t("routing.rank")} value={formatInspectValue(candidate.rank)} />
        <DetailMetaPill label={t("routing.weight")} value={formatInspectValue(candidate.weight)} />
        <DetailMetaPill label={t("routing.priority")} value={formatInspectValue(candidate.priority)} />
        <DetailMetaPill label={t("routing.availableAt")} value={formatInspectAvailableAt(candidate.available_at)} />
        <DetailMetaPill label={t("routing.candidate")} value={candidate.candidate_id || "-"} mono />
      </div>
    </article>
  );
}

function AliasValidationMessages({ state }: { state: AliasValidation }) {
  const { t } = useI18n();
  const data = state?.data;
  const errors = Array.isArray(data?.errors) ? data.errors : [];
  const warnings = Array.isArray(data?.warnings) ? data.warnings : [];
  if (!state?.loading && !state?.error && !errors.length && !warnings.length) {
    return null;
  }
  return (
    <div className="grid min-w-0 gap-2 routing-summary-stack">
      {state.loading ? <p className="text-xs leading-relaxed text-muted-foreground trace-subline">{t("routing.validatingAlias")}</p> : null}
      {state.error ? (
        <p className="text-xs leading-relaxed break-words text-danger event-message">
          {t("routing.validationUnavailable", { error: state.error })}
        </p>
      ) : null}
      {errors.map((error) => (
        <p className="text-xs leading-relaxed break-words text-danger event-message" key={error}>
          {error}
        </p>
      ))}
      {warnings.map((warning) => (
        <p className="text-xs leading-relaxed break-words text-muted-foreground trace-subline" key={`${warning.code}:${warning.message}`}>
          {t("routing.validationWarning", { code: warning.code, message: warning.message })}
        </p>
      ))}
    </div>
  );
}

function emptyAliasValidationState(): AliasValidation {
  return { loading: false, data: null, error: "" };
}

function shouldValidateAlias(form: Partial<AliasForm> = {}) {
  return Boolean(String(form.alias || "").trim() || String(form.target_model || "").trim() || String(form.channel_id || "").trim());
}

async function validateAlias(form: Partial<AliasForm> = {}): Promise<AliasValidationData> {
  return postJSON(apiPaths.modelAliasValidate, {
    id: form.id || "",
    alias: form.alias || "",
    target_model: form.target_model || "",
    channel_id: form.channel_id || "",
    enabled: form.enabled,
    description: form.description || "",
    source: form.source || "",
  });
}

function isAliasSaveDisabled(form: Partial<AliasForm> = {}, validation: AliasValidation = emptyAliasValidationState()) {
  if (!String(form.alias || "").trim() || !String(form.target_model || "").trim()) {
    return true;
  }
  if (validation.loading || validation.error) {
    return true;
  }
  return validation.data?.valid === false;
}

function formatInspectValue(value: unknown) {
  return value === undefined || value === null || value === "" ? "-" : String(value);
}

function formatInspectAvailableAt(value?: string) {
  if (!value) {
    return "-";
  }
  const parsed = new Date(value);
  return Number.isNaN(parsed.getTime()) ? String(value) : formatDateTime(value);
}
