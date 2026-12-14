import type { ElementContent, Root, RootContent, Text } from "hast";
import ReactMarkdown, { type Components, type Options } from "react-markdown";
import remarkGfm from "remark-gfm";
import { findHighlight, findMatches } from "@/lib/highlight";
import { cn } from "@/lib/utils";

/*
 * Markdown rendering, on react-markdown + remark-gfm.
 *
 * It replaces a ~70-line hand-written renderer that escaped the source and then
 * applied regular expressions to the escaped string. That approach cannot be
 * made correct: inline formatting was applied after code spans were extracted,
 * so `**x**` inside backticks came out bold, and every construct outside the
 * seven it knew - tables, task lists, strikethrough, nested lists - arrived as
 * literal punctuation. This parses to an AST instead, renders real React
 * elements, and needs no `dangerouslySetInnerHTML`.
 *
 * It is a separate module because it is a large dependency for something only
 * the trace detail page uses, and it is loaded through `React.lazy` so it stays
 * out of the entry chunk. `common/MarkdownBlock.jsx` is now a one-line
 * re-export of this file, so that dynamic import - and the chunk it pulls in -
 * is still the same one.
 *
 * The wrapper keeps `.prose-block.rendered-markdown`, which is what the
 * stylesheet and the smoke suite target, and `pre` keeps `.md-pre`. Raw HTML in
 * the source is not rendered: react-markdown ignores it without a rehype
 * plugin, and its default `urlTransform` drops `javascript:` and the other
 * unsafe link protocols, so the escaping the hand-written version did by hand is
 * structural here.
 */
const REMARK_PLUGINS: NonNullable<Options["remarkPlugins"]> = [remarkGfm];

/*
 * The typography of the rendered Markdown, restated from the legacy rules in
 * `styles.css` as descendant variants on the wrapper rather than as one custom
 * component per tag.
 *
 * The reason is the DOM. A wrapper-level variant adds no element and no
 * attribute of its own, so everything react-markdown produces stays exactly as
 * the parser made it - including `pre.md-pre > code`, which the smoke suite
 * queries, and the task-list checkbox, whose props a re-spreading component
 * would have to reproduce by hand. Utilities outrank the legacy layer whatever
 * their specificity (see `styles/tailwind.css`), so these restate the legacy
 * values instead of correcting them, and a property not named here still comes
 * from the legacy rule.
 *
 * Two names read oddly and are deliberate: `bg-input` is the theme's spelling
 * of the inset surface the legacy sheets call `--surface-inset`, and
 * `text-muted-foreground` is `--muted`.
 */
const PROSE = [
  // .prose-block
  "whitespace-pre-wrap [word-break:break-word]",
  // .rendered-markdown > :first-child, > :last-child
  "[&>:first-child]:mt-0 [&>:last-child]:mb-0",
  // .rendered-markdown p, ul, ol, blockquote, pre, h1..h6 { margin: 0 0 12px }.
  // `mx-0` is not decoration: a blockquote's user-agent margin is 1em 40px, so
  // the inline half of the shorthand is what keeps it flush with the text.
  "[&_:is(p,ul,ol,blockquote,pre,h1,h2,h3,h4,h5,h6)]:mx-0 [&_:is(p,ul,ol,blockquote,pre,h1,h2,h3,h4,h5,h6)]:mt-0 [&_:is(p,ul,ol,blockquote,pre,h1,h2,h3,h4,h5,h6)]:mb-3",
  // .rendered-markdown ul, ol { padding-left: 1.4rem }
  "[&_:is(ul,ol)]:pl-[1.4rem]",
  // .rendered-markdown blockquote
  "[&_blockquote]:border-l-2 [&_blockquote]:border-brand-border [&_blockquote]:pl-[14px] [&_blockquote]:text-muted-foreground",
  // .rendered-markdown code
  "[&_code]:rounded-md [&_code]:bg-input [&_code]:px-[0.35rem] [&_code]:py-[0.12rem] [&_code]:font-mono [&_code]:text-sm",
  // .rendered-markdown .md-pre
  "[&_.md-pre]:mt-0 [&_.md-pre]:mb-3 [&_.md-pre]:overflow-auto [&_.md-pre]:rounded-lg [&_.md-pre]:bg-input [&_.md-pre]:p-4 [&_.md-pre]:text-foreground",
  // .rendered-markdown .md-pre code
  "[&_.md-pre_code]:block [&_.md-pre_code]:rounded-none [&_.md-pre_code]:bg-transparent [&_.md-pre_code]:p-0 [&_.md-pre_code]:text-inherit [&_.md-pre_code]:whitespace-pre-wrap",
  // .rendered-markdown a
  "[&_a]:text-brand [&_a]:underline",
  // .rendered-markdown table
  "[&_table]:mx-0 [&_table]:mt-0 [&_table]:mb-3 [&_table]:w-full [&_table]:border-collapse [&_table]:text-sm",
  // .rendered-markdown th, td
  "[&_:is(th,td)]:border [&_:is(th,td)]:border-border-subtle [&_:is(th,td)]:px-2.5 [&_:is(th,td)]:py-1.5 [&_:is(th,td)]:text-left",
  // .rendered-markdown th
  "[&_th]:bg-input [&_th]:font-semibold",
  // .rendered-markdown del
  "[&_del]:text-muted-foreground",
  // .rendered-markdown input[type="checkbox"]
  "[&_input[type=checkbox]]:mr-1.5",
  // .rendered-markdown li:has(> input[type="checkbox"])
  "[&_li:has(>input[type=checkbox])]:ml-[-1.1rem] [&_li:has(>input[type=checkbox])]:list-none",
].join(" ");

