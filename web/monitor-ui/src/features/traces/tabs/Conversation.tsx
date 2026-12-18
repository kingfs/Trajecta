import { useMemo, useState } from "react";
import { useSearchParams } from "react-router-dom";
import { InlineTag } from "@/components/patterns/badges";
import { CollapsibleCard, MessageContent } from "@/components/patterns/display";
import { EmptyState } from "@/components/patterns/empty-state";
import { Panel } from "@/components/patterns/panel";
import { SkeletonText } from "@/components/patterns/skeleton";
import { Button } from "@/components/ui/button";
import { useJSON } from "@/hooks/useJSON";
import { apiPaths } from "@/lib/api";
import type { TraceDetail } from "@/lib/api/schemas";
import { useI18n } from "@/lib/i18n";
import { AuditFold } from "../AuditFold";
import { TraceConversation } from "../TraceConversation";
import type { TraceTabProps } from "../TraceDetailPage";

/*
 * The conversation tab (Task 3.1 skeleton; content lands in Task 3.3).
 *
 * The observation is the tab's own read: the shell already has the trace
 * detail, so this panel only asks for the parsed step model. The recorded
 * messages are the fallback when a trace has no parse yet - the same rule the
 * legacy page had - so the main view is never an empty panel when the cassette
 * itself carries a conversation.
 *
 * Tools, resources and audit are folded away below the conversation rather
 * than competing with it for the first screen. Their detailed surfaces are
 * Tasks 3.3 and 3.6; this skeleton shows the counts and the one-line facts so a
 * reader can tell whether there is anything to open.
 */

type ObservationNode = {
  id?: string;
  path?: string;
  role?: string;
  normalized_type?: string;
  provider_type?: string;
  text_preview?: string;
  raw?: unknown;
  children?: ObservationNode[];
};

type TraceObservation = {
  nodes?: ObservationNode[];
};

type TraceAudit = NonNullable<TraceDetail["audit"]>;
type TraceResourcePayload = { items: Array<{ kind: string; value: string; count: number }> };
type RequestTool = NonNullable<TraceDetail["tools"]>[number];

export default function ConversationTab({ traceID, detail, onReanalyze }: TraceTabProps) {
  const { t } = useI18n();
  const [searchParams, setSearchParams] = useSearchParams();
  const [renderMarkdown, setRenderMarkdown] = useState(true);

  // Anchors and highlights stay URL state, because a finding or a resource
  // link opens the conversation at a step and that position is shareable.
  const anchor = searchParams.get("node") || "";
  const highlight = searchParams.get("hl") || "";
  const observation = useJSON<TraceObservation>(traceID ? apiPaths.traceObservation(traceID) : null, [traceID]);

  const selectAnchor = (value: string) => {
    const next = new URLSearchParams(searchParams);
    if (value) {
      next.set("node", value);
    } else {
      next.delete("node");
    }
    next.delete("hl");
    setSearchParams(next, { replace: true });
  };

  const fallback = useMemo(
    () => (hasRecordedConversation(detail) ? <RecordedMessages detail={detail} renderMarkdown={renderMarkdown} /> : null),
    [detail, renderMarkdown],
  );

  const tools = detail?.tools ?? [];
  const audit = detail?.audit;

  return (
    <div className="flex flex-col gap-4">
      <TraceConversation
        observation={observation.data}
        anchor={anchor}
        highlight={highlight}
        renderMarkdown={renderMarkdown}
        onRenderMarkdownChange={setRenderMarkdown}
        onSelectAnchor={selectAnchor}
        fallback={
          fallback ?? (
            <EmptyState
              title={observation.loading ? t("traceDetail.loading") : t("traceDetail.noProtocolObservation")}
              detail={observation.loading ? t("conversation.loadingObservation") : t("traceDetail.noProtocolObservationDetail")}
              action={
                observation.loading || !onReanalyze ? undefined : (
                  <Button variant="primary" className="min-h-11" onClick={onReanalyze}>
                    {t("traceDetail.reanalyze")}
                  </Button>
                )
              }
            />
          )
        }
      />

      <div className="grid gap-3">
        <CollapsibleCard title={t("traceDetail.tabTools")} subtitle={t("traceDetail.toolsCount", { count: tools.length })}>
          <ToolsFold tools={tools} />
        </CollapsibleCard>
        <ResourceFold traceID={traceID} count={detail?.resources ?? 0} />
        <CollapsibleCard title={t("nav.audit")} subtitle={t("audit.totalFindings", { count: audit?.findings ?? 0 })}>
          <AuditFold audit={audit} />
        </CollapsibleCard>
      </div>
    </div>
  );
}

function hasRecordedConversation(detail: TraceDetail | null): boolean {
  if (!detail) {
    return false;
  }
  return Boolean(
    detail.messages?.length || detail.ai_content || detail.ai_reasoning || detail.ai_blocks?.length || detail.tool_calls?.length,
  );
}

