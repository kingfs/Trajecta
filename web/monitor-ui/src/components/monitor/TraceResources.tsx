import { InlineTag } from "@/components/patterns/badges";
import { EmptyState } from "@/components/patterns/empty-state";
import { Button } from "../ui/button";
import { Card } from "../ui/card";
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
 * The panel chrome, written as utilities so the section keeps its frame once
 * the legacy sheet is gone. `Card` supplies the frame and the fill, so these
 * strings are overrides: `p-0` turns its uniform padding into the shared
 * header/body split and `mb-0` leaves the page's `gap-4` as the only rhythm.
 *
 * The legacy tokens (`panel-head`, `panel-head-actions`, `trace-subline`) stay
 * on their elements: they are the Playwright hooks.
 */
const PANEL = "mb-0 overflow-hidden rounded-xl p-0 shadow-[0_1px_2px_rgba(0,0,0,0.04)]";
const PANEL_HEAD = "panel-head flex flex-wrap items-start justify-between gap-3 border-b border-border-subtle px-5 py-4";
const PANEL_BODY = "flex min-w-0 flex-col gap-4 p-5";
const PANEL_ACTIONS = "panel-head-actions flex flex-wrap items-center gap-2";
const TITLE = "m-0 text-base font-semibold text-foreground";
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
    <Card as="section" className={PANEL}>
      <div className={PANEL_HEAD}>
        <div className="min-w-0">
          <h2 className={TITLE}>{t("resources.traceTitle")}</h2>
          <p className={HINT}>{t("resources.traceHint")}</p>
        </div>
        <div className={PANEL_ACTIONS}>
          <InlineTag>{t("resources.count", { count: items.length })}</InlineTag>
          {refreshAction}
        </div>
      </div>

      <div className={PANEL_BODY}>
        {error ? <EmptyState title={t("resources.loadError")} detail={error} tone="danger" /> : null}
        {loading && !data ? <EmptyState title={t("resources.loading")} detail={t("resources.loadingDetail")} /> : null}

        {items.length ? (
          <ResourceTree items={treeItems} countKey="access_count" t={t} leafHref={treeLeafHref} onLocate={onLocate} />
        ) : data && !error ? (
          <EmptyState title={t("resources.emptyTitle")} detail={t("resources.emptyDetail")} action={refreshAction} />
        ) : null}
      </div>
    </Card>
  );
}
