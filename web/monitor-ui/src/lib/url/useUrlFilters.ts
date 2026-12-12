import {
  type inferParserType,
  parseAsArrayOf,
  parseAsInteger,
  parseAsString,
  parseAsStringLiteral,
  type UseQueryStatesKeysMap,
  useQueryStates,
} from "nuqs";
import { useMemo } from "react";
import { countActiveFilters, type FilterSchema } from "./filter-schema";

/*
 * Typed filters in the URL: one parser per key, one `activeCount` for the
 * collapsed FilterBar, and one `clearAll` for its "clear" action. Page code
 * declares the schema; it never touches `URLSearchParams` by hand.
 *
 * Writing uses `history: "replace"` because these are refinements, not
 * navigation steps; a reader who types into a search box should not have to
 * press Back once per character.
 */

type ParsersFor<S extends FilterSchema> = {
  [K in keyof S]: S[K] extends { type: "number" }
    ? ReturnType<typeof parseAsInteger.withDefault>
    : S[K] extends { type: "string[]" }
      ? ReturnType<typeof parseAsArrayOf>
      : S[K] extends { type: "enum"; values: readonly string[] }
        ? ReturnType<typeof parseAsStringLiteral>
        : ReturnType<typeof parseAsString.withDefault>;
};

export type UrlFilterValues<S extends FilterSchema> = inferParserType<ParsersFor<S>>;

export function useUrlFilters<S extends FilterSchema>(schema: S) {
  const parsers = useMemo(() => {
    const result: Record<string, unknown> = {};
    for (const [key, spec] of Object.entries(schema)) {
      if (spec.type === "number") {
        result[key] = parseAsInteger.withDefault(spec.default);
      } else if (spec.type === "string[]") {
        result[key] = parseAsArrayOf(parseAsString, ",").withDefault(spec.default);
      } else if (spec.type === "enum") {
        result[key] = parseAsStringLiteral(spec.values).withDefault(spec.default);
      } else {
        result[key] = parseAsString.withDefault(spec.default);
      }
    }
    return result as ParsersFor<S>;
  }, [schema]);

  const [values, setValues] = useQueryStates(parsers as UseQueryStatesKeysMap, {
    clearOnDefault: true,
    history: "replace",
    shallow: false,
  });

  const activeCount = useMemo(() => countActiveFilters(schema, values as Record<string, unknown>), [schema, values]);

  return {
    values: values as UrlFilterValues<S>,
    setValue: setValues,
    clearAll: () => setValues(null),
    activeCount,
  };
}
