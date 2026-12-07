import { Card } from "@/components/ui/card";
import { useI18n } from "@/lib/i18n";

const baseOrigin = () => {
  if (typeof window === "undefined") {
    return "http://localhost:8080";
  }
  return window.location.origin;
};

type ConnectionExample = {
  title: string;
  baseURL: string;
  endpoint: string;
  detail: string;
  curl: string;
};

export function ConnectPanel() {
  const { t } = useI18n();
  const origin = baseOrigin();
  // biome-ignore lint/suspicious/noTemplateCurlyInString: the environment placeholder is printed verbatim
  const token = "${TRAJECTA_TOKEN}";
  const examples: ConnectionExample[] = [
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
    <Card as="section">
      <div className="panel-head">
        <div>
          <h2>{t("connect.chooseAPI")}</h2>
        </div>
        <div className="panel-head-actions">
          <span className="badge">{origin}</span>
        </div>
      </div>
      <p className="system-note">{t("connect.copyHint")}</p>
      <div className="provider-entry-grid">
        {examples.map((item) => (
          <article className="provider-entry-card" key={item.title}>
            <div>
              <p className="eyebrow">{item.endpoint}</p>
              <h3>{item.title}</h3>
            </div>
            <p className="trace-subline">{item.detail}</p>
            <div className="detail-meta-strip">
              <span className="detail-meta-pill">
                <span className="detail-meta-label">{t("connect.baseURL")}</span>
                <strong className="mono">{item.baseURL}</strong>
              </span>
            </div>
            <pre className="code-block connect-code">{item.curl}</pre>
          </article>
        ))}
      </div>
    </Card>
  );
}
