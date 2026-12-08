import React, { useState } from "react";
import { Badge } from "../../components/ui/badge";
import { Button } from "../../components/ui/button";
import { FormField } from "../../components/ui/form-field";
import { SheetSection, SheetSectionTitle } from "../../components/ui/sheet";
import { EmptyState } from "../../components/common/EmptyState";
import { apiPaths, putJSON } from "../../lib/api";
import { useI18n } from "../../lib/i18n";
import { useWriteMutation } from "../../lib/mutations";
import { SystemFact } from "./format";

/*
 * TLS 证书 detail: the certificate the Monitor is served with.
 *
 * Caddy terminates TLS in front of the Monitor and reads active.crt/active.key
 * from a directory both containers share. This sheet is how those bytes change
 * without a restart: the pair is validated, stored in the application database
 * (the private key sealed with the local secret), written to the shared
 * directory, and Caddy is asked to reload through its admin API. The facts at the
 * top always describe the certificate actually in effect.
 */

function formatTime(value) {
  if (!value) {
    return "—";
  }
  const date = new Date(value);
  return Number.isNaN(date.getTime()) ? String(value) : date.toISOString().replace("T", " ").replace(/\.\d+Z$/, " UTC");
}

const SOURCE_TONE = { imported: "success", default: "warning", missing: "danger" };
const SOURCE_LABEL = { imported: "tls.sourceImported", default: "tls.sourceDefault", missing: "tls.sourceMissing" };

export function TLSPanel({ read }) {
  const { t } = useI18n();
  const [certPEM, setCertPEM] = useState("");
  const [keyPEM, setKeyPEM] = useState("");

  const upload = useWriteMutation({
    mutationFn: () => putJSON(apiPaths.tlsCertificate, { cert_pem: certPEM, key_pem: keyPEM }),
    success: "tls.uploaded",
    error: "tls.uploadFailed",
    invalidate: [["GET", apiPaths.tlsCertificate]],
    onSuccess: () => {
      setCertPEM("");
      setKeyPEM("");
    },
  });

  const readFile = (setter) => async (event) => {
    const file = event.target.files?.[0];
    if (!file) {
      return;
    }
    setter(await file.text());
  };

  const data = read?.data;
  if (!data) {
    return (
      <SheetSection>
        <EmptyState tone="danger" title={t("tls.loadFailed")} detail={read?.error || ""} compact />
      </SheetSection>
    );
  }

  const info = data.info;
  const source = data.source || "missing";
  const canSubmit = certPEM.trim() !== "" && keyPEM.trim() !== "" && !upload.isPending;
  const sans = [...(info?.dns_names || []), ...(info?.ip_addresses || [])];

  return (
    <>
      <SheetSection>
        <div className="mb-3 flex flex-wrap items-center gap-2">
          <Badge tone={SOURCE_TONE[source] || "default"} dot>
            {t(SOURCE_LABEL[source] || "tls.sourceMissing")}
          </Badge>
          {info?.self_signed ? <Badge tone="warning">{t("tls.selfSigned")}</Badge> : null}
        </div>
        <p className="text-xs text-muted-foreground">{t("tls.intro")}</p>
        {info ? (
          <dl className="mt-3 grid gap-x-6 sm:grid-cols-2">
            <SystemFact label={t("tls.subject")} value={info.subject} mono />
            <SystemFact label={t("tls.issuer")} value={info.issuer} mono />
            <SystemFact label={t("tls.sans")} value={sans.length ? sans.join(", ") : t("tls.none")} mono />
            <SystemFact label={t("tls.validity")} value={`${formatTime(info.not_before)} → ${formatTime(info.not_after)}`} />
            <SystemFact label={t("tls.fingerprint")} value={info.fingerprint} mono />
          </dl>
        ) : (
          <p className="mt-3 text-xs text-muted-foreground">{t("tls.missingDetail")}</p>
        )}
      </SheetSection>

      <SheetSection>
        <SheetSectionTitle>{t("tls.replaceTitle")}</SheetSectionTitle>
        <p className="mb-3 text-xs text-muted-foreground">{t("tls.replaceNote")}</p>
        <div className="grid gap-3 sm:grid-cols-2">
          <div className="flex min-w-0 flex-col gap-2">
            <input
              type="file"
              accept=".pem,.crt,.cer,.cert"
              aria-label={t("tls.certLabel")}
              className="text-xs text-muted-foreground file:mr-2 file:cursor-pointer file:rounded-md file:border file:border-border file:bg-secondary file:px-2 file:py-1 file:text-xs file:text-foreground"
              onChange={readFile(setCertPEM)}
            />
            <FormField label={t("tls.certLabel")}>
              <textarea
                className="min-h-24 w-full rounded-md border border-border bg-secondary p-2 font-mono text-xs text-foreground outline-none focus-visible:ring-2 focus-visible:ring-ring"
                rows={5}
                value={certPEM}
                onChange={(event) => setCertPEM(event.target.value)}
                placeholder={t("tls.certPlaceholder")}
              />
            </FormField>
          </div>
          <div className="flex min-w-0 flex-col gap-2">
            <input
              type="file"
              accept=".pem,.key"
              aria-label={t("tls.keyLabel")}
              className="text-xs text-muted-foreground file:mr-2 file:cursor-pointer file:rounded-md file:border file:border-border file:bg-secondary file:px-2 file:py-1 file:text-xs file:text-foreground"
              onChange={readFile(setKeyPEM)}
            />
            <FormField label={t("tls.keyLabel")}>
              <textarea
                className="min-h-24 w-full rounded-md border border-border bg-secondary p-2 font-mono text-xs text-foreground outline-none focus-visible:ring-2 focus-visible:ring-ring"
                rows={5}
                value={keyPEM}
                onChange={(event) => setKeyPEM(event.target.value)}
                placeholder={t("tls.keyPlaceholder")}
              />
            </FormField>
          </div>
        </div>
        <div className="mt-3 flex flex-wrap items-center gap-2">
          <Button type="button" variant="primary" disabled={!canSubmit} onClick={() => upload.mutate()}>
            {upload.isPending ? t("tls.uploading") : t("tls.upload")}
          </Button>
        </div>
      </SheetSection>

      <SheetSection>
        <p className="text-xs text-muted-foreground">{t("tls.reloadNote")}</p>
        {data.caddy_admin_url && data.last_reload_error ? (
          <p className="mt-2 text-xs text-danger">{t("tls.reloadFailed", { error: data.last_reload_error })}</p>
        ) : null}
        {data.last_reload_at ? <p className="mt-2 text-xs text-faint">{t("tls.reloadedAt", { time: formatTime(data.last_reload_at) })}</p> : null}
      </SheetSection>
    </>
  );
}
