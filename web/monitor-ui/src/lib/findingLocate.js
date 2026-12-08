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
import { apiPaths, requestJSON } from "./api.js";

export function traceFindingLocateURL(traceID, findingID) {
  return apiPaths.traceFindingLocate(traceID, findingID);
}

/**
 * The URL that opens the trace on a finding's own step.
 *
 * `node` is the step anchor the trace page scrolls to and opens. `hl` is
 * deliberately not used here: it is the literal bytes the conversation marks,
 * and a finding's matched value is exactly what must never travel in the URL -
 * an address bar, the browser history and any proxy log would keep a credential
 * or a national ID. The trace page re-runs the same locate read from its audit
 * tab, and the inbox preview keeps the located value in component state.
 *
 * A finding with no resolved anchor still yields a usable link: the trace opens
 * normally and the reader can locate from there.
 */
export function findingStepHref(traceID, anchor, { fromView = "quality", findingID = "" } = {}) {
  if (!traceID) return "";
  const params = new URLSearchParams();
  if (fromView) params.set("view", fromView);
  // The trace page resolves `finding` itself with the same locate read the audit
  // tab uses, so the reader lands on the step with the value highlighted while
  // only the opaque id travels. `node` stays as the fallback the page honours.
  const id = String(findingID || "").trim();
  if (id) params.set("finding", id);
  const node = String(anchor || "").trim();
  if (node) params.set("node", node);
  const query = params.toString();
  return query ? `/traces/${encodeURIComponent(traceID)}?${query}` : `/traces/${encodeURIComponent(traceID)}`;
}

/**
 * locateFindingInConversation asks where one finding was proven.
 *
 * @param {string} traceID
 * @param {string} findingID
 * @param {{signal?: AbortSignal}} [options]
 * @returns {Promise<{anchor: string, value: string, payload: any}>}
 */
export async function locateFindingInConversation(traceID, findingID, options = {}) {
  if (!traceID || !findingID) {
    return { anchor: "", value: "", payload: null };
  }
  const payload = await requestJSON(traceFindingLocateURL(traceID, findingID), options);
  return {
    anchor: payload?.anchor || "",
    value: payload?.value || "",
    payload,
  };
}
