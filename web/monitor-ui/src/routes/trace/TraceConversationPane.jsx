import React from "react";
import { Badge } from "../../components/ui/badge";
import { CollapsibleCard, CodeBlock, MessageContent } from "../../components/common/Display";
import { EmptyState } from "../../components/common/EmptyState";
import { Surface } from "../../components/ui/surface";
import { TraceConversation } from "../../components/monitor/TraceConversation";
import { buildToolMessageSummary, findDeclaredToolForCall, formatJSONValue } from "../../lib/traceTools";
import { useI18n } from "../../lib/i18n";

/*
 * The 会话 tab: the exchange as the agent's own message flow.
 *
 * The parsed Observation IR is the primary source, because it is the only one
 * with addresses a finding can link to. A trace recorded before the parser ran
 * has no IR, so the recorder's flat message list is the fallback - it still
 * answers "what was said", it just has no step to land on.
 *
 * The fallback is a separate component rather than a branch inside the
 * conversation so the two models stay distinguishable: one is a timeline of
 * nodes, the other is a list of messages, and only the first can be linked to.
 */

function hasConversation(detail) {
  return Boolean(
    detail?.messages?.length ||
      detail?.ai_content ||
      detail?.ai_reasoning ||
      detail?.ai_blocks?.length ||
      detail?.tool_calls?.length,
  );
}

function toolCallAnchor(callID = "") {
  return `call-${anchorToken(callID)}`;
}

function toolOutputAnchor(callID = "") {
  return `output-${anchorToken(callID)}`;
}

function anchorToken(value = "") {
  return encodeURIComponent(String(value || "").trim()).replaceAll("%", "_");
}

function ToolCallView({ call, match = null }) {
  const { t } = useI18n();
  const callID = call.id || "";
  return (
    <div id={callID ? toolCallAnchor(callID) : undefined} className="flex min-w-0 flex-col gap-2 rounded-md border border-border-subtle bg-secondary/40 p-2.5">
      <div className="flex flex-wrap items-center gap-2">
        <span className="text-xs font-semibold text-foreground">{call.function?.name || t("traceDetail.toolLabel")}</span>
        {match?.name ? <Badge tone="accent">{t("traceDetail.declared")}</Badge> : null}
      </div>
      {callID ? (
        <div className="flex flex-wrap items-center gap-2 text-label text-faint">
          <span className="font-mono">{t("traceDetail.callID", { id: callID })}</span>
          <a className="text-brand underline-offset-2 hover:underline" href={`#${toolOutputAnchor(callID)}`}>
            {t("traceDetail.output")}
          </a>
        </div>
      ) : null}
      <CodeBlock value={formatJSONValue(call.function?.arguments)} />
    </div>
  );
}

function BlockView({ block }) {
  return (
    <div className="flex min-w-0 flex-col gap-1.5 rounded-md border border-border-subtle bg-secondary/40 p-2.5">
      <span className="text-xs font-semibold text-foreground">{block.title || block.kind}</span>
      <CodeBlock value={block.text || block.meta || ""} />
    </div>
  );
}

function MessageCard({ message, renderMarkdown, declaredTools = [] }) {
  const { t } = useI18n();
  const isCollapsible = message.message_type === "tool_use" || message.message_type === "tool_result";
  const toolSummary = buildToolMessageSummary(message, declaredTools);
  const callID = message.tool_call_id || "";
  const outputAnchor = callID ? toolOutputAnchor(callID) : "";
  const body = (
    <article
      id={outputAnchor || undefined}
      className="flex min-w-0 flex-col gap-2 rounded-md border border-border-subtle bg-card p-3"
      data-role={message.role}
    >
      <div className="flex flex-wrap items-center gap-2 text-label text-faint">
        <Badge tone={message.role === "assistant" ? "accent" : "default"}>{message.role}</Badge>
        <span>{message.message_type || "message"}</span>
        {callID ? (
          <>
            <span className="font-mono">{t("traceDetail.callID", { id: callID })}</span>
            <a className="text-brand underline-offset-2 hover:underline" href={`#${toolCallAnchor(callID)}`}>
              {t("traceDetail.callLink")}
            </a>
          </>
        ) : null}
      </div>
      {toolSummary ? <div className="text-xs text-muted-foreground">{toolSummary}</div> : null}
      {message.content ? (
        <MessageContent value={message.content} format={message.content_format} renderMarkdown={renderMarkdown} className="text-sm leading-relaxed" />
      ) : null}
      {message.tool_calls?.length
        ? message.tool_calls.map((call) => (
            <ToolCallView key={call.id || call.function?.name} call={call} match={findDeclaredToolForCall(call, declaredTools)} />
          ))
        : null}
      {message.blocks?.length
        ? message.blocks.map((block, index) => <BlockView key={`${block.kind}-${index}`} block={block} />)
        : null}
      {!message.content && !message.tool_calls?.length && !message.blocks?.length ? (
        <div className="text-xs text-faint">{t("traceDetail.noStructuredPayload")}</div>
      ) : null}
    </article>
  );

  if (!isCollapsible) {
    return body;
  }
  return (
    <CollapsibleCard
      title={`${message.role} / ${message.message_type}`}
      subtitle={toolSummary || message.name || message.tool_call_id || ""}
      defaultOpen={false}
      bodyClassName="px-4 pt-0 pb-4"
    >
      {body}
    </CollapsibleCard>
  );
}

function extractHTTPBody(value = "") {
  if (!value) {
    return "";
  }
  const separator = value.includes("\r\n\r\n") ? "\r\n\r\n" : "\n\n";
  const index = value.indexOf(separator);
  if (index === -1) {
    return value;
  }
  return value.slice(index + separator.length);
}

