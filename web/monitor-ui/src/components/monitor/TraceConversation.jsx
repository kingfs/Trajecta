import React, { useEffect, useMemo, useRef, useState } from "react";
import { ChevronDown, ChevronUp, X } from "lucide-react";
import { Button } from "../ui/button";
import { Input } from "../ui/input";
import { Badge } from "../ui/badge";
import { Surface } from "../ui/surface";
import { MessageContent } from "../common/Display";
import { EmptyState } from "../common/EmptyState";
import { useI18n } from "../../lib/i18n";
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

/*
 * The 会话 tab.
 *
 * It renders the trace as a conversation - one card per step of the Observation
 * IR, in payload order - instead of as the flat list of extracted messages it
 * used to be. The reason is the audit findings: a finding names a node
 * (`trace#…#node#node_1bf9…#path#$.input[159]`), and only the IR has addresses
 * a link can land on, so the conversation is built from it and every card
 * carries the node it came from.
 *
 * The shape follows what makes a long trajectory readable: a chronology with a
 * failure marker you can see while scrolling, long text collapsed behind an
 * informative preview rather than a wall, a tool call and its result in one
 * card, and no chrome around the content.
 *
 * The DOM is the anchor contract. A step renders an `<article id={step.id}
 * data-node-path={step.path} data-conversation-step>`; a part, call or result
 * that has its own address renders an empty `<span id>` inside the card it was
 * merged into. `findConversationTarget` resolves a `node` parameter to one of
 * those ids and the landing effect scrolls it into view; nothing here may
 * rename or drop them, because a finding's locate action is a link to exactly
 * that id.
 */

const CALL_KINDS = new Set(["tool_call", "server_tool_call", "code"]);
const RESULT_KINDS = new Set(["tool_result", "server_tool_result", "code_result"]);
const PLAIN_KINDS = new Set(["instruction", "message", "text", "refusal", "safety", "error", "citation"]);
const WORK_KINDS = new Set([...CALL_KINDS, ...RESULT_KINDS, "reasoning"]);
// A short tool call belongs inline with the messages; only a long run is worth
// hiding. This keeps a normal six-step trace exactly as it was and folds the
// 100-step runs that make a real agent transcript unreadable.
const WORKLOG_MIN_STEPS = 12;

function isWorkStep(step) {
  return WORK_KINDS.has(step.kind);
}

/*
 * One input turn is a message the reader wrote, the agent's reasoning and tool
 * loop, then the answer. The old list rendered every reasoning and tool step as
 * a peer card; on a 1,107-step agent trace that is 21k DOM nodes and a 410k-pixel
 * page before the reader has asked for any of it. Keep the conversation turning
 * on messages and fold each contiguous run of work behind one disclosure.
 */
