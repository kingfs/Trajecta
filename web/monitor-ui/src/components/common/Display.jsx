import React, { useMemo, useState } from "react";
import * as Collapsible from "@radix-ui/react-collapsible";
import { useI18n } from "../../lib/i18n";
import { findHighlight, findMatches } from "../../lib/highlight";
import { formatRawNumber } from "../../lib/monitor";

/**
 * A disclosure, owned by Radix Collapsible.
 *
 * It was a `useState` and a plain button, which left two things missing: the
 * trigger reported no `aria-expanded`, so a screen reader could not tell whether
 * the section in front of it was open, and it never named the section it opens.
 * The label beside it was the literal string "hide"/"show" in a UI that ships
 * two languages. Radix derives the state attribute from the root, generates the
 * content id, and names it through `aria-controls` while the content is mounted,
 * which is the only time that id resolves. The label is a dictionary entry now.
 */
export function CollapsibleCard({ title, subtitle, defaultOpen = false, children, bodyClassName = "" }) {
  const { t } = useI18n();
  const [open, setOpen] = useState(defaultOpen);

  return (
    <Collapsible.Root asChild open={open} onOpenChange={setOpen}>
      <section className="collapse-card">
        <Collapsible.Trigger asChild>
          <button className="collapse-head" type="button">
            <div>
              <strong>{title}</strong>
              {subtitle ? <span>{subtitle}</span> : null}
            </div>
            <span>{open ? t("common.hide") : t("common.show")}</span>
          </button>
        </Collapsible.Trigger>
        <Collapsible.Content asChild>
          <div className={`collapse-body ${bodyClassName}`.trim()}>{children}</div>
        </Collapsible.Content>
      </section>
    </Collapsible.Root>
  );
}

export function StatCard({ label, value, accent = "", detail = "", mono = false, title = "" }) {
  // Fixed baseline for a stat strip: the label is one truncated line, the
  // value sits on a shared tabular baseline (mono when the caller opts in),
  // and the detail is pinned to the bottom, so an 8-column strip reads as
  // eight aligned columns rather than eight independently sized cards. The
  // detail wraps to at most two lines instead of ellipsizing: a rate detail
  // ("window avg 0.0 · peak 0") carries both numbers, and truncating it
  // dropped the peak entirely on the overview strip and on mobile.
  // `stat-card`/`stat-detail` hooks are kept for the smoke suite.
  return (
    <article className={`stat-card flex h-full min-w-0 flex-col gap-1 px-3 py-3 ${accent}`.trim()} title={title || rawValueTitle(value)}>
      <span className="block truncate">{label}</span>
      <strong className={`block truncate text-xl leading-7 tabular-nums ${mono ? "font-mono" : ""}`.trim()}>{value}</strong>
      {detail ? <small className={`stat-detail mt-auto block whitespace-normal text-xs leading-snug tabular-nums line-clamp-2 ${mono ? "font-mono" : ""}`.trim()} title={typeof detail === "string" ? detail : undefined}>{detail}</small> : null}
    </article>
  );
}

function rawValueTitle(value) {
  if (typeof value === "number") {
    return formatRawNumber(value);
  }
  return "";
}

export function CodeBlock({ value }) {
  return <pre className="code-block">{value}</pre>;
}

export function MessageContent({ value, format, renderMarkdown, className = "", collapsedLines = 10, forceExpanded = false, highlight = "", find = "" }) {
  const [expanded, setExpanded] = useState(false);
  // `forceExpanded` is how a caller that jumped to this content - the trace
  // page's conversation, landing on a finding's anchor - shows it open without
  // owning the disclosure state: a clamped block would hide the very sentence
  // the link was about.
  const collapsible = useMemo(() => shouldCollapseContent(value, collapsedLines) && !forceExpanded, [value, collapsedLines, forceExpanded]);
  const bodyClassName = [
    className,
    "message-content",
    collapsible && !expanded ? "message-content-collapsed" : "",
  ].filter(Boolean).join(" ");

  const showAll = expanded || forceExpanded;
  if (renderMarkdown && format === "markdown") {
    return (
      <ExpandableContent expanded={showAll} collapsible={collapsible} onToggle={() => setExpanded((current) => !current)}>
        <MarkdownContent value={value} className={bodyClassName} highlight={highlight} find={find} />
      </ExpandableContent>
    );
  }
  return (
    <ExpandableContent expanded={showAll} collapsible={collapsible} onToggle={() => setExpanded((current) => !current)}>
      <div className={`${bodyClassName} prose-block`.trim()}>
        {find ? findText(value, find) : highlightText(value, highlight)}
      </div>
    </ExpandableContent>
  );
}

/*
 * The resource tab's locate action marks the bytes the resource row stands for,
 * so the reader can see the detection inside the message it came from.
 *
 * A path is stored with the Windows separators normalized but the conversation
 * may show the JSON-escaped spelling, so the escaped form is tried as a second
 * needle. A value that no longer occurs renders the text unchanged - the jump
 * still landed on the step, which is the part that matters.
 */
/*
 * The conversation finder marks every occurrence of the typed query. It is a
 * separate renderer from the audited-value highlight above: browser find is a
 * case-insensitive substring search and has no boundary rule, while a locator
 * marks one exact value and refuses to mark a prefix of a longer path.
 */
function findText(value, query) {
  const found = findMatches(value, query);
  if (!found) {
    return String(value || "");
  }
  return found.segments.map((segment, index) =>
    segment.hit ? (
      <mark className="content-find" key={`find-${index}`}>{segment.text}</mark>
    ) : (
      segment.text
    ),
  );
}

function highlightText(value, needle) {
  const text = String(value || "");
  const found = findHighlight(text, needle);
  if (!found) {
    return text;
  }
  const out = [];
  found.parts.forEach((piece, index) => {
    if (index > 0) {
      out.push(<mark className="content-hit" key={`content-hit-${index}`}>{found.needle}</mark>);
    }
    out.push(piece);
  });
  return out;
}

function ExpandableContent({ expanded, collapsible, onToggle, children }) {
  const { t } = useI18n();
  return (
    <div className={collapsible ? "message-content-wrap message-content-wrap-collapsible" : "message-content-wrap"}>
      {children}
      {collapsible ? (
        <button className="message-expand-button" type="button" onClick={onToggle} aria-expanded={expanded}>
          {expanded ? t("common.showLess") : t("common.showAll")}
        </button>
      ) : null}
    </div>
  );
}

function shouldCollapseContent(value, collapsedLines) {
  const text = String(value || "");
  if (!text.trim()) {
    return false;
  }
  const lineCount = text.split(/\r\n|\r|\n/).length;
  return lineCount > collapsedLines || text.length > 900;
}

/*
 * Markdown is a large dependency that only the trace detail page reaches, so it
 * is loaded on demand and the plain text is shown while it arrives. The fallback
 * uses the same classes, so a slow chunk is a moment of unstyled text rather than
 * an empty box.
 */
const MarkdownBlock = React.lazy(() => import("./MarkdownBlock"));

function MarkdownContent({ value, className = "", highlight = "", find = "" }) {
  return (
    <React.Suspense fallback={<div className={`${className} prose-block`.trim()}>{value}</div>}>
      <MarkdownBlock value={value} className={className} highlight={highlight} find={find} />
    </React.Suspense>
  );
}
