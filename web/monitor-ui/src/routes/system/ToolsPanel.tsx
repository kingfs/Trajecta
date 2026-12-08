import { useEffect, useState } from "react";
import { DetailMetaPill, InlineTag } from "@/components/patterns/badges";
import { EmptyState } from "@/components/patterns/empty-state";
import { Button } from "@/components/ui/button";
import { useJSON } from "@/hooks/useJSON";
import { apiPaths, requestJSON } from "@/lib/api";
import { useI18n } from "@/lib/i18n";
import { cn } from "@/lib/utils";
import { SystemPanel } from "./format";

type Executor = {
  name?: string;
  type?: string;
  enabled?: boolean;
  available?: boolean;
  output_configured?: boolean;
  command_configured?: boolean;
  warnings?: unknown[];
};

type FunctionExecutorConfig = {
  enabled?: boolean;
  timeout?: string;
  max_result_bytes?: number;
  redaction?: { arguments?: boolean; output?: boolean };
  supported_types?: string[];
  warnings?: unknown[];
  executors?: Executor[];
};

type ExecutorPayload = {
  validate_only?: boolean;
  summary?: FunctionExecutorConfig;
};

type Translate = (key: string, values?: Record<string, unknown>) => string;

type WriteState = { loading: boolean; message: string; error: string };

