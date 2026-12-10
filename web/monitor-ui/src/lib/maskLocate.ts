/*
 * The audit-side locate for a replaced credential.
 *
 * The credential audit row knows the original bytes but not the node they came
 * from, so the server searches the current parse and returns every occurrence.
 * Every one of them is raised as a conversation step id: the reader asked to see
 * all the places the replaced value appears, not just the first.
 *
 * The value itself never enters the response or the URL; the row already
 * carries it and the caller keeps it in component state.
 */
import { apiPaths, type JSONPayload, type JSONRequestOptions, requestJSON } from "./api.ts";

/** Only the fields the locate action reads; the raw row is returned as well. */
interface MaskLocatePayload {
  anchor?: string;
  items?: readonly { anchor?: string }[];
}

export function traceMaskLocateURL(traceID: string, maskID: string): string {
  return apiPaths.traceMaskLocate(traceID, maskID);
}

/**
 * locateMaskInConversation asks where a masked original value sits.
 *
 */
export async function locateMaskInConversation(
  traceID: string,
  maskID: string,
  options: JSONRequestOptions = {},
): Promise<{ anchor: string; anchors: string[]; payload: JSONPayload | null }> {
  if (!traceID || !maskID) {
    return { anchor: "", anchors: [], payload: null };
  }
  const payload = await requestJSON<MaskLocatePayload>(traceMaskLocateURL(traceID, maskID), options);
  const anchors: string[] = [];
  for (const item of payload?.items || []) {
    if (item.anchor && !anchors.includes(item.anchor)) {
      anchors.push(item.anchor);
    }
  }
  return {
    anchor: payload?.anchor || anchors[0] || "",
    anchors,
    payload,
  };
}