/*
 * Both marks keep their legacy class name, because both are addressed from
 * outside this module: the resource locator and the conversation finder query
 * `mark.content-hit` and `mark.content-find`, and the finder toggles
 * `content-find-active` on the node itself as the reader steps through hits.
 *
 * That toggle is why the find mark carries only its geometry here. A utility
 * outranks the legacy layer, so a fill declared in this module would beat the
 * active state's own background and the current hit would stop being
 * distinguishable. The hit mark has no such second state, so it is complete.
 */
const HIT_CLASS = ["content-hit", "px-[1px] rounded-(--radius-xs) bg-brand-soft text-brand-hover ring-1 ring-inset ring-brand-border"];
const FIND_CLASS = ["content-find", "px-[1px] rounded-(--radius-xs)"];

type MarkOptions = { value?: string };
type RehypePlugin = (options?: MarkOptions) => (tree: Root) => void;

/*
 * The walk both passes share. It is written against the shape rather than
 * against `Element`, because the same visitor has to enter the root and any
 * element below it, and because a node it does not recognise has to be left
 * alone rather than rebuilt.
 */
function splitTextNodes(tree: Root, split: (node: Text) => ElementContent[]): void {
  const visit = (node: unknown): void => {
    if (!hasChildren(node)) {
      return;
    }
    const next: RootContent[] = [];
    for (const child of node.children) {
      if (child.type === "text") {
        next.push(...split(child));
      } else {
        visit(child);
        next.push(child);
      }
    }
    node.children = next;
  };
  visit(tree);
}

function hasChildren(node: unknown): node is { children: RootContent[] } {
  return typeof node === "object" && node !== null && Array.isArray((node as { children?: unknown }).children);
}

/*
 * The resource locate action marks its value inside rendered Markdown without
 * touching the source: the tree is already parsed, so a text node is where the
 * value can be split into text + <mark> + text and nothing else changes. Splitting
 * the Markdown source first would break emphasis and code spans.
 */
const rehypeHighlight: RehypePlugin = (options = {}) => {
  const value = options.value || "";
  return (tree) => {
    splitTextNodes(tree, (node) => highlightTextNode(node, value));
  };
};

/*
 * The finder's Markdown pass. It uses the same text-node strategy as the
 * audited-value highlight, but matches case-insensitively and marks every
 * occurrence, which is what a browser find bar does.
 */
const rehypeFind: RehypePlugin = (options = {}) => {
  const query = options.value || "";
  return (tree) => {
    splitTextNodes(tree, (node) => findTextNodes(node, query));
  };
};

function findTextNodes(node: Text, query: string): ElementContent[] {
  const found = findMatches(node.value, query);
  if (!found) {
    return [node];
  }
  const out: ElementContent[] = [];
  for (const segment of found.segments) {
    if (!segment.text) {
      continue;
    }
    out.push(
      segment.hit
        ? {
            type: "element",
            tagName: "mark",
            properties: { className: FIND_CLASS },
            children: [{ type: "text", value: segment.text }],
          }
        : { type: "text", value: segment.text },
    );
  }
  return out;
}

function highlightTextNode(node: Text, value: string): ElementContent[] {
  const found = findHighlight(node.value, value);
  if (!found) {
    return [node];
  }
  const out: ElementContent[] = [];
  found.parts.forEach((piece, index) => {
    if (index > 0) {
      out.push({
        type: "element",
        tagName: "mark",
        properties: { className: HIT_CLASS },
        children: [{ type: "text", value: found.needle }],
      });
    }
    if (piece) {
      out.push({ type: "text", value: piece });
    }
  });
  return out;
}

const COMPONENTS: Components = {
  pre: ({ node: _node, className, ...props }) => <pre className={className ? `md-pre ${className}` : "md-pre"} {...props} />,
  a: ({ node: _node, ...props }) => <a target="_blank" rel="noreferrer" {...props} />,
};

export type MarkdownBlockProps = {
  value?: string;
  className?: string;
  /** The audited value the resource locator marks, once per block. */
  highlight?: string;
  /** The conversation finder's query; every occurrence is marked. */
  find?: string;
};

export default function MarkdownBlock({ value = "", className = "", highlight = "", find = "" }: MarkdownBlockProps) {
  const rehypePlugins: NonNullable<Options["rehypePlugins"]> = find
    ? [[rehypeFind, { value: find }]]
    : highlight
      ? [[rehypeHighlight, { value: highlight }]]
      : [];
  return (
    <div className={cn(className, "prose-block rendered-markdown", PROSE)}>
      <ReactMarkdown remarkPlugins={REMARK_PLUGINS} rehypePlugins={rehypePlugins} components={COMPONENTS}>
        {String(value || "")}
      </ReactMarkdown>
    </div>
  );
}
