import React, { useEffect, useState } from "react";
import { Badge } from "../../components/ui/badge";
import { Button } from "../../components/ui/button";
import { FormField } from "../../components/ui/form-field";
import { Input } from "../../components/ui/input";
import { SheetSection, SheetSectionTitle } from "../../components/ui/sheet";
import { Switch } from "../../components/ui/switch";
import { EmptyState } from "../../components/common/EmptyState";
import { apiPaths, patchJSON } from "../../lib/api";
import { useI18n } from "../../lib/i18n";
import { useWriteMutation } from "../../lib/mutations";
import { SystemFact } from "./format";

/**
 * 出站代理 detail.
 *
 * The fields are named after the Linux variables operators already know, and the
 * server resolves them with the same semantics: http_proxy for plain HTTP,
 * https_proxy for HTTPS with an empty value falling back to http_proxy, and
 * no_proxy as a comma-separated bypass list. It is a server-side policy rather
 * than a browser setting, so this sheet only edits and saves it.
 *
 * When the switch is off every outbound request is direct; the process
 * environment is deliberately not consulted, because a shell variable would
 * otherwise move internal upstream traffic without anyone changing this page.
 */
export function NetworkProxyPanel({ read }) {
  const { t } = useI18n();
  const view = read?.data;
  const [form, setForm] = useState(() => settingsFromPayload(view));

  useEffect(() => {
    if (read?.data) {
      setForm(settingsFromPayload(read.data));
    }
  }, [read?.data]);

  const update = (key, value) => setForm((current) => ({ ...current, [key]: value }));
  // The stored copy wins: the server canonicalizes a bare host:port into a full
  // proxy URL, and the page shows what the transport will actually use.
  const save = useWriteMutation({
    mutationFn: () => patchJSON(apiPaths.networkProxySettings, form),
    success: "system.proxySaved",
    error: "system.proxyUnavailable",
    invalidate: [["GET", apiPaths.networkProxySettings]],
  });

  if (!view) {
    return (
      <SheetSection>
        <EmptyState tone="danger" title={t("system.proxyUnavailable")} detail={read?.error || ""} compact />
      </SheetSection>
    );
  }

  return (
    <>
      <SheetSection>
        <div className="mb-3 flex flex-wrap items-center gap-2">
          {form.enabled ? (
            <Badge tone="success" dot>
              {t("system.proxyOn")}
            </Badge>
          ) : (
            <Badge tone="default" dot>
              {t("system.proxyOff")}
            </Badge>
          )}
        </div>
        <p className="text-xs text-muted-foreground">{t("system.proxyIntro")}</p>
      </SheetSection>

      <SheetSection>
        <SheetSectionTitle>{t("system.networkProxy")}</SheetSectionTitle>
        <div className="grid gap-3 sm:grid-cols-2">
          <FormField label={t("system.proxyEnabled")} className="sm:col-span-2">
            <Switch
              checked={form.enabled}
              onCheckedChange={(checked) => update("enabled", checked)}
              aria-label={t("system.proxyEnabled")}
              disabled={save.isPending}
            />
          </FormField>
          <FormField label={t("system.proxyHTTP")}>
            <Input
              className="w-full font-mono"
              value={form.http_proxy}
              onChange={(event) => update("http_proxy", event.target.value)}
              placeholder="http://127.0.0.1:7890"
              spellCheck={false}
              autoComplete="off"
            />
          </FormField>
          <FormField label={t("system.proxyHTTPS")}>
            <Input
              className="w-full font-mono"
              value={form.https_proxy}
              onChange={(event) => update("https_proxy", event.target.value)}
              placeholder={form.http_proxy.trim() || "http://127.0.0.1:7890"}
              spellCheck={false}
              autoComplete="off"
            />
          </FormField>
          <FormField label={t("system.proxyNoProxy")} hint={t("system.proxyNoProxyHint")} className="sm:col-span-2">
            <Input
              className="w-full font-mono"
              value={form.no_proxy}
              onChange={(event) => update("no_proxy", event.target.value)}
              placeholder="localhost,127.0.0.1,10.0.0.0/8,.corp.example.com,api.internal:8080"
              spellCheck={false}
              autoComplete="off"
            />
          </FormField>
        </div>
        <div className="mt-3 flex flex-wrap items-center gap-2">
          <Button variant="primary" type="button" disabled={save.isPending} onClick={() => save.mutate()}>
            {t("common.save")}
          </Button>
          {save.isPending ? <span className="text-xs text-faint">{t("common.saving")}</span> : null}
        </div>
        {view.effective_https_proxy && form.enabled ? (
          <dl className="mt-3">
            <SystemFact label={t("system.proxyEffective")} value={view.effective_https_proxy} mono />
          </dl>
        ) : null}
      </SheetSection>

      <SheetSection>
        <p className="text-xs text-muted-foreground">{t("system.proxyScope")}</p>
      </SheetSection>
    </>
  );
}

function settingsFromPayload(payload) {
  return {
    enabled: Boolean(payload?.enabled),
    http_proxy: payload?.http_proxy || "",
    https_proxy: payload?.https_proxy || "",
    no_proxy: payload?.no_proxy || "",
  };
}
