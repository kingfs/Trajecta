import { type ChangeEvent, useState } from "react";
import { InlineTag } from "@/components/patterns/badges";
import { EmptyState } from "@/components/patterns/empty-state";
import { Button } from "@/components/ui/button";
import { Card } from "@/components/ui/card";
import { useJSON } from "@/hooks/useJSON";
import { apiPaths, putJSON } from "@/lib/api";
import { useI18n } from "@/lib/i18n";
import { useWriteMutation } from "@/lib/mutations";
import { SystemFact } from "./format";

/*
 * The certificate the Monitor is served with.
 *
 * Caddy terminates TLS in front of the Monitor and reads active.crt/active.key
 * from a directory both containers share. This page is how those bytes change
 * without a restart: the pair is validated, stored in the application database
 * (the private key sealed with the local secret), written to the shared
 * directory, and Caddy is asked to reload through its admin API. The overview at
 * the top always describes the certificate actually in effect - the imported
 * one, or the self-signed default baked into the Caddy image.
 */

type CertificateInfo = {
  subject: string;
  issuer: string;
  dns_names: string[];
  ip_addresses: string[];
  not_before: string;
  not_after: string;
  fingerprint: string;
  self_signed: boolean;
};

type TLSStatus = {
  info?: CertificateInfo;
  source?: string;
  caddy_admin_url?: string;
  last_reload_error?: string;
  last_reload_at?: string;
};

type Translate = (key: string, values?: Record<string, unknown>) => string;

function formatTime(value: string | undefined): string {
  if (!value) {
    return "-";
  }
  const date = new Date(value);
  return Number.isNaN(date.getTime())
    ? String(value)
    : date
        .toISOString()
        .replace("T", " ")
        .replace(/\.\d+Z$/, " UTC");
}

function CertificateFacts({ info, t }: { info: CertificateInfo; t: Translate }) {
  const sans = [...(info.dns_names || []), ...(info.ip_addresses || [])];
  return (
    <div className="system-kv">
      <SystemFact label={t("tls.subject")} value={info.subject} />
      <SystemFact label={t("tls.issuer")} value={info.issuer} />
      <SystemFact label={t("tls.sans")} value={sans.length ? sans.join(", ") : t("tls.none")} />
      <SystemFact label={t("tls.validity")} value={`${formatTime(info.not_before)} → ${formatTime(info.not_after)}`} />
      <SystemFact label={t("tls.fingerprint")} value={info.fingerprint} />
    </div>
  );
}

export function TLSPanel() {
  const { t } = useI18n();
  const status = useJSON<TLSStatus>(apiPaths.tlsCertificate, []);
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

  const readFile = (setter: (value: string) => void) => async (event: ChangeEvent<HTMLInputElement>) => {
    const file = event.target.files?.[0];
    if (!file) {
      return;
    }
    setter(await file.text());
  };

  const data = status.data;
  const info = data?.info;
  const source = data?.source || "missing";
  const sourceKey = source === "imported" ? "tls.sourceImported" : source === "default" ? "tls.sourceDefault" : "tls.sourceMissing";
  const sourceTone: "green" | "gold" | "danger" = source === "imported" ? "green" : source === "default" ? "gold" : "danger";
  const canSubmit = certPEM.trim() !== "" && keyPEM.trim() !== "" && !upload.isPending;

  return (
    <Card as="section">
      <div className="panel-head">
        <div>
          <h2>{t("tls.title")}</h2>
          <p className="system-note">{t("tls.intro")}</p>
        </div>
        <div className="trace-tag-group">
          <InlineTag tone={sourceTone}>{t(sourceKey)}</InlineTag>
          {info?.self_signed ? <InlineTag tone="gold">{t("tls.selfSigned")}</InlineTag> : null}
        </div>
      </div>

      {status.error ? <EmptyState title={t("tls.loadFailed")} detail={status.error} tone="danger" compact /> : null}
      {!status.error && status.loading ? <p className="system-note">{t("system.loading")}</p> : null}

      {!status.error && !status.loading ? (
        <>
          {info ? <CertificateFacts info={info} t={t} /> : <p className="system-note">{t("tls.missingDetail")}</p>}

          <p className="system-note">{t("tls.reloadNote")}</p>
          {data?.caddy_admin_url && data?.last_reload_error ? (
            <p className="system-note danger">{t("tls.reloadFailed", { error: data.last_reload_error })}</p>
          ) : null}
          {data?.last_reload_at ? <p className="system-note">{t("tls.reloadedAt", { time: formatTime(data.last_reload_at) })}</p> : null}

          <div className="system-subhead">
            <h3>{t("tls.replaceTitle")}</h3>
          </div>
          <p className="system-note">{t("tls.replaceNote")}</p>
          <form
            className="provider-form provider-form-modal"
            onSubmit={(event) => {
              event.preventDefault();
              if (canSubmit) {
                upload.mutate();
              }
            }}
          >
            <label htmlFor="tls-cert">{t("tls.certLabel")}</label>
            <input id="tls-cert-file" type="file" accept=".pem,.crt,.cer,.cert" onChange={readFile(setCertPEM)} />
            <textarea
              id="tls-cert"
              className="mono"
              rows={5}
              value={certPEM}
              onChange={(event) => setCertPEM(event.target.value)}
              placeholder={t("tls.certPlaceholder")}
            />

            <label htmlFor="tls-key">{t("tls.keyLabel")}</label>
            <input id="tls-key-file" type="file" accept=".pem,.key" onChange={readFile(setKeyPEM)} />
            <textarea
              id="tls-key"
              className="mono"
              rows={5}
              value={keyPEM}
              onChange={(event) => setKeyPEM(event.target.value)}
              placeholder={t("tls.keyPlaceholder")}
            />

            <div className="panel-head-actions">
              <Button type="submit" variant="primary" disabled={!canSubmit}>
                {upload.isPending ? t("tls.uploading") : t("tls.upload")}
              </Button>
            </div>
          </form>
        </>
      ) : null}
    </Card>
  );
}
