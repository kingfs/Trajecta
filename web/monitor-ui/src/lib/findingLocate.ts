/*
 * The audit-side locate action.
 *
 * A finding names a node, not the bytes that proved it, and the findings table
 * stores a redacted excerpt for personal data. The endpoint therefore recomputes
 * the match from the cassette on demand and returns it for this one read: the
 * value is highlighted in the conversation but never travels in the URL (that
 * would put a personal number in the address bar and the browser history), so
 * the caller keeps it in component state.
 */
import { apiPaths, type JSONPayload, type JSONRequestOptions, requestJSON } from "./api.ts";

/** The locate read's payload; the raw row is returned untouched as well. */
interface FindingLocatePayload {
  anchor?: string;
  value?: string;
}

export function traceFindingLocateURL(traceID: string, findingID: string): string {
  return apiPaths.traceFindingLocate(traceID, findingID);
}

/**
 * locateFindingInConversation asks where one finding was proven.
 *
 */
export async function locateFindingInConversation(
  traceID: string,
  findingID: string,
  options: JSONRequestOptions = {},
): Promise<{ anchor: string; value: string; payload: JSONPayload | null }> {
  if (!traceID || !findingID) {
    return { anchor: "", value: "", payload: null };
  }
  const payload = await requestJSON<FindingLocatePayload>(traceFindingLocateURL(traceID, findingID), options);
  return {
    anchor: payload?.anchor || "",
    value: payload?.value || "",
    payload,
  };
}
