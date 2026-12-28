import { ChevronDown, ChevronUp, X } from "lucide-react";
import type { KeyboardEvent as ReactKeyboardEvent, ReactNode } from "react";
import { useEffect, useId, useMemo, useRef, useState } from "react";
import {
  buildConversationSteps,
  conversationStats,
  conversationText,
  distinctParts,
  findConversationTarget,
  kindLabel,
  parseConversationAnchor,
  stepHaystack,
  toolArgumentsOf,
  toolNameOf,
  toolOutputOf,
} from "../../lib/conversation";
import { useI18n } from "../../lib/i18n";
import { cn } from "../../lib/utils";
import { InlineTag } from "../patterns/badges";
import { MessageContent } from "../patterns/display";
import { EmptyState } from "../patterns/empty-state";
import { Button } from "../ui/button";
import { Card } from "../ui/card";
import { Input } from "../ui/input";

/*
 * The 会话 tab.
 *
 * It renders the trace as a conversation - one card per step of the Observation
 * IR, in payload order - instead of as the flat list of extracted messages it
 * used to be. The reason is the audit findings: a finding names a node
 * (`trace#…​#node#node_1bf9…#path#$.input[159]`), and only the IR has addresses
 * a link can land on, so the conversation is built from it and every card
 * carries the node it came from.
 *
 * The shape follows what makes a long trajectory readable: a chronology with a
 * failure marker you can see while scrolling, long text collapsed behind an
 * informative preview rather than a wall, a tool call and its result in one
 * card, and no chrome around the content.
 */

type Translate = (key: string, values?: Record<string, unknown>) => string;

// The conversation normally lands on the latest user turn with that step
// expanded. A huge turn is the one case where that automatic expansion would
// put megabytes of text into the DOM before the reader asked for it; keep the
// clamp and let the existing Show control open it.
const MESSAGE_AUTO_OPEN_TEXT_LIMIT = 16000;

/*
 * One node of the Observation IR, as `GET /api/traces/{id}/observation`
 * serialises it (`internal/monitor.observationNodeView`). `raw` is the parser's
 * own JSON for the value, already decoded by the API.
 */
type ObservationNode = {
  id?: string;
  parent_id?: string;
  provider_type?: string;
  normalized_type?: string;
  role?: string;
  path?: string;
  index?: number;
  depth?: number;
  text_preview?: string;
  raw?: unknown;
  children?: ObservationNode[];
};

/** The observation read the tab is handed; only its flat `nodes` are drawn. */
type TraceObservation = {
  nodes?: ObservationNode[];
};

/*
 * The conversation model `lib/conversation` builds. That module is still
 * untyped, so these mirror the objects its builders return: a part of a step, a
 * tool call that arrived inside a message, the result that answered it, and the
 * step that carries them.
 */
type ConversationPart = {
  id: string;
  parentID: string;
  path: string;
  kind: string;
  role: string;
  providerType: string;
  text: string;
  raw: unknown;
  failed: boolean;
};

type ConversationCallEntry = ConversationPart & {
  parts: ConversationPart[];
  results: ConversationResultEntry[];
};

type ConversationResultEntry = ConversationPart & {
  isResultUnit: true;
  parts: ConversationPart[];
  results: ConversationResultEntry[];
};

type ConversationStepData = ConversationPart & {
  index: number;
  parts: ConversationPart[];
  calls: ConversationCallEntry[];
  results: ConversationResultEntry[];
};

type ConversationWorkSegment = {
  type: "work";
  key: string;
  steps: ConversationStepData[];
};

type ConversationStepSegment = {
  type: "step";
  key: string;
  step: ConversationStepData;
};

type ConversationSegment = ConversationWorkSegment | ConversationStepSegment;

type ConversationStats = {
  steps: number;
  toolCalls: number;
  toolResults: number;
  reasoning: number;
  failed: number;
  truncated: number;
};

/** One tick of the navigation rail: where an input turn sits in the list. */
type RailTick = {
  key: string;
  ordinal: number;
  percent: number;
  preview: string;
};

/** One mark of the finder, as a position on the rail. */
type FindTick = {
  index: number;
  percent: number;
};

const CALL_KINDS = new Set(["tool_call", "server_tool_call", "code"]);
const RESULT_KINDS = new Set(["tool_result", "server_tool_result", "code_result"]);
const PLAIN_KINDS = new Set(["instruction", "message", "text", "refusal", "safety", "error", "citation"]);
const WORK_KINDS = new Set([...CALL_KINDS, ...RESULT_KINDS, "reasoning"]);
// A short tool call belongs inline with the messages; only a long run is worth
// hiding. This keeps a normal six-step trace exactly as it was and folds the
// 100-step runs that make a real agent transcript unreadable.
const WORKLOG_MIN_STEPS = 12;

/*
 * The new visual system, written as utilities so the conversation keeps its
 * shape once the legacy sheet is gone. Every legacy class token stays on its
 * element after the utilities: the smoke suite queries `.conversation-rail`,
 * `.conversation-index`, `.conversation-result` and the finder count, and the
 * trace page still addresses the panel by class.
 *
 * The reused strings are the surfaces that appear in several places - a
 * metadata row, a nested call/result card, the preformatted body - so the same
 * box is not written twice with two different paddings.
 */
const PANEL_UTIL = "flex flex-col gap-4 rounded-xl p-5 shadow-[var(--shadow-xs)]";
const META_ROW = "flex min-w-0 flex-wrap items-center gap-2";
const SUB_CARD = "flex flex-col gap-1 rounded-md border bg-secondary p-2 scroll-mt-[5.5rem]";
const PRE_UTIL =
  "m-0 max-h-[42vh] overflow-auto rounded-md bg-secondary p-2 font-mono text-xs leading-[1.55] whitespace-pre-wrap text-foreground [overflow-wrap:anywhere]";
const EMPTY_UTIL = "m-0 text-xs italic text-faint";
const ANCHOR_UTIL = "block h-0 scroll-mt-[5.5rem]";
const MUTED_LABEL = "text-xs text-faint";
const TAG_ROW = "flex flex-wrap items-center gap-1.5";

function isWorkStep(step: ConversationStepData) {
  return WORK_KINDS.has(step.kind);
}

/*
 * One input turn is a message the reader wrote, the agent's reasoning and tool
 * loop, then the answer. The old list rendered every reasoning and tool step as
 * a peer card; on a 1,107-step agent trace that is 21k DOM nodes and a 410k-pixel
 * page before the reader has asked for any of it. Keep the conversation turning
 * on messages and fold each contiguous run of work behind one disclosure.
 */
