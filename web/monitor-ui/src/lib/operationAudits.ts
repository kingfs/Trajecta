import type { OperationAuditItem } from "./api/schemas.ts";
import { apiPaths, apiURL } from "./api.ts";

/*
 * The pure half of the System page's Operation Audit tab.
 *
 * The admin-only `GET /api/operation-audits` endpoint is a filter + keyset read
 * over the append-only management audit table; the browser only formats the
 * safe fields it returns. Query building, enum labels/tones, actor/target
 * projections and change-summary rendering live here so `tests-unit` can pin
 * them without a browser.
 */

export const OPERATION_AUDIT_SOURCES = ["monitor", "cli", "mcp", "system"] as const;
export type OperationAuditSource = (typeof OPERATION_AUDIT_SOURCES)[number];

export const OPERATION_AUDIT_OUTCOMES = ["success", "failure", "denied"] as const;
export type OperationAuditOutcome = (typeof OPERATION_AUDIT_OUTCOMES)[number];

export const OPERATION_AUDIT_DEFAULT_LIMIT = 50;
export const OPERATION_AUDIT_MAX_LIMIT = 200;

/** The tones the audit tags use; every value is an `InlineTag` tone. */
export type OperationAuditTone = "default" | "green" | "gold" | "danger" | "accent" | "blue";

/**
 * Filters accepted by `GET /api/operation-audits`, plus the keyset cursor used
 * by "Load more". Empty/null fields are omitted from the query string.
 */
export type OperationAuditFilters = {
  q?: string | null;
  source?: string | null;
  outcome?: string | null;
  actor?: string | null;
  action?: string | null;
  target_type?: string | null;
  target_id?: string | null;
  since?: string | null;
  until?: string | null;
  limit?: string | number | null;
  cursor?: string | null;
};

const FILTER_PARAM_ORDER = [
  "q",
  "source",
  "outcome",
  "actor",
  "action",
  "target_type",
  "target_id",
  "since",
  "until",
  "limit",
  "cursor",
] as const;

const NARROWING_FILTER_KEYS = ["q", "source", "outcome", "actor", "action", "target_type", "target_id", "since", "until"] as const;

const SOURCE_LABEL_KEYS: Record<string, string> = {
  monitor: "system.auditSourceMonitor",
  cli: "system.auditSourceCli",
  mcp: "system.auditSourceMcp",
  system: "system.auditSourceSystem",
};

const SOURCE_TONES: Record<string, OperationAuditTone> = {
  monitor: "accent",
  cli: "default",
  mcp: "blue",
  system: "gold",
};

const OUTCOME_LABEL_KEYS: Record<string, string> = {
  success: "system.auditOutcomeSuccess",
  failure: "system.auditOutcomeFailure",
  denied: "system.auditOutcomeDenied",
};

const OUTCOME_TONES: Record<string, OperationAuditTone> = {
  success: "green",
  failure: "gold",
  denied: "danger",
};

const ROLE_LABEL_KEYS: Record<string, string> = {
  admin: "system.auditRoleAdmin",
  viewer: "system.auditRoleViewer",
  local: "system.auditRoleLocal",
};

function valueText(value: unknown): string {
  if (typeof value === "string") {
    return value.trim();
  }
  if (value === null || value === undefined) {
    return "";
  }
  return String(value).trim();
}

function enumKey(value: unknown): string {
  return valueText(value).toLowerCase();
}

/**
 * Clamp the page-size control into the range the endpoint accepts. An empty or
 * non-numeric draft falls back to the endpoint's default (50); numeric values
 * are truncated and clamped to 1..200 so the UI never sends a value the server
 * has to reject.
 */
export function normalizeOperationAuditLimit(value: unknown): number {
  if (value === null || value === undefined) {
    return OPERATION_AUDIT_DEFAULT_LIMIT;
  }
  if (typeof value === "string" && value.trim() === "") {
    return OPERATION_AUDIT_DEFAULT_LIMIT;
  }
  const parsed = typeof value === "number" ? value : Number(String(value).trim());
  if (!Number.isFinite(parsed)) {
    return OPERATION_AUDIT_DEFAULT_LIMIT;
  }
  const whole = Math.trunc(parsed);
  if (whole < 1) {
    return 1;
  }
  if (whole > OPERATION_AUDIT_MAX_LIMIT) {
    return OPERATION_AUDIT_MAX_LIMIT;
  }
  return whole;
}

/**
 * Build the exact query string the panel sends. The order is deliberate so a
 * URL is stable as filters are edited; `limit` is always present because the
 * panel always shows which page size produced the rows on screen.
 */
export function buildOperationAuditParams(filters: OperationAuditFilters = {}): URLSearchParams {
  const params = new URLSearchParams();
  for (const key of FILTER_PARAM_ORDER) {
    if (key === "limit") {
      params.set("limit", String(normalizeOperationAuditLimit(filters.limit)));
      continue;
    }
    const value = key === "source" || key === "outcome" ? enumKey(filters[key]) : valueText(filters[key]);
    if (value) {
      params.set(key, value);
    }
  }
  return params;
}

