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

/*
 * The cross-trace read (GET /api/findings) is a different shape: it returns one
 * row per occurrence, newest first, each carrying the group `fingerprint` and
 * the operator `triage` state stored for that fingerprint. The 质量 inbox groups
 * those rows by severity (the reading order the design asks for), while the
 * triage decisions stay keyed by fingerprint, so one decision made on a row is
 * reflected on every row of the same issue.
 */

/** Severity reading order, critical first. An unknown value sorts last. */
export const FINDING_SEVERITY_ORDER = ["critical", "high", "medium", "low", "info"];

/** The operator triage vocabulary. `open` is the absence of a decision. */
export const FINDING_TRIAGE_STATUSES = ["read", "ignored", "suppressed"];
export const FINDING_TRIAGE_OPEN = "open";

export function normalizeFindingSeverity(severity) {
  const value = String(severity || "").trim().toLowerCase();
  return value || "info";
}

export function findingSeverityRank(severity) {
  const index = FINDING_SEVERITY_ORDER.indexOf(normalizeFindingSeverity(severity));
  return index === -1 ? FINDING_SEVERITY_ORDER.length : index;
}

/** A finding row's stable key. The id alone is not unique across traces. */
export function findingRowKey(finding, index = 0) {
  const traceID = String(finding?.trace_id || "");
  const id = String(finding?.id || "");
  if (traceID && id) return `${traceID}-${id}`;
  return id || `finding-${index}`;
}

function createdAtMillis(finding) {
  const parsed = Date.parse(String(finding?.created_at || ""));
  return Number.isFinite(parsed) ? parsed : 0;
}

/**
 * Group the cross-trace findings by severity for the inbox.
 *
 * Rows inside a group are newest first, independent of the order the page
 * arrived in: the server sorts by `created_at`, but a page that is merged with
 * a second read (or a test) must not depend on it. Empty severities are not
 * returned, so the reader sees only groups that have something in them.
 */
export function groupFindingsBySeverity(items) {
  const list = Array.isArray(items) ? items : [];
  const groups = new Map();
  for (const item of list) {
    const severity = normalizeFindingSeverity(item?.severity);
    if (!groups.has(severity)) groups.set(severity, []);
    groups.get(severity).push(item);
  }
  return [...groups.entries()]
    .sort((a, b) => findingSeverityRank(a[0]) - findingSeverityRank(b[0]))
    .map(([severity, groupItems]) => ({
      severity,
      count: groupItems.length,
      items: groupItems
        .map((item, index) => ({ item, index }))
        .sort((a, b) => createdAtMillis(b.item) - createdAtMillis(a.item) || a.index - b.index)
        .map((entry) => entry.item),
    }));
}

/** The effective triage status of a row: a decision, or `open` when undecided. */
export function findingTriageStatus(finding) {
  const status = String(finding?.triage?.status || "").trim().toLowerCase();
  return status || FINDING_TRIAGE_OPEN;
}

/**
 * Overlay local triage decisions on top of the last read.
 *
 * The batch write answers with a count, not with the rows, so the inbox paints
 * the decision optimistically and then drops the overlay once the refetch has
 * delivered the server's own copy. `overlay` maps fingerprint -> status; a
 * missing fingerprint keeps whatever the read returned.
 */
export function applyFindingTriageOverlay(items, overlay) {
  const list = Array.isArray(items) ? items : [];
  if (!overlay || Object.keys(overlay).length === 0) return list;
  return list.map((item) => {
    const fingerprint = String(item?.fingerprint || "");
    if (!fingerprint || !(fingerprint in overlay)) return item;
    const status = overlay[fingerprint];
    return {
      ...item,
      triage: status === FINDING_TRIAGE_OPEN ? null : { ...(item?.triage || {}), status },
    };
  });
}

/** The unique, non-empty fingerprints behind a set of findings. */
export function uniqueFindingFingerprints(items) {
  const seen = new Set();
  const fingerprints = [];
  for (const item of Array.isArray(items) ? items : []) {
    const fingerprint = String(item?.fingerprint || "").trim();
    if (!fingerprint || seen.has(fingerprint)) continue;
    seen.add(fingerprint);
    fingerprints.push(fingerprint);
  }
  return fingerprints;
}

/**
 * The batch triage request the server accepts (contract §4.2): fingerprints,
 * one status, and an optional note. It throws on a status the endpoint would
 * reject with 400 `invalid_status`, so a caller cannot send one by accident.
 */
export function buildFindingTriageRequest(fingerprints, status, note) {
  const normalized = String(status || "").trim().toLowerCase();
  if (normalized !== FINDING_TRIAGE_OPEN && !FINDING_TRIAGE_STATUSES.includes(normalized)) {
    throw new Error(`unsupported finding triage status: ${status}`);
  }
  const unique = uniqueFindingFingerprints(
    (Array.isArray(fingerprints) ? fingerprints : []).map((fingerprint) => ({ fingerprint })),
  );
  const request = { fingerprints: unique, status: normalized };
  if (typeof note === "string" && note.trim()) {
    request.note = note.trim();
  }
  return request;
}

/** How many rows in a group carry each triage state, for the group header. */
export function summarizeFindingTriage(items) {
  const summary = { total: 0, open: 0, read: 0, ignored: 0, suppressed: 0 };
  for (const item of Array.isArray(items) ? items : []) {
    summary.total += 1;
    const status = findingTriageStatus(item);
    if (status === FINDING_TRIAGE_OPEN) summary.open += 1;
    else if (status in summary) summary[status] += 1;
  }
  return summary;
}

function locationOf(item) {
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

function adaptLocation(location) {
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
export function groupFindings(items) {
  const list = Array.isArray(items) ? items : [];
  return list.map((item, index) => {
    const grouped = Array.isArray(item?.locations) && item.locations.length > 0;
    const locations = grouped
      ? item.locations.map(adaptLocation)
      : [locationOf(item || {})];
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
