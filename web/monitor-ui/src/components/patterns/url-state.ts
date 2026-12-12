import { parseAsInteger, parseAsString, parseAsStringLiteral, type SingleParser, useQueryState, useQueryStates } from "nuqs";

export { setOrDeleteParam as setOrDelete } from "@/lib/monitor";
export { useUrlFilters } from "@/lib/url";
export { parseAsInteger, parseAsString, parseAsStringLiteral, useQueryStates };

/*
 * The query string as state, typed.
 *
 * The console keeps its tab, window, filter and page selections in the URL, so
 * every view is linkable and the back button works. Until now each page parsed
 * and wrote `URLSearchParams` by hand and mirrored the values in `useState`,
 * which is two sources of truth for one filter. nuqs reads and writes the same
 * parameters with a parser per key, and this module is the house style for it:
 *
 *   - `clearOnDefault` removes a parameter that equals its default, so the
 *     canonical URL of a page stays short (`/traces`, not `/traces?page=1`).
 *   - `history: "replace"` is the default here because these are filters: a
 *     reader who types four characters into a search box should not have to
 *     press Back four times to leave the page. Pass `history: "push"` for a
 *     parameter that is a navigation step rather than a refinement.
 */
export type QueryParamOptions<T> = {
  defaultValue: T;
  history?: "replace" | "push";
};

export function useQueryParam<T>(key: string, parse: SingleParser<T>, { defaultValue, history = "replace" }: QueryParamOptions<T>) {
  return useQueryState(key, { ...parse, defaultValue, clearOnDefault: true, history, shallow: false });
}

/** The options to spread into `useQueryStates` for a group of filter parameters. */
export const FILTER_STATE_OPTIONS = { clearOnDefault: true, history: "replace", shallow: false } as const;
