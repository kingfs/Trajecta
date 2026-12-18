/* SessionRow's presentation model; `.ts` so the unit test needs no DOM. */

/**
 * The values the row renders. `success_rate` is a 0..1 ratio; callers map the
 * API's percentage (`SessionListItem.success_rate / 100`) onto it.
 */
export type SessionRowItem = {
  session_id?: string;
  started_at?: string;
  last_seen_at?: string;
  request_count?: number;
  success_rate?: number;
  total_tokens?: number;
  harness?: string;
};

export const SESSION_COLUMNS = ["session", "requests", "health", "tokens", "actions"] as const;

/** Two mobile lines: identity+harness, then requests+health. */
export function sessionMobileLines(item: SessionRowItem): [string, string] {
  const identity = `${item.session_id ?? "—"}${item.harness ? ` · ${item.harness}` : ""}`;
  const metrics = [
    item.request_count !== undefined ? `${item.request_count} req` : "",
    item.success_rate !== undefined ? `${Math.round(item.success_rate * 100)}%` : "",
  ]
    .filter(Boolean)
    .join(" · ");
  return [identity, metrics];
}

/** The open action is disabled for an empty session id. */
export function sessionOpenPath(item: SessionRowItem): string {
  return item.session_id ? `/sessions/${encodeURIComponent(item.session_id)}` : "";
}
