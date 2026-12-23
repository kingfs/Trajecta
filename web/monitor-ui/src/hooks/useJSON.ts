import { keepPreviousData, useQuery } from "@tanstack/react-query";
import { useEffect } from "react";
import type { z } from "zod";
import { requestJSON } from "../lib/api.ts";
import { realtimeTopicForURL, registerRealtimeQuery } from "../lib/realtime.ts";

/**
 * Read a Monitor endpoint.
 *
 * This used to be a `useEffect` + `AbortController` + `useState` trio, one per
 * call site, with no cache: two components reading the same URL on one screen
 * made two requests, and every remount started from an empty page. It is now a
 * thin wrapper over TanStack Query, which also brings request de-duplication,
 * cancellation on unmount or key change, and a cache that a page can come back
 * to.
 *
 * The signature and the returned shape are unchanged on purpose, so the 34 call
 * sites that already exist did not have to move: `useJSON(url, deps)` returns
 * `{ loading, data, error }`.
 *
 * `deps` are the request's identity beyond the URL. Most callers pass values
 * that are already in the query string, which is harmless; the ones that matter
 * are the window and filter selections.
 *
 * By default nothing polls. A read whose URL belongs to a realtime topic registers
 * itself with the console socket (lib/realtime.js), and the page is refetched
 * when the server says that topic changed - which replaced a `refetchInterval`
 * on eight reads and a `setInterval` in the sidebar. Runtime counters that also
 * change without a store write can opt into sampling through `refetchInterval`.
 */
export type UseJSONOptions<T = unknown> = {
  /** Poll interval in ms, or false to stop polling. */
  refetchInterval?: number | false;
  /**
   * Whether the read subscribes to its realtime topic (default true). A page
   * that pauses its live view passes false while paused so socket invalidations
   * no longer refetch the frozen reads; re-enabling it re-subscribes.
   */
  realtime?: boolean;
  /**
   * Optional runtime contract for the response, from `lib/api/schemas.ts`.
   *
   * Without it the hook stays exactly what it was: an untyped read whose `data`
   * is whatever the endpoint sent. With it the payload is parsed before it is
   * cached, so `data` is the schema's output type and a response the backend
   * does not actually send becomes a readable error instead of a page that
   * crashes on `undefined`. It also infers `T`, so a caller does not have to
   * name the type twice.
   */
  schema?: z.ZodType<T>;
  /** Forwarded to TanStack Query; `staleTime` and `enabled` are the ones used. */
  [key: string]: unknown;
};

/**
 * Parse one payload, turning a zod failure into an Error that names the first
 * offending path. A bare `ZodError` would reach the page as a JSON blob of
 * issues; naming the path is what lets a reader see "items[0].status_code" and
 * know which field the backend changed.
 */
function parseWithSchema<T>(schema: z.ZodType<T>, payload: unknown, url: string): T {
  const result = schema.safeParse(payload);
  if (result.success) {
    return result.data;
  }
  const issue = result.error.issues[0];
  const path = issue && issue.path.length > 0 ? issue.path.map(String).join(".") : "(root)";
  throw new Error(`unexpected response from ${url}: ${path}: ${issue?.message ?? "invalid payload"}`);
}

export function useJSON<T = unknown>(url: string | null | undefined, deps: readonly unknown[] = [], options: UseJSONOptions<T> = {}) {
  // A falsy url parks the hook: nothing is requested and the state stays idle.
  // Callers use it to wait for a parent resource before firing sub-resources.
  const enabled = typeof url === "string" && url !== "";
  const { refetchInterval, schema, realtime = true, ...rest } = options;
  const queryKey = ["GET", url, ...deps];

  const query = useQuery<T>({
    queryKey,
    queryFn: async ({ signal }) => {
      const payload = await requestJSON(url as string, { signal });
      return schema ? parseWithSchema(schema, payload, url as string) : payload;
    },
    enabled,
    refetchInterval,
    // Hold the previous key's data while the next one loads. Without this a
    // window switch blanks the page for a moment, which the old hook did not do.
    placeholderData: keepPreviousData,
    ...rest,
  });

  // The topic is derived from the URL, so a read is subscribed as soon as it is
  // mounted and unsubscribed when it is not. The query key array is rebuilt on
  // every render while its identity - the request - does not change, so the
  // effect depends on the serialised key and registers the parsed one. The
  // registry only ever compares keys by content (TanStack Query hashes them),
  // which is what makes the round trip safe.
  const topic = enabled && realtime ? realtimeTopicForURL(url as string) : "";
  const registrationKey = topic ? JSON.stringify(queryKey) : "";
  useEffect(() => {
    if (!registrationKey) {
      return undefined;
    }
    return registerRealtimeQuery(topic, JSON.parse(registrationKey) as readonly unknown[]);
  }, [topic, registrationKey]);

  return {
    // `isPending` is true only while there is nothing to show for the current
    // key: a background refetch must not replace a rendered page with a spinner.
    loading: enabled && query.isPending,
    data: query.data ?? null,
    error: query.error ? query.error.message || "unknown error" : "",
  };
}