/** The list request URL, including the always-present normalized limit. */
export function buildOperationAuditURL(filters: OperationAuditFilters = {}): string {
  return apiURL(apiPaths.operationAudits, buildOperationAuditParams(filters));
}

/** How many narrowing filters are applied; drives the mobile FilterBar count. */
export function operationAuditActiveFilterCount(filters: OperationAuditFilters = {}): number {
  let count = 0;
  for (const key of NARROWING_FILTER_KEYS) {
    if (valueText(filters[key]) !== "") {
      count += 1;
    }
  }
  return count;
}

export function operationAuditSourceLabelKey(source: unknown): string {
  return SOURCE_LABEL_KEYS[enumKey(source)] ?? "";
}

export function operationAuditSourceTone(source: unknown): OperationAuditTone {
  return SOURCE_TONES[enumKey(source)] ?? "default";
}

export function operationAuditOutcomeLabelKey(outcome: unknown): string {
  return OUTCOME_LABEL_KEYS[enumKey(outcome)] ?? "";
}

export function operationAuditOutcomeTone(outcome: unknown): OperationAuditTone {
  return OUTCOME_TONES[enumKey(outcome)] ?? "default";
}

export function operationAuditRoleLabelKey(role: unknown): string {
  return ROLE_LABEL_KEYS[enumKey(role)] ?? "";
}

export type OperationAuditActorView = {
  username: string;
  role: string;
  roleKey: string;
  tokenID: number;
  tokenPrefix: string;
};

/** Normalize the safe actor columns; Monitor users carry a name/role, MCP tokens a prefix/id. */
export function operationAuditActorView(item: Partial<OperationAuditItem>): OperationAuditActorView {
  const role = valueText(item.actor_role);
  const tokenIDValue = Number(item.actor_token_id);
  return {
    username: valueText(item.actor_username),
    role,
    roleKey: operationAuditRoleLabelKey(role),
    tokenID: Number.isFinite(tokenIDValue) && tokenIDValue > 0 ? Math.trunc(tokenIDValue) : 0,
    tokenPrefix: valueText(item.actor_token_prefix),
  };
}

/** The token reference shown beside an actor: `prefix · #id`, whichever parts exist. */
export function operationAuditTokenRef(actor: Pick<OperationAuditActorView, "tokenID" | "tokenPrefix">): string {
  const prefix = valueText(actor.tokenPrefix);
  const id = actor.tokenID > 0 ? `#${actor.tokenID}` : "";
  return [prefix, id].filter(Boolean).join(" · ");
}

export type OperationAuditTargetView = {
  primary: string;
  secondary: string;
  type: string;
  id: string;
  label: string;
};

/** Present `target_label`, `target_type` and `target_id` without inventing values. */
export function operationAuditTargetView(item: Partial<OperationAuditItem>): OperationAuditTargetView {
  const type = valueText(item.target_type);
  const id = valueText(item.target_id);
  const label = valueText(item.target_label);
  const primary = label || id || type;
  let secondary = "";
  if (label) {
    secondary = [type, id].filter(Boolean).join(" · ");
  } else if (id) {
    secondary = type;
  }
  return { primary, secondary, type, id, label };
}

export type OperationAuditRouteView = { method: string; route: string };

/** The HTTP method and normalized route pattern; CLI/MCP rows may carry neither. */
export function operationAuditRouteView(item: Partial<OperationAuditItem>): OperationAuditRouteView {
  return {
    method: valueText(item.http_method),
    route: valueText(item.route_pattern),
  };
}

function summaryRecord(summary: unknown): Record<string, unknown> {
  return typeof summary === "object" && summary !== null && !Array.isArray(summary) ? (summary as Record<string, unknown>) : {};
}

// Codepoint order matches Go's encoding/json map ordering for ASCII keys and is
// independent of the browser's locale, so a preview never reorders between two
// readers of the same record.
function sortedSummaryEntries(summary: unknown): [string, unknown][] {
  return Object.entries(summaryRecord(summary)).sort(([left], [right]) => (left < right ? -1 : left > right ? 1 : 0));
}

/** Number of top-level keys in a change summary; zero renders as an em dash. */
export function operationAuditChangeSummaryCount(summary: unknown): number {
  return sortedSummaryEntries(summary).length;
}

/**
 * Deterministic one-line JSON for a change summary. Go serializes the stored
 * map with sorted keys and the UI sorts them too, so the same record renders the
 * same string regardless of how the JSON was produced.
 */
export function operationAuditChangeSummaryCompact(summary: unknown): string {
  const entries = sortedSummaryEntries(summary);
  if (entries.length === 0) {
    return "";
  }
  try {
    return JSON.stringify(Object.fromEntries(entries));
  } catch {
    return "";
  }
}

/** Indented JSON for the expandable detail under the compact preview. */
export function operationAuditChangeSummaryPretty(summary: unknown): string {
  const entries = sortedSummaryEntries(summary);
  if (entries.length === 0) {
    return "";
  }
  try {
    return JSON.stringify(Object.fromEntries(entries), null, 2);
  } catch {
    return "";
  }
}
