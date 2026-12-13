import { ChevronDown, ChevronRight } from "lucide-react";
import { useMemo, useState } from "react";
import { InlineTag } from "@/components/patterns/badges";
import { Button } from "@/components/ui/button";
import { Dialog, DialogClose, DialogContent, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { buildPathDocument, childJSONPath, describeJSONValue, joinJSONPath, parseNodePayload, previewJSONValue } from "@/lib/jsonTree";
import { cn } from "@/lib/utils";

/*
 * The parsed half of a trace, as a tree.
 *
 * It replaced a recursive renderer that opened every node it had: a request of
 * forty messages drew all forty, each with its own raw JSON block, and the
 * response half of the page was a search problem rather than a section. Here a
 * container is one row until it is opened, and the row carries the parser's name
 * for the value when it had one.
 *
 * Clicking a row opens the value in a dialog, which is how a long string - a
 * whole assistant message, the arguments of a call - is read without widening
 * the column it sits in.
 */

type Translate = (key: string, values?: Record<string, unknown>) => string;

/*
 * One node of the parsed exchange, as `GET /api/traces/{id}` returns it
 * (`internal/monitor.observationNodeView`). `raw` is the parser's own JSON for
 * the value: already decoded by the API, while a fixture may carry it as the
 * JSON text itself, which is why the tree parses it either way.
 */
export type ProtocolTreeNode = {
  id?: string;
  parent_id?: string;
  provider_type?: string;
  normalized_type?: string;
  role?: string;
  path?: string;
  index?: number;
  depth?: number;
  text_preview?: string;
  textPreview?: string;
  raw?: unknown;
  children?: ProtocolTreeNode[];
};

export type ProtocolTreeProps = {
  nodes?: ProtocolTreeNode[];
  t: Translate;
};

/*
 * What the dialog is showing: the value, the path it was read from, and the
 * parser's node for it when there is one. `path` is absent for an unplaced node
 * whose own path was empty.
 */
type TreeSelection = {
  node: ProtocolTreeNode | undefined;
  path: string | undefined;
  name: string | undefined;
  value: unknown;
  /* The payload text when the value was not JSON. The dialog re-reads it from
     the node's `raw`, so this field rides along unread; it is typed instead of
     dropped so the selection literal stays the one the JSX built. */
  text?: string;
};

type TreeNodeTone = "default" | "danger" | "gold" | "green" | "accent";

const TOOL_CALL_TYPES = new Set(["tool_call", "server_tool_call", "tool_call_delta"]);
const TOOL_RESULT_TYPES = new Set(["tool_result", "server_tool_result"]);
const FAILURE_TYPES = new Set(["error", "refusal", "safety"]);

/*
 * The tree is the parsed payload read as data, so it is monospaced at the
 * label size and indented by a guide line rather than by padding: a message
 * nested four levels deep still has to line up with its siblings. Every value
 * below repeats the box the legacy sheet drew, because the tokens stay on the
 * elements only as hooks.
 */
const TREE = "json-tree grid gap-0.5 font-mono text-sm";
const NODE = "json-node grid gap-0.5";
const NODE_CHILDREN = "json-node-children ml-2 grid gap-0.5 border-l border-border-subtle pl-3";
const NODE_ROW = "json-node-row flex min-w-0 items-center gap-0.5 pt-2";
const NODE_TOGGLE = cn(
  "json-node-toggle grid size-[18px] flex-none cursor-pointer place-items-center rounded-sm border-0 bg-transparent p-0 text-faint",
  "hover:bg-accent hover:text-foreground",
);
const NODE_TOGGLE_LEAF = "json-node-toggle json-node-toggle-leaf size-[18px] flex-none cursor-default";
const NODE_MAIN = cn(
  "json-node-main flex min-w-0 flex-1 cursor-pointer items-center gap-2 rounded-sm border-0 bg-transparent px-1.5 py-[3px] text-left",
  "font-mono text-sm text-foreground hover:bg-secondary",
);
const NODE_KEY = cn("json-node-key", "flex-none", "text-muted-foreground", "mono", "font-mono");
const NODE_VALUE = "json-node-value min-w-0 flex-1 truncate text-faint";
const NODE_TAGS = "json-node-tags flex-none";
const TAG_ROW = "trace-tag-group flex flex-wrap items-center gap-1.5";
const EYEBROW = "eyebrow m-0 mb-1 text-label font-semibold tracking-[0.08em] uppercase text-faint";
const VALUE_PRE = cn(
  "json-value-text m-0 max-h-[min(52vh,620px)] overflow-auto rounded-lg border border-border-subtle bg-secondary p-3.5",
  "font-mono text-sm whitespace-pre-wrap wrap-anywhere text-foreground",
);

function labelTone(label: string): TreeNodeTone {
  if (FAILURE_TYPES.has(label)) {
    return "danger";
  }
  if (TOOL_CALL_TYPES.has(label)) {
    return "gold";
  }
  if (TOOL_RESULT_TYPES.has(label)) {
    return "green";
  }
  if (label === "reasoning") {
    return "accent";
  }
  return "default";
}

export function ProtocolTree({ nodes = [], t }: ProtocolTreeProps) {
  const { document, nodesByPath, unplaced, rowPreviews } = useMemo(() => buildPathDocument(nodes), [nodes]);
  const [selected, setSelected] = useState<TreeSelection | null>(null);
  const entries = Object.entries(document);
  // The root is open and everything under it is closed: the reader sees the
  // shape of the payload - the keys the parser kept - without the page growing
  // by a row per message.
  const rootPath = "$";

  return (
    <>
      <div className={TREE}>
        {entries.map(([key, value]) => (
          <JSONNode
            key={key}
            name={key}
            value={value}
            path={joinJSONPath(rootPath, key)}
            depth={0}
            nodesByPath={nodesByPath}
            rowPreviews={rowPreviews}
            onSelect={setSelected}
            t={t}
          />
        ))}
        {/* A node whose path is not a JSON path - an entry-payload root, or a
            shape a parser invented - still has to be readable. */}
        {unplaced.map(({ node, payload }) => (
          <article className="json-node json-node-detached grid gap-0.5 pl-5" key={node.id || node.path}>
            <button
              type="button"
              className={NODE_MAIN}
              onClick={() =>
                setSelected({
                  node,
                  path: node.path,
                  name: node.path,
                  value: payload.ok ? payload.value : payload.text,
                  text: payload.ok ? "" : payload.text,
                })
              }
            >
              <span className={NODE_KEY}>{node.path || node.id}</span>
              <span className={NODE_VALUE}>{previewJSONValue(payload.ok ? payload.value : payload.text)}</span>
              <NodeLabel node={node} value={payload.ok ? payload.value : payload.text} />
            </button>
          </article>
        ))}
      </div>
      {selected ? (
        <ValueDialog
          selection={selected}
          onClose={() => setSelected(null)}
          onSelect={setSelected}
          nodesByPath={nodesByPath}
          rowPreviews={rowPreviews}
          t={t}
        />
      ) : null}
    </>
  );
}

type JSONNodeProps = {
  name: string;
  value: unknown;
  path: string;
  depth: number;
  nodesByPath: Map<string, ProtocolTreeNode>;
  rowPreviews: Map<string, string>;
  onSelect: (selection: TreeSelection) => void;
  t: Translate;
};

function JSONNode({ name, value, path, depth, nodesByPath, rowPreviews, onSelect, t }: JSONNodeProps) {
  const container = typeof value === "object" && value !== null;
  const [open, setOpen] = useState(false);
  const node = nodesByPath.get(path);
  const children = container ? Object.entries(value) : [];
  // The parser's own sentence for this value when it has one, and the shape of
  // the value otherwise.
  const shaped = previewJSONValue(value);
  const text = rowPreviews?.get(path) || "";
  const preview = text || shaped;

  return (
    <div className={NODE} data-depth={depth}>
      <div className={NODE_ROW}>
        {container ? (
          <button
            type="button"
            className={NODE_TOGGLE}
            aria-expanded={open}
            aria-label={t(open ? "traceDetail.collapseNode" : "traceDetail.expandNode", { name })}
            onClick={() => setOpen((current) => !current)}
          >
            {open ? <ChevronDown size={13} aria-hidden="true" /> : <ChevronRight size={13} aria-hidden="true" />}
          </button>
        ) : (
          <span className={NODE_TOGGLE_LEAF} aria-hidden="true" />
        )}
        <button
          type="button"
          className={NODE_MAIN}
          // The parser's own name for the value is the thing a reader came for,
          // and the modal is where the text behind a preview is read in full.
          title={text ? `${path} · ${shaped}` : path}
          onClick={() => onSelect({ node, path, name, value })}
        >
          <span className={NODE_KEY}>{name}</span>
          <span className={NODE_VALUE}>{preview}</span>
          <NodeLabel node={node} value={value} />
        </button>
      </div>
      {container && open ? (
        <div className={NODE_CHILDREN}>
          {children.map(([key, child]) => (
            <JSONNode
              key={key}
              name={key}
              value={child}
              path={childJSONPath(path, value, key)}
              depth={depth + 1}
              nodesByPath={nodesByPath}
              rowPreviews={rowPreviews}
              onSelect={onSelect}
              t={t}
            />
          ))}
        </div>
      ) : null}
    </div>
  );
}

/* The parser's tag for a row. It takes no translator: the label it shows is the
   parser's own vocabulary, which is never localized. */
type NodeLabelProps = {
  node: ProtocolTreeNode | undefined;
  value: unknown;
};

function NodeLabel({ node, value }: NodeLabelProps) {
  if (!node) {
    return null;
  }
  const { label } = describeJSONValue(node, value);
  const role = node.role ? ` · ${node.role}` : "";
  return (
    <span className={NODE_TAGS}>
      {/* `patterns/badges` has no default for `title`; passing it explicitly
          keeps the chip rendering without the attribute. */}
      <InlineTag tone={labelTone(label)} title={undefined}>
        {label}
        {role}
      </InlineTag>
    </span>
  );
}

type ValueDialogProps = {
  selection: TreeSelection;
  onClose: () => void;
  onSelect: (selection: TreeSelection) => void;
  nodesByPath: Map<string, ProtocolTreeNode>;
  rowPreviews: Map<string, string>;
  t: Translate;
};

function ValueDialog({ selection, onClose, onSelect, nodesByPath, rowPreviews, t }: ValueDialogProps) {
  const { value, node, path } = selection;
  const payload = parseNodePayload(node?.raw);
  // An error body the parser could not read as JSON is shown as what it is.
  const text = !payload.ok && payload.text ? payload.text : "";
  const container = typeof value === "object" && value !== null;

  return (
    <Dialog open onOpenChange={(next) => (next ? undefined : onClose())}>
      <DialogContent
        className="tool-modal w-[min(960px,calc(100vw_-_32px))] max-h-[min(82vh,920px)] overflow-auto rounded-xl border border-border bg-card p-[22px] shadow-[var(--shadow-lg)]"
        aria-describedby={undefined}
      >
        <DialogHeader className="tool-modal-head mb-3.5 flex flex-wrap items-start justify-between gap-4">
          <div>
            <p className={EYEBROW}>{t("traceDetail.jsonValue")}</p>
            {/* The path is the identity of the value: it is what the reader
                clicked, what the parser named, and what a finding cites. */}
            <DialogTitle className="mono font-mono wrap-anywhere">{path}</DialogTitle>
          </div>
          <DialogClose asChild>
            <Button variant="default" size="icon" aria-label={t("traceDetail.closeJsonValue")}>
              <span className="tool-modal-close font-sans text-base leading-none uppercase">x</span>
            </Button>
          </DialogClose>
        </DialogHeader>
        {node ? (
          <div className={TAG_ROW}>
            {node.normalized_type ? (
              <InlineTag tone={labelTone(node.normalized_type)} title={undefined}>
                {node.normalized_type}
              </InlineTag>
            ) : null}
            {node.provider_type && node.provider_type !== node.normalized_type ? (
              <InlineTag title={undefined}>{node.provider_type}</InlineTag>
            ) : null}
            {node.role ? <InlineTag title={undefined}>{node.role}</InlineTag> : null}
          </div>
        ) : null}
        {text ? (
          <pre className={VALUE_PRE}>{text}</pre>
        ) : container ? (
          <div
            className={cn(
              TREE,
              "json-tree-in-modal max-h-[min(52vh,620px)] overflow-auto rounded-lg border border-border-subtle bg-secondary p-2.5",
            )}
          >
            {Object.entries(value).map(([key, child]) => (
              <JSONNode
                key={key}
                name={key}
                value={child}
                path={childJSONPath(path, value, key)}
                depth={0}
                nodesByPath={nodesByPath}
                rowPreviews={rowPreviews}
                // Drilling further stays in the dialog rather than closing it
                // and looking for the same value in the page behind it.
                onSelect={onSelect}
                t={t}
              />
            ))}
          </div>
        ) : (
          <pre className={VALUE_PRE}>{typeof value === "string" ? value : JSON.stringify(value, null, 2)}</pre>
        )}
      </DialogContent>
    </Dialog>
  );
}
