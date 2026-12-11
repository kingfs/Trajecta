/*
 * Adapt the trace findings read into cards.
 *
 * One issue with N occurrences arrives as one item with a `locations` array:
 * the server owns the grouping (it has the keyed match fingerprint, the two
 * projection path vocabularies and the analyzer/XIR duplicate rule), so the
 * client must not re-derive it. Re-deriving here would be a second
 * implementation of the same rules, free to drift from the server's.
 *
 * An item without `locations` is a single place: a server that predates the
 * grouping, or a finding with no node to jump to. It becomes one card with one
 * location so the card rendering has a single shape.
 */
import type { Finding, FindingLocation } from "./api/schemas";

/** One display card's jump target, carrying the row it came from. */
export type GroupedFindingLocation = FindingLocation & { finding: { id: string } };

/** A finding card: the server row plus a stable key and its proven locations. */
export type GroupedFinding = Finding & {
  key: string;
  occurrence_count: number;
  locations: GroupedFindingLocation[];
};

function locationOf(item: Finding): GroupedFindingLocation {
  return {
    finding_id: item.id || "",
    node_id: item.node_id || "",
    node_path: item.evidence_path || item.node_id || "",
    source: item.source || "",
    // The locate read only needs the id; keeping the full item lets a caller
    // reuse the row it already has.
    finding: item,
  };
}

function adaptLocation(location: FindingLocation): GroupedFindingLocation {
  return {
    finding_id: location?.finding_id || "",
    node_id: location?.node_id || "",
    node_path: location?.node_path || location?.node_id || "",
    source: location?.source || "",
    // A locate reads by id only, so the grouped payload's locations are enough.
    finding: { id: location?.finding_id || "" },
  };
}

/**
 * Group a findings list for display.
 *
 * The server's `locations` are authoritative; the client only shapes them. A
 * payload without `locations` is one occurrence of that item.
 */
export function groupFindings(items: readonly Finding[] | null | undefined): GroupedFinding[] {
  const list = Array.isArray(items) ? items : [];
  return list.map((item, index) => {
    const grouped = Array.isArray(item?.locations) && item.locations.length > 0;
    const locations = grouped ? item.locations.map(adaptLocation) : [locationOf(item)];
    const count = Number(item?.occurrence_count || 0);
    return {
      ...item,
      // The representative is the id the locate read opens; keep the key
      // stable across re-renders even for a row that has no id.
      key: String(item?.id || `finding-${index}`),
      occurrence_count: count > 0 ? count : locations.length,
      locations,
    };
  });
}
