import React, { useEffect, useState } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { Badge } from "../../components/ui/badge";
import { Button } from "../../components/ui/button";
import { Switch } from "../../components/ui/switch";
import { Surface } from "../../components/ui/surface";
import { SheetSection, SheetSectionTitle } from "../../components/ui/sheet";
import { EmptyState } from "../../components/common/EmptyState";
import { apiPaths, requestJSON } from "../../lib/api";
import { useI18n } from "../../lib/i18n";
import { SystemFact } from "./format";

/**
 * 服务端工具 detail: the Responses function-executor bindings.
 *
 * The enable switch only moves the process-wide flag; the executors and their
 * validation come from the server, and a failed validation is reported as an
 * inline error rather than dropping the whole panel. `validate_only` runs the
 * same compile path without applying it, which is what the 校验 action is for.
 */
export function ToolsPanel({ read }) {
  const { t } = useI18n();
  const queryClient = useQueryClient();
  const data = read?.data;
  const executors = data?.executors || [];
  const warnings = data?.warnings || [];
  const [enabledDraft, setEnabledDraft] = useState(false);
  const [writeState, setWriteState] = useState({ loading: false, message: "", error: "" });

  useEffect(() => {
    if (read?.data) {
      setEnabledDraft(Boolean(read.data.enabled));
      setWriteState({ loading: false, message: "", error: "" });
    }
  }, [read?.data]);

  const submitExecutorConfig = (validateOnly) => {
    setWriteState({ loading: true, message: "", error: "" });
    requestJSON(apiPaths.responsesFunctionExecutors, {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ validate_only: validateOnly, enabled: enabledDraft }),
    })
      .then((payload) => {
        setWriteState({
          loading: false,
          message: payload.validate_only ? t("audit.validationPassed") : t("audit.applyToProcess"),
          error: "",
        });
        if (!payload.validate_only) {
          queryClient.invalidateQueries({ queryKey: ["GET", apiPaths.responsesFunctionExecutors] });
        }
      })
      .catch((error) => {
        setWriteState({ loading: false, message: "", error: error.message || t("audit.updateExecutorsError") });
      });
  };

  if (!data) {
    return (
      <SheetSection>
        <EmptyState tone="danger" title={t("audit.loadFunctionExecutorsError")} detail={read?.error || ""} compact />
      </SheetSection>
    );
  }

  return (
    <>
      <SheetSection>
        <div className="mb-3 flex flex-wrap items-center gap-2">
          <Badge tone={data.enabled ? "success" : "default"} dot>
            {data.enabled ? t("audit.enabled") : t("audit.disabled")}
          </Badge>
          <span className="text-xs text-muted-foreground">{t("audit.toolsHint")}</span>
        </div>
        <div className="flex flex-wrap items-center gap-3">
          <span className="flex items-center gap-2 text-xs text-muted-foreground">
            <Switch
              checked={enabledDraft}
              onCheckedChange={setEnabledDraft}
              aria-label={t("audit.enableServerTools")}
              disabled={writeState.loading}
            />
            {t("audit.enableServerTools")}
          </span>
          <Button variant="ghost" type="button" disabled={writeState.loading} onClick={() => submitExecutorConfig(true)}>
            {t("audit.validate")}
          </Button>
          <Button variant="primary" type="button" disabled={writeState.loading} onClick={() => submitExecutorConfig(false)}>
            {t("common.apply")}
          </Button>
          {writeState.message ? <Badge tone="success">{writeState.message}</Badge> : null}
          {writeState.error ? <Badge tone="danger">{writeState.error}</Badge> : null}
        </div>
      </SheetSection>

      <SheetSection>
        <SheetSectionTitle>{t("audit.serverTools")}</SheetSectionTitle>
        <dl className="grid gap-x-6 sm:grid-cols-2">
          <SystemFact label={t("audit.timeout")} value={data.timeout || "—"} />
          <SystemFact label={t("audit.maxResult")} value={data.max_result_bytes ? `${data.max_result_bytes} bytes` : "—"} />
          <SystemFact label={t("audit.arguments")} value={data.redaction?.arguments ? t("audit.redacted") : t("audit.visible")} />
          <SystemFact label={t("audit.output")} value={data.redaction?.output ? t("audit.redacted") : t("audit.visible")} />
        </dl>
        <div className="mt-3 flex flex-wrap items-center gap-2">
          {(data.supported_types || []).map((type) => (
            <Badge key={type} tone="accent">
              {type}
            </Badge>
          ))}
          {!data.supported_types?.length ? <Badge>{t("audit.noSupportedTypes")}</Badge> : null}
        </div>
      </SheetSection>

      {warnings.length ? (
        <SheetSection>
          <SheetSectionTitle>{t("audit.warnings")}</SheetSectionTitle>
          <ul className="flex flex-col gap-1">
            {warnings.map((warning, index) => (
              <li key={`${String(warning)}:${index}`} className="text-xs break-words text-warning">
                {String(warning)}
              </li>
            ))}
          </ul>
        </SheetSection>
      ) : null}

      <SheetSection>
        <SheetSectionTitle>{t("audit.serverTools")}</SheetSectionTitle>
        {executors.length ? (
          <div className="flex flex-col gap-2">
            {executors.map((executor) => (
              <Surface key={`${executor.name}:${executor.type}`} className="p-3">
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <div className="flex min-w-0 flex-col">
                    <strong className="truncate text-sm font-medium text-foreground">{executor.name || t("audit.unnamed")}</strong>
                    <span className="font-mono text-xs text-faint">{executor.type || "unknown"}</span>
                  </div>
                  <div className="flex flex-wrap items-center gap-1">
                    <Badge tone={executor.enabled ? "success" : "default"}>{executor.enabled ? t("common.enabled") : t("common.disabled")}</Badge>
                    <Badge tone={executor.available ? "success" : "danger"}>
                      {executor.available ? t("audit.executorAvailable") : t("audit.executorUnavailable")}
                    </Badge>
                    <Badge tone={executor.output_configured ? "accent" : "default"}>
                      {executor.output_configured ? t("audit.outputConfigured") : t("audit.noOutput")}
                    </Badge>
                    <Badge tone={executor.command_configured ? "accent" : "warning"}>
                      {executor.command_configured ? t("audit.commandConfigured") : t("audit.noCommand")}
                    </Badge>
                  </div>
                </div>
                {(executor.warnings || []).length ? (
                  <ul className="mt-2 flex flex-col gap-1">
                    {(executor.warnings || []).filter(Boolean).map((warning, index) => (
                      <li key={`${String(warning)}:${index}`} className="text-xs break-words text-warning">
                        {String(warning)}
                      </li>
                    ))}
                  </ul>
                ) : null}
              </Surface>
            ))}
          </div>
        ) : (
          <EmptyState title={t("audit.noFunctionExecutors")} detail={t("audit.noFunctionExecutorsDetail")} compact />
        )}
      </SheetSection>
    </>
  );
}
