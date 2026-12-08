import React, { useMemo, useState } from "react";
import { ChevronDown, ChevronRight, X } from "lucide-react";
import { Dialog, DialogClose, DialogContent, DialogHeader, DialogTitle } from "../ui/dialog";
import { Button } from "../ui/button";
import { Badge } from "../ui/badge";
import { buildPathDocument, childJSONPath, describeJSONValue, joinJSONPath, parseNodePayload, previewJSONValue } from "../../lib/jsonTree";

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
 *
 * The tree is a list, not a table: a row is a chevron, a key and a preview, and
 * the depth is a left padding rather than a nested box, so a deep payload stays
 * one scannable column.
 */

const TOOL_CALL_TYPES = new Set(["tool_call", "server_tool_call", "tool_call_delta"]);
const TOOL_RESULT_TYPES = new Set(["tool_result", "server_tool_result"]);
const FAILURE_TYPES = new Set(["error", "refusal", "safety"]);

const INDENT = 14;

function labelTone(label) {
  if (FAILURE_TYPES.has(label)) {
    return "danger";
  }
  if (TOOL_CALL_TYPES.has(label)) {
    return "warning";
  }
  if (TOOL_RESULT_TYPES.has(label)) {
    return "success";
  }
  if (label === "reasoning") {
    return "accent";
  }
  return "default";
}

export function ProtocolTree({ nodes = [], t }) {
  const { document, nodesByPath, unplaced, rowPreviews } = useMemo(() => buildPathDocument(nodes), [nodes]);
  const [selected, setSelected] = useState(null);
  const entries = Object.entries(document);
  // The root is open and everything under it is closed: the reader sees the
  // shape of the payload - the keys the parser kept - without the page growing
  // by a row per message.
  const rootPath = "$";

  return (
    <>
      <ul className="flex min-w-0 flex-col gap-px">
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
          <li key={node.id || node.path} className="min-w-0">
            <button
              type="button"
              className="flex w-full min-w-0 items-center gap-2 rounded-sm px-1.5 py-1 text-left outline-none hover:bg-accent focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-inset"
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
              <span className="truncate font-mono text-label text-brand">{node.path || node.id}</span>
              <span className="min-w-0 flex-1 truncate text-xs text-muted-foreground">
                {previewJSONValue(payload.ok ? payload.value : payload.text)}
              </span>
              <NodeLabel node={node} value={payload.ok ? payload.value : payload.text} t={t} />
            </button>
          </li>
        ))}
      </ul>
      {selected ? (
        <ValueDialog selection={selected} onClose={() => setSelected(null)} onSelect={setSelected} nodesByPath={nodesByPath} rowPreviews={rowPreviews} t={t} />
      ) : null}
    </>
  );
}

function JSONNode({ name, value, path, depth, nodesByPath, rowPreviews, onSelect, t }) {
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
    <li className="min-w-0">
      <div className="flex min-w-0 items-center gap-1" style={{ paddingLeft: depth * INDENT }}>
        {container ? (
          <button
            type="button"
            className="shrink-0 rounded-sm p-0.5 text-faint outline-none hover:bg-accent hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring"
            aria-expanded={open}
            aria-label={t(open ? "traceDetail.collapseNode" : "traceDetail.expandNode", { name })}
            onClick={() => setOpen((current) => !current)}
          >
            {open ? <ChevronDown size={13} aria-hidden="true" /> : <ChevronRight size={13} aria-hidden="true" />}
          </button>
        ) : (
          <span className="size-4 shrink-0" aria-hidden="true" />
        )}
        <button
          type="button"
          className="flex min-w-0 flex-1 items-center gap-2 rounded-sm px-1 py-0.5 text-left outline-none hover:bg-accent focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-inset"
          // The parser's own name for the value is the thing a reader came for,
          // and the modal is where the text behind a preview is read in full.
          title={text ? `${path} · ${shaped}` : path}
          onClick={() => onSelect({ node, path, name, value })}
        >
          <span className="shrink-0 font-mono text-label text-brand">{name}</span>
          <span className="min-w-0 flex-1 truncate text-xs text-muted-foreground">{preview}</span>
          <NodeLabel node={node} value={value} t={t} />
        </button>
      </div>
      {container && open ? (
        <ul className="flex min-w-0 flex-col gap-px">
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
        </ul>
      ) : null}
    </li>
  );
}

function NodeLabel({ node, value, t }) {
  if (!node) {
    return null;
  }
  const { label } = describeJSONValue(node, value);
  const role = node.role ? ` · ${node.role}` : "";
  return (
    <span className="shrink-0">
      <Badge tone={labelTone(label)}>
        {label}
        {role}
      </Badge>
    </span>
  );
}

function ValueDialog({ selection, onClose, onSelect, nodesByPath, rowPreviews, t }) {
  const { value, node, path } = selection;
  const payload = parseNodePayload(node?.raw);
  // An error body the parser could not read as JSON is shown as what it is.
  const text = !payload.ok && payload.text ? payload.text : "";
  const container = typeof value === "object" && value !== null;

  return (
    <Dialog open onOpenChange={(next) => (next ? undefined : onClose())}>
      <DialogContent className="max-w-2xl" aria-describedby={undefined}>
        <DialogHeader className="flex-row items-start justify-between gap-3">
          <div className="min-w-0">
            <p className="text-label font-semibold tracking-[0.08em] text-faint uppercase">{t("traceDetail.jsonValue")}</p>
            {/* The path is the identity of the value: it is what the reader
                clicked, what the parser named, and what a finding cites. */}
            <DialogTitle className="truncate font-mono text-sm font-semibold text-foreground">{path}</DialogTitle>
          </div>
          <DialogClose asChild>
            <Button variant="default" size="icon" aria-label={t("traceDetail.closeJsonValue")}>
              <X size={14} aria-hidden="true" />
            </Button>
          </DialogClose>
        </DialogHeader>
        <div className="flex min-w-0 flex-col gap-3">
          {node ? (
            <div className="flex flex-wrap items-center gap-1.5">
              {node.normalized_type ? <Badge tone={labelTone(node.normalized_type)}>{node.normalized_type}</Badge> : null}
              {node.provider_type && node.provider_type !== node.normalized_type ? <Badge>{node.provider_type}</Badge> : null}
              {node.role ? <Badge>{node.role}</Badge> : null}
            </div>
          ) : null}
          {text ? (
            <pre className="m-0 max-h-[60vh] overflow-auto rounded-md border border-border-subtle bg-[var(--surface-inset)] p-3 font-mono text-xs whitespace-pre-wrap text-muted-foreground">
              {text}
            </pre>
          ) : container ? (
            <ul className="flex max-h-[60vh] min-w-0 flex-col gap-px overflow-auto">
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
            </ul>
          ) : (
            <pre className="m-0 max-h-[60vh] overflow-auto rounded-md border border-border-subtle bg-[var(--surface-inset)] p-3 font-mono text-xs whitespace-pre-wrap text-muted-foreground">
              {typeof value === "string" ? value : JSON.stringify(value, null, 2)}
            </pre>
          )}
        </div>
      </DialogContent>
    </Dialog>
  );
}