function buildConversationSegments(steps: ConversationStepData[]): ConversationSegment[] {
  const segments: ConversationSegment[] = [];
  // A six-step trace keeps every step inline; a trace this long is already a
  // worklog by nature, so even short reasoning/tool runs fold into the run
  // around them.
  const threshold = steps.length >= 200 ? 4 : WORKLOG_MIN_STEPS;
  let work: ConversationStepData[] | null = null;
  const flush = () => {
    if (!work?.length) {
      return;
    }
    if (work.length >= threshold) {
      segments.push({ type: "work", key: `work-${stepKey(work[0])}`, steps: work });
    } else {
      for (const step of work) {
        segments.push({ type: "step", key: stepKey(step), step });
      }
    }
    work = null;
  };
  for (const step of steps) {
    if (isWorkStep(step)) {
      work = work || [];
      work.push(step);
      continue;
    }
    flush();
    segments.push({ type: "step", key: stepKey(step), step });
  }
  flush();
  return segments;
}

/*
 * The steps the navigation rail marks, and the one the conversation lands on by
 * default: a turn the caller opened. A tool call or its result is part of a
 * turn, not a new one, so it gets no tick.
 */
const INPUT_ROLES = new Set(["user", "human"]);

function isInputStep(step: ConversationStepData) {
  return INPUT_ROLES.has(String(step.role || "").toLowerCase()) || step.kind === "instruction";
}

function stepKey(step: ConversationStepData | undefined) {
  if (!step) {
    return "";
  }
  return step.id || `${step.path}-${step.index}`;
}

function kindTone(kind: string) {
  if (RESULT_KINDS.has(kind)) {
    return "tool";
  }
  if (CALL_KINDS.has(kind)) {
    return "tool";
  }
  if (kind === "reasoning") {
    return "reasoning";
  }
  if (kind === "error" || kind === "refusal") {
    return "danger";
  }
  return "default";
}

/** The author of a step, not its outcome: a human turn and a model turn read
 *  as different lanes, while `tool` steps keep the kind hue above. */
function roleTone(role: string) {
  const value = role.toLowerCase();
  if (value === "user" || value === "human") return "user";
  if (value.includes("assistant") || value === "model" || value === "agent") return "assistant";
  return "default";
}

function stepTitle(step: ConversationStepData) {
  if (CALL_KINDS.has(step.kind)) {
    return toolNameOf(step) || toolArgumentsOf(step);
  }
  if (RESULT_KINDS.has(step.kind)) {
    return toolOutputOf(step).text;
  }
  return step.text;
}

/**
 * The parser's `raw` payload as a member map. Anything that is not an object -
 * including the `null` a node without a payload carries - reads as empty.
 */
function rawRecord(value: unknown): Record<string, unknown> {
  return value !== null && typeof value === "object" ? (value as Record<string, unknown>) : {};
}

function resultFailed(result: ConversationPart | null | undefined) {
  const raw = rawRecord(result?.raw);
  const status = String(raw.status || "").toLowerCase();
  if (raw.is_error === true) {
    return true;
  }
  const exit = raw.exit_code;
  if (exit !== undefined && exit !== null && Number(exit) !== 0) {
    return true;
  }
  return ["error", "failed", "failure", "fail", "timeout", "cancelled", "canceled", "aborted", "killed"].includes(status);
}

function previewText(text = "") {
  const source = String(text);
  // A rail tick is at most 160 characters; do not run the newline regex over a
  // multi-megabyte message just to produce it.
  const flat = (source.length > 400 ? source.slice(0, 400) : source).replace(/\s*\n+\s*/g, " ⏎ ");
  return flat.length > 160 ? `${flat.slice(0, 160)}…` : flat;
}

type TextBlockProps = {
  bodyID?: string;
  text: string;
  format: "text" | "markdown";
  renderMarkdown: boolean;
  open: boolean;
  onToggle: () => void;
  highlight?: string;
  find?: string;
  t: Translate;
};

function TextBlock({ bodyID, text, format, renderMarkdown, open, onToggle, highlight = "", find = "", t }: TextBlockProps) {
  const long = text.length > 900 || text.split(/\r\n|\r|\n/).length > 12;
  return (
    <div className="min-w-0 conversation-block" id={bodyID}>
      <MessageContent
        value={text}
        format={format}
        renderMarkdown={renderMarkdown}
        className="text-sm leading-relaxed text-foreground conversation-text"
        collapsedLines={12}
        forceExpanded={open}
        highlight={highlight}
        find={find}
      />
      {long ? (
        <button
          type="button"
          className="mt-1 inline-flex cursor-pointer items-center gap-1 border-0 bg-transparent p-0 text-xs font-medium text-brand hover:text-brand-hover conversation-more"
          onClick={onToggle}
        >
          {open ? t("common.hide") : t("common.show")}
          <span className={`${MUTED_LABEL} conversation-dim`}> · {t("conversation.chars", { count: text.length })}</span>
        </button>
      ) : null}
    </div>
  );
}

type ConversationResultProps = {
  result: ConversationResultEntry;
  open: boolean;
  onToggle: () => void;
  /**
   * The call site still passes the markdown switch, but a result is always
   * rendered as plain text, so it is not read here. It stays in the props so
   * the caller does not have to change.
   */
  renderMarkdown?: boolean;
  highlight?: string;
  find?: string;
  t: Translate;
};

function ConversationResult({ result, open, onToggle, highlight = "", find = "", t }: ConversationResultProps) {
  const failed = resultFailed(result);
  const { text, structured } = toolOutputOf(result);
  const raw = rawRecord(result.raw);
  const exit = raw.exit_code;
  return (
    <div
      className={cn(SUB_CARD, failed ? "border-danger" : "border-border-subtle", "conversation-result")}
      data-failed={failed ? "true" : "false"}
    >
      {/* The result is its own node, so it keeps its own anchor inside the card
          it was merged into. */}
      <span className={`${ANCHOR_UTIL} conversation-anchor`} id={result.id} aria-hidden="true" />
      <div className={`${META_ROW} conversation-result-head`}>
        <span className={`${MUTED_LABEL} font-mono conversation-dim mono`}>{t("conversation.result")}</span>
        {raw.status ? (
          <InlineTag title={undefined} tone={failed ? "danger" : "default"}>
            {String(raw.status)}
          </InlineTag>
        ) : null}
        {exit !== undefined && exit !== null ? (
          <InlineTag title={undefined} tone={Number(exit) === 0 ? "green" : "danger"}>
            exit {String(exit)}
          </InlineTag>
        ) : null}
        {failed ? (
          <InlineTag title={undefined} tone="danger">
            {t("conversation.failed")}
          </InlineTag>
        ) : null}
        <span className={`${MUTED_LABEL} font-mono conversation-dim mono`}>{result.path}</span>
      </div>
      {text ? (
        structured ? (
          <pre className={`${PRE_UTIL} conversation-pre`}>{text}</pre>
        ) : (
          <TextBlock
            text={text}
            format="text"
            renderMarkdown={false}
            open={open}
            onToggle={onToggle}
            highlight={highlight}
            find={find}
            t={t}
          />
        )
      ) : (
        <p className={`${EMPTY_UTIL} conversation-empty`}>{t("conversation.noContent")}</p>
      )}
    </div>
  );
}

