import * as Collapsible from "@radix-ui/react-collapsible";
import type React from "react";
import { lazy, Suspense, useMemo, useState } from "react";
import { findHighlight, findMatches } from "@/lib/highlight";
import { useI18n } from "@/lib/i18n";
import { formatRawNumber } from "@/lib/monitor";
import { cn } from "@/lib/utils";

/*
 * The shared display primitives: a disclosure, a stat tile, a code block and the
 * body of a conversation message.
 *
 * This replaces the retired components/common/Display.jsx with the same
 * four exports and the same props, so a page can move its import without
 * touching a call site. Every legacy class name stays on its element
 * (`collapse-card`, `collapse-head`, `collapse-body`, `stat-card`,
 * `stat-detail`, `code-block`, `message-content`, `message-content-collapsed`,
 * `content-find`, `content-hit`): the smoke suite queries them, and the pages
 * that are still `.jsx` address them from their own stylesheets.
 *
 * Two facts about the cascade shape everything below. A utility outranks a
 * legacy rule whatever that rule's specificity, so each contextual rule these
 * elements used to inherit - a tile inside a `.hero-grid`, a disclosure inside a
 * card - is restated here as a parent variant instead of being left to the
 * sheet. And a utility is also why the fade under a clamped message is still a
 * stylesheet rule: its colour depends on which kind of message the block belongs
 * to and on the theme, and those variants belong to the pages that own them.
 */

/* ------------------------------------------------------------------ card */

/*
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
export type CollapsibleCardProps = {
  title: React.ReactNode;
  subtitle?: React.ReactNode;
  defaultOpen?: boolean;
  children?: React.ReactNode;
  /** An extra class for the body; `collapse-plain` is the one callers pass. */
  bodyClassName?: string;
};

/*
 * The surface is `styles/components.css`'s shared card, and the one contextual
 * rule that used to reach it flattens a disclosure that sits inside a card so it
 * does not become a frame inside a frame. That rule has to be restated per
 * ancestor: a utility wins over it, and the console has two such containers.
 */
const COLLAPSE_CARD = cn(
  "collapse-card overflow-hidden rounded-lg border border-border-subtle bg-card",
  "[[data-slot=card]_.timeline-card_&]:border-0 [[data-slot=card]_.timeline-card_&]:rounded-none [[data-slot=card]_.timeline-card_&]:bg-transparent",
  "[[data-slot=card]_.routing-decision-panel_&]:border-0 [[data-slot=card]_.routing-decision-panel_&]:rounded-none [[data-slot=card]_.routing-decision-panel_&]:bg-transparent",
);

const COLLAPSE_HEAD =
  "collapse-head flex w-full cursor-pointer items-center justify-between gap-3 border-0 bg-transparent px-4 py-3 text-left text-foreground";

/*
 * The subtitle and the show/hide label are both the muted second line of the
 * head; they were styled by one descendant rule, which is why they share a
 * class string rather than a class name.
 */
const COLLAPSE_HEAD_META = "font-sans text-[length:var(--text-sm)] text-faint";

export function CollapsibleCard({ title, subtitle, defaultOpen = false, children, bodyClassName = "" }: CollapsibleCardProps) {
  const { t } = useI18n();
  const [open, setOpen] = useState(defaultOpen);

  return (
    <Collapsible.Root asChild open={open} onOpenChange={setOpen}>
      <section className={COLLAPSE_CARD}>
        <Collapsible.Trigger asChild>
          <button className={COLLAPSE_HEAD} type="button">
            <div>
              <strong className="block">{title}</strong>
              {subtitle ? <span className={COLLAPSE_HEAD_META}>{subtitle}</span> : null}
            </div>
            <span className={COLLAPSE_HEAD_META}>{open ? t("common.hide") : t("common.show")}</span>
          </button>
        </Collapsible.Trigger>
        <Collapsible.Content asChild>
          {/* `collapse-plain` drops the top padding of a body whose first child
              is already flush with the head; a caller's class has to keep
              working, so the variant is written against the same element. */}
          <div className={cn("collapse-body border-t border-border-subtle p-4", "[&.collapse-plain]:pt-0", bodyClassName)}>{children}</div>
        </Collapsible.Content>
      </section>
    </Collapsible.Root>
  );
}

/* ------------------------------------------------------------- stat tile */

