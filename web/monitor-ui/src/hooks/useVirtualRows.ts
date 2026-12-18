import { useVirtualizer } from "@tanstack/react-virtual";
import type { RefObject } from "react";

/**
 * Windowed rows for a single page that is unusually long (Task 3.18).
 *
 * Paging is unchanged: the page size is still 20/50, but a caller may hand a
 * page of 1,000 rows (a fixture, or a future keyset view) and the DOM must stay
 * bounded. The caller keeps using the same row components; only the container
 * and the absolute offsets change.
 *
 * This hook is deliberately standalone for now. `components/monitor/RequestList`
 * is the intended first consumer, but it renders an expandable failure group
 * and nested `upstream_calls` rows that have to be flattened into a single
 * virtual list first, and the traffic panel keeps its sticky column head
 * against the viewport; introducing a bounded scroll container there would
 * change both behaviours. A future integration should flatten
 * `buildRequestRows` + the expanded children into the indexed row array, keep
 * the existing `.trace-row*` hooks and failure-group toggle, and only enable
 * the virtualizer above {@link VIRTUAL_ROW_THRESHOLD}.
 */
export function useVirtualRows({
  count,
  parentRef,
  estimateSize = 64,
  enabled,
}: {
  count: number;
  parentRef: RefObject<HTMLElement | null>;
  estimateSize?: number;
  enabled: boolean;
}) {
  return useVirtualizer({
    count,
    getScrollElement: () => parentRef.current,
    estimateSize: () => estimateSize,
    overscan: 8,
    enabled,
  });
}

/** Above this many rows on one page the table switches to windowed rendering. */
export const VIRTUAL_ROW_THRESHOLD = 200;
