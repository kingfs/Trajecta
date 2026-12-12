/*
 * The query-key factory.
 *
 * `useJSON` keys a read by its request URL today; these factories name the
 * resource and its filters so a reader can ask "which keys belong to traces?"
 * without matching URL prefixes. Filters are part of the key, in a fixed order,
 * so the same filters always produce the same key.
 */

export type FilterValues = Record<string, string | number | boolean | string[] | null | undefined>;

function stableFilters(filters: FilterValues = {}): Record<string, string> {
  const out: Record<string, string> = {};
  for (const key of Object.keys(filters).sort()) {
    const value = filters[key];
    if (value === undefined || value === null || value === "") continue;
    if (Array.isArray(value)) {
      if (value.length > 0) out[key] = value.join(",");
      continue;
    }
    out[key] = String(value);
  }
  return out;
}

function resourceKey(resource: string) {
  return {
    all: [resource] as const,
    list: (filters?: FilterValues) => [resource, "list", stableFilters(filters)] as const,
    detail: (id: string) => [resource, "detail", id] as const,
  };
}

export const queryKeys = {
  traces: resourceKey("traces"),
  sessions: resourceKey("sessions"),
  models: resourceKey("models"),
  channels: resourceKey("channels"),
  findings: resourceKey("findings"),
  overview: resourceKey("overview"),
};

/** True when a key belongs to the resource (list or detail). */
export function keyBelongsTo(key: readonly unknown[], resource: string): boolean {
  return key[0] === resource;
}
