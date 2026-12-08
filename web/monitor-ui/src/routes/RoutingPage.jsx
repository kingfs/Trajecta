import React, { useCallback, useEffect, useState } from "react";
import { toast } from "sonner";
import { Link2, Plus } from "lucide-react";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "../components/ui/select";
import { Input } from "../components/ui/input";
import { Button } from "../components/ui/button";
import { Badge } from "../components/ui/badge";
import { FormField } from "../components/ui/form-field";
import { ErrorRegion, EmptyRegion, LoadingRegion } from "../components/ui/states";
import { Switch } from "../components/common/Controls";
import { ExplainFunnel } from "../components/monitor/ExplainFunnel";
import { useJSON } from "../hooks/useJSON";
import { useRefresh } from "../hooks/useRefresh";
import { useSearchParams } from "react-router-dom";
import { apiPaths, patchJSON, postJSON, requestJSON } from "../lib/api";
import { useI18n } from "../lib/i18n";
import { useWriteMutation } from "../lib/mutations";
import { formatCount } from "../lib/monitor";

/*
 * The routing controls that outlived the standalone /routing page.
 *
 * The page itself is gone: its decision list and credential summary duplicated
 * what a trace's own request tab already shows. What remains is exported as
 * panels that read as content only - the caller owns the surface - so the
 * channel detail page (the only consumer) can place them in its routing tab
 * without nesting one card inside another.
 *
 * The dry-run inspector is the reason this module exists at all. It is the one
 * place a reader can ask "what would the router do with this request" without
 * sending traffic, so its form and its result are first-class: the form state
 * lives in the URL (shareable), and the result is rendered by ExplainFunnel.
 */

export function RoutingSettingsPanel() {
  const { t } = useI18n();
  const [settings, setSettings] = useState({ responses_strategy: "auto", selection_policy: "p2c", priority_mode: "compat", plan_engine: "legacy" });
  const [loadError, setLoadError] = useState("");
  const [loading, setLoading] = useState(true);

  const load = useCallback(() => {
    let cancelled = false;
    setLoading(true);
    requestJSON(apiPaths.routingSettings)
      .then((payload) => {
        if (cancelled) {
          return;
        }
        setSettings((current) => ({ ...current, ...payload }));
        setLoadError("");
      })
      .catch((error) => {
        if (!cancelled) {
          setLoadError(error.message);
        }
      })
      .finally(() => {
        if (!cancelled) {
          setLoading(false);
        }
      });
    return () => {
      cancelled = true;
    };
  }, []);

  useEffect(() => load(), [load]);

  const update = (key, value) => setSettings((current) => ({ ...current, [key]: value }));
  // The server's copy wins over the one that was submitted: it is the stored
  // settings, not the echoed request.
  const save = useWriteMutation({
    mutationFn: () => patchJSON(apiPaths.routingSettings, settings),
    success: "routing.saved",
    error: "routing.settingsUnavailable",
    onSuccess: (payload) => setSettings((current) => ({ ...current, ...payload })),
  });

  if (loadError) {
    return <ErrorRegion title={t("routing.settingsUnavailable")} detail={loadError} onRetry={() => load()} retryLabel={t("common.refresh")} />;
  }
  if (loading) {
    return <LoadingRegion label={t("common.loading")} rows={2} columns={4} rowHeight={36} />;
  }

  return (
    <form
      className="grid grid-cols-1 gap-3 sm:grid-cols-2 xl:grid-cols-4"
      onSubmit={(event) => {
        event.preventDefault();
        save.mutate();
      }}
    >
      <FormField label={t("routing.responsesStrategy")}>
        <Select value={settings.responses_strategy || "auto"} onValueChange={(next) => update("responses_strategy", next)}>
          <SelectTrigger aria-label={t("routing.responsesStrategy")}><SelectValue /></SelectTrigger>
          <SelectContent>
            <SelectItem value="auto">{t("routing.strategyAuto")}</SelectItem>
            <SelectItem value="prefer_native">{t("routing.strategyPreferNative")}</SelectItem>
            <SelectItem value="prefer_local_server">{t("routing.strategyPreferLocalServer")}</SelectItem>
            <SelectItem value="native_only">{t("routing.strategyNativeOnly")}</SelectItem>
            <SelectItem value="local_server_only">{t("routing.strategyLocalServerOnly")}</SelectItem>
          </SelectContent>
        </Select>
      </FormField>
      <FormField label={t("routing.selectionPolicy")}>
        <Select value={settings.selection_policy || "p2c"} onValueChange={(next) => update("selection_policy", next)}>
          <SelectTrigger aria-label={t("routing.selectionPolicy")}><SelectValue /></SelectTrigger>
          <SelectContent>
            <SelectItem value="p2c">p2c</SelectItem>
            <SelectItem value="first_available">first_available</SelectItem>
          </SelectContent>
        </Select>
      </FormField>
      <FormField label={t("routing.priorityMode")}>
        <Select value={settings.priority_mode || "compat"} onValueChange={(next) => update("priority_mode", next)}>
          <SelectTrigger aria-label={t("routing.priorityMode")}><SelectValue /></SelectTrigger>
          <SelectContent>
            <SelectItem value="compat">{t("routing.priorityCompat")}</SelectItem>
            <SelectItem value="strict">{t("routing.priorityStrict")}</SelectItem>
          </SelectContent>
        </Select>
      </FormField>
      <FormField label={t("routing.planEngine")}>
        <Select value={settings.plan_engine || "legacy"} onValueChange={(next) => update("plan_engine", next)}>
          <SelectTrigger aria-label={t("routing.planEngine")}><SelectValue /></SelectTrigger>
          <SelectContent>
            <SelectItem value="legacy">{t("routing.planLegacy")}</SelectItem>
            <SelectItem value="route">{t("routing.planRoute")}</SelectItem>
          </SelectContent>
        </Select>
      </FormField>
      <div className="flex items-center gap-2 sm:col-span-2 xl:col-span-4">
        <Button variant="primary" type="submit" size="sm" disabled={save.isPending}>
          {save.isPending ? t("common.saving") : t("common.save")}
        </Button>
        <Badge>{t("routing.settings")}</Badge>
      </div>
    </form>
  );
}

