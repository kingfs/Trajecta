import { ChevronDown, ChevronRight, Crosshair, FileText, Folder, FolderOpen, Globe, Server } from "lucide-react";
import { useMemo, useState } from "react";
import { Link } from "react-router-dom";
import { formatDateTime } from "../../lib/monitor";
import { allDirectoryIDs, buildResourceForest, defaultExpandedIDs } from "../../lib/resourceTree";
import { InlineTag } from "../patterns/badges";
import { Button } from "../ui/button";

/*
 * The resource index as directory trees.
 *
 * A flat list makes a reader reconstruct the common prefix of every row by eye:
 * a hundred reads under /data/src/git.example.net/ai/adp are a hundred rows that
 * all start the same way. Here that prefix is one collapsed row whose count is
 * the whole subtree, and opening it is the only way to spend vertical space.
 *
 * The counts on a row are the accesses its subtree accounts for - the number the
 * reader wanted before opening it - and the same value is repeated on each leaf
 * so a single file still reports how often it was touched.
 *
 * The paths and URLs are separate trees because their roots mean different
 * things: a path tree starts at / or ~ or a drive, while a URL tree starts at the
 * authority category (domain, ip, host) and then the authority itself.
 *
 * A row that names a resource also carries its locate action: hovering (or
 * focusing) the row reveals a crosshair that opens the trace conversation at the
 * step where the value was detected. The action lives beside the row rather than
 * inside it, because the leaf is already a link to the latest request and a
 * button cannot be nested in a link.
 */

type Translate = (key: string, values?: Record<string, unknown>) => string;

/*
 * One resource row as the API returns it: `store.Resource` in the deployment
 * catalogue (both counts) and `store.TraceResource` on a trace (the access count
 * only, beside the id and the seen timestamps). The row is addressed by kind and
 * value, which is also what the unit tests build.
 */
export type ResourceTreeItem = {
  kind: string;
  value: string;
  access_count?: number;
  trace_count?: number;
  last_seen_at?: string;
};

/*
 * One row of the built forest. `kind` is the vocabulary `resourceTree.js` emits:
 * a URL category or authority, a path root, a directory, a file, or an endpoint
 * the URL parser could not read.
 */
type ResourceTreeNode<T extends ResourceTreeItem> = {
  id: string;
  name: string;
  kind: string;
  count: number;
  ownItems: T[];
  children: ResourceTreeNode<T>[];
};

type ResourceForest<T extends ResourceTreeItem> = {
  roots: ResourceTreeNode<T>[];
};

/** The two forests plus the leaf totals the section header reports. */
type ResourceForests<T extends ResourceTreeItem> = {
  paths: ResourceForest<T>;
  urls: ResourceForest<T>;
  pathTotal: number;
  urlTotal: number;
};

export type ResourceTreeProps<T extends ResourceTreeItem = ResourceTreeItem> = {
  items?: T[];
  /** The count field this page reads: `access_count` (steps) or `trace_count`. */
  countKey?: string;
  t: Translate;
  /** The href of the latest request for a leaf; absent on a page with no link. */
  leafHref?: (item: T) => string;
  /** Opens the trace conversation at the step that named the resource. */
  onLocate?: (item: T) => void | Promise<void>;
};

const CATEGORY_LABELS: Record<string, string> = {
  url: "resources.categoryUrl",
  host: "resources.categoryHost",
  ip: "resources.categoryIp",
  domain: "resources.categoryDomain",
};

/*
 * The row type is the component's type parameter: a page that hands its own rows
 * (`TraceResource`, `Resource`) to the tree gets the same rows back from
 * `leafHref` and `onLocate`, instead of a widened catalogue row.
 */

/*
 * The rows, written against the primitives instead of the legacy sheet. A name
 * can wrap anywhere - a path has no spaces to break on - so the row never
 * widens the column, and the locate action is a sibling of the row button,
 * revealed by the row's hover or focus rather than shown on every leaf.
 */
