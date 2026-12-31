import { ExternalLink, Play, Send } from "lucide-react";
import { type FormEvent, useEffect, useMemo, useRef, useState } from "react";
import { Link } from "react-router-dom";
import { PageHeader } from "@/components/patterns/page-header";
import { Panel } from "@/components/patterns/panel";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Input, Label } from "@/components/ui/input";
import { Switch } from "@/components/ui/switch";
import { Textarea } from "@/components/ui/textarea";
import { useJSON } from "@/hooks/useJSON";
import { apiPaths, apiURL, UNAUTHORIZED_EVENT } from "@/lib/api";
import { type ModelSquare, modelSquareSchema } from "@/lib/api/schemas";
import { useI18n } from "@/lib/i18n";
import {
  createPlaygroundSSEAccumulator,
  extractPlaygroundText,
  finishPlaygroundSSE,
  PLAYGROUND_PROTOCOLS,
  type PlaygroundEnvelope,
  type PlaygroundMetadata,
  type PlaygroundProtocol,
  type PlaygroundSSEBlockResult,
  parsePlaygroundMaxTokens,
  pushPlaygroundSSEChunk,
} from "@/lib/playground";

const PROTOCOL_LABEL_KEYS: Record<PlaygroundProtocol, string> = {
  chat_completions: "playground.protocol.chat",
  responses: "playground.protocol.responses",
  anthropic_messages: "playground.protocol.anthropic",
};

const FIELD_LABEL = "mb-1 block font-sans text-xs font-medium text-muted-foreground";
const SELECT_CLASS =
  "h-8 w-full min-w-0 cursor-pointer rounded-md border border-border bg-secondary px-3 font-sans text-sm leading-[1.4] text-foreground outline-none transition-colors hover:border-border-strong focus:border-[color:var(--accent-solid)] focus:shadow-[0_0_0_3px_var(--accent-soft)]";
const META_ITEM = "grid min-w-0 gap-0.5 rounded-md border border-border-subtle bg-secondary/60 px-3 py-2";
const META_LABEL = "text-label font-semibold uppercase tracking-[0.08em] text-faint";
const META_VALUE = "min-w-0 text-sm font-medium break-words text-foreground";

/*
 * The Browser Playground (#13b): one form sends a synthesized request through
 * POST /api/playground/run, which forwards it through the in-process proxy
 * handler. The exchange is recorded like any data-plane call, so the page can
 * show the model output, the routing/timing metadata and a one-click link to
 * the trace detail page. Streaming responses are relayed as SSE; the proxy
 * appends one trailing `playground.meta` event carrying the finalized trace.
 */