function buildConversationSegments(steps) {
  const segments = [];
  // A six-step trace keeps every step inline; a trace this long is already a
  // worklog by nature, so even short reasoning/tool runs fold into the run
  // around them.
  const threshold = steps.length >= 200 ? 4 : WORKLOG_MIN_STEPS;
  let work = null;
  const flush = () => {
    if (!work || !work.length) {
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

function isInputStep(step) {
  return INPUT_ROLES.has(String(step.role || "").toLowerCase()) || step.kind === "instruction";
}

function stepKey(step) {
  return step.id || `${step.path}-${step.index}`;
}

function kindTone(kind) {
  if (RESULT_KINDS.has(kind)) {
    return "success";
  }
  if (CALL_KINDS.has(kind)) {
    return "warning";
  }
  if (kind === "reasoning") {
    return "accent";
  }
  if (kind === "error" || kind === "refusal") {
    return "danger";
  }
  return "default";
}

function stepTitle(step) {
  if (CALL_KINDS.has(step.kind)) {
    return toolNameOf(step) || toolArgumentsOf(step);
  }
  if (RESULT_KINDS.has(step.kind)) {
    return toolOutputOf(step).text;
  }
  return step.text;
}

function resultFailed(result) {
  const raw = result?.raw && typeof result.raw === "object" ? result.raw : {};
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
  const flat = String(text).replace(/\s*\n+\s*/g, " ⏎ ");
  return flat.length > 160 ? `${flat.slice(0, 160)}…` : flat;
}

/* An empty element that exists only to be scrolled to. */
function Anchor({ id, path }) {
  return <span id={id || undefined} data-part-path={path || undefined} aria-hidden="true" className="block h-0 scroll-mt-24" />;
}

function TextBlock({ bodyID, text, format, renderMarkdown, open, onToggle, highlight = "", find = "", t }) {
  const long = text.length > 900 || text.split(/\r\n|\r|\n/).length > 12;
  return (
    <div className="flex min-w-0 flex-col gap-1" id={bodyID}>
      <MessageContent
        value={text}
        format={format}
        renderMarkdown={renderMarkdown}
        className="text-sm leading-relaxed"
        collapsedLines={12}
        forceExpanded={open}
        highlight={highlight}
        find={find}
      />
      {long ? (
        <button
          type="button"
          className="self-start rounded-sm text-label text-brand underline-offset-2 outline-none hover:underline focus-visible:ring-2 focus-visible:ring-ring"
          onClick={onToggle}
        >
          {open ? t("common.hide") : t("common.show")}
          <span className="text-faint"> · {t("conversation.chars", { count: text.length })}</span>
        </button>
      ) : null}
    </div>
  );
}

function ConversationResult({ result, open, onToggle, renderMarkdown, highlight = "", find = "", t }) {
  const failed = resultFailed(result);
  const { text, structured } = toolOutputOf(result);
  const raw = result.raw && typeof result.raw === "object" ? result.raw : {};
  const exit = raw.exit_code;
  return (
    <div
      className={`flex min-w-0 flex-col gap-1.5 rounded-md border p-2.5 ${
        failed ? "border-danger-border bg-danger-soft/40" : "border-border-subtle bg-secondary/40"
      }`}
      data-conversation-result=""
      data-failed={failed ? "true" : "false"}
    >
      {/* The result is its own node, so it keeps its own anchor inside the card
          it was merged into. */}
      <Anchor id={result.id} />
      <div className="flex min-w-0 flex-wrap items-center gap-1.5">
        <span className="font-mono text-label text-faint">{t("conversation.result")}</span>
        {raw.status ? <Badge tone={failed ? "danger" : "default"}>{String(raw.status)}</Badge> : null}
        {exit !== undefined && exit !== null ? <Badge tone={Number(exit) === 0 ? "success" : "danger"}>exit {String(exit)}</Badge> : null}
        {failed ? <Badge tone="danger">{t("conversation.failed")}</Badge> : null}
        <span className="truncate font-mono text-label text-faint">{result.path}</span>
      </div>
      {text ? (
        structured ? (
          <pre className="m-0 overflow-auto rounded-sm bg-[var(--surface-inset)] p-2 font-mono text-xs whitespace-pre-wrap text-muted-foreground">
            {text}
          </pre>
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
        <p className="text-xs text-faint">{t("conversation.noContent")}</p>
      )}
    </div>
  );
}

// A tool call that arrived inside a message - every OpenAI chat trace records
// one this way - drawn as the action it is: what ran, with what arguments, and
// the result that came back.
function ConversationCall({ call, open, onToggle, renderMarkdown, highlight = "", find = "", t }) {
  const failed = call.failed || (call.results || []).some(resultFailed);
  const args = toolArgumentsOf(call);
  const raw = call.raw && typeof call.raw === "object" ? call.raw : {};
  return (
    <div
      className={`flex min-w-0 flex-col gap-1.5 rounded-md border p-2.5 ${
        failed ? "border-danger-border bg-danger-soft/30" : "border-border-subtle bg-secondary/40"
      }`}
      data-conversation-call=""
      data-kind={call.kind}
      data-failed={failed ? "true" : "false"}
    >
      <Anchor id={call.id} />
      <div className="flex min-w-0 flex-wrap items-center gap-1.5">
        <Badge tone={kindTone(call.kind)}>{kindLabel(call.kind, t)}</Badge>
        {toolNameOf(call) ? <span className="truncate font-mono text-xs text-foreground">{toolNameOf(call)}</span> : null}
        {failed ? <Badge tone="danger">{t("conversation.failed")}</Badge> : null}
        <span className="truncate font-mono text-label text-faint">{call.path}</span>
      </div>
      <div className="flex min-w-0 items-baseline gap-1.5">
        <span className="shrink-0 font-mono text-label text-faint">{t("conversation.callID")}</span>
        <span className="min-w-0 truncate font-mono text-label text-muted-foreground">{String(raw.call_id || raw.id || "") || "-"}</span>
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
        <p className="text-xs text-faint">{t("conversation.noArguments")}</p>
      )}
      {(call.parts || []).map((part) =>
        part.text ? (
          <div className="flex min-w-0 flex-col gap-1" key={part.id}>
            <Anchor id={part.id} />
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

function ConversationStep({ step, ordinal, focused, open, onToggleOpen, onSelectAnchor, renderMarkdown, highlight = "", find = "", registerRef, t }) {
  const failed = step.failed || step.results.some(resultFailed);
  const kind = step.kind;
  const isCall = CALL_KINDS.has(kind);
  const isResult = RESULT_KINDS.has(kind);
  const title = stepTitle(step);
  const parts = distinctParts(step);
  const bodyText = isCall ? toolArgumentsOf(step) : isResult ? "" : step.text || parts.map((part) => part.text).filter(Boolean).join("\n\n");
  const extraParts = isCall || isResult ? parts : parts.filter((part) => part.text !== bodyText);
  const format = renderMarkdown && PLAIN_KINDS.has(kind) ? "markdown" : "text";
  const anchorValue = step.id || step.path;

  return (
    <article
      className={`flex min-w-0 scroll-mt-28 flex-col gap-2 rounded-md border p-3 ${
        focused ? "border-brand-border bg-brand-soft/30 ring-2 ring-ring ring-inset" : "border-border-subtle bg-card"
      } ${failed ? "border-l-2 border-l-danger-solid" : ""}`}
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
          <Anchor key={part.id} id={part.id} path={part.path} />
        ))}
      {(step.calls || [])
        .filter((call) => !call.id)
        .map((call) => (
          <Anchor key={call.path} path={call.path} />
        ))}

      <header className="flex min-w-0 flex-wrap items-center gap-1.5">
        <span className="font-mono text-label text-faint" data-conversation-index="">
          #{ordinal}
        </span>
        <Badge tone={kindTone(kind)}>{kindLabel(kind, t)}</Badge>
        {step.role ? <Badge tone="accent">{step.role}</Badge> : null}
        {isCall && title ? <span className="truncate font-mono text-xs text-foreground">{title}</span> : null}
        {failed ? <Badge tone="danger">{t("conversation.failed")}</Badge> : null}
        <span className="min-w-0 flex-1" />
        {step.path ? (
          <button
            type="button"
            className="max-w-48 truncate rounded-sm px-1 font-mono text-label text-faint underline-offset-2 outline-none hover:text-brand hover:underline focus-visible:ring-2 focus-visible:ring-ring"
            title={t("conversation.locate", { anchor: step.path })}
            onClick={() => onSelectAnchor(step.path)}
          >
            {step.path}
          </button>
        ) : null}
        {step.id ? (
          <button
            type="button"
            className="shrink-0 rounded-sm px-1 font-mono text-label text-faint underline-offset-2 outline-none hover:text-brand hover:underline focus-visible:ring-2 focus-visible:ring-ring"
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

      <div className="flex min-w-0 flex-col gap-2">
        {isCall ? (
          <>
            <div className="flex min-w-0 items-baseline gap-1.5">
              <span className="shrink-0 font-mono text-label text-faint">{t("conversation.callID")}</span>
              <span className="min-w-0 truncate font-mono text-label text-muted-foreground">
                {String((step.raw && typeof step.raw === "object" ? step.raw.call_id || step.raw.id : "") || "-")}
              </span>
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
              <p className="text-xs text-faint">{t("conversation.noArguments")}</p>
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
          <pre className="m-0 overflow-auto rounded-sm bg-[var(--surface-inset)] p-2 font-mono text-xs whitespace-pre-wrap text-muted-foreground">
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
          <div className="flex min-w-0 flex-col gap-1 rounded-md border border-border-subtle bg-secondary/30 p-2.5" key={part.id}>
            <Anchor id={part.id} />
            <div className="flex min-w-0 flex-wrap items-center gap-1.5">
              <Badge tone={kindTone(part.kind)}>{kindLabel(part.kind, t)}</Badge>
              <span className="truncate font-mono text-label text-faint">{part.path}</span>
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
              <pre className="m-0 overflow-auto rounded-sm bg-[var(--surface-inset)] p-2 font-mono text-xs whitespace-pre-wrap text-muted-foreground">
                {JSON.stringify(part.raw, null, 2)}
              </pre>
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

function ConversationWorklog({ steps, open, onToggle, renderStep, t }) {
  const bodyID = React.useId();
  const reasoning = steps.filter((step) => step.kind === "reasoning").length;
  const calls = steps.filter((step) => CALL_KINDS.has(step.kind)).length;
  const results = steps.filter((step) => RESULT_KINDS.has(step.kind)).length;
  const failed = steps.filter((step) => step.failed || step.results.some(resultFailed)).length;
  return (
    <section className="flex min-w-0 flex-col gap-2 rounded-md border border-border-subtle bg-secondary/20 p-2.5" data-conversation-worklog="">
      <button
        type="button"
        className="flex min-w-0 flex-wrap items-center gap-2 rounded-sm text-left outline-none focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-inset"
        aria-expanded={open}
        aria-controls={bodyID}
        onClick={onToggle}
      >
        {open ? <ChevronUp size={14} aria-hidden="true" className="shrink-0 text-faint" /> : <ChevronDown size={14} aria-hidden="true" className="shrink-0 text-faint" />}
        <span className="shrink-0 text-xs font-semibold text-foreground">{t("conversation.worklog")}</span>
        <span className="shrink-0 font-mono text-label text-faint">{t("conversation.worklogCount", { count: steps.length })}</span>
        <span className="flex min-w-0 flex-wrap items-center gap-1.5">
          {reasoning ? <Badge tone="accent">{t("conversation.statReasoning", { count: reasoning })}</Badge> : null}
          {calls ? <Badge tone="warning">{t("conversation.statCalls", { count: calls })}</Badge> : null}
          {results ? <Badge tone="success">{t("conversation.statResults", { count: results })}</Badge> : null}
          {failed ? <Badge tone="danger">{t("conversation.statFailed", { count: failed })}</Badge> : null}
        </span>
      </button>
      {open ? (
        <div className="flex min-w-0 flex-col gap-2" id={bodyID}>
          {steps.map(renderStep)}
        </div>
      ) : null}
    </section>
  );
}

export function TraceConversation({ observation, anchor = "", highlight = "", highlightAnchors = [], renderMarkdown, onRenderMarkdownChange, onSelectAnchor, fallback = null }) {
  const { t } = useI18n();
  const steps = useMemo(() => buildConversationSteps(observation?.nodes || []), [observation]);
  const stats = useMemo(() => conversationStats(steps), [steps]);
  const segments = useMemo(() => buildConversationSegments(steps), [steps]);
  const [query, setQuery] = useState("");
  const [failuresOnly, setFailuresOnly] = useState(false);
  const [openAll, setOpenAll] = useState(null);
  const [overrides, setOverrides] = useState({});
  const [openWork, setOpenWork] = useState({});
  const [landedInput, setLandedInput] = useState("");
  const [railTicks, setRailTicks] = useState([]);
  const [matchCount, setMatchCount] = useState(0);
  const [activeMatch, setActiveMatch] = useState(0);
  const [findTicks, setFindTicks] = useState([]);
  const scrolled = useRef("");
  const listRef = useRef(null);
  const findInputRef = useRef(null);
  const findMarksRef = useRef([]);
  const activeMatchRef = useRef(0);
  const appliedQueryRef = useRef("");
  const collectFrameRef = useRef(0);
  const collectRef = useRef(() => {});
  const stepRefs = useRef(new Map());
  const landed = useRef(false);
  const target = useMemo(() => findConversationTarget(steps, anchor), [steps, anchor]);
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
    const keys = new Set();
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
  // A reader who scrolls - or who clicks anything, including the rail - while a
  // landing is still settling keeps their place: the deferred repeats below only
  // belong to the reader who has not moved.
  const settled = useRef(() => false);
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

  const isOpen = (key, fallback) => {
    if (Object.prototype.hasOwnProperty.call(overrides, key)) {
      return overrides[key];
    }
    if (openAll !== null) {
      return openAll;
    }
    return fallback;
  };
  const toggleOpen = (key) => setOverrides((current) => ({ ...current, [key]: !isOpen(key, false) }));

  // A worklog opens for an anchor, a locate read, or a find hit even when the
  // reader has not touched it; those paths name a step that would otherwise be
  // behind the disclosure. An explicit toggle wins after that.
  const isWorkOpen = (segment) => {
    const forced = segment.steps.some(
      (step) => step.id === target || openedAnchors.has(step.id) || findOpenKeys.has(stepKey(step)),
    );
    if (forced) {
      return true;
    }
    if (Object.prototype.hasOwnProperty.call(openWork, segment.key)) {
      return openWork[segment.key];
    }
    if (openAll !== null) {
      return openAll;
    }
    return false;
  };
  const toggleWork = (segment) => setOpenWork((current) => ({ ...current, [segment.key]: !isWorkOpen(segment) }));

  // Landing on a finding's anchor is the whole point of the addresses: scroll
  // the step into view once, and leave the URL alone (the reader may scroll
  // away without losing the target they came for).
  useEffect(() => {
    if (!target || scrolled.current === target) {
      return;
    }
    const { path } = parseConversationAnchor(anchor);
    const element =
      document.getElementById(target) ||
      (path ? document.querySelector(`[data-node-path="${path.replaceAll('"', '\\"')}"]`) : null);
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
      scrolls.forEach((timer) => window.clearTimeout(timer));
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
    setLandedInput(key);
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
      scrolls.forEach((timer) => window.clearTimeout(timer));
    };
  }, [steps, inputSteps, target, query, failuresOnly]);

  // One tick per input turn at its real position in the transcript, so the rail
  // is a minimap of the conversation rather than an evenly-spaced list of
  // numbers. The list is observed because expanding a step moves every tick
  // below it.
  useEffect(() => {
    const list = listRef.current;
    if (!list) {
      return undefined;
    }
    const measure = () => {
      const listTop = list.getBoundingClientRect().top;
      const height = list.offsetHeight || 1;
      const next = [];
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
  //
  // `mark.content-find` is the contract with `common/Display`: the highlight
  // renderer owns the element, this component only reads it back.
  collectRef.current = () => {
    const list = listRef.current;
    if (!list) {
      findMarksRef.current = [];
      setMatchCount(0);
      setFindTicks([]);
      return;
    }
    const previousCount = findMarksRef.current.length;
    const marks = Array.from(list.querySelectorAll("mark.content-find"));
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
      marks[index].scrollIntoView({ block: "center", behavior: changed ? "auto" : "smooth" });
    }
  };

  useEffect(() => {
    const frame = window.requestAnimationFrame(() => collectRef.current());
    return () => window.cancelAnimationFrame(frame);
  }, [query, renderMarkdown, failuresOnly, openAll, overrides, steps, findOpenKeys]);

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
    const focusFind = (event) => {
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
    : segments.reduce(
        (total, segment) => total + (segment.type === "step" ? 1 : isWorkOpen(segment) ? segment.steps.length : 0),
        0,
      );

  const registerStepRef = (key) => (element) => {
    if (element) {
      stepRefs.current.set(key, element);
    } else {
      stepRefs.current.delete(key);
    }
  };
  const jumpTo = (key) => {
    stepRefs.current.get(key)?.scrollIntoView({ block: "start", behavior: "smooth" });
  };
  const jumpTop = () => {
    stepRefs.current.get(stepKey(steps[0]))?.scrollIntoView({ block: "start", behavior: "smooth" });
  };
  const jumpBottom = () => {
    stepRefs.current.get(stepKey(steps[steps.length - 1]))?.scrollIntoView({ block: "end", behavior: "smooth" });
  };
  const jumpToMatch = (targetIndex) => {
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
    marks[index].scrollIntoView({ block: "center", behavior: "smooth" });
  };
  const stepMatch = (delta) => {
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
  const onFindKeyDown = (event) => {
    if (event.key === "Enter") {
      event.preventDefault();
      stepMatch(event.shiftKey ? -1 : 1);
    } else if (event.key === "Escape") {
      event.preventDefault();
      clearFind();
    }
  };
  const railVisible = steps.length > 1 || findTicks.length > 0;

  const renderStep = (step) => (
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
    <div className={`grid min-w-0 gap-3 ${railVisible ? "lg:grid-cols-[minmax(0,1fr)_auto]" : "grid-cols-1"}`}>
      <Surface as="section" className="flex min-w-0 flex-col">
        <div className="flex min-w-0 flex-wrap items-center gap-2 border-b border-border-subtle px-4 py-2.5">
          <Input
            ref={findInputRef}
            type="search"
            className="w-full max-w-xs"
            value={query}
            placeholder={t("conversation.search")}
            aria-label={t("conversation.search")}
            title={t("conversation.findShortcut")}
            onChange={(event) => setQuery(event.target.value)}
            onKeyDown={onFindKeyDown}
          />
          {findQuery ? (
            <div className="flex min-w-0 items-center gap-1.5">
              <span className="font-mono text-label text-faint" aria-live="polite" data-conversation-find-count="">
                {matchCount
                  ? t("conversation.findCount", { index: activeMatch + 1, total: matchCount })
                  : t("conversation.findNone")}
              </span>
              <Button
                variant="ghost"
                size="icon-sm"
                aria-label={t("conversation.findPrevious")}
                title={t("conversation.findPrevious")}
                onClick={() => stepMatch(-1)}
              >
                <ChevronUp size={14} aria-hidden="true" />
              </Button>
              <Button
                variant="ghost"
                size="icon-sm"
                aria-label={t("conversation.findNext")}
                title={t("conversation.findNext")}
                onClick={() => stepMatch(1)}
              >
                <ChevronDown size={14} aria-hidden="true" />
              </Button>
              <Button
                variant="ghost"
                size="icon-sm"
                aria-label={t("conversation.findClear")}
                title={t("conversation.findClear")}
                onClick={clearFind}
              >
                <X size={14} aria-hidden="true" />
              </Button>
            </div>
          ) : null}
          <label className="flex cursor-pointer items-center gap-1.5 text-xs text-muted-foreground">
            <input
              type="checkbox"
              className="accent-[var(--accent-solid)]"
              checked={failuresOnly}
              onChange={(event) => setFailuresOnly(event.target.checked)}
            />
            {t("conversation.failuresOnly")}
          </label>
          <label className="flex cursor-pointer items-center gap-1.5 text-xs text-muted-foreground">
            <input
              type="checkbox"
              className="accent-[var(--accent-solid)]"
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
              setOpenAll(openAll === true ? false : true);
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
              <Button variant="ghost" size="sm" title={t("conversation.jumpTop")} aria-label={t("conversation.jumpTop")} onClick={jumpTop}>
                <ChevronUp size={14} aria-hidden="true" />
                {t("conversation.jumpTopShort")}
              </Button>
              <Button variant="ghost" size="sm" title={t("conversation.jumpBottom")} aria-label={t("conversation.jumpBottom")} onClick={jumpBottom}>
                <ChevronDown size={14} aria-hidden="true" />
                {t("conversation.jumpLatestShort")}
              </Button>
            </>
          ) : null}
          <span className="ml-auto font-mono text-label text-faint">{t("conversation.count", { shown: renderedSteps, total: steps.length })}</span>
        </div>

        <div className="flex min-w-0 flex-wrap items-center gap-1.5 border-b border-border-subtle px-4 py-2">
          <Badge>{t("conversation.statSteps", { count: stats.steps })}</Badge>
          {stats.toolCalls ? <Badge tone="warning">{t("conversation.statCalls", { count: stats.toolCalls })}</Badge> : null}
          {stats.toolResults ? <Badge tone="success">{t("conversation.statResults", { count: stats.toolResults })}</Badge> : null}
          {stats.reasoning ? <Badge tone="accent">{t("conversation.statReasoning", { count: stats.reasoning })}</Badge> : null}
          {stats.failed ? <Badge tone="danger">{t("conversation.statFailed", { count: stats.failed })}</Badge> : null}
        </div>

        {visible.length ? (
          // The ordinal each card shows is the step's place in the whole
          // conversation, not in the filtered view: a search must not renumber the
          // trace a reader is looking at.
          <div className="flex min-w-0 flex-col gap-2 p-4" ref={listRef}>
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
          <EmptyState title={t("conversation.noMatch")} detail={t("conversation.noMatchDetail")} compact />
        )}
      </Surface>
      {railVisible ? (
        <nav className="sticky top-24 hidden h-[70vh] w-6 shrink-0 flex-col items-center gap-1 lg:flex" aria-label={t("conversation.railLabel")} data-conversation-rail="">
          <button
            type="button"
            className="rounded-sm p-0.5 text-faint outline-none hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring"
            onClick={jumpTop}
            title={t("conversation.jumpTop")}
            aria-label={t("conversation.jumpTop")}
          >
            <ChevronUp size={14} aria-hidden="true" />
          </button>
          <div className="relative w-px flex-1 bg-border-subtle">
            {railTicks.map((tick) => (
              <button
                key={tick.key}
                type="button"
                className="absolute -left-1 size-2.5 -translate-y-1/2 rounded-pill border border-border bg-card outline-none hover:border-brand hover:bg-brand-soft focus-visible:ring-2 focus-visible:ring-ring"
                style={{ top: `${tick.percent}%` }}
                title={`#${tick.ordinal} · ${tick.preview}`}
                aria-label={t("conversation.railTickLabel", { index: tick.ordinal, preview: tick.preview })}
                data-conversation-rail-tick=""
                onClick={() => jumpTo(tick.key)}
              />
            ))}
            {findTicks.map((tick) => (
              <button
                key={`find-${tick.index}`}
                type="button"
                className={`absolute -left-1 size-2.5 -translate-y-1/2 rounded-pill outline-none focus-visible:ring-2 focus-visible:ring-ring ${
                  tick.index === activeMatch ? "bg-warning-solid" : "bg-warning-soft"
                }`}
                style={{ top: `${tick.percent}%` }}
                title={t("conversation.findTick", { index: tick.index + 1 })}
                aria-label={t("conversation.findTick", { index: tick.index + 1 })}
                onClick={() => jumpToMatch(tick.index)}
              />
            ))}
          </div>
          <button
            type="button"
            className="rounded-sm p-0.5 text-faint outline-none hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring"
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

function sameFindTicks(left = [], right = []) {
  if (left.length !== right.length) {
    return false;
  }
  return left.every((tick, index) => tick.index === right[index].index && tick.percent === right[index].percent);
}