const TREE = "resource-tree grid gap-5";
const TOOLBAR = "resource-tree-toolbar flex flex-wrap items-start justify-between gap-3";
const LEGEND = "resource-tree-legend m-0 max-w-[90ch] font-sans text-xs leading-relaxed text-muted-foreground";
const TOOLBAR_ACTIONS = "resource-tree-toolbar-actions flex gap-1";
const SECTION = "resource-tree-section grid gap-1.5";
const SECTION_HEAD = "resource-tree-section-head flex flex-wrap items-center gap-2.5";
const SECTION_TITLE = "m-0 font-sans text-sm font-semibold text-foreground";
const LIST = "resource-tree-list m-0 grid list-none gap-px p-0";
const NESTED_LIST =
  "resource-tree-list m-0 ml-4.5 grid list-none gap-px border-l border-border-subtle p-0 pl-2 max-[720px]:ml-2.5 max-[720px]:pl-1.5";
const ROW = "resource-tree-row group flex min-w-0 items-center rounded-sm pr-1 hover:bg-secondary";
const ROW_BUTTON =
  "resource-tree-row-button flex min-w-0 items-center gap-1.5 rounded-sm border-0 bg-transparent px-1.5 py-1 text-left font-sans text-sm text-inherit";
const SPACER = "resource-tree-spacer w-3.5 flex-none";
const ROW_SPACER = "resource-tree-row-spacer min-w-2 flex-1";
const NAME = "resource-tree-name min-w-0 break-words text-sm";
const COUNT =
  "resource-tree-count ml-auto min-w-[3ch] flex-none rounded-pill bg-secondary px-1.5 text-center font-mono text-[11px] leading-6 text-muted-foreground";
const OPEN_LABEL =
  "resource-tree-open flex-none font-sans text-[11px] whitespace-nowrap text-brand opacity-0 group-hover:opacity-100 group-focus-within:opacity-100 max-[720px]:hidden";
const LOCATE =
  "resource-tree-locate inline-flex size-6 flex-none cursor-pointer items-center justify-center rounded-sm border border-transparent bg-transparent text-faint opacity-0 transition-opacity group-hover:opacity-100 group-focus-within:opacity-100 hover:border-border hover:bg-secondary hover:text-brand focus-visible:opacity-100 disabled:cursor-progress disabled:opacity-100 max-[720px]:opacity-100";
const LOCATE_BUSY = "resource-tree-locate-busy [&_svg]:animate-spin";

