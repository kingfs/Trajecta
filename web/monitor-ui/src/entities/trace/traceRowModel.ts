/*
 * TraceRow's presentation model, kept in `.ts` so the unit test can assert the
 * column order, the two mobile lines and the session-link rule without a DOM.
 */

export type TraceRowItem = {
  trace_id?: string;
  recorded_at?: string;
  model?: string;
  status_code?: number;
  status?: string;
  session_id?: string;
  duration_ms?: number;
  ttft_ms?: number;
  total_tokens?: number;
  selected_upstream_id?: string;
  upstream_name?: string;
  failure_reason?: string;
  /** The generic error text a trace list row carries (`TraceListItem.error`). */
  error?: string;
};

/** Desktop column order, left to right. */
export const TRACE_COLUMNS = ["time", "model_status", "session", "latency", "tokens", "route", "actions"] as const;

/**
 * Whether the row is a failure. The list classes 3xx/4xx/5xx as failures, the
 * same rule the legacy `RequestList` uses; a missing status is not a failure,
 * and a routing failure can be attached to an otherwise successful exchange.
 */
export function traceFailed(item: TraceRowItem): boolean {
  if (item.failure_reason || item.error) return true;
  if (item.status_code === undefined) return false;
  return item.status_code < 200 || item.status_code >= 300;
}

/** The badge text for a failed row: the HTTP status when it explains the failure. */
export function traceFailureLabel(item: TraceRowItem): string {
  const code = item.status_code;
  return code && (code < 200 || code >= 300) ? `HTTP ${code}` : "failed";
}

/** A row is two lines below `md`: identity+status, then the metrics. */
export function mobileLines(item: TraceRowItem): [string, string] {
  const identity = `${item.recorded_at ?? ""} · ${item.model ?? "—"}`.trim();
  const failed = traceFailed(item);
  const status = item.failure_reason || item.error || (failed ? traceFailureLabel(item) : "");
  const metrics = [
    item.duration_ms !== undefined ? `${Math.round(item.duration_ms)}ms` : "",
    item.total_tokens !== undefined ? `${item.total_tokens} tok` : "",
  ]
    .filter(Boolean)
    .join(" · ");
  return [status ? `${identity} · ${status}` : identity, metrics];
}

/** The session action exists only when the trace carries a session. */
export function sessionsPath(item: TraceRowItem): string {
  return item.session_id ? `/sessions/${encodeURIComponent(item.session_id)}` : "";
}
