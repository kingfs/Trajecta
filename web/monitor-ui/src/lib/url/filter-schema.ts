/*
 * The filter schema vocabulary shared by `useUrlFilters` and its unit tests.
 * A schema entry names the parser kind, the default, and (for an enum) the
 * allowed values, so the URL and the backend parameter list stay one thing.
 */

export type FilterSpec =
  | { type: "string"; default: string }
  | { type: "number"; default: number }
  | { type: "string[]"; default: string[] }
  | { type: "enum"; values: readonly string[]; default: string };

export type FilterSchema = Record<string, FilterSpec>;

export function filterDefault(spec: FilterSpec): string | number | string[] {
  return spec.default;
}

/** A value counts as active when it differs from its schema default. */
export function isFilterActive(spec: FilterSpec, value: unknown): boolean {
  if (Array.isArray(spec.default)) {
    const current = Array.isArray(value) ? value : [];
    return current.length > 0 && current.join("\u0000") !== spec.default.join("\u0000");
  }
  return value !== undefined && value !== null && value !== spec.default;
}

export function countActiveFilters(schema: FilterSchema, values: Record<string, unknown>): number {
  let count = 0;
  for (const [key, spec] of Object.entries(schema)) {
    if (isFilterActive(spec, values[key])) count++;
  }
  return count;
}

/** The parser defaults, in the shape nuqs expects. */
export function filterDefaults(schema: FilterSchema): Record<string, string | number | string[]> {
  return Object.fromEntries(Object.entries(schema).map(([key, spec]) => [key, filterDefault(spec)]));
}