export function ResourceTree<T extends ResourceTreeItem = ResourceTreeItem>({
  items = [],
  countKey = "access_count",
  t,
  leafHref,
  onLocate,
}: ResourceTreeProps<T>) {
  const forest = useMemo<ResourceForests<T>>(() => buildResourceForest(items, { countKey }), [items, countKey]);
  const initial = useMemo(() => {
    const ids = new Set<string>();
    for (const id of defaultExpandedIDs(forest.paths) as Set<string>) {
      ids.add(id);
    }
    for (const id of defaultExpandedIDs(forest.urls) as Set<string>) {
      ids.add(id);
    }
    return ids;
  }, [forest]);
  // The default set depends on the data, and the reader's own toggles have to
  // survive a reparse or a filter change, so an explicit choice is kept aside
  // instead of being folded into the same set.
  const [overrides, setOverrides] = useState<Map<string, boolean>>(() => new Map());
  // One locate request at a time: the server reparses the cassette to answer, so
  // a second click while the first is in flight is a queued duplicate, not a new
  // question.
  const [locatingKey, setLocatingKey] = useState("");
  const isOpen = (node: ResourceTreeNode<T>): boolean =>
    overrides.has(node.id) ? (overrides.get(node.id) ?? false) : initial.has(node.id);
  const toggle = (node: ResourceTreeNode<T>) => {
    setOverrides((previous) => {
      const next = new Map(previous);
      next.set(node.id, !(previous.has(node.id) ? previous.get(node.id) : initial.has(node.id)));
      return next;
    });
  };
  const setAll = (open: boolean) => {
    const next = new Map<string, boolean>();
    for (const id of allDirectoryIDs(forest.paths) as Set<string>) {
      next.set(id, open);
    }
    for (const id of allDirectoryIDs(forest.urls) as Set<string>) {
      next.set(id, open);
    }
    setOverrides(next);
  };
  const locate = async (item: T) => {
    if (!onLocate || locatingKey) {
      return;
    }
    setLocatingKey(`${item.kind}\u0000${item.value}`);
    try {
      await onLocate(item);
    } finally {
      setLocatingKey("");
    }
  };

  const metric = countKey === "trace_count" ? t("resources.traces") : t("resources.nodeCount");
  const sections = [
    { key: "paths", title: t("resources.treePaths"), roots: forest.paths.roots, total: forest.pathTotal },
    { key: "urls", title: t("resources.treeUrls"), roots: forest.urls.roots, total: forest.urlTotal },
  ].filter((section) => section.roots.length > 0);

  if (!sections.length) {
    return null;
  }

  return (
    <div className={TREE}>
      <div className={TOOLBAR}>
        <p className={LEGEND}>{t("resources.treeLegend", { metric })}</p>
        <div className={TOOLBAR_ACTIONS}>
          <Button variant="ghost" type="button" onClick={() => setAll(true)}>
            {t("resources.expandAll")}
          </Button>
          <Button variant="ghost" type="button" onClick={() => setAll(false)}>
            {t("resources.collapseAll")}
          </Button>
        </div>
      </div>
      {sections.map((section) => (
        <section className={SECTION} key={section.key}>
          <div className={SECTION_HEAD}>
            <h3 className={SECTION_TITLE}>{section.title}</h3>
            <InlineTag tone={section.key === "urls" ? "accent" : "green"} title={undefined}>
              {t("resources.count", { count: section.total })}
            </InlineTag>
          </div>
          <ul className={LIST}>
            {section.roots.map((root) => (
              <ResourceNode
                key={root.id}
                node={root}
                depth={0}
                isOpen={isOpen}
                onToggle={toggle}
                t={t}
                leafHref={leafHref}
                metric={metric}
                onLocate={onLocate ? locate : null}
                locatingKey={locatingKey}
              />
            ))}
          </ul>
        </section>
      ))}
    </div>
  );
}

type ResourceNodeProps<T extends ResourceTreeItem> = {
  node: ResourceTreeNode<T>;
  depth: number;
  isOpen: (node: ResourceTreeNode<T>) => boolean;
  onToggle: (node: ResourceTreeNode<T>) => void;
  t: Translate;
  leafHref?: (item: T) => string;
  metric: string;
  onLocate: ((item: T) => Promise<void>) | null;
  locatingKey: string;
};