/*
 * The legacy tile, kept for the pages that have not moved to `StatStrip` yet.
 * It is two shapes in one component: a card of its own, and - inside a
 * `.hero-grid` - a cell of the readout strip, where the strip owns the frame and
 * the cell owns only its divider.
 *
 * `styles/console.css` drew the second shape with descendant rules. Those rules
 * lose to a utility, so the strip's geometry is written here as parent variants,
 * including the two breakpoints where the row becomes two columns and the
 * dividers follow. A migrated page uses `Stat`/`StatStrip` instead and gets the
 * same picture from one component.
 */
const STAT_CARD = cn(
  "stat-card relative flex min-w-0 flex-col gap-1 overflow-visible rounded-lg border border-border-subtle bg-card p-4 shadow-[var(--edge-highlight)]",
  // The easing is written as the token itself rather than as `ease-out-soft`:
  // the utility inlines the Tailwind theme's curve, while every legacy rule
  // resolves `--ease-out-soft` from tokens.css.
  "transition-[border-color,box-shadow,transform] duration-[180ms] ease-[var(--ease-out-soft)]",
  "[.hero-grid_&]:gap-0.5 [.hero-grid_&]:rounded-none [.hero-grid_&]:border-0 [.hero-grid_&]:border-r [.hero-grid_&]:border-border-subtle",
  "[.hero-grid_&]:bg-transparent [.hero-grid_&]:px-4 [.hero-grid_&]:py-3 [.hero-grid_&]:shadow-none [.hero-grid_&]:last:border-r-0",
  "[[data-slot=card]_.hero-grid_&]:px-4 [[data-slot=card]_.hero-grid_&]:py-2.5 [[data-slot=card]_.hero-grid_&]:first:pl-0 [[data-slot=card]_.hero-grid_&]:last:pr-0",
  "[.hero-grid_&]:max-[900px]:border-b [.hero-grid_&]:max-[900px]:border-border-subtle [.hero-grid_&]:max-[900px]:even:border-r-0",
  "[.hero-grid_&]:max-[900px]:nth-last-[-n+2]:border-b-0 [.hero-grid_&]:max-[720px]:px-3 [.hero-grid_&]:max-[720px]:py-2.5",
);

const STAT_LABEL = "font-sans text-label font-medium tracking-[0.06em] uppercase text-faint";

/*
 * The value carries the emphasis, so it is the only element with a size of its
 * own: 26px on a card, 24px in a strip, 22px on a phone, and two steps down when
 * it is monospaced. The mono step is written as a compound so it also outranks
 * the phone rule, which is what the sheet's specificity did.
 */
const STAT_VALUE = cn(
  "font-sans text-[1.625rem] leading-[1.15] font-semibold tracking-[-0.02em] [word-break:break-word] tabular-nums",
  "[.hero-grid_.stat-card_&]:text-[1.5rem] [.hero-grid_.stat-card_&]:max-[720px]:text-[1.375rem]",
);

const STAT_VALUE_MONO = cn("font-mono text-[1.25rem]", "[.hero-grid_.stat-card_&]:[&.mono]:text-[1.125rem]");

const STAT_DETAIL = cn(
  "stat-detail font-sans text-sm leading-[1.45] text-faint",
  "[.hero-grid_.stat-card_&]:text-xs [.hero-grid_.stat-card_&]:leading-[1.4]",
);

/*
 * The tone classes 150 call sites already pass, mapped onto the tokens that
 * carry the same hue. An accent this map does not know keeps its legacy rule:
 * emitting the default colour over it would paint every unknown tone as plain
 * text, which is a silent change rather than a fallback.
 */
const ACCENT_VALUE: Record<string, string> = {
  "accent-green": "text-success",
  "accent-red": "text-danger",
  "accent-gold": "text-warning",
  "system-fact-warn": "text-warning",
};

export type StatCardProps = {
  label: React.ReactNode;
  value: React.ReactNode;
  /** A legacy tone class (`accent-green`, `accent-red`, `accent-gold`). */
  accent?: string;
  detail?: React.ReactNode;
  mono?: boolean;
  title?: string;
};

export function StatCard({ label, value, accent = "", detail = "", mono = false, title = "" }: StatCardProps) {
  return (
    <article className={cn(STAT_CARD, accent)} title={title || rawValueTitle(value)}>
      <span className={STAT_LABEL}>{label}</span>
      <strong className={cn(STAT_VALUE, mono && "mono", mono && STAT_VALUE_MONO, accent ? ACCENT_VALUE[accent] : "text-foreground")}>
        {value}
      </strong>
      {detail ? <small className={cn(STAT_DETAIL, mono && "mono font-mono")}>{detail}</small> : null}
    </article>
  );
}

