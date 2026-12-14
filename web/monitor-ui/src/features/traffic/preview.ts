import type { TraceListItem } from "@/lib/api/schemas";

/*
 * The list preview is whatever the index returned in `request_preview`; the UI
 * never reads or parses a recording file to build it (Task 3.16). It is a
 * single line, so whitespace is collapsed and the length is bounded here.
 */
export function previewText(item: Pick<TraceListItem, "request_preview">, limit = 160): string {
  const raw = item.request_preview?.trim();
  if (!raw) {
    return "";
  }
  const collapsed = raw.replace(/\s+/g, " ");
  return collapsed.length > limit ? `${collapsed.slice(0, limit - 1)}…` : collapsed;
}