/*
 * RatesAlertsPanel is a separate panel rather than a second card inside the
 * settings one: it is an observance alarm, not a routing rule, and it applies to
 * the whole process (global / upstream / model).
 */
export function RatesAlertsPanel() {
  const { t } = useI18n();
  const [settings, setSettings] = useState({ enabled: false, max_rpm: 0, max_tpm: 0, severity: "warning" });
  const [loadError, setLoadError] = useState("");
  const [loading, setLoading] = useState(true);

  const load = useCallback(() => {
    let cancelled = false;
    setLoading(true);
    requestJSON(apiPaths.ratesAlertsSettings)
      .then((payload) => {
        if (cancelled) {
          return;
        }
        setSettings((current) => ({ ...current, ...payload }));
        setLoadError("");
      })
      .catch((error) => {
        if (!cancelled) {
          setLoadError(error.message);
        }
      })
      .finally(() => {
        if (!cancelled) {
          setLoading(false);
        }
      });
    return () => {
      cancelled = true;
    };
  }, []);

  useEffect(() => load(), [load]);

  const update = (key, value) => setSettings((current) => ({ ...current, [key]: value }));
  const save = useWriteMutation({
    mutationFn: () => patchJSON(apiPaths.ratesAlertsSettings, {
      enabled: Boolean(settings.enabled),
      max_rpm: Number(settings.max_rpm || 0),
      max_tpm: Number(settings.max_tpm || 0),
      severity: settings.severity,
    }),
    success: "routing.saved",
    error: "routing.ratesUnavailable",
    onSuccess: (payload) => setSettings((current) => ({ ...current, ...payload })),
  });

  if (loadError) {
    return <ErrorRegion title={t("routing.ratesUnavailable")} detail={loadError} onRetry={() => load()} retryLabel={t("common.refresh")} />;
  }
  if (loading) {
    return <LoadingRegion label={t("common.loading")} rows={1} columns={4} rowHeight={36} />;
  }

  return (
    <form
      className="grid grid-cols-1 items-end gap-3 sm:grid-cols-2 xl:grid-cols-5"
      onSubmit={(event) => {
        event.preventDefault();
        save.mutate();
      }}
    >
      <div className="flex min-h-8 items-center gap-2">
        <Switch checked={Boolean(settings.enabled)} onChange={(enabled) => update("enabled", enabled)} label={t("routing.ratesEnabled")} />
        <span className="text-sm text-muted-foreground">{t("routing.ratesEnabled")}</span>
      </div>
      <FormField label={t("routing.ratesMaxRpm")}>
        <Input type="number" min="0" value={settings.max_rpm} disabled={!settings.enabled} onChange={(event) => update("max_rpm", event.target.value)} />
      </FormField>
      <FormField label={t("routing.ratesMaxTpm")}>
        <Input type="number" min="0" value={settings.max_tpm} disabled={!settings.enabled} onChange={(event) => update("max_tpm", event.target.value)} />
      </FormField>
      <FormField label={t("routing.ratesSeverity")}>
        <Select value={settings.severity || "warning"} onValueChange={(next) => update("severity", next)} disabled={!settings.enabled}>
          <SelectTrigger aria-label={t("routing.ratesSeverity")}><SelectValue /></SelectTrigger>
          <SelectContent>
            <SelectItem value="warning">warning</SelectItem>
            <SelectItem value="error">error</SelectItem>
            <SelectItem value="critical">critical</SelectItem>
          </SelectContent>
        </Select>
      </FormField>
      <div>
        <Button variant="primary" type="submit" size="sm" disabled={save.isPending}>{save.isPending ? t("common.saving") : t("common.save")}</Button>
      </div>
      <p className="text-xs text-faint sm:col-span-2 xl:col-span-5">{t("routing.ratesAlertsDetail")}</p>
    </form>
  );
}