function formatBodyForDisplay(value = "", t) {
  const trimmed = String(value || "").trim();
  if (!trimmed) {
    return t("traceDetail.emptyBody");
  }
  try {
    return JSON.stringify(JSON.parse(trimmed), null, 2);
  } catch {
    return trimmed;
  }
}

function PayloadSummary({ raw }) {
  const { t } = useI18n();
  const requestBody = extractHTTPBody(raw?.request_protocol || "");
  const responseBody = extractHTTPBody(raw?.response_protocol || "");
  return (
    <div className="grid min-w-0 gap-3 md:grid-cols-2">
      <section className="flex min-w-0 flex-col gap-1.5">
        <div className="text-label font-semibold tracking-[0.08em] text-faint uppercase">{t("traceDetail.requestBody")}</div>
        <CodeBlock value={formatBodyForDisplay(requestBody, t)} />
      </section>
      <section className="flex min-w-0 flex-col gap-1.5">
        <div className="text-label font-semibold tracking-[0.08em] text-faint uppercase">{t("traceDetail.responseBody")}</div>
        <CodeBlock value={formatBodyForDisplay(responseBody, t)} />
      </section>
    </div>
  );
}

function TraceMessagesFallback({ detail, raw, renderMarkdown, onRenderMarkdownChange, declaredTools }) {
  const { t } = useI18n();
  return (
    <Surface as="section" className="flex min-w-0 flex-col">
      <header className="flex shrink-0 flex-wrap items-center justify-between gap-3 border-b border-border-subtle px-4 py-2.5">
        <h2 className="text-sm font-semibold text-foreground">
          {hasConversation(detail) ? t("traceDetail.requestAndResponse") : t("traceDetail.requestResponseBody")}
        </h2>
        <label className="flex cursor-pointer items-center gap-2 text-xs text-muted-foreground">
          <input
            type="checkbox"
            className="accent-[var(--accent-solid)]"
            checked={renderMarkdown}
            onChange={(event) => onRenderMarkdownChange(event.target.checked)}
          />
          {t("traceDetail.renderMarkdown")}
        </label>
      </header>
      <div className="flex min-w-0 flex-col gap-3 p-4">
        {hasConversation(detail) ? (
          <>
            <div className="flex min-w-0 flex-col gap-3">
              {(detail.messages || []).map((message, index) => (
                <MessageCard
                  key={`${message.role}-${index}`}
                  message={message}
                  renderMarkdown={renderMarkdown}
                  declaredTools={declaredTools}
                />
              ))}
            </div>
            {detail.ai_reasoning ? (
              <CollapsibleCard title={t("traceDetail.reasoning")} subtitle={t("traceDetail.assistantReasoning")} defaultOpen={false}>
                <CodeBlock value={detail.ai_reasoning} />
              </CollapsibleCard>
            ) : null}
            {detail.ai_content ? (
              <article className="flex min-w-0 flex-col gap-2 rounded-md border border-border-subtle bg-card p-3">
                <div className="flex flex-wrap items-center gap-2 text-label text-faint">
                  <Badge tone="accent">assistant</Badge>
                  <span>{t("traceDetail.finalOutput")}</span>
                </div>
                <MessageContent value={detail.ai_content} format="markdown" renderMarkdown={renderMarkdown} className="text-sm leading-relaxed" />
              </article>
            ) : null}
            {detail.tool_calls?.length ? (
              <CollapsibleCard
                title={t("traceDetail.toolCalls")}
                subtitle={t("traceDetail.callCount", { count: detail.tool_calls.length })}
                defaultOpen={false}
              >
                {detail.tool_calls.map((call) => (
                  <ToolCallView key={call.id || call.function?.name} call={call} match={findDeclaredToolForCall(call, declaredTools)} />
                ))}
              </CollapsibleCard>
            ) : null}
            {detail.ai_blocks?.length ? (
              <CollapsibleCard
                title={t("traceDetail.outputBlocks")}
                subtitle={t("traceDetail.blockCount", { count: detail.ai_blocks.length })}
                defaultOpen={false}
              >
                {detail.ai_blocks.map((block, index) => (
                  <BlockView key={`${block.kind}-${index}`} block={block} />
                ))}
              </CollapsibleCard>
            ) : null}
          </>
        ) : (
          <PayloadSummary raw={raw} />
        )}
      </div>
    </Surface>
  );
}

export function TraceConversationPane({
  observation,
  anchor,
  highlight,
  highlightAnchors,
  renderMarkdown,
  onRenderMarkdownChange,
  onSelectAnchor,
  detail,
  raw,
  declaredTools,
}) {
  const { t } = useI18n();
  // While the observation is in flight the recorded messages would flash and
  // then be replaced by the parsed steps, which reads as a jump on a long
  // conversation.
  const fallback =
    observation.loading && !observation.data ? (
      <EmptyState title={t("traceDetail.loading")} detail={t("conversation.loadingObservation")} />
    ) : (
      <TraceMessagesFallback
        detail={detail}
        raw={raw}
        renderMarkdown={renderMarkdown}
        onRenderMarkdownChange={onRenderMarkdownChange}
        declaredTools={declaredTools}
      />
    );

  return (
    <TraceConversation
      observation={observation.data}
      anchor={anchor}
      highlight={highlight}
      highlightAnchors={highlightAnchors}
      renderMarkdown={renderMarkdown}
      onRenderMarkdownChange={onRenderMarkdownChange}
      onSelectAnchor={onSelectAnchor}
      fallback={fallback}
    />
  );
}
