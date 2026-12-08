import React, { useMemo, useState } from "react";
import { Link } from "react-router-dom";
import { ChevronDown, ChevronRight, Crosshair, FileText, Folder, FolderOpen, Globe, Server } from "lucide-react";
import { Button } from "../ui/button";
import { Badge } from "../ui/badge";
import { formatDateTime } from "../../lib/monitor";
import { allDirectoryIDs, buildResourceForest, defaultExpandedIDs } from "../../lib/resourceTree";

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

const CATEGORY_LABELS = {
  url: "resources.categoryUrl",
  host: "resources.categoryHost",
  ip: "resources.categoryIp",
  domain: "resources.categoryDomain",
};

const INDENT = 14;

export function ResourceTree({ items = [], countKey = "access_count", t, leafHref, onLocate }) {
  const forest = useMemo(() => buildResourceForest(items, { countKey }), [items, countKey]);
  const initial = useMemo(() => {
    const ids = new Set();
    for (const id of defaultExpandedIDs(forest.paths)) {
      ids.add(id);
    }
    for (const id of defaultExpandedIDs(forest.urls)) {
      ids.add(id);
    }
    return ids;
  }, [forest]);
  // The default set depends on the data, and the reader's own toggles have to
  // survive a reparse or a filter change, so an explicit choice is kept aside
  // instead of being folded into the same set.
  const [overrides, setOverrides] = useState(() => new Map());
  // One locate request at a time: the server reparses the cassette to answer, so
  // a second click while the first is in flight is a queued duplicate, not a new
  // question.
  const [locatingKey, setLocatingKey] = useState("");

  const isOpen = (node) => (overrides.has(node.id) ? overrides.get(node.id) : initial.has(node.id));
  const toggle = (node) => {
    setOverrides((previous) => {
      const next = new Map(previous);
      next.set(node.id, !(previous.has(node.id) ? previous.get(node.id) : initial.has(node.id)));
      return next;
    });
  };
  const setAll = (open) => {
    const next = new Map();
    for (const id of allDirectoryIDs(forest.paths)) {
      next.set(id, open);
    }
    for (const id of allDirectoryIDs(forest.urls)) {
      next.set(id, open);
    }
    setOverrides(next);
  };

  const locate = async (item) => {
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
    <div className="flex min-w-0 flex-col gap-4">
      <div className="flex min-w-0 flex-wrap items-center justify-between gap-2">
        <p className="min-w-0 text-label leading-relaxed text-faint">{t("resources.treeLegend", { metric })}</p>
        <div className="flex shrink-0 items-center gap-1.5">
          <Button variant="ghost" size="sm" type="button" onClick={() => setAll(true)}>
            {t("resources.expandAll")}
          </Button>
          <Button variant="ghost" size="sm" type="button" onClick={() => setAll(false)}>
            {t("resources.collapseAll")}
          </Button>
        </div>
      </div>
      {sections.map((section) => (
        <section className="flex min-w-0 flex-col gap-1.5" key={section.key}>
          <div className="flex min-w-0 items-center justify-between gap-2 border-b border-border-subtle pb-1">
            <h3 className="text-xs font-semibold text-foreground">{section.title}</h3>
            <Badge tone={section.key === "urls" ? "accent" : "success"}>{t("resources.count", { count: section.total })}</Badge>
          </div>
          <ul className="flex min-w-0 flex-col gap-px">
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

function ResourceNode({ node, depth, isOpen, onToggle, t, leafHref, metric, onLocate, locatingKey }) {
  const hasChildren = node.children.length > 0;
  const open = hasChildren && isOpen(node);
  const item = node.ownItems[0] ?? null;
  const href = item && leafHref ? leafHref(item) : "";
  const label = node.kind === "category" ? t(CATEGORY_LABELS[node.name] || "resources.categoryUrl") : node.name;
  const title = describeNode(node, t);
  const canLocate = Boolean(item && onLocate);
  const locateKey = item ? `${item.kind}\u0000${item.value}` : "";
  const locating = canLocate && locatingKey === locateKey;
  const locateLabel = item ? t("resources.locateHint", { value: item.value.length > 120 ? `${item.value.slice(0, 120)}…` : item.value }) : "";
  // The clickable part is the chevron, the icon and the name. The locate
  // action sits immediately after the name - the reader asked for it there -
  // and the count stays at the right edge of the row, so the two never compete
  // for the same far-away corner.
  const rowMain = (
    <>
      {hasChildren ? (
        open ? (
          <ChevronDown size={13} aria-hidden="true" className="shrink-0 text-faint" />
        ) : (
          <ChevronRight size={13} aria-hidden="true" className="shrink-0 text-faint" />
        )
      ) : (
        <span className="size-3.5 shrink-0" aria-hidden="true" />
      )}
      <span className="shrink-0 text-faint">{nodeIcon(node, open)}</span>
      <span className={`min-w-0 flex-1 truncate text-xs ${node.kind === "category" ? "text-muted-foreground" : "font-mono text-foreground"}`}>
        {label}
      </span>
    </>
  );

  const rowButton = hasChildren ? (
    <button
      type="button"
      className="flex min-w-0 flex-1 items-center gap-1.5 rounded-sm px-1 py-0.5 text-left outline-none hover:bg-accent focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-inset"
      aria-expanded={open}
      onClick={() => onToggle(node)}
      title={title}
    >
      {rowMain}
    </button>
  ) : href ? (
    <Link
      className="flex min-w-0 flex-1 items-center gap-1.5 rounded-sm px-1 py-0.5 text-left outline-none hover:bg-accent focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-inset"
      to={href}
      title={title}
    >
      {rowMain}
    </Link>
  ) : (
    <span className="flex min-w-0 flex-1 items-center gap-1.5 px-1 py-0.5" title={title}>
      {rowMain}
    </span>
  );

  return (
    <li className="min-w-0">
      <div className="flex min-w-0 items-center gap-1" style={{ paddingLeft: depth * INDENT }}>
        {rowButton}
        {canLocate ? (
          <button
            type="button"
            className="shrink-0 rounded-sm p-1 text-faint outline-none hover:bg-accent hover:text-brand focus-visible:ring-2 focus-visible:ring-ring disabled:opacity-50"
            title={locateLabel}
            aria-label={locateLabel}
            aria-busy={locating ? "true" : "false"}
            disabled={locating}
            onClick={() => onLocate(item)}
          >
            <Crosshair size={13} aria-hidden="true" />
          </button>
        ) : null}
        {item && !hasChildren && href ? <span className="shrink-0 text-label text-brand">{t("resources.openLatestTrace")}</span> : null}
        <span className="shrink-0 font-mono text-label text-faint tabular-nums" title={t("resources.treeCountHint", { metric })}>
          {node.count}
        </span>
      </div>
      {open ? (
        <ul className="flex min-w-0 flex-col gap-px">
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

function nodeIcon(node, open) {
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
function describeNode(node, t) {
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
