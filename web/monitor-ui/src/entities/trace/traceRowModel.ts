import type { TraceListItem } from "../../lib/api/schemas";

/*
 * The presentation model behind one request row.
 *
 * Kept in a `.ts` module so the table geometry, the failure grouping and the
 * preview rule can be unit-tested without a DOM. The row component and the
 * table both read the same constants, which is what keeps the header and the
 * rows aligned when one side changes.
 */

/**
 * `trace_id` is read as an optional alias: the schema's identity is `id`, and
 * the child exchange rows were written against this second spelling, so it
 * stays here as the fallback key instead of being silently dropped.
 */
export type TraceRowItem = TraceListItem & { trace_id?: string };

/** Desktop column order, left to right. */
export const TRACE_COLUMNS = ["time", "model_status", "session", "latency", "tokens", "route", "actions"] as const;

/** The header keys, in the same order as `TRACE_COLUMNS`. */
export const TRACE_COLUMN_LABEL_KEYS: Record<(typeof TRACE_COLUMNS)[number], string> = {
  time: "common.time",
  model_status: "common.model",
  session: "common.session",
  latency: "requests.speed",
  tokens: "common.tokens",
  route: "common.upstream",
  actions: "common.actions",
};

export type TokenCounts = {
  prompt_tokens?: number;
  completion_tokens?: number;
  total_tokens?: number;
  cached_tokens?: number;
};

/**
 * The failed requests of one session folded into one expandable row. Its
 * counters are the sum of the rows it holds, so `TokenMetrics` renders it the
 * same way it renders a trace.
 */
export type FailureGroup = {
  type: "group";
  key: string;
  sessionID: string | undefined;
  statusCode: number;
  count: number;
  firstSeen: string;
  lastSeen: string;
  totalDuration: number;
  avgDuration: number;
  duration_ms: number;
  total_tokens: number;
  prompt_tokens: number;
  completion_tokens: number;
  cached_tokens: number;
  items: TraceRowItem[];
};

/** A rendered row: one trace, or the group of failures that replaced several of them. */
export type RequestListRow = { type: "item"; item: TraceRowItem } | FailureGroup;

/**
 * One flattened line the table renders. A failure group that is open expands
 * into its member rows as separate lines, and a trace with upstream child
 * exchanges expands into one line per child, so the virtualizer counts real
 * on-screen rows rather than list items.
 */
export type FlatRequestRow =
  | {
      kind: "item";
      key: string;
      item: TraceRowItem;
      groupedChild: boolean;
      childRole: string;
    }
  | {
      kind: "group";
      key: string;
      group: FailureGroup;
      isOpen: boolean;
    };

export function isFailedTrace(item: Pick<TraceListItem, "status_code">): boolean {
  return item.status_code < 200 || item.status_code >= 300;
}

/**
 * The list preview is whatever the index returned in `request_preview`; the UI
 * never reads or parses a recording file to build it. It is a single line, so
 * whitespace is collapsed and the length is bounded here.
 */
export function previewText(item: Pick<TraceListItem, "request_preview">, limit = 160): string {
  const raw = item.request_preview?.trim();
  if (!raw) {
    return "";
  }
  const collapsed = raw.replace(/\s+/g, " ");
  return collapsed.length > limit ? `${collapsed.slice(0, limit - 1)}…` : collapsed;
}

/** The hover tooltip may show more of the preview than the single row line. */
export const PREVIEW_TITLE_LIMIT = 400;

/** The session action exists only when the trace carries a session. */
export function sessionsPath(item: Pick<TraceListItem, "session_id">): string {
  return item.session_id ? `/sessions/${encodeURIComponent(item.session_id)}` : "";
}

/**
 * Fold a page of traces into the lines the list shows. Without
 * `groupSessionFailures` every trace is one line; with it, two or more failed
 * traces of the same session and status collapse into one expandable group,
 * placed where the first member appeared. This is the legacy grouping rule and
 * the session trace list depends on it.
 */