export function ModelAliasesPanel() {
  const refresh = useRefresh();
  const { t } = useI18n();
  const aliases = useJSON(apiPaths.modelAliases, []);
  const [form, setForm] = useState({ alias: "", target_model: "", channel_id: "" });
  const [validation, setValidation] = useState(emptyAliasValidationState());
  const [editID, setEditID] = useState("");
  const [editForm, setEditForm] = useState(null);
  const [editValidation, setEditValidation] = useState(emptyAliasValidationState());
  const items = Array.isArray(aliases.data?.items) ? aliases.data.items : [];
  const update = (key, value) => setForm((current) => ({ ...current, [key]: value }));
  const updateEdit = (key, value) => setEditForm((current) => ({ ...current, [key]: value }));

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
        .then((data) => {
          if (!cancelled) {
            setValidation({ loading: false, data, error: "" });
          }
        })
        .catch((error) => {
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
        .then((data) => {
          if (!cancelled) {
            setEditValidation({ loading: false, data, error: "" });
          }
        })
        .catch((error) => {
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

  const create = async (event) => {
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
      toast.error(error.message);
    }
  };
  const startEdit = (item) => {
    setEditID(item.id || "");
    setEditForm({
      id: item.id || "",
      alias: item.alias || "",
      target_model: item.target_model || "",
      channel_id: item.channel_id || "",
      enabled: item.enabled !== false,
      description: item.description || "",
      source: item.source || "",
    });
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

  const saveEdit = async (event) => {
    event.preventDefault();
    try {
      const checked = await validateAlias(editForm);
      setEditValidation({ loading: false, data: checked, error: "" });
      if (!checked.valid) {
        toast.warning(t("routing.resolveValidationErrors"));
        return;
      }
      saveAlias.mutate();
    } catch (error) {
      toast.error(error.message);
    }
  };
  const createDisabled = isAliasSaveDisabled(form, validation);
  const editDisabled = isAliasSaveDisabled(editForm || {}, editValidation);

  return (
    <div className="flex min-w-0 flex-col gap-4">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div>
          <h3 className="text-sm font-semibold text-foreground">{t("routing.modelAliases")}</h3>
          <p className="text-xs text-muted-foreground">{t("routing.modelResolution")}</p>
        </div>
        <Badge>{t("routing.aliasCount", { count: formatCount(items.length) })}</Badge>
      </div>
      {aliases.error ? (
        <ErrorRegion title={t("routing.aliasesUnavailable")} detail={aliases.error} onRetry={refresh} retryLabel={t("common.refresh")} />
      ) : null}
      <form className="grid grid-cols-1 items-end gap-3 sm:grid-cols-2 xl:grid-cols-4" onSubmit={create}>
        <FormField label={t("routing.alias")}>
          <Input placeholder={t("routing.aliasPlaceholder")} value={form.alias} onChange={(event) => update("alias", event.target.value)} />
        </FormField>
        <FormField label={t("routing.targetModel")}>
          <Input placeholder={t("routing.targetModelPlaceholder")} value={form.target_model} onChange={(event) => update("target_model", event.target.value)} />
        </FormField>
        <FormField label={t("routing.optionalChannel")}>
          <Input placeholder={t("routing.optionalChannel")} value={form.channel_id} onChange={(event) => update("channel_id", event.target.value)} />
        </FormField>
        <Button variant="primary" type="submit" size="sm" disabled={createDisabled}>
          <Plus size={13} aria-hidden="true" />
          {t("routing.create")}
        </Button>
        <div className="sm:col-span-2 xl:col-span-4">
          <AliasValidationMessages state={validation} />
        </div>
      </form>

      {items.length ? (
        <ul className="flex flex-col divide-y divide-border-subtle overflow-hidden rounded-md border border-border-subtle">
          {items.map((item) => (
            <li key={item.id || `${item.alias}:${item.channel_id}:${item.target_model}`} className="min-w-0 px-3 py-2.5">
              {editID === item.id && editForm ? (
                <form className="grid grid-cols-1 items-end gap-2 sm:grid-cols-2 xl:grid-cols-4" onSubmit={saveEdit}>
                  <FormField label={t("routing.alias")}>
                    <Input placeholder={t("routing.alias")} value={editForm.alias} onChange={(event) => updateEdit("alias", event.target.value)} />
                  </FormField>
                  <FormField label={t("routing.targetModel")}>
                    <Input placeholder={t("routing.targetModel")} value={editForm.target_model} onChange={(event) => updateEdit("target_model", event.target.value)} />
                  </FormField>
                  <FormField label={t("routing.optionalChannel")}>
                    <Input placeholder={t("routing.optionalChannel")} value={editForm.channel_id} onChange={(event) => updateEdit("channel_id", event.target.value)} />
                  </FormField>
                  <div className="flex min-h-8 items-center gap-2">
                    <Switch checked={editForm.enabled !== false} onChange={(enabled) => updateEdit("enabled", enabled)} label={t("routing.enabled")} />
                    <span className="text-sm text-muted-foreground">{t("routing.enabled")}</span>
                  </div>
                  <div className="sm:col-span-2 xl:col-span-4">
                    <AliasValidationMessages state={editValidation} />
                  </div>
                  <div className="flex items-center gap-2 sm:col-span-2 xl:col-span-4">
                    <Button variant="primary" type="submit" size="sm" disabled={editDisabled}>{t("common.save")}</Button>
                    <Button variant="ghost" size="sm" type="button" onClick={cancelEdit}>{t("common.cancel")}</Button>
                  </div>
                </form>
              ) : (
                <div className="flex min-w-0 flex-wrap items-center gap-x-3 gap-y-1.5">
                  <Link2 size={13} aria-hidden="true" className="shrink-0 text-faint" />
                  <span className="font-mono text-sm text-foreground">{item.alias}</span>
                  <span className="text-xs text-faint" aria-hidden="true">→</span>
                  <span className="font-mono text-sm text-muted-foreground">{item.target_model}</span>
                  <Badge tone="accent">{item.channel_id || t("routing.global")}</Badge>
                  <Badge tone={item.enabled === false ? "warning" : "success"}>
                    {item.enabled === false ? t("routing.disabled") : t("routing.enabled")}
                  </Badge>
                  {item.source ? <Badge>{item.source}</Badge> : null}
                  {item.description ? <span className="text-xs text-faint">{item.description}</span> : null}
                  <Button variant="ghost" size="sm" type="button" className="ml-auto" onClick={() => startEdit(item)}>{t("routing.edit")}</Button>
                </div>
              )}
            </li>
          ))}
        </ul>
      ) : aliases.loading && !aliases.data ? (
        <LoadingRegion label={t("common.loading")} rows={2} columns={3} rowHeight={36} />
      ) : !aliases.error ? (
        <EmptyRegion compact title={t("routing.noAliases")} detail={t("routing.noAliasesDetail")} />
      ) : null}
    </div>
  );
}

/*
 * The dry run.
 *
 * The input lives in the URL so a reader can hand a colleague the exact request
 * they are asking about. Only the input is in the URL: the result is the
 * backend's answer at the moment the button was pressed, and restoring it from
 * a query string would present a stale decision as current.
 */
export function RouteInspectorPanel() {
  const { t } = useI18n();
  const [searchParams, setSearchParams] = useSearchParams();
  const [result, setResult] = useState(null);
  const form = {
    endpoint: searchParams.get("dry_endpoint") || "responses",
    model: searchParams.get("dry_model") || "",
    stream: searchParams.get("dry_stream") === "1",
    tools: searchParams.get("dry_tools") === "1",
  };
  const update = (key, value) => {
    // The result belongs to the input that produced it; a changed input must
    // not keep presenting the previous answer as current.
    setResult(null);
    const next = new URLSearchParams(searchParams);
    if (key === "model") {
      if (value) {
        next.set("dry_model", value);
      } else {
        next.delete("dry_model");
      }
    } else if (key === "endpoint") {
      if (value === "responses") {
        next.delete("dry_endpoint");
      } else {
        next.set("dry_endpoint", value);
      }
    } else if (key === "stream") {
      if (value) {
        next.set("dry_stream", "1");
      } else {
        next.delete("dry_stream");
      }
    } else if (key === "tools") {
      if (value) {
        next.set("dry_tools", "1");
      } else {
        next.delete("dry_tools");
      }
    }
    setSearchParams(next, { replace: true });
  };
  const inspect = useWriteMutation({
    mutationFn: () => postJSON(apiPaths.routingInspect, form),
    error: "routing.inspectorUnavailable",
    onSuccess: setResult,
  });
  const runInspect = (event) => {
    event.preventDefault();
    setResult(null);
    inspect.mutate();
  };

  return (
    <div className="flex min-w-0 flex-col gap-4">
      <form className="grid grid-cols-1 items-end gap-3 sm:grid-cols-2 xl:grid-cols-5" onSubmit={runInspect}>
        <FormField label={t("routing.endpoint")}>
          <Select value={form.endpoint} onValueChange={(next) => update("endpoint", next)}>
            <SelectTrigger aria-label={t("routing.endpoint")}><SelectValue /></SelectTrigger>
            <SelectContent>
              <SelectItem value="chat_completions">chat_completions</SelectItem>
              <SelectItem value="responses">responses</SelectItem>
              <SelectItem value="anthropic_messages">anthropic_messages</SelectItem>
            </SelectContent>
          </Select>
        </FormField>
        <FormField label={t("routing.model")}>
          <Input placeholder={t("routing.model")} value={form.model} onChange={(event) => update("model", event.target.value)} spellCheck={false} />
        </FormField>
        <div className="flex min-h-8 items-center gap-2">
          <Switch checked={form.stream} onChange={(stream) => update("stream", stream)} label={t("routing.stream")} />
          <span className="text-sm text-muted-foreground">{t("routing.stream")}</span>
        </div>
        <div className="flex min-h-8 items-center gap-2">
          <Switch checked={form.tools} onChange={(tools) => update("tools", tools)} label={t("routing.tools")} />
          <span className="text-sm text-muted-foreground">{t("routing.tools")}</span>
        </div>
        <div>
          <Button variant="primary" type="submit" size="sm" disabled={inspect.isPending || !form.model.trim()}>
            {inspect.isPending ? t("routing.inspecting") : t("routing.inspect")}
          </Button>
        </div>
      </form>
      {result ? (
        <ExplainFunnel result={result} />
      ) : inspect.isPending ? (
        <LoadingRegion label={t("routing.inspecting")} rows={3} columns={3} rowHeight={42} />
      ) : inspect.isError ? (
        <ErrorRegion
          compact
          title={t("routing.inspectorUnavailable")}
          detail={inspect.error?.message || ""}
          onRetry={() => inspect.mutate()}
          retryLabel={t("common.refresh")}
        />
      ) : (
        <EmptyRegion compact title={t("routing.noDryRun")} detail={t("routing.noDryRunDetail")} />
      )}
    </div>
  );
}

function AliasValidationMessages({ state }) {
  const { t } = useI18n();
  const data = state?.data;
  const errors = Array.isArray(data?.errors) ? data.errors : [];
  const warnings = Array.isArray(data?.warnings) ? data.warnings : [];
  if (!state?.loading && !state?.error && !errors.length && !warnings.length) {
    return null;
  }
  return (
    <div className="flex flex-col gap-1">
      {state.loading ? <p className="text-xs text-muted-foreground">{t("routing.validatingAlias")}</p> : null}
      {state.error ? <p className="text-xs text-danger">{t("routing.validationUnavailable", { error: state.error })}</p> : null}
      {errors.map((error) => <p className="text-xs text-danger" key={error}>{error}</p>)}
      {warnings.map((warning) => (
        <p className="text-xs text-warning" key={`${warning.code}:${warning.message}`}>
          {t("routing.validationWarning", { code: warning.code, message: warning.message })}
        </p>
      ))}
    </div>
  );
}

function emptyAliasValidationState() {
  return { loading: false, data: null, error: "" };
}

function shouldValidateAlias(form = {}) {
  return Boolean(String(form.alias || "").trim() || String(form.target_model || "").trim() || String(form.channel_id || "").trim());
}

async function validateAlias(form = {}) {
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

function isAliasSaveDisabled(form = {}, validation = emptyAliasValidationState()) {
  if (!String(form.alias || "").trim() || !String(form.target_model || "").trim()) {
    return true;
  }
  if (validation.loading || validation.error) {
    return true;
  }
  return validation.data?.valid === false;
}