type ConversationCallProps = {
  call: ConversationCallEntry;
  open: boolean;
  onToggle: (key: string) => void;
  renderMarkdown: boolean;
  highlight?: string;
  find?: string;
  t: Translate;
};

// A tool call that arrived inside a message - every OpenAI chat trace records
// one this way - drawn as the action it is: what ran, with what arguments, and
// the result that came back.
function ConversationCall({ call, open, onToggle, renderMarkdown, highlight = "", find = "", t }: ConversationCallProps) {
  const failed = call.failed || (call.results || []).some(resultFailed);
  const args = toolArgumentsOf(call);
  const raw = rawRecord(call.raw);
  return (
    <div
      className={cn(
        SUB_CARD,
        failed ? "border-danger border-l-2 border-l-danger" : "border-border border-l-2 border-l-agent-tool-solid",
        "conversation-call",
      )}
      data-conversation-call=""
      data-kind={call.kind}
      data-failed={failed ? "true" : "false"}
    >
      <span className={`${ANCHOR_UTIL} conversation-anchor`} id={call.id} aria-hidden="true" />
      <div className={`${META_ROW} conversation-call-head`}>
        <InlineTag title={undefined} tone={kindTone(call.kind)} className="text-muted-foreground">
          {kindLabel(call.kind, t)}
        </InlineTag>
        {toolNameOf(call) ? (
          <span className="font-mono text-sm font-semibold text-foreground conversation-name mono">{toolNameOf(call)}</span>
        ) : null}
        {failed ? (
          <InlineTag title={undefined} tone="danger">
            {t("conversation.failed")}
          </InlineTag>
        ) : null}
        <span className={`${MUTED_LABEL} font-mono conversation-dim mono`}>{call.path}</span>
      </div>
      <div className={`${META_ROW} conversation-call-meta`}>
        <span className={`${MUTED_LABEL} font-mono conversation-dim mono`}>{t("conversation.callID")}</span>
        <span className="font-mono text-xs text-foreground mono">{String(raw.call_id || raw.id || "" || "-")}</span>
      </div>
      {args ? (
        <TextBlock
          text={args}
          format="text"
          renderMarkdown={false}
          open={open}
          onToggle={() => onToggle(call.id)}
          highlight={highlight}
          find={find}
          t={t}
        />
      ) : (
        <p className={`${EMPTY_UTIL} conversation-empty`}>{t("conversation.noArguments")}</p>
      )}
      {(call.parts || []).map((part) =>
        part.text ? (
          <div
            className="flex flex-col gap-1 rounded-md border border-border-subtle bg-secondary p-2 scroll-mt-[5.5rem] conversation-part"
            key={part.id}
          >
            <span className={`${ANCHOR_UTIL} conversation-anchor`} id={part.id} aria-hidden="true" />
            <TextBlock
              text={part.text}
              format="text"
              renderMarkdown={renderMarkdown}
              open={open}
              onToggle={() => onToggle(part.id)}
              highlight={highlight}
              find={find}
              t={t}
            />
          </div>
        ) : null,
      )}
      {(call.results || []).map((result) => (
        <ConversationResult
          key={result.id}
          result={result}
          open={open}
          onToggle={() => onToggle(result.id)}
          renderMarkdown={renderMarkdown}
          highlight={highlight}
          find={find}
          t={t}
        />
      ))}
    </div>
  );
}

type ConversationStepProps = {
  step: ConversationStepData;
  ordinal: number;
  focused: boolean;
  open: boolean;
  onToggleOpen: (key: string) => void;
  onSelectAnchor: (anchor: string) => void;
  renderMarkdown: boolean;
  highlight?: string;
  find?: string;
  registerRef: (element: HTMLElement | null) => void;
  t: Translate;
};