export function buildRequestRows(items: readonly TraceRowItem[], groupSessionFailures: boolean): RequestListRow[] {
  if (!groupSessionFailures) {
    return items.map((item) => ({ type: "item", item }));
  }
  const groups = new Map<string, TraceRowItem[]>();
  const itemToGroupKey = new Map<string, string>();
  for (const item of items) {
    if (!isFailedTrace(item) || !item.session_id) {
      continue;
    }
    const key = `${item.session_id}:${item.status_code}`;
    const members = groups.get(key);
    if (members) {
      members.push(item);
    } else {
      groups.set(key, [item]);
    }
    itemToGroupKey.set(item.id, key);
  }
  const emittedGroups = new Set<string>();
  const rows: RequestListRow[] = [];
  for (const item of items) {
    const groupKey = itemToGroupKey.get(item.id);
    const groupItems = groupKey ? groups.get(groupKey) || [] : [];
    if (!groupKey || groupItems.length < 2) {
      rows.push({ type: "item", item });
      continue;
    }
    if (emittedGroups.has(groupKey)) {
      continue;
    }
    rows.push(buildFailureGroup(groupKey, groupItems));
    emittedGroups.add(groupKey);
  }
  return rows;
}

/**
 * Expand the logical rows into the exact lines the table draws: groups become
 * one group line plus, while open, their member rows (indented behind the
 * group) and every trace's upstream child exchanges.
 */
export function flattenRequestRows(rows: readonly RequestListRow[], expandedGroups: ReadonlySet<string>, fromView = ""): FlatRequestRow[] {
  const includeChildren = fromView !== "routing";
  const out: FlatRequestRow[] = [];
  const pushItem = (item: TraceRowItem, groupedChild: boolean, keyPrefix: string) => {
    const id = item.id || item.trace_id || "";
    out.push({
      kind: "item",
      key: `${keyPrefix}:${id}`,
      item,
      groupedChild,
      childRole: "",
    });
    if (!includeChildren || !Array.isArray(item.upstream_calls)) {
      return;
    }
    for (const child of item.upstream_calls) {
      const childItem = child as TraceRowItem;
      const childID = childItem.id || childItem.trace_id || "";
      out.push({
        kind: "item",
        key: `${keyPrefix}:child:${id}:${childID}`,
        item: childItem,
        groupedChild: true,
        childRole: "upstream",
      });
    }
  };
  for (const row of rows) {
    if (row.type === "group") {
      const isOpen = expandedGroups.has(row.key);
      out.push({ kind: "group", key: row.key, group: row, isOpen });
      if (isOpen) {
        for (const item of row.items) {
          pushItem(item, true, `group:${row.key}`);
        }
      }
      continue;
    }
    pushItem(row.item, false, "row");
  }
  return out;
}

function buildFailureGroup(groupKey: string, items: TraceRowItem[]): FailureGroup {
  const first = items[0];
  const totalDuration = items.reduce((sum, item) => sum + Number(item.duration_ms || 0), 0);
  const totalTokens = items.reduce((sum, item) => sum + Number(item.total_tokens || 0), 0);
  return {
    type: "group",
    key: `failure-group:${groupKey}`,
    sessionID: first?.session_id,
    statusCode: first?.status_code ?? 0,
    count: items.length,
    firstSeen: minRecordedAt(items),
    lastSeen: maxRecordedAt(items),
    totalDuration,
    avgDuration: Math.round(totalDuration / items.length),
    duration_ms: totalDuration,
    total_tokens: totalTokens,
    prompt_tokens: items.reduce((sum, item) => sum + Number(item.prompt_tokens || 0), 0),
    completion_tokens: items.reduce((sum, item) => sum + Number(item.completion_tokens || 0), 0),
    cached_tokens: items.reduce((sum, item) => sum + Number(item.cached_tokens || 0), 0),
    items,
  };
}

function minRecordedAt(items: readonly TraceRowItem[]): string {
  return items.reduce((min, item) => {
    if (!min || new Date(item.recorded_at) < new Date(min)) {
      return item.recorded_at;
    }
    return min;
  }, "");
}

function maxRecordedAt(items: readonly TraceRowItem[]): string {
  return items.reduce((max, item) => {
    if (!max || new Date(item.recorded_at) > new Date(max)) {
      return item.recorded_at;
    }
    return max;
  }, "");
}
