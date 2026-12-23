/*
 * Pure shaping for the Routing inspector's response: the wire types the page
 * reads and the one place that turns the two candidate lists into the single
 * view the page renders.
 *
 * The router copies one candidate slice into both `result.candidates` and
 * `plan.fallbacks_considered`, so the page must never render both. These
 * helpers pick one list and group it into selected / selectable (fallback
 * order) / filtered without losing the backend order.
 */

export type InspectResolvedCandidate = {
  model?: string;
  alias?: string;
  channel_id?: string;
  source?: string;
};

export type InspectCandidate = {
  candidate_id?: string;
  route_target_id?: string;
  channel_id?: string;
  execution_mode?: string;
  upstream_endpoint?: string;
  upstream_model?: string;
  weight?: number;
  priority?: number;
  selectable?: boolean;
  reason?: string;
  rank?: number;
  health_state?: string;
  model_health_state?: string;
  circuit_open?: boolean;
  available_at?: string;
};

export type InspectPlan = {
  client_entrypoint?: string;
  requested_model?: string;
  strategy?: string;
  execution_mode?: string;
  priority_mode?: string;
  selected_tier?: number;
  selected_candidate_id?: string;
  selected_route_target_id?: string;
  selected_channel_id?: string;
  upstream_endpoint?: string;
  upstream_model?: string;
  reason?: string;
  resolved_model_candidates?: InspectResolvedCandidate[];
  fallbacks_considered?: InspectCandidate[];
};

export type InspectRequest = {
  endpoint?: string;
  model?: string;
  stream?: boolean;
  tools?: boolean;
};

export type InspectResult = {
  error?: string;
  request?: InspectRequest;
  result?: { plan?: InspectPlan; candidates?: InspectCandidate[] };
};

/**
 * The candidate list the page should draw, returned exactly once.
 *
 * `result.candidates` is authoritative when it has entries. Older/partial
 * payloads may only carry `plan.fallbacks_considered`; that is the same list
 * from the router and is used only when `candidates` is missing or empty.
 */
export function inspectorCandidates(result?: InspectResult | null): InspectCandidate[] {
  const candidates = result?.result?.candidates;
  if (Array.isArray(candidates) && candidates.length) {
    return candidates;
  }
  const fallbacks = result?.result?.plan?.fallbacks_considered;
  return Array.isArray(fallbacks) ? fallbacks : [];
}

export type InspectorCandidateGroups = {
  selected: InspectCandidate[];
  selectable: InspectCandidate[];
  filtered: InspectCandidate[];
};

function fallbackRank(candidate: InspectCandidate): number {
  const rank = Number(candidate.rank);
  return Number.isFinite(rank) && rank > 0 ? rank : Number.MAX_SAFE_INTEGER;
}

/**
 * Splits candidates into the three render groups. The selectable group is the
 * fallback order: ranked candidates first by ascending rank, then unranked
 * ones in backend order. Filtered candidates keep backend order because their
 * rank is 0 and their exclusion reason explains them instead.
 */
export function groupInspectorCandidates(candidates: InspectCandidate[] = [], selectedID = ""): InspectorCandidateGroups {
  const groups: InspectorCandidateGroups = { selected: [], selectable: [], filtered: [] };
  const order = new Map<InspectCandidate, number>();
  for (const [index, candidate] of candidates.entries()) {
    order.set(candidate, index);
  }
  for (const candidate of candidates) {
    if (!candidate?.selectable) {
      groups.filtered.push(candidate);
    } else if (selectedID && candidate.candidate_id === selectedID) {
      groups.selected.push(candidate);
    } else {
      groups.selectable.push(candidate);
    }
  }
  groups.selectable.sort((left, right) => {
    const delta = fallbackRank(left) - fallbackRank(right);
    return delta !== 0 ? delta : (order.get(left) ?? 0) - (order.get(right) ?? 0);
  });
  return groups;
}