/*
 * The recorded messages, shown while the trace has no parsed observation.
 *
 * Deliberately plain: this is the fallback the legacy page also kept, and Task
 * 3.3 replaces it with the step model. It still renders the assistant's final
 * output, because a trace whose parse failed is exactly when the raw
 * conversation matters most.
 */
function RecordedMessages({ detail, renderMarkdown }: { detail: TraceDetail | null; renderMarkdown: boolean }) {
  const { t } = useI18n();
  const messages = detail?.messages ?? [];
  return (
    <Panel title={t("traceDetail.requestAndResponse")}>
      <div className="flex flex-col gap-3.5">
        {messages.map((message, index) => (
          <article
            // biome-ignore lint/suspicious/noArrayIndexKey: two recorded messages can share a role
            key={`${message.role}-${index}`}
            className="rounded-lg border border-border-subtle bg-secondary px-4 py-3"
          >
            <div className="mb-2 flex flex-wrap items-center gap-2">
              <InlineTag>{message.role}</InlineTag>
              {message.name ? <InlineTag tone="gold">{message.name}</InlineTag> : null}
              {message.is_error ? <InlineTag tone="danger">{t("common.errorTitle")}</InlineTag> : null}
            </div>
            <MessageContent
              value={message.content}
              format={message.content_format}
              renderMarkdown={renderMarkdown}
              className="text-sm leading-relaxed whitespace-pre-wrap break-words"
            />
          </article>
        ))}
        {detail?.ai_content ? (
          <article className="rounded-lg border border-border-subtle bg-info-soft px-4 py-3">
            <div className="mb-2 flex flex-wrap items-center gap-2">
              <InlineTag tone="assistant">assistant</InlineTag>
            </div>
            <MessageContent
              value={detail.ai_content}
              format="markdown"
              renderMarkdown={renderMarkdown}
              className="text-sm leading-relaxed whitespace-pre-wrap break-words"
            />
          </article>
        ) : null}
      </div>
    </Panel>
  );
}

function ToolsFold({ tools }: { tools: readonly RequestTool[] }) {
  const { t } = useI18n();
  if (tools.length === 0) {
    return <EmptyState compact title={t("steps.noTools")} />;
  }
  return (
    <div className="flex flex-wrap gap-2">
      {tools.map((tool, index) => {
        const name = tool.name || tool.function?.name || `tool ${index + 1}`;
        return (
          // biome-ignore lint/suspicious/noArrayIndexKey: a declared tool has no stable id in the payload
          <span key={`${name}-${index}`} className="flex min-w-0 flex-col gap-1 rounded-md border border-border-subtle px-2.5 py-1.5">
            <InlineTag tone="tool">{name}</InlineTag>
            {tool.description ? (
              <span className="line-clamp-2 max-w-72 text-xs leading-relaxed text-muted-foreground">{tool.description}</span>
            ) : null}
          </span>
        );
      })}
    </div>
  );
}

/*
 * Resources are fetched only when the fold opens: the trace detail carries the
 * count, not the tree, and a reader who never opens it should not pay for the
 * walk. `<details>` keeps the fold keyboard-accessible without a new pattern.
 */
function ResourceFold({ traceID, count }: { traceID: string; count: number }) {
  const { t } = useI18n();
  const [open, setOpen] = useState(false);
  const resources = useJSON<TraceResourcePayload>(open && traceID ? apiPaths.traceResources(traceID) : null, [traceID]);
  return (
    <details
      data-slot="resource-fold"
      className="rounded-lg border border-border-subtle bg-card"
      onToggle={(event) => setOpen((event.currentTarget as HTMLDetailsElement).open)}
    >
      <summary className="flex cursor-pointer list-none items-center justify-between gap-3 px-4 py-3 [&::-webkit-details-marker]:hidden">
        <span className="flex min-w-0 items-center gap-2">
          <strong className="text-sm font-semibold text-foreground">{t("resources.tab")}</strong>
          <span className="text-xs text-muted-foreground">{count}</span>
        </span>
        <span className="text-xs text-faint">{t("common.show")}</span>
      </summary>
      <div className="border-t border-border-subtle p-4">
        {resources.loading && !resources.data ? <SkeletonText lines={3} /> : null}
        {resources.error ? <EmptyState compact title={t("traceDetail.loadError")} detail={resources.error} tone="danger" /> : null}
        {resources.data && resources.data.items.length > 0 ? (
          <ul className="m-0 flex list-none flex-col gap-1.5 p-0">
            {resources.data.items.slice(0, 500).map((item) => (
              <li key={`${item.kind}-${item.value}`} className="[content-visibility:auto] flex min-w-0 items-center gap-2">
                <InlineTag tone="gold">{item.kind}</InlineTag>
                <span className="truncate font-mono text-xs text-muted-foreground" title={item.value}>
                  {item.value}
                </span>
                {item.count > 1 ? <span className="text-xs tabular-nums text-faint">×{item.count}</span> : null}
              </li>
            ))}
          </ul>
        ) : null}
        {resources.data && resources.data.items.length === 0 ? <EmptyState compact title={t("resources.noResources")} /> : null}
      </div>
    </details>
  );
}
