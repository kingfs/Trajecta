import type { SessionListItem } from "../../lib/api/schemas";

/*
 * The presentation model behind one session row, kept in a `.ts` module so the
 * column contract and the open path can be unit-tested without a DOM.
 */

export type SessionRowItem = SessionListItem;

/** Desktop column order, left to right. */
export const SESSION_COLUMNS = ["session", "requests", "health", "tokens", "actions"] as const;

/** The header keys, in the same order as `SESSION_COLUMNS`. */
export const SESSION_COLUMN_LABEL_KEYS: Record<(typeof SESSION_COLUMNS)[number], string> = {
  session: "sessions.title",
  requests: "common.requests",
  health: "sessions.health",
  tokens: "common.tokens",
  actions: "common.actions",
};

/** The open action is disabled for an empty session id. */
export function sessionOpenPath(item: Pick<SessionRowItem, "session_id">): string {
  return item.session_id ? `/sessions/${encodeURIComponent(item.session_id)}` : "";
}
