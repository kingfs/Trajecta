import { Card } from "@/components/ui/card";
import { useI18n } from "@/lib/i18n";

const baseOrigin = () => {
  if (typeof window === "undefined") {
    return "http://localhost:8080";
  }
  return window.location.origin;
};

/*
 * The connection cheat sheet, written in utilities so it survives the legacy
 * sheet. Every legacy class token stays on the element that carried it: the
 * smoke suite addresses `provider-entry-card` and `connect-code`, and the panel
 * head is the same shape the other pages use.
 *
 * The three entries are rows inside one panel rather than cards in a grid -
 * that is what the console's `[data-slot=card] .provider-entry-card` rule
 * already flattened them into, and it is why the list keeps the row list
 * shape once the sheet is gone.
 */
const PANEL = "mb-0 rounded-xl border border-border-subtle bg-card p-0 shadow-[0_1px_2px_rgba(0,0,0,0.04)]";
const PANEL_HEAD = "mb-0 flex flex-wrap items-start justify-between gap-3 border-b border-border-subtle px-5 py-4";
const PANEL_BODY = "flex flex-col gap-4 p-5";
const SECTION_TITLE = "m-0 text-base font-semibold text-foreground";
const TAG_ROW = "flex flex-wrap items-center gap-1.5";
const UPPER_LABEL = "m-0 text-[11px] font-semibold uppercase tracking-[0.08em] text-faint";
const MUTED = "m-0 text-xs leading-relaxed text-muted-foreground";
const ENTRY = "provider-entry-card grid min-w-0 gap-3 border-t-0 border-b border-border-subtle p-0 pb-4 last:border-0 last:pb-0";
const PILL =
  "detail-meta-pill inline-flex min-h-[26px] max-w-full min-w-0 items-center gap-2 rounded-pill border border-border-subtle bg-secondary px-3 font-sans text-xs leading-none font-medium text-muted-foreground";
const CODE =
  "code-block connect-code m-0 max-w-full overflow-auto rounded-md border border-border-subtle bg-input p-3 font-mono text-xs leading-[1.6] whitespace-pre text-muted-foreground";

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
    <Card as="section" className={PANEL}>
      <div className={`${PANEL_HEAD} panel-head`}>
        <div className="min-w-0">
          <h2 className={SECTION_TITLE}>{t("connect.chooseAPI")}</h2>
        </div>
        <div className={`${TAG_ROW} panel-head-actions`}>
          <span className="badge inline-flex min-h-[26px] max-w-full items-center rounded-pill border border-border-subtle bg-secondary px-3 font-sans text-xs leading-none font-medium whitespace-nowrap text-muted-foreground">
            {origin}
          </span>
        </div>
      </div>
      <div className={PANEL_BODY}>
        <p className={`${MUTED} system-note`}>{t("connect.copyHint")}</p>
        <div className="provider-entry-grid grid grid-cols-1 gap-4">
          {examples.map((item) => (
            <article className={ENTRY} key={item.title}>
              <div className="min-w-0">
                <p className={`${UPPER_LABEL} eyebrow`}>{item.endpoint}</p>
                <h3 className="m-0 mt-1 text-sm font-semibold break-words text-foreground">{item.title}</h3>
              </div>
              <p className={`${MUTED} trace-subline`}>{item.detail}</p>
              <div className={`${TAG_ROW} detail-meta-strip`}>
                <span className={PILL}>
                  <span className="detail-meta-label font-sans text-[11px] tracking-[0.06em] uppercase text-faint">
                    {t("connect.baseURL")}
                  </span>
                  <strong className="mono min-w-0 font-mono text-sm font-semibold break-words text-foreground">{item.baseURL}</strong>
                </span>
              </div>
              <pre className={CODE}>{item.curl}</pre>
            </article>
          ))}
        </div>
      </div>
    </Card>
  );
}
