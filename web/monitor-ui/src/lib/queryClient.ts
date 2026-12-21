import { type Query, QueryClient } from "@tanstack/react-query";

/*
 * One QueryClient for the whole console.
 *
 * Retry is a policy, not a constant: a 4xx means the request will fail the same
 * way again, so it surfaces immediately; a 5xx is worth two more attempts.
 * `requestJSON` attaches the HTTP status to the error it throws, so the policy
 * reads it directly instead of parsing the message.
 *
 * `staleTime` is chosen per domain from the request URL, because a live system
 * sample and a five-minute catalog read do not have the same freshness need.
 * Deduplication within that window is what keeps two components on one screen
 * from fetching the same URL twice (the events page and the sidebar both read
 * the summary).
 *
 * `refetchOnWindowFocus` stays off: the realtime socket is the freshness
 * channel, and focus refetching a dashboard that already pushes just redraws it
 * under the reader. `gcTime` keeps an unmounted page's data long enough that
 * navigating back within it renders instantly.
 */

/** Errors carry the HTTP status; anything else is not retried. */
export function shouldRetry(failureCount: number, error: unknown): boolean {
  const status = (error as { status?: unknown } | null | undefined)?.status;
  return typeof status === "number" && status >= 500 && failureCount < 2;
}

const LIST_STALE_MS = 10_000;
const DETAIL_STALE_MS = 30_000;
const STATIC_STALE_MS = 5 * 60_000;
const REALTIME_STALE_MS = 0;

/**
 * Freshness by domain:
 *   - live samples / event feed / analysis queue -> 0 (the socket or the poll
 *     is the truth)
 *   - the event summary is the one shared live read (the rail and several
 *     pages mount the same URL), so it keeps the list window instead; a zero
 *     window makes the second mount refetch after the first response lands,
 *     and the events topic still invalidates it on every write
 *   - static catalogs and about -> 5 minutes
 *   - single-record reads -> 30s
 *   - list reads -> 10s
 */
export function staleTimeForURL(url: string): number {
  const [pathPart = "", queryPart = ""] = url.split("?");
  const path = pathPart.replace(/\/+$/, "");
  if (path === "/api/events/summary") {
    return LIST_STALE_MS;
  }
  // `/api/overview` is a list-window read by default (the page and the
  // realtime `traffic` topic keep it current). The retired `/api/overview/live`
  // path never existed, and no current caller sends `live=1` either: the live
  // console (`/live`) reads the same windowed URL. Reserve the realtime window
  // for the `live=1` query the UI redesign plans to use, so the rule does not
  // grow a second path.
  if (path === "/api/overview" && new URLSearchParams(queryPart).get("live") === "1") {
    return REALTIME_STALE_MS;
  }
  if (path.startsWith("/api/system") || path.startsWith("/api/events") || path.startsWith("/api/analysis")) {
    return REALTIME_STALE_MS;
  }
  if (path.startsWith("/api/catalog") || path.startsWith("/api/plugins") || path.startsWith("/api/about") || path.startsWith("/api/xir")) {
    return STATIC_STALE_MS;
  }
  if (/^\/api\/(traces|sessions|models|channels|upstreams)\/[^/]+$/.test(path)) {
    return DETAIL_STALE_MS;
  }
  return LIST_STALE_MS;
}

function staleTimeForQuery(query: Query): number {
  const key = query.queryKey;
  const url = Array.isArray(key) && typeof key[1] === "string" ? key[1] : "";
  return staleTimeForURL(url);
}

export function createQueryClient() {
  return new QueryClient({
    defaultOptions: {
      queries: {
        retry: shouldRetry,
        refetchOnWindowFocus: false,
        staleTime: staleTimeForQuery,
        gcTime: 5 * 60_000,
      },
    },
  });
}

export const queryClient = createQueryClient();
