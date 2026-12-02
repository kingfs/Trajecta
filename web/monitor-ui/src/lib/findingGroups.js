/*
 * Group audit findings into one issue with N occurrences.
 *
 * The analyzer emits one finding per node and rule, and the audit read also
 * merges the advisory XIR detections. The same value repeated in a request's
 * history therefore arrives as several cards whose text is identical and whose
 * only difference is the locate target. The data model is right - each
 * occurrence has its own evidence path - so the presentation groups them:
 * one card, one excerpt, and one location button per proof.
 *
 * The backend supplies `match_hash` (the store's keyed fingerprint of the
 * matched bytes)
 * and, when it has already grouped, a `locations` array. The client fallback
 * keeps older servers working: it groups by the same hash when present, or by
 * the normalized path plus the redacted excerpt when it is not.
 */

const TITLE_PREFIXES = ["Credential: ", "Sensitive data: "];

/** The rule name without the detector-specific title prefix. */
export function findingRule(title) {
  const value = String(title || "");
  if (value.startsWith("Personal data: ")) {
    const rule = value.slice("Personal data: ".length).trim();
    // The analyzer names the kind (`chinese_id`, `mobile`); the XIR rule
    // is the full `pii.*` name. Normalize so both planes share a key.
    if (rule === "mobile") {
      return "pii.cn_mobile";
    }
    return rule.startsWith("pii.") ? rule : `pii.${rule}`;
  }
  for (const prefix of TITLE_PREFIXES) {
    if (value.startsWith(prefix)) {
      return value.slice(prefix.length).trim();
    }
  }
  return value.trim();
}

/**
 * Map the analyzer and XIR path vocabularies onto one place. The analyzer names
 * a Responses input item `$.input[N]`; the XIR audit projection names the same
 * item `$.messages[N]`, and its content parts `$.messages[N].parts[K]`. They
 * agree on the container, which is also the conversation step, so that is the
 * key. Any other path is returned unchanged.
 */
export function findingPathPlace(path) {
  let value = String(path || "");
  const marker = "#path#";
  const at = value.indexOf(marker);
  if (at >= 0) {
    value = value.slice(at + marker.length);
  }
  value = value.trim();
  const match = /^\$(?:\.messages|\.input)\[(\d+)\]/.exec(value);
  return match ? `$.message[${match[1]}]` : value;
}

function groupCategory(item) {
  if (item.category !== "secret_leak") {
    return item.category || "";
  }
  return findingRule(item.title).startsWith("pii.") ? "pii_leak" : "credential_leak";
}

/** The grouping key for one finding view. */
export function findingGroupKey(item) {
  const rule = findingRule(item.title);
  const category = groupCategory(item);
  const hash = String(item.match_hash || "").trim();
  if (hash) {
    return [category, rule, hash].join("\x00");
  }
  // Rows written before match_hash existed. The place, not the full path: the
  // projection copies a message's text onto the message node, so the same
  // bytes were recorded once for the message and once for its content part.
  // The redacted excerpt keeps two different values of one rule in one message
  // apart.
  return [category, rule, findingPathPlace(item.evidence_path), item.evidence_excerpt || ""].join("\x00");
}

/**
 * Whether a persisted analyzer row already proves this finding: the same rule
 * at the same value. A row with a match hash is decided by the hash; an older
 * row without one is decided by the place. Without this the client would still
 * show the analyzer row and the advisory XIR row of one value as two
 * occurrences.
 */
function coveredByAnalyzer(item, analyzerItems) {
  const rule = findingRule(item.title);
  const category = groupCategory(item);
  const hash = String(item.match_hash || "").trim();
  const place = findingPathPlace(item.evidence_path);
  return analyzerItems.some((have) => {
    if (groupCategory(have) !== category || findingRule(have.title) !== rule) {
      return false;
    }
    const haveHash = String(have.match_hash || "").trim();
    if (haveHash && hash) {
      return haveHash === hash;
    }
    return findingPathPlace(have.evidence_path) === place;
  });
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

/**
 * Group a findings list for display.
 *
 * When the backend already grouped (a location list with more than one entry),
 * its grouping is authoritative: the client only adapts the location shape.
 * Otherwise the client groups by `match_hash`, falling back to path+excerpt.
 */
export function groupFindings(items) {
  const list = Array.isArray(items) ? items : [];
  const preGrouped = list.some(
    (item) => Array.isArray(item.locations) && item.locations.length > 1,
  );
  if (preGrouped) {
    return list.map((item) => {
      const locations = Array.isArray(item.locations) ? item.locations : [];
      return {
        ...item,
        key: String(item.id || item.match_hash || ""),
        occurrence_count: Number(item.occurrence_count || locations.length || 1),
        locations: locations.map((location) => ({
          finding_id: location.finding_id || "",
          node_id: location.node_id || "",
          node_path: location.node_path || location.node_id || "",
          source: location.source || "",
          finding: { id: location.finding_id || "" },
        })),
      };
    });
  }

  // A persisted analyzer row already proves the value the advisory XIR row
  // reports; only the analyzer location is a distinct occurrence.
  const analyzerItems = list.filter((item) => item.source === "analyzer");
  const candidates = list.filter(
    (item) => item.source !== "xir" || !coveredByAnalyzer(item, analyzerItems),
  );

  const order = [];
  const groups = new Map();
  const locations = new Map();
  for (const item of candidates) {
    const key = findingGroupKey(item);
    let group = groups.get(key);
    if (!group) {
      group = { ...item, locations: [], occurrence_count: 0 };
      groups.set(key, group);
      order.push(key);
    } else if (group.source !== "analyzer" && item.source === "analyzer") {
      // Prefer the analyzer row: it has a stable database id and a redacted
      // excerpt, while the XIR row is advisory and has neither.
      group = { ...item, locations: [], occurrence_count: 0 };
      groups.set(key, group);
    }
    if (!group.match_hash && item.match_hash) {
      group.match_hash = item.match_hash;
    }
    if (!locations.has(key)) {
      locations.set(key, []);
    }
    locations.get(key).push(locationOf(item));
  }
  return order.map((key) => {
    const group = groups.get(key);
    const groupLocations = locations.get(key) || [];
    return {
      ...group,
      key,
      occurrence_count: groupLocations.length,
      locations: groupLocations,
    };
  });
}
