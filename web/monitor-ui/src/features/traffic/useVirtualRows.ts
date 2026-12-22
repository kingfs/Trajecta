import { useVirtualizer } from "@tanstack/react-virtual";
import type { RefObject } from "react";

/**
 * Windowed rows for a single page that is unusually long.
 *
 * Paging is unchanged: the page size is still 50, but a caller may hand a page
 * of hundreds of rows (a fixture, an export, or a future keyset view) and the
 * DOM must stay bounded. The caller keeps using the same row components; only
 * the container and the absolute offsets change.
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

/** Above this many rendered rows on one page the table switches to windowed rendering. */
export const VIRTUAL_ROW_THRESHOLD = 200;