function ResourceNode<T extends ResourceTreeItem>({
  node,
  depth,
  isOpen,
  onToggle,
  t,
  leafHref,
  metric,
  onLocate,
  locatingKey,
}: ResourceNodeProps<T>) {
  const hasChildren = node.children.length > 0;
  const open = hasChildren && isOpen(node);
  const item = node.ownItems[0] ?? null;
  const href = item && leafHref ? leafHref(item) : "";
  const label = node.kind === "category" ? t(CATEGORY_LABELS[node.name] || "resources.categoryUrl") : node.name;
  const title = describeNode(node, t);
  const canLocate = Boolean(item && onLocate);
  const locateKey = item ? `${item.kind}\u0000${item.value}` : "";
  const locating = canLocate && locatingKey === locateKey;
  const locateLabel = item
    ? t("resources.locateHint", { value: item.value.length > 120 ? `${item.value.slice(0, 120)}…` : item.value })
    : "";
  // The clickable part is the chevron, the icon and the name. The locate
  // action sits immediately after the name - the reader asked for it there -
  // and the count stays at the right edge of the row, so the two never compete
  // for the same far-away corner.
  const rowMain = (
    <>
      {hasChildren ? (
        open ? (
          <ChevronDown size={14} aria-hidden="true" />
        ) : (
          <ChevronRight size={14} aria-hidden="true" />
        )
      ) : (
        <span className={SPACER} aria-hidden="true" />
      )}
      {nodeIcon(node, open)}
      <span className={`${NAME} ${node.kind === "category" ? "font-sans font-semibold" : "mono font-mono"}`.trim()}>{label}</span>
    </>
  );

  const rowButton = hasChildren ? (
    <button type="button" className={`${ROW_BUTTON} cursor-pointer`} aria-expanded={open} onClick={() => onToggle(node)} title={title}>
      {rowMain}
    </button>
  ) : href ? (
    <Link className={`${ROW_BUTTON} cursor-pointer`} to={href} title={title}>
      {rowMain}
    </Link>
  ) : (
    <span className={ROW_BUTTON} title={title}>
      {rowMain}
    </span>
  );

  return (
    <li className={`resource-tree-node resource-tree-${node.kind} min-w-0`}>
      <div className={ROW}>
        {rowButton}
        {canLocate ? (
          <button
            type="button"
            className={`${LOCATE}${locating ? ` ${LOCATE_BUSY}` : ""}`}
            title={locateLabel}
            aria-label={locateLabel}
            aria-busy={locating ? "true" : "false"}
            disabled={locating}
            onClick={() => {
              if (item && onLocate) {
                onLocate(item);
              }
            }}
          >
            <Crosshair size={13} aria-hidden="true" />
          </button>
        ) : null}
        <span className={ROW_SPACER} aria-hidden="true" />
        {item && !hasChildren && href ? <span className={OPEN_LABEL}>{t("resources.openLatestTrace")}</span> : null}
        <span className={COUNT} title={t("resources.treeCountHint", { metric })}>
          {node.count}
        </span>
      </div>
      {open ? (
        <ul className={NESTED_LIST}>
          {node.children.map((child) => (
            <ResourceNode
              key={child.id}
              node={child}
              depth={depth + 1}
              isOpen={isOpen}
              onToggle={onToggle}
              t={t}
              leafHref={leafHref}
              metric={metric}
              onLocate={onLocate}
              locatingKey={locatingKey}
            />
          ))}
        </ul>
      ) : null}
    </li>
  );
}

function nodeIcon<T extends ResourceTreeItem>(node: ResourceTreeNode<T>, open: boolean) {
  if (node.kind === "category" || node.kind === "host") {
    return <Globe size={13} aria-hidden="true" />;
  }
  if (node.kind === "dir" || node.kind === "root") {
    return open ? <FolderOpen size={13} aria-hidden="true" /> : <Folder size={13} aria-hidden="true" />;
  }
  if (node.kind === "endpoint") {
    return <Server size={13} aria-hidden="true" />;
  }
  return <FileText size={13} aria-hidden="true" />;
}

/* The tooltip carries what the row cannot: the exact value behind a directory
   row, and the counts and last-seen time of a leaf. A tree hides the full path
   of an inner node, so the title is where it stays available. */
function describeNode<T extends ResourceTreeItem>(node: ResourceTreeNode<T>, t: Translate) {
  const item = node.ownItems[0] ?? null;
  if (!item) {
    return t("resources.treeSubtree", { count: node.count });
  }
  const parts = [item.value];
  if (item.trace_count !== undefined) {
    parts.push(`${t("resources.traces")}: ${item.trace_count}`);
  }
  if (item.access_count !== undefined) {
    parts.push(`${t("resources.nodeCount")}: ${item.access_count}`);
  }
  if (item.last_seen_at) {
    parts.push(`${t("resources.lastSeen")}: ${formatDateTime(item.last_seen_at)}`);
  }
  return parts.join("\n");
}
