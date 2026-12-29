import { useJSON } from "@/hooks/useJSON";
import { apiPaths, apiURL } from "@/lib/api";
import { type TraceFilterOptions, traceFilterOptionsSchema } from "@/lib/api/schemas";

/**
 * Read the filter-options payload for one traffic window.
 *
 * The read follows the selected window (a new window is a new query key, so
 * the selects never offer values that cannot appear in the list) and, because
 * `/api/traces/filter-options` is exempt from the snapshot rule in
 * lib/realtime.ts, it also refetches when new traffic is recorded.
 *
 * A failed read is reported through `error` and never blocks the list: the
 * selects render the error state and the rows/table still load.
 */
export function useTrafficFilterOptions(windowValue: string) {
  const params = new URLSearchParams({ window: windowValue });
  const result = useJSON<TraceFilterOptions>(apiURL(apiPaths.traceFilterOptions, params), [windowValue], {
    schema: traceFilterOptionsSchema,
  });
  // `useJSON` keeps the previous payload while a new key loads. The window is
  // part of the payload, so the old window's options must not be offered under
  // the new one while the next read is in flight.
  const current = result.data?.window === windowValue ? result.data : null;
  return {
    ...result,
    data: current,
    loading: result.loading || (result.data !== null && current === null),
  };
}