function ConversationStep({
  step,
  ordinal,
  focused,
  open,
  onToggleOpen,
  onSelectAnchor,
  renderMarkdown,
  highlight = "",
  find = "",
  registerRef,
  t,
}: ConversationStepProps) {
  const failed = step.failed || step.results.some(resultFailed);
  const kind = step.kind;
  const isCall = CALL_KINDS.has(kind);
  const isResult = RESULT_KINDS.has(kind);
  const title = stepTitle(step);
  const parts: ConversationPart[] = distinctParts(step);
  const bodyText = isCall
    ? toolArgumentsOf(step)
    : isResult
      ? ""
      : step.text ||
        parts
          .map((part) => part.text)
          .filter(Boolean)
          .join("\n\n");
  const extraParts = isCall || isResult ? parts : parts.filter((part) => part.text !== bodyText);
  const format: "text" | "markdown" = renderMarkdown && PLAIN_KINDS.has(kind) ? "markdown" : "text";
  const anchorValue = step.id || step.path;
  const raw = rawRecord(step.raw);
  // The left edge is the failure marker a reader can find while scrolling: it
  // reddens on failure and takes the kind's hue otherwise, so the transcript
  // stays readable without reading every header.
  const stepTone = failed
    ? "border-l-danger bg-danger-soft/40"
    : kind === "reasoning"
      ? "border-l-brand"
      : isCall
        ? "border-l-warning"
        : isResult
          ? "border-l-success"
          : "border-l-border-strong";

  return (
    <article
      className={cn(
        "relative flex min-w-0 flex-col gap-2.5 rounded-lg border border-y-border-subtle border-r-border-subtle border-l-2 bg-card py-3 pr-3 pl-4 scroll-mt-[5.5rem]",
        stepTone,
        focused && "ring-2 ring-brand-border ring-inset",
        "conversation-step",
      )}
      id={step.id}
      ref={registerRef}
      data-conversation-step=""
      data-kind={kind}
      data-failed={failed ? "true" : "false"}
      data-focused={focused ? "true" : "false"}
      data-node-path={step.path}
    >
      {/* Parts that add nothing textual - or that repeat their parent - still
          need an address, because a finding may name the part. */}
      {step.parts
        .filter((part) => !extraParts.includes(part))
        .map((part) => (
          <span key={part.id} className={`${ANCHOR_UTIL} conversation-anchor`} id={part.id} aria-hidden="true" data-part-path={part.path} />
        ))}
      {(step.calls || [])
        .filter((call) => !call.id)
        .map((call) => (
          <span key={call.path} className={`${ANCHOR_UTIL} conversation-anchor`} aria-hidden="true" data-part-path={call.path} />
        ))}

      <header className="flex min-w-0 flex-wrap items-center gap-2 conversation-step-head">
        <span className="font-mono text-xs tabular-nums text-faint conversation-index mono">#{ordinal}</span>
        <InlineTag title={undefined} tone={kindTone(kind)}>
          {kindLabel(kind, t)}
        </InlineTag>
        {step.role ? (
          <InlineTag title={undefined} tone={roleTone(step.role)}>
            {step.role}
          </InlineTag>
        ) : null}
        {isCall && title ? (
          <span className="min-w-0 font-mono text-sm font-semibold break-words text-foreground conversation-name mono">{title}</span>
        ) : null}
        {failed ? (
          <InlineTag title={undefined} tone="danger">
            {t("conversation.failed")}
          </InlineTag>
        ) : null}
        <span className="flex-1 conversation-head-spacer" />
        {step.path ? (
          <button
            type="button"
            className="max-w-[16rem] cursor-pointer truncate rounded-sm border border-border-subtle bg-secondary px-1.5 py-px font-mono text-xs text-faint hover:border-border-strong hover:text-foreground conversation-anchor-chip mono"
            title={t("conversation.locate", { anchor: step.path })}
            onClick={() => onSelectAnchor(step.path)}
          >
            {step.path}
          </button>
        ) : null}
        {step.id ? (
          <button
            type="button"
            className="max-w-[16rem] cursor-pointer truncate rounded-sm border border-border-subtle bg-secondary px-1.5 py-px font-mono text-xs text-faint hover:border-border-strong hover:text-foreground conversation-anchor-chip mono"
            title={t("conversation.locate", { anchor: step.id })}
            onClick={() => onSelectAnchor(step.id)}
          >
            {step.id.replace(/^node_/, "")}
          </button>
        ) : null}
        {anchorValue ? (
          <Button variant="ghost" size="sm" onClick={() => onSelectAnchor(anchorValue)}>
            {t("conversation.link")}
          </Button>
        ) : null}
      </header>

      <div className="flex min-w-0 flex-col gap-2 conversation-step-body">
        {isCall ? (
          <>
            <div className={`${META_ROW} conversation-call-head`}>
              <span className={`${MUTED_LABEL} font-mono conversation-dim mono`}>{t("conversation.callID")}</span>
              <span className="font-mono text-xs text-foreground mono">{String(raw.call_id || raw.id || "-")}</span>
            </div>
            {bodyText ? (
              <TextBlock
                text={bodyText}
                format="text"
                renderMarkdown={false}
                open={open}
                onToggle={() => onToggleOpen(step.id)}
                highlight={highlight}
                find={find}
                t={t}
              />
            ) : (
              <p className={`${EMPTY_UTIL} conversation-empty`}>{t("conversation.noArguments")}</p>
            )}
          </>
        ) : isResult ? null : bodyText ? (
          <TextBlock
            text={bodyText}
            format={format}
            renderMarkdown={renderMarkdown}
            open={open}
            onToggle={() => onToggleOpen(step.id)}
            highlight={highlight}
            find={find}
            t={t}
          />
        ) : step.calls.length ? null : (
          <pre className={`${PRE_UTIL} max-h-[24vh] conversation-pre conversation-pre-raw`}>
            {step.raw ? JSON.stringify(step.raw, null, 2) : t("conversation.noContent")}
          </pre>
        )}

        {step.calls.map((call) => (
          <ConversationCall
            key={call.id}
            call={call}
            open={open}
            onToggle={onToggleOpen}
            renderMarkdown={renderMarkdown}
            highlight={highlight}
            find={find}
            t={t}
          />
        ))}

        {extraParts.map((part) => (
          <div
            className="flex flex-col gap-1 rounded-md border border-border-subtle bg-secondary p-2 scroll-mt-[5.5rem] conversation-part"
            key={part.id}
          >
            <span className={`${ANCHOR_UTIL} conversation-anchor`} id={part.id} aria-hidden="true" />
            <div className={`${META_ROW} conversation-part-head`}>
              <InlineTag title={undefined} tone={kindTone(part.kind)}>
                {kindLabel(part.kind, t)}
              </InlineTag>
              <span className={`${MUTED_LABEL} font-mono conversation-dim mono`}>{part.path}</span>
            </div>
            {part.text ? (
              <TextBlock
                text={part.text}
                format={renderMarkdown && PLAIN_KINDS.has(part.kind) ? "markdown" : "text"}
                renderMarkdown={renderMarkdown}
                open={open}
                onToggle={() => onToggleOpen(part.id)}
                highlight={highlight}
                find={find}
                t={t}
              />
            ) : part.raw ? (
              <pre className={`${PRE_UTIL} max-h-[24vh] conversation-pre conversation-pre-raw`}>{JSON.stringify(part.raw, null, 2)}</pre>
            ) : null}
          </div>
        ))}

        {step.results.map((result) => (
          <ConversationResult
            key={result.id}
            result={result}
            open={open}
            onToggle={() => onToggleOpen(result.id)}
            renderMarkdown={renderMarkdown}
            highlight={highlight}
            find={find}
            t={t}
          />
        ))}
      </div>
    </article>
  );
}

type ConversationWorklogProps = {
  steps: ConversationStepData[];
  open: boolean;
  onToggle: () => void;
  renderStep: (step: ConversationStepData) => ReactNode;
  t: Translate;
};

function ConversationWorklog({ steps, open, onToggle, renderStep, t }: ConversationWorklogProps) {
  const bodyID = useId();
  const reasoning = steps.filter((step) => step.kind === "reasoning").length;
  const calls = steps.filter((step) => CALL_KINDS.has(step.kind)).length;
  const results = steps.filter((step) => RESULT_KINDS.has(step.kind)).length;
  const failed = steps.filter((step) => step.failed || step.results.some(resultFailed)).length;
  return (
    <section className="border-t border-border-subtle conversation-worklog">
      <button
        type="button"
        className="flex w-full cursor-pointer flex-wrap items-center gap-2 border-0 bg-transparent px-0 py-2.5 text-left font-sans text-sm leading-[1.4] text-muted-foreground hover:text-foreground conversation-worklog-head"
        aria-expanded={open}
        aria-controls={bodyID}
        onClick={onToggle}
      >
        {open ? <ChevronUp size={14} aria-hidden="true" /> : <ChevronDown size={14} aria-hidden="true" />}
        <span className="font-semibold text-foreground conversation-worklog-title">{t("conversation.worklog")}</span>
        <span className="font-mono text-xs text-faint conversation-worklog-count mono">
          {t("conversation.worklogCount", { count: steps.length })}
        </span>
        <span className={`${TAG_ROW} ml-auto trace-tag-group`}>
          {reasoning ? (
            <InlineTag title={undefined} tone="accent">
              {t("conversation.statReasoning", { count: reasoning })}
            </InlineTag>
          ) : null}
          {calls ? (
            <InlineTag title={undefined} tone="gold">
              {t("conversation.statCalls", { count: calls })}
            </InlineTag>
          ) : null}
          {results ? (
            <InlineTag title={undefined} tone="green">
              {t("conversation.statResults", { count: results })}
            </InlineTag>
          ) : null}
          {failed ? (
            <InlineTag title={undefined} tone="danger">
              {t("conversation.statFailed", { count: failed })}
            </InlineTag>
          ) : null}
        </span>
      </button>
      {open ? (
        <div className="mt-0.5 mb-2 ml-2.5 border-l border-border-subtle pl-3 conversation-worklog-body" id={bodyID}>
          {steps.map(renderStep)}
        </div>
      ) : null}
    </section>
  );
}

