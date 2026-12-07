import React, { useState } from "react";
import { toast } from "sonner";
import { Button } from "../../components/ui/button";
import { Badge } from "../../components/ui/badge";
import { SegmentedControl, SegmentedControlItem } from "../../components/ui/segmented-control";
import { Panel } from "../../components/ui/surface";
import { useI18n } from "../../lib/i18n";
import { copyText } from "../../lib/clipboard";

/*
 * 接入 → 客户端.
 *
 * The panel used to render three full curl recipes at once, so the reader
 * scrolled past two they did not need to reach the one they did. Console 2.0
 * asks one question first - which protocol does your client speak - and shows
 * a single recipe with two copy buttons: the base URL and the request.
 *
 * The base URL is the origin the reader is already on, so a deployment behind
 * Caddy prints its own address rather than a hard-coded localhost.
 */
const baseOrigin = () => {
  if (typeof window === "undefined") {
    return "http://localhost:8080";
  }
  return window.location.origin;
};

const EXAMPLES = [
  {
    id: "chat",
    label: "Chat Completions",
    title: "connect.openaiTitle",
    baseURL: (origin) => `${origin}/v1`,
    endpoint: "/v1/chat/completions",
    detail: "connect.openaiDetail",
    curl: (origin) =>
      `curl ${origin}/v1/chat/completions \\\n  -H "Authorization: Bearer \${TRAJECTA_TOKEN}" \\\n  -H "Content-Type: application/json" \\\n  -d '{"model":"gpt-5","messages":[{"role":"user","content":"ping"}],"max_completion_tokens":64}'`,
  },
  {
    id: "responses",
    label: "Responses",
    title: "connect.responsesTitle",
    baseURL: (origin) => `${origin}/responses`,
    endpoint: "/responses",
    detail: "connect.responsesDetail",
    curl: (origin) =>
      `curl ${origin}/responses \\\n  -H "Authorization: Bearer \${TRAJECTA_TOKEN}" \\\n  -H "Content-Type: application/json" \\\n  -d '{"model":"gpt-5.1-codex","input":"ping"}'`,
  },
  {
    id: "messages",
    label: "Anthropic Messages",
    title: "connect.anthropicTitle",
    baseURL: (origin) => `${origin}/anthropic`,
    endpoint: "/anthropic/messages",
    detail: "connect.anthropicDetail",
    curl: (origin) =>
      `curl ${origin}/anthropic/messages \\\n  -H "Authorization: Bearer \${TRAJECTA_TOKEN}" \\\n  -H "Content-Type: application/json" \\\n  -d '{"model":"claude-sonnet-4-5","messages":[{"role":"user","content":[{"type":"text","text":"ping"}]}],"max_tokens":64}'`,
  },
];

export function ConnectPanel() {
  const { t } = useI18n();
  const [selected, setSelected] = useState("chat");
  const origin = baseOrigin();
  const active = EXAMPLES.find((item) => item.id === selected) || EXAMPLES[0];
  const baseURL = active.baseURL(origin);
  const curl = active.curl(origin);

  const copy = async (value) => {
    const ok = await copyText(value);
    if (ok) toast.success(t("common.copied"));
    else toast.error(t("common.copyFailed"));
  };

  return (
    <Panel
      header={
        <span className="flex items-center gap-2">
          {t("connect.chooseAPI")}
          <Badge>{origin}</Badge>
        </span>
      }
    >
      <div className="flex flex-col gap-4">
        <SegmentedControl value={selected} onValueChange={setSelected} aria-label={t("connect.chooseAPI")}>
          {EXAMPLES.map((item) => (
            <SegmentedControlItem key={item.id} value={item.id} active={selected === item.id}>
              {item.label}
            </SegmentedControlItem>
          ))}
        </SegmentedControl>

        <div className="flex flex-col gap-2">
          <div className="flex items-baseline justify-between gap-3">
            <div className="min-w-0">
              <p className="eyebrow">{active.endpoint}</p>
              <h3 className="text-base font-semibold text-foreground">{t(active.title)}</h3>
            </div>
          </div>
          <p className="text-sm text-muted-foreground">{t(active.detail)}</p>
        </div>

        <div className="flex flex-wrap items-center gap-2 rounded-md border border-border-subtle bg-input px-3 py-2">
          <span className="text-label font-semibold tracking-[0.08em] text-faint uppercase">{t("connect.baseURL")}</span>
          <code className="min-w-0 flex-1 truncate font-mono text-sm text-foreground">{baseURL}</code>
          <Button variant="ghost" size="sm" type="button" onClick={() => copy(baseURL)}>
            {t("common.copy")}
          </Button>
        </div>

        <div className="relative">
          <pre className="code-block connect-code overflow-x-auto p-3 pr-16 font-mono text-xs">{curl}</pre>
          <Button
            variant="default"
            size="sm"
            type="button"
            className="absolute top-2 right-2"
            onClick={() => copy(curl)}
          >
            {t("common.copy")}
          </Button>
        </div>

        <p className="system-note">{t("connect.copyHint")}</p>
      </div>
    </Panel>
  );
}