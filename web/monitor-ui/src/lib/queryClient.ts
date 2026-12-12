import { type Query, QueryClient } from "@tanstack/react-query";

/*
 * One QueryClient for the whole console.
 *
 * Retry is a policy, not a constant: a 4xx means the request will fail the same
 * way again, so it surfaces immediately; a 5xx is worth two more attempts.
 * `staleTime` is chosen per domain from the request URL, because a live system
 * sample and a five-minute catalog read do not have the same freshness need.
 *
 * `refetchOnWindowFocus` stays off: the realtime socket is the freshness
 * channel, and focus refetching a dashboard that already pushes just redraws it
 * under the reader. There is deliberately no global `onError` toast - the page
 * decides through `AsyncBoundary`/`notify`, and a second toast per failed poll
 * is noise.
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
 *   - live samples / event feed / analysis queue -> 0 (the socket is the truth)
 *   - static catalogs and about -> 5 minutes
 *   - single-record reads -> 30s
 *   - list reads -> 10s
 */
export function staleTimeForURL(url: string): number {
  const [queryPart] = url.split("?");
  const path = (queryPart ?? "").replace(/\/+$/, "");
  if (
    path.startsWith("/api/system") ||
    path.startsWith("/api/events") ||
    path.startsWith("/api/analysis") ||
    path.startsWith("/api/overview/live")
  ) {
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
