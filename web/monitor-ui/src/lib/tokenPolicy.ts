/**
 * Parsing and display helpers for a token's model allow-list and per-minute
 * request limit. Kept out of TokensPanel so the node unit tests can exercise
 * them without a React/JSX loader.
 */

export type TokenPolicyFields = {
  allowed_models?: string[] | null;
  rpm_limit?: number | null;
};

/** Parse the comma-separated allow-list field: trim, drop blanks, dedupe case-insensitively. */
export function parseAllowedModels(value: string): string[] {
  const seen = new Set<string>();
  const models: string[] = [];
  for (const part of value.split(",")) {
    const model = part.trim();
    if (!model) continue;
    const key = model.toLowerCase();
    if (seen.has(key)) continue;
    seen.add(key);
    models.push(model);
  }
  return models;
}

/** Parse the requests-per-minute field; empty means 0 (unlimited), invalid input returns null. */
export function parseRPMLimit(value: string): number | null {
  const trimmed = value.trim();
  if (!trimmed) return 0;
  if (!/^\d+$/.test(trimmed)) return null;
  const parsed = Number(trimmed);
  if (!Number.isSafeInteger(parsed) || parsed < 0) return null;
  return parsed;
}

/** Normalize a listed token's optional policy fields for rendering. */
export function tokenPolicyView(item: TokenPolicyFields): { models: string[]; rpm: number } {
  const models = Array.isArray(item.allowed_models)
    ? item.allowed_models.filter((model) => typeof model === "string" && model.trim() !== "")
    : [];
  const rpm = typeof item.rpm_limit === "number" && Number.isFinite(item.rpm_limit) && item.rpm_limit > 0 ? Math.floor(item.rpm_limit) : 0;
  return { models, rpm };
}