/**
 * A scaled value ("824M") is a magnitude, not a count: the exact figure is what
 * the reader is hovering for, so a numeric value carries it in the tooltip
 * unless the caller wrote its own title.
 */
function rawValueTitle(value: React.ReactNode): string {
  return typeof value === "number" ? formatRawNumber(value) : "";
}

/* ------------------------------------------------------------ code block */

export type CodeBlockProps = {
  value: React.ReactNode;
};

/*
 * One shape for every payload the console prints verbatim - a tool schema, a
 * request body, an audit excerpt - so a reader learns it once. The inset surface
 * is what separates it from the card it sits in; the sheet's one contextual rule
 * (a bounded height inside the audit grid) sets nothing this string sets, so it
 * keeps applying.
 */
const CODE_BLOCK = cn(
  "code-block m-0 overflow-auto rounded-md border border-border-subtle bg-input p-3",
  "font-mono text-xs leading-[1.6] whitespace-pre-wrap [word-break:break-word] text-muted-foreground",
);

export function CodeBlock({ value }: CodeBlockProps) {
  return <pre className={CODE_BLOCK}>{value}</pre>;
}

/* -------------------------------------------------------- message content */

export type MessageContentProps = {
  value: string;
  format?: string;
  renderMarkdown?: boolean;
  className?: string;
  collapsedLines?: number;
  forceExpanded?: boolean;
  highlight?: string;
  find?: string;
};

/*
 * The two marks the reader can land on inside a message.
 *
 * A find hit is a substring they typed, so it keeps the browser's familiar
 * yellow-ish read; a locate hit is the one audited value a resource row stands
 * for, so it is tinted with the accent and outlined. They are separate renderers
 * because browser find is a case-insensitive substring search with no boundary
 * rule, while a locator marks one exact value and refuses to mark a prefix of a
 * longer path.
 */
const FIND_MARK = "content-find px-px rounded-[2px] bg-[color-mix(in_srgb,var(--warning-solid)_30%,transparent)] text-inherit";
const HIT_MARK = "content-hit px-px rounded-[3px] bg-brand-soft text-brand-hover shadow-[inset_0_0_0_1px_var(--color-brand-border)]";

/*
 * The clamp is a stylesheet constant: `collapsedLines` decides whether a block
 * is collapsible, and the sheet decides how tall the collapsed block is. Keeping
 * the two apart is why a caller that asks for twelve lines still sees ten.
 */
const MESSAGE_COLLAPSED = "message-content-collapsed max-h-[calc(10*1.55em)] overflow-hidden";

const MESSAGE_EXPAND_BUTTON = cn(
  "message-expand-button min-h-[30px] cursor-pointer justify-self-start rounded-md border border-border-subtle bg-input",
  "px-[0.62rem] py-[0.34rem] font-sans text-[0.78rem] leading-none text-brand",
  "hover:border-border hover:bg-brand-soft",
);

/*
 * Plain text is rendered as it was sent, so the block keeps the source's own
 * line breaks and breaks a long path rather than scrolling it sideways.
 */
const PROSE_BLOCK = "prose-block whitespace-pre-wrap [word-break:break-word]";

/*
 * A collapsed block still puts every character in the DOM, and a recorded
 * exchange can carry a multi-megabyte message. Render the first slice until the
 * reader explicitly expands it; the full value stays in memory for that click
 * (and for a locate/search that has already asked for the whole text).
 */
const MESSAGE_RENDER_PREVIEW_CHARS = 16000;

function clipMessageText(value: string, limit: number): string {
  const text = String(value || "");
  if (text.length <= limit) {
    return text;
  }
  let cut = limit;
  const last = text.charCodeAt(cut - 1);
  if (last >= 0xd800 && last <= 0xdbff) {
    cut -= 1;
  }
  return `${text.slice(0, cut)}…`;
}

