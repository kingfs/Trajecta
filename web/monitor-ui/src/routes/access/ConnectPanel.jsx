import React from "react";
import { toast } from "sonner";
import { Copy } from "lucide-react";
import { Button } from "../../components/ui/button";
import { Card } from "../../components/ui/card";
import { copyText } from "../../lib/clipboard";
import { useI18n } from "../../lib/i18n";

const baseOrigin = () => {
  if (typeof window === "undefined") {
    return "http://localhost:8080";
  }
  return window.location.origin;
};

export function ConnectPanel() {
  const { t } = useI18n();
  const origin = baseOrigin();
  const token = "${TRAJECTA_TOKEN}";
  const examples = [
    {
      title: "OpenAI-compatible Chat Completions",
      baseURL: `${origin}/v1`,
      endpoint: "/v1/chat/completions",
      detail: t("connect.openaiDetail"),
      curl: `curl ${origin}/v1/chat/completions \\
  -H "Authorization: Bearer ${token}" \\
  -H "Content-Type: application/json" \\
  -d '{"model":"gpt-5","messages":[{"role":"user","content":"ping"}],"max_completion_tokens":64}'`,
    },
    {
      title: "OpenAI Responses / Codex",
      baseURL: `${origin}/responses`,
      endpoint: "/responses",
      detail: t("connect.responsesDetail"),
      curl: `curl ${origin}/responses \\
  -H "Authorization: Bearer ${token}" \\
  -H "Content-Type: application/json" \\
  -d '{"model":"gpt-5.1-codex","input":"ping"}'`,
    },
    {
      title: "Anthropic Messages / Claude Code",
      baseURL: `${origin}/anthropic`,
      endpoint: "/anthropic/messages",
      detail: t("connect.anthropicDetail"),
      curl: `curl ${origin}/anthropic/messages \\
  -H "Authorization: Bearer ${token}" \\
  -H "Content-Type: application/json" \\
  -d '{"model":"claude-sonnet-4-5","messages":[{"role":"user","content":[{"type":"text","text":"ping"}]}],"max_tokens":64}'`,
    },
  ];

  return (
    <>
      <Card as="section">
        <div className="panel-head">
          <div>
            <h2>{t("connect.chooseAPI")}</h2>
          </div>
          <div className="panel-head-actions">
            <span className="badge font-mono">{origin}</span>
          </div>
        </div>
        <p className="system-note">{t("connect.copyHint")}</p>
        <div className="provider-entry-grid">
          {examples.map((item) => (
            <article className="provider-entry-card shadow-none" key={item.title}>
              <div>
                <p className="eyebrow font-mono">{item.endpoint}</p>
                <h3>{item.title}</h3>
              </div>
              <p className="trace-subline">{item.detail}</p>
              <div className="detail-meta-strip">
                <span className="detail-meta-pill">
                  <span className="detail-meta-label">{t("connect.baseURL")}</span>
                  <strong className="mono">{item.baseURL}</strong>
                </span>
              </div>
              <pre className="code-block connect-code font-mono">{item.curl}</pre>
              <div className="flex justify-end">
                <Button
                  variant="ghost"
                  size="sm"
                  type="button"
                  onClick={async () => {
                    if (await copyText(item.curl)) {
                      toast.success(t("common.copied"));
                    }
                  }}
                >
                  <Copy size={13} aria-hidden="true" />
                  {t("common.copy")}
                </Button>
              </div>
            </article>
          ))}
        </div>
      </Card>
    </>
  );
}
