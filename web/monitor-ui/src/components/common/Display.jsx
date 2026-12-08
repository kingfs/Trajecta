import React, { useMemo, useState } from "react";
import * as Collapsible from "@radix-ui/react-collapsible";
import { useI18n } from "../../lib/i18n";
import { findHighlight, findMatches } from "../../lib/highlight";
import { formatRawNumber } from "../../lib/monitor";
import { MetricTile } from "../ui/metric-tile";
import { cn } from "../../lib/utils";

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
  // `collapse-plain` is the trace page's way of asking the body for no top
  // padding. It is translated here rather than forwarded: a utility would
  // out-rank its stylesheet rule and silently put the padding back, so the old
  // modifier would stop working the day it became a utility.
  const body = bodyClassName.includes("collapse-plain") ? "px-4 pt-0 pb-4" : cn("p-4", bodyClassName);

  return (
    <Collapsible.Root asChild open={open} onOpenChange={setOpen}>
      <section className="overflow-hidden rounded-lg border border-border-subtle bg-card">
        <Collapsible.Trigger asChild>
          <button
            className="flex w-full cursor-pointer items-center justify-between gap-3 rounded-none border-0 bg-transparent px-4 py-3 text-left text-foreground outline-none focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-inset"
            type="button"
          >
            <span className="min-w-0">
              <strong className="block text-sm font-semibold text-foreground">{title}</strong>
              {subtitle ? <span className="block truncate text-xs text-faint">{subtitle}</span> : null}
            </span>
            <span className="shrink-0 text-xs text-faint">{open ? t("common.hide") : t("common.show")}</span>
          </button>
        </Collapsible.Trigger>
        <Collapsible.Content asChild>
          <div className={cn("border-t border-border-subtle", body)}>{children}</div>
        </Collapsible.Content>
      </section>
    </Collapsible.Root>
  );
}

// A stat tile answers "what is the number" and "which way is it going"; the two
// are the kit's MetricTile. `accent` is the old prop name for the colour of the
// value, and the three values it takes are the status verdicts a tile can
// report, so they map onto the tile's tones rather than onto raw classes.
const STAT_TONES = {
  "accent-green": "success",
  "accent-red": "danger",
  "accent-gold": "warning",
};

export function StatCard({ label, value, accent = "", detail = "", mono = false, title = "" }) {
  return (
    <MetricTile
      label={label}
      value={<span className={mono ? "font-mono" : undefined}>{value}</span>}
      detail={detail ? <span className={mono ? "font-mono" : undefined}>{detail}</span> : undefined}
      tone={STAT_TONES[accent] || "default"}
      title={title || rawValueTitle(value)}
    />
  );
}

function rawValueTitle(value) {
  if (typeof value === "number") {
    return formatRawNumber(value);
  }
  return "";
}

export function CodeBlock({ value }) {
  return (
    <pre className="m-0 overflow-auto rounded-md border border-border-subtle bg-[var(--surface-inset)] p-3 font-mono text-xs leading-relaxed break-words whitespace-pre-wrap text-muted-foreground">
      {value}
    </pre>
  );
}

export function MessageContent({ value, format, renderMarkdown, className = "", collapsedLines = 10, forceExpanded = false, highlight = "", find = "" }) {
  const [expanded, setExpanded] = useState(false);
  // `forceExpanded` is how a caller that jumped to this content - the trace
  // page's conversation, landing on a finding's anchor - shows it open without
  // owning the disclosure state: a clamped block would hide the very sentence
  // the link was about.
  const collapsible = useMemo(() => shouldCollapseContent(value, collapsedLines) && !forceExpanded, [value, collapsedLines, forceExpanded]);
  // The collapse chain stays a class contract rather than a set of utilities:
  // the clamped height and the fade that says "there is more" are keyed to the
  // message's role by the conversation stylesheet (`.message-assistant
  // .message-content-collapsed::after` and its tool variant), which this lane
  // does not own. Restyling the wrapper here would drop the fade for every
  // tool result the trace page renders.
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
    <div className={cn("grid gap-[10px] message-content-wrap", collapsible && "message-content-wrap-collapsible")}>
      {children}
      {collapsible ? (
        <button
          className="min-h-[30px] cursor-pointer justify-self-start rounded-md border border-border bg-[var(--surface-inset)] px-2.5 py-1 text-xs leading-none text-brand outline-none hover:border-border-strong hover:bg-brand-soft focus-visible:ring-2 focus-visible:ring-ring"
          type="button"
          onClick={onToggle}
          aria-expanded={expanded}
        >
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
 *
 * The plain-text box keeps `.prose-block`: it is the one class that decides how
 * a model's raw output wraps, and the rendered-markdown path shares it. It is a
 * content-rendering rule, not a wrapper, so it stays with the conversation.
 */
const MarkdownBlock = React.lazy(() => import("./MarkdownBlock"));

function MarkdownContent({ value, className = "", highlight = "", find = "" }) {
  return (
    <React.Suspense fallback={<div className={`${className} prose-block`.trim()}>{value}</div>}>
      <MarkdownBlock value={value} className={className} highlight={highlight} find={find} />
    </React.Suspense>
  );
}
