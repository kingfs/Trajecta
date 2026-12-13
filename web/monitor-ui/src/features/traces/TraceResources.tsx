import { InlineTag } from "@/components/patterns/badges";
import { EmptyState } from "@/components/patterns/empty-state";
import { Panel } from "@/components/patterns/panel";
import { Button } from "@/components/ui/button";
import { ResourceTree } from "./ResourceTree";

/*
 * The per-trace resources as directory trees: the local paths and URLs the
 * exchange carried, folded by the directories and hosts they share. No file
 * content is stored, and a value appears once however many times the trace
 * repeated it; the number on a row is the count of semantic steps in its
 * subtree.
 *
 * The refresh action runs a reparse, which is what fills the index for traces
 * recorded before the index existed. It is an explicit button rather than a
 * write on page load: opening a trace should not change the database.
 */

type Translate = (key: string, values?: Record<string, unknown>) => string;

/** One row of `GET /api/traces/{id}/resources`, from `store.TraceResource`. */
type TraceResourceItem = {
  id: number;
  kind: string;
  value: string;
  access_count: number;
  first_seen_at: string;
  last_seen_at: string;
};

/** The per-trace list: the trace's own rows, not the deployment catalogue. */
type TraceResourcesPayload = {
  id: string;
  items: TraceResourceItem[];
  total: number;
};

export type TraceResourcesProps = {
  data?: TraceResourcesPayload | null;
  loading?: boolean;
  /** The read's error message; `useJSON` reports "" when there is none. */
  error?: string;
  refreshing?: boolean;
  onRefresh?: () => void;
  onLocate?: (item: TraceResourceItem) => void | Promise<void>;
  t: Translate;
};

/*
 * `mb-0` leaves the page's `gap-4` as the only rhythm and `overflow-hidden`
 * keeps the tree from painting past the frame. `trace-subline` stays on the
 * hint line: it is the Playwright hook.
 */
const HINT = "trace-subline m-0 text-xs leading-relaxed text-muted-foreground";

export function TraceResources({ data, loading, error, onRefresh, refreshing, onLocate, t }: TraceResourcesProps) {
  // The payload is re-read on every reparse; the guard keeps a response without
  // an item list (or with a non-list) from rendering an empty tree.
  const items: TraceResourceItem[] = Array.isArray(data?.items) ? data.items : [];
  // ResourceTree has not moved to TypeScript yet: its `items = []` default
  // infers `never[]`, and `leafHref` is an un-defaulted (so required) prop. The
  // trace view draws leaves without a link, so both are asserted at this
  // boundary; the assertions go away when ResourceTree moves.
  const treeItems = items as never[];
  const treeLeafHref = undefined as never;
  const refreshAction = (
    <Button variant="primary" type="button" disabled={refreshing} onClick={onRefresh}>
      {refreshing ? t("resources.refreshing") : t("resources.refresh")}
    </Button>
  );

  return (
    <Panel
      className="mb-0 overflow-hidden"
      title={
        <>
          <h2 className="m-0 text-base font-semibold text-foreground">{t("resources.traceTitle")}</h2>
          <p className={HINT}>{t("resources.traceHint")}</p>
        </>
      }
      actions={
        <>
          <InlineTag>{t("resources.count", { count: items.length })}</InlineTag>
          {refreshAction}
        </>
      }
    >
      {error ? <EmptyState title={t("resources.loadError")} detail={error} tone="danger" /> : null}
      {loading && !data ? <EmptyState title={t("resources.loading")} detail={t("resources.loadingDetail")} /> : null}

      {items.length ? (
        <ResourceTree items={treeItems} countKey="access_count" t={t} leafHref={treeLeafHref} onLocate={onLocate} />
      ) : data && !error ? (
        <EmptyState title={t("resources.emptyTitle")} detail={t("resources.emptyDetail")} action={refreshAction} />
      ) : null}
    </Panel>
  );
}