export type TraceConversationProps = {
  /** The observation read; only its flat `nodes` are drawn. */
  observation: TraceObservation | null;
  /** The place a finding or a link named, as the URL carries it. */
  anchor?: string;
  highlight?: string;
  highlightAnchors?: string[];
  renderMarkdown: boolean;
  onRenderMarkdownChange: (value: boolean) => void;
  onSelectAnchor: (anchor: string) => void;
  /** Rendered while the trace has no parsed nodes. */
  fallback?: ReactNode;
};

export function TraceConversation({
  observation,
  anchor = "",
  highlight = "",
  highlightAnchors = [],
  renderMarkdown,
  onRenderMarkdownChange,
  onSelectAnchor,
  fallback = null,
}: TraceConversationProps) {
  const { t } = useI18n();
  const steps: ConversationStepData[] = useMemo(() => buildConversationSteps(observation?.nodes || []), [observation]);
  const stats: ConversationStats = useMemo(() => conversationStats(steps), [steps]);
  const segments: ConversationSegment[] = useMemo(() => buildConversationSegments(steps), [steps]);
  const [query, setQuery] = useState("");
  const [failuresOnly, setFailuresOnly] = useState(false);
  const [openAll, setOpenAll] = useState<boolean | null>(null);
  const [overrides, setOverrides] = useState<Record<string, boolean>>({});
  const [openWork, setOpenWork] = useState<Record<string, boolean>>({});
  const [landedInput, setLandedInput] = useState("");
  const [railTicks, setRailTicks] = useState<RailTick[]>([]);
  const [matchCount, setMatchCount] = useState(0);
  const [activeMatch, setActiveMatch] = useState(0);
  const [findTicks, setFindTicks] = useState<FindTick[]>([]);
  const scrolled = useRef("");
  const listRef = useRef<HTMLDivElement | null>(null);
  const findInputRef = useRef<HTMLInputElement | null>(null);
  const findMarksRef = useRef<HTMLElement[]>([]);
  const activeMatchRef = useRef(0);
  const appliedQueryRef = useRef("");
  const collectFrameRef = useRef(0);
  const collectRef = useRef<() => void>(() => {});
  const stepRefs = useRef(new Map<string, HTMLElement>());
  const landed = useRef(false);
  const target: string = useMemo(() => findConversationTarget(steps, anchor), [steps, anchor]);
  // Every step a locate read reported, not just the one the URL names: a
  // credential replaced in several messages has to be visible in all of them.
  const openedAnchors = useMemo(() => new Set(highlightAnchors || []), [highlightAnchors]);
  const inputSteps = useMemo(
    () => steps.map((step, index) => ({ step, ordinal: index + 1 })).filter(({ step }) => isInputStep(step)),
    [steps],
  );
  // A find must not hide the conversation (that is a filter, not a browser
  // find), but a match inside a clamped step is invisible until the step opens.
  // The steps whose text contains the query are opened automatically.
  const findOpenKeys = useMemo(() => {
    const needle = query.trim().toLowerCase();
    const keys = new Set<string>();
    if (!needle) {
      return keys;
    }
    for (const step of steps) {
      if (stepHaystack(step).includes(needle)) {
        keys.add(stepKey(step));
      }
    }
    return keys;
  }, [steps, query]);
  // A reader who scrolls while the anchor is still settling keeps their place:
  // the repeats above only belong to the reader who has not moved.
  // A reader who scrolls - or who clicks anything, including the rail - while a
  // landing is still settling keeps their place: the deferred repeats below only
  // belong to the reader who has not moved.
  const settled = useRef<() => boolean>(() => false);
  useEffect(() => {
    let moved = false;
    const mark = () => {
      moved = true;
    };
    settled.current = () => moved;
    window.addEventListener("wheel", mark, { passive: true });
    window.addEventListener("touchmove", mark, { passive: true });
    window.addEventListener("pointerdown", mark, { passive: true });
    window.addEventListener("keydown", mark);
    return () => {
      window.removeEventListener("wheel", mark);
      window.removeEventListener("touchmove", mark);
      window.removeEventListener("pointerdown", mark);
      window.removeEventListener("keydown", mark);
    };
  }, []);

  const isOpen = (key: string, fallback: boolean) => {
    if (Object.hasOwn(overrides, key)) {
      return overrides[key] ?? false;
    }
    if (openAll !== null) {
      return openAll;
    }
    return fallback;
  };
  const toggleOpen = (key: string) => setOverrides((current) => ({ ...current, [key]: !isOpen(key, false) }));

  // A worklog opens for an anchor, a locate read, or a find hit even when the
  // reader has not touched it; those paths name a step that would otherwise be
  // behind the disclosure. An explicit toggle wins after that.
  const isWorkOpen = (segment: ConversationWorkSegment) => {
    const forced = segment.steps.some((step) => step.id === target || openedAnchors.has(step.id) || findOpenKeys.has(stepKey(step)));
    if (forced) {
      return true;
    }
    if (Object.hasOwn(openWork, segment.key)) {
      return openWork[segment.key] ?? false;
    }
    if (openAll !== null) {
      return openAll;
    }
    return false;
  };
  const toggleWork = (segment: ConversationWorkSegment) => setOpenWork((current) => ({ ...current, [segment.key]: !isWorkOpen(segment) }));

  // Landing on a finding's anchor is the whole point of the addresses: scroll
  // the step into view once, and leave the URL alone (the reader may scroll
  // away without losing the target they came for).
  useEffect(() => {
    if (!target || scrolled.current === target) {
      return;
    }
    const { path } = parseConversationAnchor(anchor);
    const element =
      document.getElementById(target) || (path ? document.querySelector(`[data-node-path="${path.replaceAll('"', '\\"')}"]`) : null);
    if (!element) {
      return;
    }
    scrolled.current = target;
    // Twice, because the content above the target grows after the first scroll:
    // Markdown is a lazy chunk, so a long message that rendered as plain text
    // re-renders taller once the parser arrives, and a target that was centred
    // ends up below the fold again. The repeats stop as soon as the reader
    // scrolls for themselves, and the last one is a no-op when nothing moved.
    const scrolls = [0, 250, 700, 1500].map((delay) =>
      window.setTimeout(() => {
        if (!settled.current()) {
          element.scrollIntoView({ block: "center", behavior: delay === 0 ? "auto" : "smooth" });
        }
      }, delay),
    );
    return () => {
      scrolls.forEach((timer) => {
        window.clearTimeout(timer);
      });
    };
  }, [target, anchor]);

  // The conversation is long by nature and the reader usually arrives to read the
  // newest turn. Landing on the last input step puts that turn - and the output
  // that answered it - on screen; a finding's anchor still wins, and a reader who
  // is already filtering keeps the view they asked for.
  useEffect(() => {
    if (landed.current || !steps.length) {
      return undefined;
    }
    landed.current = true;
    if (target || query.trim() || failuresOnly) {
      return undefined;
    }
    const lastInput = [...inputSteps].reverse()[0];
    const key = lastInput ? stepKey(lastInput.step) : "";
    const element = key ? stepRefs.current.get(key) : null;
    if (!element) {
      return undefined;
    }
    if (lastInput && conversationText(lastInput.step).length <= MESSAGE_AUTO_OPEN_TEXT_LIMIT) {
      setLandedInput(key);
    }
    // The same deferred repeats as an anchor landing: a lazy Markdown chunk
    // makes the content above grow after the first scroll.
    const scrolls = [0, 250, 700].map((delay) =>
      window.setTimeout(() => {
        if (!settled.current()) {
          element.scrollIntoView({ block: "start", behavior: delay === 0 ? "auto" : "smooth" });
        }
      }, delay),
    );
    return () => {
      scrolls.forEach((timer) => {
        window.clearTimeout(timer);
      });
    };
  }, [steps, inputSteps, target, query, failuresOnly]);

  // One tick per input turn at its real position in the transcript, so the rail
  // is a minimap of the conversation rather than an evenly-spaced list of
  // numbers. The list is observed because expanding a step moves every tick
  // below it.
  // biome-ignore lint/correctness/useExhaustiveDependencies: the rail re-measures when the query or the filter changes, even though the body reaches them through the DOM.
  useEffect(() => {
    const list = listRef.current;
    if (!list) {
      return undefined;
    }
    const measure = () => {
      const listTop = list.getBoundingClientRect().top;
      const height = list.offsetHeight || 1;
      const next: RailTick[] = [];
      for (const { step, ordinal } of inputSteps) {
        const element = stepRefs.current.get(stepKey(step));
        if (!element) {
          continue;
        }
        const offset = element.getBoundingClientRect().top - listTop;
        next.push({
          key: stepKey(step),
          ordinal,
          percent: Math.min(100, Math.max(0, (offset / height) * 100)),
          preview: previewText(conversationText(step)),
        });
      }
      setRailTicks(next);
    };
    measure();
    const observer = typeof ResizeObserver === "undefined" ? null : new ResizeObserver(measure);
    observer?.observe(list);
    window.addEventListener("resize", measure);
    return () => {
      observer?.disconnect();
      window.removeEventListener("resize", measure);
    };
  }, [inputSteps, query, failuresOnly]);

  // The finder marks every rendered occurrence, so the count and the rail ticks
  // are read from the DOM after React and the lazy Markdown chunk settle. The
  // observer covers a Markdown chunk arriving after the first frame.
  collectRef.current = () => {
    const list = listRef.current;
    if (!list) {
      findMarksRef.current = [];
      setMatchCount(0);
      setFindTicks([]);
      return;
    }
    const previousCount = findMarksRef.current.length;
    const marks = Array.from(list.querySelectorAll<HTMLElement>("mark.content-find"));
    findMarksRef.current = marks;
    setMatchCount((current) => (current === marks.length ? current : marks.length));
    const queryNow = query.trim();
    const changed = appliedQueryRef.current !== queryNow;
    appliedQueryRef.current = queryNow;
    let index = activeMatchRef.current;
    if (changed) {
      index = 0;
    }
    if (!marks.length) {
      index = 0;
    } else if (index > marks.length - 1) {
      index = marks.length - 1;
    }
    activeMatchRef.current = index;
    setActiveMatch((current) => (current === index ? current : index));
    marks.forEach((mark, position) => {
      const active = position === index;
      mark.classList.toggle("content-find-active", active);
      if (active) {
        mark.setAttribute("aria-current", "true");
      } else {
        mark.removeAttribute("aria-current");
      }
    });
    const listTop = list.getBoundingClientRect().top;
    const height = list.offsetHeight || 1;
    const ticks = marks.slice(0, 200).map((mark, position) => {
      const rect = mark.getBoundingClientRect();
      const percent = Math.min(100, Math.max(0, ((rect.top - listTop) / height) * 100));
      return { index: position, percent: Math.round(percent * 10) / 10 };
    });
    setFindTicks((current) => (sameFindTicks(current, ticks) ? current : ticks));
    // Scroll when the query changes, and when the first marks arrive after a
    // lazy Markdown chunk: the fallback text rendered before that chunk has no
    // marks, so the first collect saw none.
    if ((changed || previousCount === 0) && marks.length) {
      marks[index]?.scrollIntoView({ block: "center", behavior: changed ? "auto" : "smooth" });
    }
  };

  // biome-ignore lint/correctness/useExhaustiveDependencies: the marks are collected from the DOM, so every input that changes what is rendered is a dependency.
  useEffect(() => {
    const frame = window.requestAnimationFrame(() => collectRef.current());
    return () => window.cancelAnimationFrame(frame);
  }, [query, renderMarkdown, failuresOnly, openAll, overrides, steps, findOpenKeys]);

  // biome-ignore lint/correctness/useExhaustiveDependencies: the observer re-subscribes when the rendered list changes, even though the body reads it through a ref.
  useEffect(() => {
    const list = listRef.current;
    if (!list) {
      return undefined;
    }
    const observer = new MutationObserver(() => {
      if (collectFrameRef.current) {
        return;
      }
      collectFrameRef.current = window.requestAnimationFrame(() => {
        collectFrameRef.current = 0;
        collectRef.current();
      });
    });
    observer.observe(list, { childList: true, subtree: true, characterData: true });
    return () => {
      observer.disconnect();
      if (collectFrameRef.current) {
        window.cancelAnimationFrame(collectFrameRef.current);
      }
    };
  }, [steps, failuresOnly]);

  // Cmd/Ctrl+F is the shortcut a reader already knows for "find on this page";
  // when the 会话 tab is open it focuses the conversation finder instead. A
  // modal owns the keyboard while it is open, so the browser keeps its own
  // find there.
  useEffect(() => {
    const focusFind = (event: KeyboardEvent) => {
      if (!(event.metaKey || event.ctrlKey) || String(event.key).toLowerCase() !== "f") {
        return;
      }
      if (document.querySelector('[role="dialog"]')) {
        return;
      }
      event.preventDefault();
      findInputRef.current?.focus();
      findInputRef.current?.select();
    };
    window.addEventListener("keydown", focusFind);
    return () => window.removeEventListener("keydown", focusFind);
  }, []);

  if (!steps.length) {
    return fallback;
  }

  const findQuery = query.trim();
  const visible = steps.filter((step) => {
    if (failuresOnly && !(step.failed || step.results.some(resultFailed))) {
      return false;
    }
    return true;
  });
  // The count names what is actually mounted: a folded worklog is not "shown"
  // just because its steps exist in the trace.
  const renderedSteps = failuresOnly
    ? visible.length
    : segments.reduce((total, segment) => total + (segment.type === "step" ? 1 : isWorkOpen(segment) ? segment.steps.length : 0), 0);

  const registerStepRef = (key: string) => (element: HTMLElement | null) => {
    if (element) {
      stepRefs.current.set(key, element);
    } else {
      stepRefs.current.delete(key);
    }
  };
  const jumpTo = (key: string) => {
    stepRefs.current.get(key)?.scrollIntoView({ block: "start", behavior: "smooth" });
  };
  const jumpTop = () => {
    stepRefs.current.get(stepKey(steps[0]))?.scrollIntoView({ block: "start", behavior: "smooth" });
  };
  const jumpBottom = () => {
    stepRefs.current.get(stepKey(steps[steps.length - 1]))?.scrollIntoView({ block: "end", behavior: "smooth" });
  };
  const jumpToMatch = (targetIndex: number) => {
    const marks = findMarksRef.current;
    if (!marks.length) {
      return;
    }
    const index = ((targetIndex % marks.length) + marks.length) % marks.length;
    activeMatchRef.current = index;
    setActiveMatch(index);
    marks.forEach((mark, position) => {
      const active = position === index;
      mark.classList.toggle("content-find-active", active);
      if (active) {
        mark.setAttribute("aria-current", "true");
      } else {
        mark.removeAttribute("aria-current");
      }
    });
    marks[index]?.scrollIntoView({ block: "center", behavior: "smooth" });
  };
  const stepMatch = (delta: number) => {
    jumpToMatch(activeMatchRef.current + delta);
  };
  const clearFind = () => {
    setQuery("");
    activeMatchRef.current = 0;
    setActiveMatch(0);
    setMatchCount(0);
    findMarksRef.current = [];
    setFindTicks([]);
    findInputRef.current?.focus();
  };
  const onFindKeyDown = (event: ReactKeyboardEvent<HTMLInputElement>) => {
    if (event.key === "Enter") {
      event.preventDefault();
      stepMatch(event.shiftKey ? -1 : 1);
    } else if (event.key === "Escape") {
      event.preventDefault();
      clearFind();
    }
  };
  const railVisible = steps.length > 1 || findTicks.length > 0;

  const renderStep = (step: ConversationStepData) => (
    <ConversationStep
      key={stepKey(step)}
      step={step}
      ordinal={steps.indexOf(step) + 1}
      focused={step.id === target && !highlight && !findQuery}
      open={
        isOpen(step.id, false) ||
        step.id === target ||
        stepKey(step) === landedInput ||
        openedAnchors.has(step.id) ||
        findOpenKeys.has(stepKey(step))
      }
      onToggleOpen={toggleOpen}
      onSelectAnchor={onSelectAnchor}
      renderMarkdown={renderMarkdown}
      highlight={highlight}
      find={findQuery}
      registerRef={registerStepRef(stepKey(step))}
      t={t}
    />
  );

  return (
    // The rail is a grid column of its own rather than a floating element over
    // the panel: it reserves the width it needs, so it can never cover the text
    // it navigates, and `position: sticky` keeps it on screen while the page
    // scrolls past a long transcript.
    <div
      className={cn(
        "grid grid-cols-[minmax(0,1fr)] items-start gap-3 conversation-layout",
        railVisible && "min-[721px]:grid-cols-[minmax(0,1fr)_30px] conversation-layout-railed",
      )}
    >
      <Card as="section" className={`${PANEL_UTIL} conversation-panel`}>
        <div className="flex flex-wrap items-center gap-x-3 gap-y-2 conversation-toolbar">
          <Input
            ref={findInputRef}
            type="search"
            className="min-w-[12rem] max-w-[24rem] flex-[1_1_16rem] conversation-search"
            value={query}
            placeholder={t("conversation.search")}
            aria-label={t("conversation.search")}
            title={t("conversation.findShortcut")}
            onChange={(event) => setQuery(event.target.value)}
            onKeyDown={onFindKeyDown}
          />
          {findQuery ? (
            <div className="flex items-center gap-0.5 conversation-find-nav">
              <span
                className="min-w-[5.5ch] text-center font-mono text-xs tabular-nums whitespace-nowrap text-muted-foreground conversation-find-count mono"
                aria-live="polite"
              >
                {matchCount ? t("conversation.findCount", { index: activeMatch + 1, total: matchCount }) : t("conversation.findNone")}
              </span>
              <Button
                variant="ghost"
                size="sm"
                aria-label={t("conversation.findPrevious")}
                title={t("conversation.findPrevious")}
                onClick={() => stepMatch(-1)}
              >
                <ChevronUp size={14} aria-hidden="true" />
              </Button>
              <Button
                variant="ghost"
                size="sm"
                aria-label={t("conversation.findNext")}
                title={t("conversation.findNext")}
                onClick={() => stepMatch(1)}
              >
                <ChevronDown size={14} aria-hidden="true" />
              </Button>
              <Button
                variant="ghost"
                size="sm"
                aria-label={t("conversation.findClear")}
                title={t("conversation.findClear")}
                onClick={clearFind}
              >
                <X size={14} aria-hidden="true" />
              </Button>
            </div>
          ) : null}
          <label className="inline-flex min-h-8 cursor-pointer items-center justify-center gap-2 rounded-md border border-border bg-secondary px-3 font-sans text-sm font-medium leading-none whitespace-nowrap text-foreground hover:border-border-strong hover:bg-accent wrap-toggle">
            <input
              type="checkbox"
              className="size-4 cursor-pointer accent-brand"
              checked={failuresOnly}
              onChange={(event) => setFailuresOnly(event.target.checked)}
            />
            {t("conversation.failuresOnly")}
          </label>
          <label className="inline-flex min-h-8 cursor-pointer items-center justify-center gap-2 rounded-md border border-border bg-secondary px-3 font-sans text-sm font-medium leading-none whitespace-nowrap text-foreground hover:border-border-strong hover:bg-accent wrap-toggle">
            <input
              type="checkbox"
              className="size-4 cursor-pointer accent-brand"
              checked={renderMarkdown}
              onChange={(event) => onRenderMarkdownChange(event.target.checked)}
            />
            {t("traceDetail.renderMarkdown")}
          </label>
          <Button
            variant="ghost"
            size="sm"
            onClick={() => {
              setOverrides({});
              setOpenWork({});
              setOpenAll(openAll !== true);
            }}
          >
            {openAll === true ? t("conversation.collapseAll") : t("conversation.expandAll")}
          </Button>
          {/*
            The rail's two arrows are the desktop way through a long transcript,
            and the rail is hidden on a phone - which left the only two controls
            that answer "where does this start" and "where did it end up" gone
            exactly where scrolling is longest. These are the same two jumps in
            the toolbar; CSS shows them only when the rail is not there.
          */}
          {railVisible ? (
            <>
              <Button
                variant="ghost"
                size="sm"
                className="inline-flex min-[721px]:hidden conversation-jump"
                title={t("conversation.jumpTop")}
                aria-label={t("conversation.jumpTop")}
                onClick={jumpTop}
              >
                <ChevronUp size={14} aria-hidden="true" />
                {t("conversation.jumpTopShort")}
              </Button>
              <Button
                variant="ghost"
                size="sm"
                className="inline-flex min-[721px]:hidden conversation-jump"
                title={t("conversation.jumpBottom")}
                aria-label={t("conversation.jumpBottom")}
                onClick={jumpBottom}
              >
                <ChevronDown size={14} aria-hidden="true" />
                {t("conversation.jumpLatestShort")}
              </Button>
            </>
          ) : null}
          <span className="ml-auto font-mono text-xs whitespace-nowrap text-faint conversation-count mono">
            {t("conversation.count", { shown: renderedSteps, total: steps.length })}
          </span>
        </div>

        <div className="flex flex-wrap items-center gap-1.5 conversation-summary">
          <InlineTag title={undefined}>{t("conversation.statSteps", { count: stats.steps })}</InlineTag>
          {stats.toolCalls ? (
            <InlineTag title={undefined} tone="gold">
              {t("conversation.statCalls", { count: stats.toolCalls })}
            </InlineTag>
          ) : null}
          {stats.toolResults ? (
            <InlineTag title={undefined} tone="green">
              {t("conversation.statResults", { count: stats.toolResults })}
            </InlineTag>
          ) : null}
          {stats.reasoning ? (
            <InlineTag title={undefined} tone="accent">
              {t("conversation.statReasoning", { count: stats.reasoning })}
            </InlineTag>
          ) : null}
          {stats.failed ? (
            <InlineTag title={undefined} tone="danger">
              {t("conversation.statFailed", { count: stats.failed })}
            </InlineTag>
          ) : null}
        </div>

        {visible.length ? (
          // The ordinal each card shows is the step's place in the whole
          // conversation, not in the filtered view: a search must not renumber the
          // trace a reader is looking at.
          <div className="flex flex-col gap-2 pt-4 conversation-list" ref={listRef}>
            {failuresOnly
              ? visible.map(renderStep)
              : segments.map((segment) =>
                  segment.type === "work" ? (
                    <ConversationWorklog
                      key={segment.key}
                      steps={segment.steps}
                      open={isWorkOpen(segment)}
                      onToggle={() => toggleWork(segment)}
                      renderStep={renderStep}
                      t={t}
                    />
                  ) : (
                    renderStep(segment.step)
                  ),
                )}
          </div>
        ) : (
          <EmptyState title={t("conversation.noMatch")} detail={t("conversation.noMatchDetail")} compact icon={undefined} />
        )}
      </Card>
      {railVisible ? (
        <nav
          className="sticky top-[calc(var(--sticky-chrome-h,0px)_+_1rem)] hidden h-[min(60vh,460px)] flex-col items-center gap-1 self-start rounded-full border border-border-subtle bg-card px-1 py-1 shadow-sm min-[721px]:flex conversation-rail"
          aria-label={t("conversation.railLabel")}
        >
          <button
            type="button"
            className="grid size-5 cursor-pointer place-items-center rounded-full border-0 bg-transparent p-0 text-faint hover:bg-accent hover:text-foreground conversation-rail-arrow"
            onClick={jumpTop}
            title={t("conversation.jumpTop")}
            aria-label={t("conversation.jumpTop")}
          >
            <ChevronUp size={14} aria-hidden="true" />
          </button>
          <div className="relative min-h-0 w-3.5 flex-1 conversation-rail-track">
            {railTicks.map((tick) => (
              <button
                key={tick.key}
                type="button"
                className="absolute inset-x-0 -mt-px h-[3px] cursor-pointer rounded-full border-0 bg-border-strong p-0 transition hover:scale-x-150 hover:bg-brand focus-visible:scale-x-150 focus-visible:bg-brand conversation-rail-tick"
                style={{ top: `${tick.percent}%` }}
                title={`#${tick.ordinal} · ${tick.preview}`}
                aria-label={t("conversation.railTickLabel", { index: tick.ordinal, preview: tick.preview })}
                onClick={() => jumpTo(tick.key)}
              />
            ))}
            {findTicks.map((tick) => (
              <button
                key={`find-${tick.index}`}
                type="button"
                className={cn(
                  "absolute right-0 z-[1] -mt-[3px] size-1.5 cursor-pointer rounded-full border-0 p-0 shadow-[0_0_0_2px_var(--color-card)] transition",
                  tick.index === activeMatch
                    ? "scale-150 bg-brand conversation-rail-hit-active"
                    : "bg-warning hover:scale-150 hover:bg-brand",
                  "conversation-rail-hit",
                )}
                style={{ top: `${tick.percent}%` }}
                title={t("conversation.findTick", { index: tick.index + 1 })}
                aria-label={t("conversation.findTick", { index: tick.index + 1 })}
                onClick={() => jumpToMatch(tick.index)}
              />
            ))}
          </div>
          <button
            type="button"
            className="grid size-5 cursor-pointer place-items-center rounded-full border-0 bg-transparent p-0 text-faint hover:bg-accent hover:text-foreground conversation-rail-arrow"
            onClick={jumpBottom}
            title={t("conversation.jumpBottom")}
            aria-label={t("conversation.jumpBottom")}
          >
            <ChevronDown size={14} aria-hidden="true" />
          </button>
        </nav>
      ) : null}
    </div>
  );
}

function sameFindTicks(left: FindTick[] = [], right: FindTick[] = []): boolean {
  if (left.length !== right.length) {
    return false;
  }
  return left.every((tick, index) => tick.index === right[index]?.index && tick.percent === right[index]?.percent);
}