export function MessageContent({
  value,
  format,
  renderMarkdown,
  className = "",
  collapsedLines = 10,
  forceExpanded = false,
  highlight = "",
  find = "",
}: MessageContentProps) {
  const [expanded, setExpanded] = useState(false);
  // `forceExpanded` is how a caller that jumped to this content - the trace
  // page's conversation, landing on a finding's anchor - shows it open without
  // owning the disclosure state: a clamped block would hide the very sentence
  // the link was about.
  const collapsible = useMemo(() => shouldCollapseContent(value, collapsedLines) && !forceExpanded, [value, collapsedLines, forceExpanded]);
  // The line height stays a stylesheet rule on purpose: the callers that pass
  // `session-trajectory-message` set their own, and a utility would outrank it.
  const bodyClassName = cn(className, "message-content relative", collapsible && !expanded && MESSAGE_COLLAPSED);
  const toggle = () => setExpanded((current) => !current);
  const showAll = expanded || forceExpanded;
  const displayValue = useMemo(
    () => (showAll || highlight || find ? String(value || "") : clipMessageText(String(value || ""), MESSAGE_RENDER_PREVIEW_CHARS)),
    [value, showAll, highlight, find],
  );

  if (renderMarkdown && format === "markdown") {
    return (
      <ExpandableContent expanded={showAll} collapsible={collapsible} onToggle={toggle}>
        <MarkdownContent value={displayValue} className={bodyClassName} highlight={highlight} find={find} />
      </ExpandableContent>
    );
  }
  return (
    <ExpandableContent expanded={showAll} collapsible={collapsible} onToggle={toggle}>
      <div className={cn(bodyClassName, PROSE_BLOCK)}>{find ? findText(displayValue, find) : highlightText(displayValue, highlight)}</div>
    </ExpandableContent>
  );
}

/*
 * A mark is keyed by where it starts in the source rather than by its position
 * in the list: the list is rebuilt on every render and the same query can hit
 * the same words twice, so only an offset into the text is both stable and
 * unique.
 */
function findText(value: string, query: string): React.ReactNode {
  const found = findMatches(value, query);
  if (!found) {
    return String(value || "");
  }
  let cursor = 0;
  return found.segments.map((segment) => {
    const key = `find-${cursor}`;
    cursor += segment.text.length;
    return segment.hit ? (
      <mark className={FIND_MARK} key={key}>
        {segment.text}
      </mark>
    ) : (
      segment.text
    );
  });
}

function highlightText(value: string, needle: string): React.ReactNode {
  const text = String(value || "");
  const found = findHighlight(text, needle);
  if (!found) {
    return text;
  }
  const out: React.ReactNode[] = [];
  let cursor = 0;
  found.parts.forEach((piece, index) => {
    if (index > 0) {
      out.push(
        <mark className={HIT_MARK} key={`content-hit-${cursor}`}>
          {found.needle}
        </mark>,
      );
      cursor += found.needle.length;
    }
    out.push(piece);
    cursor += piece.length;
  });
  return out;
}

type ExpandableContentProps = {
  expanded: boolean;
  collapsible: boolean;
  onToggle: () => void;
  children: React.ReactNode;
};

/*
 * `message-content-wrap-collapsible` is kept for the fade under a clamped block:
 * the gradient's colour is chosen by the kind of message the block belongs to
 * and by the theme, which is four rules in the page sheets and not something
 * this component can know.
 */
function ExpandableContent({ expanded, collapsible, onToggle, children }: ExpandableContentProps) {
  const { t } = useI18n();
  return (
    <div className={cn("message-content-wrap grid gap-2.5", collapsible && "message-content-wrap-collapsible")}>
      {children}
      {collapsible ? (
        <button className={MESSAGE_EXPAND_BUTTON} type="button" onClick={onToggle} aria-expanded={expanded}>
          {expanded ? t("common.showLess") : t("common.showAll")}
        </button>
      ) : null}
    </div>
  );
}

function shouldCollapseContent(value: string, collapsedLines: number): boolean {
  const text = String(value || "");
  if (!text.trim()) {
    return false;
  }
  // The length check is enough to know this collapses; splitting a multi-
  // megabyte message by line before this check only copies it for nothing.
  if (text.length > 900) {
    return true;
  }
  const lineCount = text.split(/\r\n|\r|\n/).length;
  return lineCount > collapsedLines;
}

/*
 * Markdown is a large dependency that only the trace detail page reaches, so it
 * is loaded on demand and the plain text is shown while it arrives. The fallback
 * uses the same classes, so a slow chunk is a moment of unstyled text rather than
 * an empty box.
 */
const MarkdownBlock = lazy(() => import("./markdown-block"));

type MarkdownContentProps = {
  value: string;
  className?: string;
  highlight?: string;
  find?: string;
};

function MarkdownContent({ value, className = "", highlight = "", find = "" }: MarkdownContentProps) {
  return (
    <Suspense fallback={<div className={cn(className, PROSE_BLOCK)}>{value}</div>}>
      <MarkdownBlock value={value} className={className} highlight={highlight} find={find} />
    </Suspense>
  );
}
