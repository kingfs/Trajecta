import i18next from "i18next";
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
  const raw = (source ?? "").trim();
  if (raw === "bootstrap") {
    return i18next.t("channels.source.bootstrap");
  }
  if (raw === "" || raw === "manual" || raw === "web-managed") {
    return i18next.t("channels.source.webManaged");
  }
  return raw;
}

export function modelSourceLabel(source?: string): string {
  const raw = (source ?? "").trim();
  const keys: Record<string, string> = {
    manual: "channels.source.manual",
    static: "channels.source.static",
    discovered: "channels.source.discovered",
    trace: "channels.source.trace",
  };
  if (keys[raw]) {
    return i18next.t(keys[raw]);
  }
  return raw || i18next.t("channels.source.unknown");
}

/** Secret storage modes are an operator-facing label, not a raw enum. */
export function secretStorageLabel(mode?: string): string {
  switch (mode) {
    case "encrypted-local":
      return i18next.t("channels.storage.encryptedLocal");
    case "plaintext-local":
      return i18next.t("channels.storage.plaintextLocal");
    default:
      return mode || "";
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