export function ToolsPanel() {
  const { t } = useI18n();
  const state = useJSON<FunctionExecutorConfig>(apiPaths.responsesFunctionExecutors, []);
  const [localSummary, setLocalSummary] = useState<FunctionExecutorConfig | null>(null);
  const [enabledDraft, setEnabledDraft] = useState(false);
  const [writeState, setWriteState] = useState<WriteState>({ loading: false, message: "", error: "" });
  const data: FunctionExecutorConfig = localSummary ?? state.data ?? {};
  const executors = data.executors ?? [];
  const warnings = data.warnings ?? [];

  useEffect(() => {
    if (state.data) {
      setLocalSummary(null);
      setEnabledDraft(Boolean(state.data.enabled));
      setWriteState({ loading: false, message: "", error: "" });
    }
  }, [state.data]);

  const submitExecutorConfig = (validateOnly: boolean) => {
    setWriteState({ loading: true, message: "", error: "" });
    requestJSON(apiPaths.responsesFunctionExecutors, {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ validate_only: validateOnly, enabled: enabledDraft }),
    })
      .then((payload: ExecutorPayload) => {
        if (!payload.validate_only && payload.summary) {
          setLocalSummary(payload.summary);
        }
        setWriteState({
          loading: false,
          message: payload.validate_only ? t("audit.validationPassed") : t("audit.applyToProcess"),
          error: "",
        });
      })
      .catch((error: Error) => {
        setWriteState({ loading: false, message: "", error: error.message || t("audit.updateExecutorsError") });
      });
  };

  return (
    <SystemPanel
      title={t("audit.serverTools")}
      description={t("audit.toolsHint")}
      className="responses-function-executors-panel"
      actions={
        state.loading && !state.data ? (
          <InlineTag>{t("audit.loading")}</InlineTag>
        ) : (
          <InlineTag tone={data.enabled ? "green" : "gold"}>{data.enabled ? t("audit.enabled") : t("audit.disabled")}</InlineTag>
        )
      }
    >
      {state.error ? <EmptyState title={t("audit.loadFunctionExecutorsError")} detail={state.error} tone="danger" compact /> : null}
      {!state.error ? (
        <>
          <div className="responses-function-executor-controls flex flex-wrap items-center gap-3">
            <label className="provider-form-check flex min-h-[42px] items-center gap-2 text-xs text-muted-foreground">
              <input
                type="checkbox"
                className="size-4 accent-brand-solid"
                checked={enabledDraft}
                onChange={(event) => setEnabledDraft(event.target.checked)}
              />
              {t("audit.enableServerTools")}
            </label>
            <div className="provider-form-actions flex flex-wrap items-center gap-2.5">
              <Button variant="ghost" type="button" disabled={writeState.loading} onClick={() => submitExecutorConfig(true)}>
                {t("audit.validate")}
              </Button>
              <Button variant="primary" type="button" disabled={writeState.loading} onClick={() => submitExecutorConfig(false)}>
                {t("common.apply")}
              </Button>
            </div>
            {writeState.message ? <InlineTag tone="green">{writeState.message}</InlineTag> : null}
            {writeState.error ? <InlineTag tone="danger">{writeState.error}</InlineTag> : null}
          </div>
          <div className="detail-meta-strip flex flex-wrap items-center gap-2">
            <DetailMetaPill label={t("audit.timeout")} value={data.timeout || "-"} />
            <DetailMetaPill label={t("audit.maxResult")} value={data.max_result_bytes ? `${data.max_result_bytes} bytes` : "-"} />
            <DetailMetaPill label={t("audit.arguments")} value={data.redaction?.arguments ? t("audit.redacted") : t("audit.visible")} />
            <DetailMetaPill label={t("audit.output")} value={data.redaction?.output ? t("audit.redacted") : t("audit.visible")} />
          </div>
          <div className="trace-tag-group flex flex-wrap items-center gap-1.5">
            {(data.supported_types ?? []).map((type) => (
              <InlineTag key={type} tone="accent">
                {type}
              </InlineTag>
            ))}
            {!data.supported_types?.length ? <InlineTag>{t("audit.noSupportedTypes")}</InlineTag> : null}
          </div>
          <ExecutorWarnings title={t("audit.warnings")} warnings={warnings} />
          {executors.length ? (
            <div className="responses-function-executor-list flex flex-col">
              {executors.map((executor) => (
                <article
                  key={`${executor.name}:${executor.type}`}
                  className="finding-card responses-function-executor-card flex flex-col gap-3 border-t-0 border-b border-border-subtle py-3.5 last:border-0"
                >
                  <div className="finding-card-head flex flex-wrap items-start justify-between gap-3">
                    <div className="min-w-0">
                      <strong className="block text-sm font-semibold text-foreground">{executor.name || t("audit.unnamed")}</strong>
                      <span className="text-xs text-muted-foreground">{executor.type || "unknown"}</span>
                    </div>
                    <div className="trace-tag-group flex flex-wrap items-center gap-1.5">
                      <InlineTag tone={executor.enabled ? "green" : "gold"}>
                        {executor.enabled ? t("common.enabled") : t("common.disabled")}
                      </InlineTag>
                      <InlineTag tone={executor.available ? "green" : "danger"}>
                        {executor.available ? t("audit.executorAvailable") : t("audit.executorUnavailable")}
                      </InlineTag>
                      <InlineTag tone={executor.output_configured ? "accent" : "default"}>
                        {executor.output_configured ? t("audit.outputConfigured") : t("audit.noOutput")}
                      </InlineTag>
                      <InlineTag tone={executor.command_configured ? "accent" : "gold"}>
                        {executor.command_configured ? t("audit.commandConfigured") : t("audit.noCommand")}
                      </InlineTag>
                    </div>
                  </div>
                  <div className="detail-meta-strip responses-function-executor-state flex flex-wrap items-center gap-2">
                    <DetailMetaPill label={t("audit.executorAvailable")} value={formatBool(executor.available, t)} />
                    <DetailMetaPill label={t("audit.command")} value={formatBool(executor.command_configured, t)} />
                    <DetailMetaPill label={t("audit.output")} value={formatBool(executor.output_configured, t)} />
                  </div>
                  <ExecutorWarnings title={t("audit.warnings")} warnings={executor.warnings ?? []} compact />
                </article>
              ))}
            </div>
          ) : (
            <EmptyState title={t("audit.noFunctionExecutors")} detail={t("audit.noFunctionExecutorsDetail")} compact />
          )}
        </>
      ) : null}
    </SystemPanel>
  );
}

function ExecutorWarnings({ title, warnings, compact = false }: { title: string; warnings?: unknown[]; compact?: boolean }) {
  const items = Array.isArray(warnings) ? warnings.filter(Boolean) : [];
  if (!items.length) {
    return null;
  }
  return (
    <div
      className={cn(
        "responses-function-executor-warnings flex flex-col gap-1.5 rounded-lg border border-warning-border bg-warning-soft px-4 py-3 text-sm text-foreground",
        compact && "responses-function-executor-warnings-compact px-3 py-2",
      )}
    >
      <strong>{title}</strong>
      <ul className="list-disc pl-4">
        {items.map((warning, index) => (
          // biome-ignore lint/suspicious/noArrayIndexKey: a warning may repeat word for word
          <li key={`${String(warning)}:${index}`}>{String(warning)}</li>
        ))}
      </ul>
    </div>
  );
}

function formatBool(value: unknown, t: Translate) {
  return value ? t("common.yes") : t("common.no");
}