export function PlaygroundPage() {
  const { t } = useI18n();
  const [protocol, setProtocol] = useState<PlaygroundProtocol>("chat_completions");
  const [model, setModel] = useState("");
  const [systemPrompt, setSystemPrompt] = useState("");
  const [userPrompt, setUserPrompt] = useState("");
  const [maxTokens, setMaxTokens] = useState("");
  const [stream, setStream] = useState(false);
  const [running, setRunning] = useState(false);
  const [error, setError] = useState("");
  const [output, setOutput] = useState("");
  const [metadata, setMetadata] = useState<PlaygroundMetadata | null>(null);
  const [streamed, setStreamed] = useState(false);
  const abortRef = useRef<AbortController | null>(null);
  const prefilledModelRef = useRef(false);

  const { data: modelSquare } = useJSON<ModelSquare>(apiURL(apiPaths.modelSquare, { scope: "enabled" }), [], {
    schema: modelSquareSchema,
  });
  const modelOptions = useMemo(() => (modelSquare?.items ?? []).map((item) => item.model), [modelSquare]);

  // Prefill the first available model once. An operator who clears the field
  // must be able to keep it empty and type another model; the old effect
  // re-ran on every render and immediately refilled the first option.
  useEffect(() => {
    if (prefilledModelRef.current || modelOptions.length === 0) {
      return;
    }
    prefilledModelRef.current = true;
    setModel((current) => (current.trim() ? current : (modelOptions[0] ?? "")));
  }, [modelOptions]);

  useEffect(() => {
    return () => abortRef.current?.abort();
  }, []);

  const handleSubmit = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    if (running || abortRef.current) {
      return;
    }
    const trimmedModel = model.trim();
    const trimmedUser = userPrompt.trim();
    if (!trimmedModel || !trimmedUser) {
      setError(t("playground.needPrompt"));
      return;
    }
    setRunning(true);
    setError("");
    setOutput("");
    setMetadata(null);
    setStreamed(false);
    const controller = new AbortController();
    abortRef.current = controller;
    try {
      const response = await fetch(apiPaths.playgroundRun, {
        method: "POST",
        credentials: "same-origin",
        signal: controller.signal,
        headers: {
          "Content-Type": "application/json",
          Accept: stream ? "text/event-stream" : "application/json",
        },
        body: JSON.stringify({
          protocol,
          model: trimmedModel,
          system_prompt: systemPrompt,
          user_prompt: trimmedUser,
          stream,
          max_tokens: parsePlaygroundMaxTokens(maxTokens),
        }),
      });
      if (response.status === 401 && typeof window !== "undefined" && typeof window.dispatchEvent === "function") {
        window.dispatchEvent(new CustomEvent(UNAUTHORIZED_EVENT));
      }
      if (!response.ok) {
        const payload = await response.json().catch(() => ({}));
        const nested = payload?.error;
        const message =
          typeof nested === "string" ? nested : typeof nested?.message === "string" ? nested.message : `HTTP ${response.status}`;
        throw new Error(message);
      }
      const contentType = response.headers.get("Content-Type") || "";
      if (contentType.includes("text/event-stream") && response.body) {
        const reader = response.body.getReader();
        const decoder = new TextDecoder();
        const accumulator = createPlaygroundSSEAccumulator();
        const consume = (parsed: PlaygroundSSEBlockResult) => {
          if (parsed.text) {
            setOutput((previous) => previous + parsed.text);
          }
          if (parsed.error) {
            setError(parsed.error);
          }
          if (parsed.metadata) {
            setMetadata((previous) => ({ ...previous, ...parsed.metadata }));
            setStreamed(true);
            const metaError =
              parsed.metadata.error ||
              parsed.metadata.trace_error ||
              (parsed.metadata.ok === false ? (parsed.metadata.status ? `HTTP ${parsed.metadata.status}` : t("playground.error")) : "");
            if (metaError) {
              setError(metaError);
            }
          }
        };
        while (true) {
          const { value, done } = await reader.read();
          if (done) {
            break;
          }
          for (const parsed of pushPlaygroundSSEChunk(accumulator, decoder.decode(value, { stream: true }), protocol)) {
            consume(parsed);
          }
        }
        for (const parsed of pushPlaygroundSSEChunk(accumulator, decoder.decode(), protocol)) {
          consume(parsed);
        }
        for (const parsed of finishPlaygroundSSE(accumulator, protocol)) {
          consume(parsed);
        }
        return;
      }
      const payload = (await response.json()) as PlaygroundEnvelope;
      setMetadata(payload);
      const payloadError =
        payload.error ||
        payload.trace_error ||
        (payload.ok === false ? (payload.status ? `HTTP ${payload.status}` : t("playground.error")) : "");
      if (payloadError) {
        setError(payloadError);
      }
      const text = extractPlaygroundText(payload.response, protocol);
      if (text) {
        setOutput(text);
      }
    } catch (cause) {
      if ((cause as Error)?.name === "AbortError") {
        return;
      }
      setError(cause instanceof Error ? cause.message : String(cause));
    } finally {
      setRunning(false);
      abortRef.current = null;
    }
  };

  const traceId = (metadata?.trace_id ?? "").trim();
  const usage = metadata?.usage;
  const masking = metadata?.secret_masking;
  const hasResult = Boolean(metadata || output || error || running);

  return (
    <div className="flex w-full flex-col gap-4 px-6 pb-12 pt-2 shell shell-list">
      <PageHeader
        title={t("playground.title")}
        actions={
          <Button asChild variant="ghost" size="sm">
            <Link to="/connect?tab=tokens">
              <ExternalLink className="size-3.5" aria-hidden="true" />
              {t("nav.access")}
            </Link>
          </Button>
        }
      />

      <p className="m-0 text-xs leading-relaxed text-muted-foreground">{t("playground.subtitle")}</p>

      <div className="grid min-w-0 gap-4 min-[1080px]:grid-cols-[minmax(0,1fr)_minmax(0,1fr)]">
        <Panel
          title={
            <h2 className="m-0 flex items-center gap-2 text-base font-semibold text-foreground">
              <Play className="size-4 text-brand" aria-hidden="true" />
              {t("playground.formTitle")}
            </h2>
          }
        >
          <form className="playground-form grid gap-4" data-testid="playground-form" onSubmit={handleSubmit}>
            <div className="grid gap-3 sm:grid-cols-2">
              <div className="min-w-0">
                <Label htmlFor="playground-protocol" className={FIELD_LABEL}>
                  {t("playground.protocol")}
                </Label>
                <select
                  id="playground-protocol"
                  data-testid="playground-protocol"
                  className={SELECT_CLASS}
                  value={protocol}
                  onChange={(event) => setProtocol(event.target.value as PlaygroundProtocol)}
                >
                  {PLAYGROUND_PROTOCOLS.map((value) => (
                    <option key={value} value={value}>
                      {t(PROTOCOL_LABEL_KEYS[value])}
                    </option>
                  ))}
                </select>
              </div>
              <div className="min-w-0">
                <Label htmlFor="playground-model" className={FIELD_LABEL}>
                  {t("playground.model")}
                </Label>
                <Input
                  id="playground-model"
                  data-testid="playground-model"
                  className="w-full"
                  list="playground-model-options"
                  placeholder={t("playground.modelPlaceholder")}
                  value={model}
                  onChange={(event) => setModel(event.target.value)}
                />
                <datalist id="playground-model-options">
                  {modelOptions.map((option) => (
                    <option key={option} value={option} />
                  ))}
                </datalist>
              </div>
            </div>
            {modelOptions.length > 0 ? <p className="m-0 text-xs text-muted-foreground">{t("playground.modelHint")}</p> : null}

            <div className="min-w-0">
              <Label htmlFor="playground-system-prompt" className={FIELD_LABEL}>
                {t("playground.systemPrompt")}
              </Label>
              <Textarea
                id="playground-system-prompt"
                data-testid="playground-system-prompt"
                rows={3}
                placeholder={t("playground.systemPromptPlaceholder")}
                value={systemPrompt}
                onChange={(event) => setSystemPrompt(event.target.value)}
              />
            </div>

            <div className="min-w-0">
              <Label htmlFor="playground-user-prompt" className={FIELD_LABEL}>
                {t("playground.userPrompt")}
              </Label>
              <Textarea
                id="playground-user-prompt"
                data-testid="playground-user-prompt"
                rows={5}
                placeholder={t("playground.userPromptPlaceholder")}
                value={userPrompt}
                onChange={(event) => setUserPrompt(event.target.value)}
              />
            </div>

            <div className="grid gap-3 sm:grid-cols-[minmax(0,1fr)_auto] sm:items-end">
              <div className="min-w-0">
                <Label htmlFor="playground-max-tokens" className={FIELD_LABEL}>
                  {t("playground.maxTokens")}
                </Label>
                <Input
                  id="playground-max-tokens"
                  data-testid="playground-max-tokens"
                  className="w-full"
                  inputMode="numeric"
                  placeholder={t("playground.maxTokensPlaceholder")}
                  value={maxTokens}
                  onChange={(event) => setMaxTokens(event.target.value)}
                />
              </div>
              <div className="flex min-h-8 items-center gap-2">
                <Switch id="playground-stream" data-testid="playground-stream" checked={stream} onCheckedChange={setStream} />
                <Label htmlFor="playground-stream" className="cursor-pointer">
                  {t("playground.stream")}
                </Label>
              </div>
            </div>

            <div className="flex flex-wrap items-center gap-2">
              <Button type="submit" variant="primary" data-testid="playground-run" disabled={running}>
                <Send className="size-3.5" aria-hidden="true" />
                {running ? t("playground.running") : t("playground.run")}
              </Button>
            </div>
          </form>
        </Panel>

        <Panel
          title={<h2 className="m-0 text-base font-semibold text-foreground">{t("playground.resultTitle")}</h2>}
          actions={streamed && !error ? <Badge variant="success">{t("playground.streamDone")}</Badge> : undefined}
        >
          <div className="grid gap-4">
            {!hasResult ? <p className="m-0 text-xs leading-relaxed text-muted-foreground">{t("playground.emptyResult")}</p> : null}

            {error ? (
              <div
                className="rounded-md border border-danger-border bg-danger-soft/40 px-3 py-2 text-xs leading-relaxed text-danger-strong"
                data-testid="playground-error"
                role="alert"
              >
                <strong className="mr-1 font-semibold">{t("playground.error")}:</strong>
                {error}
              </div>
            ) : null}

            {output || running ? (
              <div className="grid min-w-0 gap-1.5">
                <span className={META_LABEL}>{t("playground.output")}</span>
                <pre
                  className="playground-output m-0 max-h-[420px] min-h-20 overflow-auto rounded-md border border-border-subtle bg-input p-3 font-mono text-xs leading-[1.6] whitespace-pre-wrap break-words text-foreground"
                  data-testid="playground-output"
                >
                  {output || "…"}
                </pre>
              </div>
            ) : null}

            {metadata ? (
              <div className="grid gap-3" data-testid="playground-meta">
                <span className={META_LABEL}>{t("playground.metadata")}</span>
                <div className="grid gap-2 sm:grid-cols-2">
                  <div className={META_ITEM}>
                    <span className={META_LABEL}>{t("playground.traceId")}</span>
                    <code className={`${META_VALUE} font-mono text-xs`} data-testid="playground-trace-id">
                      {traceId || "—"}
                    </code>
                  </div>
                  <div className={META_ITEM}>
                    <span className={META_LABEL}>{t("playground.upstream")}</span>
                    <span className={`${META_VALUE} font-mono text-xs`}>{metadata.selected_upstream_id || "—"}</span>
                  </div>
                  <div className={META_ITEM}>
                    <span className={META_LABEL}>{t("playground.duration")}</span>
                    <span className={META_VALUE}>{t("playground.milliseconds", { value: metadata.duration_ms ?? 0 })}</span>
                  </div>
                  <div className={META_ITEM}>
                    <span className={META_LABEL}>{t("playground.ttft")}</span>
                    <span className={META_VALUE}>{t("playground.milliseconds", { value: metadata.ttft_ms ?? 0 })}</span>
                  </div>
                  <div className={`${META_ITEM} sm:col-span-2`}>
                    <span className={META_LABEL}>{t("playground.usage")}</span>
                    <span className={META_VALUE}>
                      {t("playground.usageValue", {
                        input: usage?.input_tokens ?? 0,
                        output: usage?.output_tokens ?? 0,
                        total: usage?.total_tokens ?? 0,
                      })}
                    </span>
                  </div>
                  <div className={`${META_ITEM} sm:col-span-2`}>
                    <span className={META_LABEL}>{t("playground.masking")}</span>
                    {masking?.triggered ? (
                      <div className="flex flex-wrap items-center gap-1.5">
                        <Badge variant="warning">{t("playground.maskingSummary", { count: masking.count })}</Badge>
                        {(masking.rules ?? []).map((rule) => (
                          <Badge key={`${rule.rule ?? ""}:${rule.vendor ?? ""}:${rule.kind ?? ""}`} variant="default">
                            {t("playground.maskingRule", {
                              rule: rule.rule || rule.vendor || rule.kind || "secret",
                              count: rule.count,
                            })}
                          </Badge>
                        ))}
                      </div>
                    ) : (
                      <span className="text-xs text-muted-foreground">{t("playground.maskingNone")}</span>
                    )}
                  </div>
                </div>

                <div className="flex flex-wrap items-center gap-2">
                  {traceId ? (
                    <Button asChild variant="primary" size="sm">
                      <Link to={`/traces/${encodeURIComponent(traceId)}`} data-testid="playground-trace-link">
                        <ExternalLink className="size-3.5" aria-hidden="true" />
                        {t("playground.viewTrace")}
                      </Link>
                    </Button>
                  ) : (
                    <span className="text-xs text-muted-foreground">{t("playground.noTrace")}</span>
                  )}
                  <Button asChild variant="ghost" size="sm">
                    <Link to="/traces">{t("playground.openTraces")}</Link>
                  </Button>
                </div>
              </div>
            ) : null}
          </div>
        </Panel>
      </div>
    </div>
  );
}
