import type { ChannelModel } from "@/lib/api/schemas";
import { formatCount } from "@/lib/monitor";

/*
 * The small shared helpers every channel surface reads. They live in a `.ts`
 * module so the list row, detail panels and the page shells can share them
 * without importing through one another.
 */

export type Translate = (key: string, values?: Record<string, unknown>) => string;

/**
 * The stored `source` is an internal value; `bootstrap` survives from a legacy
 * database import even though the bootstrap import itself is gone.
 */
export function providerSourceLabel(source?: string): string {
  switch (source) {
    case "bootstrap":
      return "bootstrap";
    case "manual":
    case "":
    case undefined:
      return "web-managed";
    default:
      return source;
  }
}

export function modelSourceLabel(source?: string): string {
  switch (source) {
    case "manual":
      return "manual";
    case "static":
      return "static";
    case "discovered":
      return "probe discovered";
    case "trace":
      return "seen in trace";
    default:
      return source || "unknown";
  }
}

/**
 * The detail model cards keep the enabled rows first and then the busiest
 * models, so a card the reader scans first is one that actually routes.
 */
export function sortProviderModels(items: ChannelModel[]): ChannelModel[] {
  return items.slice().sort((left, right) => {
    if (Boolean(left.enabled) !== Boolean(right.enabled)) {
      return left.enabled ? -1 : 1;
    }
    const leftRequests = Number(left.summary?.request_count || 0);
    const rightRequests = Number(right.summary?.request_count || 0);
    if (leftRequests !== rightRequests) {
      return rightRequests - leftRequests;
    }
    return String(left.model || "").localeCompare(String(right.model || ""));
  });
}

export function removingKey<T>(record: Record<string, T>, key: string): Record<string, T> {
  const next = { ...record };
  delete next[key];
  return next;
}

/** A zero-usage count is silent; a missing-usage request count is surfaced. */
export function usageCoverageDetail(
  missing: number | undefined,
  t: Translate = (_key, values) => `${String(values?.count || 0)} missing usage`,
): string {
  const count = Number(missing || 0);
  return count > 0 ? t("providers.missingUsage", { count: formatCount(count) }) : "";
}
