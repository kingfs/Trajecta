/*
 * Presentation of the traffic filter-options payload.
 *
 * `GET /api/traces/filter-options` is the source of the choices in the five
 * multi-selects, but its `value` is a wire identifier (a channel id, a harness
 * canonical id, a parse status) and its `label` is not always the label the
 * console shows. These pure helpers turn one window's payload into the options
 * each select renders and resolve the display text of a selected value - the
 * chip row uses the same function, so a selected channel named "OpenAI primary"
 * reads the same in the trigger and in its chip. Labels fall back to the raw
 * value when an option is absent (a deep link, or a value that did not appear
 * in the newly selected window), which is also what keeps such a value
 * removable.
 */
import type { FilterOption as ApiFilterOption, TraceFilterOptions } from "../../lib/api/schemas.ts";
import { prettifyHarnessName } from "../../lib/harness.ts";
import { formatProviderTag } from "../../lib/monitor.ts";

export type MultiFilterDimension = "channel" | "model" | "provider" | "harness" | "observation";

/** Structural match for `MultiSelectOption` in components/patterns/multi-select. */
export type FilterSelectOption = { value: string; label: string; count?: number };

export type Translate = (key: string) => string;

/** Fixed display order of the parse statuses, matching the locale table. */
export const OBSERVATION_VALUES = ["unparsed", "parsed", "failed", "queued", "running", "unsupported"] as const;

const OBSERVATION_LABEL_KEYS: Record<string, string> = {
  unparsed: "requests.unparsed",
  parsed: "requests.parsed",
  failed: "requests.parseFailed",
  queued: "requests.parseQueued",
  running: "requests.parseRunning",
  unsupported: "requests.parseUnsupported",
};

/** Localized parse-status label; unknown statuses render as their raw value. */
export function observationLabel(value: string, translate: Translate): string {
  const key = OBSERVATION_LABEL_KEYS[value];
  if (key) {
    const translated = translate(key);
    if (translated && translated !== key) {
      return translated;
    }
  }
  return value;
}

/** One option's visible label for a dimension. */
export function optionLabel(dimension: MultiFilterDimension, option: ApiFilterOption, translate: Translate): string {
  const label = (option.label || "").trim();
  const value = (option.value || "").trim();
  switch (dimension) {
    case "channel":
    case "model":
      return label || value;
    case "provider":
      return formatProviderTag(label || value);
    case "harness":
      return label || prettifyHarnessName(value) || value;
    case "observation":
      return observationLabel(value, translate);
  }
}

/** Map one dimension's payload array to multi-select options. */
export function buildSelectOptions(
  dimension: MultiFilterDimension,
  options: readonly ApiFilterOption[] | null | undefined,
  translate: Translate,
): FilterSelectOption[] {
  return (options ?? []).map((option) => {
    const view: FilterSelectOption = { value: option.value, label: optionLabel(dimension, option, translate) };
    if (option.count !== undefined) {
      view.count = option.count;
    }
    return view;
  });
}

/**
 * Display text for one selected value. Uses the current window's option label
 * when the value is present and formats the raw value otherwise.
 */
export function selectedValueLabel(
  dimension: MultiFilterDimension,
  value: string,
  options: readonly ApiFilterOption[] | null | undefined,
  translate: Translate,
): string {
  const match = (options ?? []).find((option) => option.value === value);
  if (match) {
    return optionLabel(dimension, match, translate);
  }
  switch (dimension) {
    case "channel":
    case "model":
      return value;
    case "provider":
      return formatProviderTag(value);
    case "harness":
      return prettifyHarnessName(value) || value;
    case "observation":
      return observationLabel(value, translate);
  }
}

/** Split the payload into the five dimension arrays the panels read. */
export function filterOptionsByDimension(data: TraceFilterOptions | null | undefined): Record<MultiFilterDimension, ApiFilterOption[]> {
  return {
    channel: data?.channels ?? [],
    model: data?.models ?? [],
    provider: data?.providers ?? [],
    harness: data?.harnesses ?? [],
    observation: data?.observations ?? [],
  };
}

/** Build the option list for all five dimensions at once. */
export function buildAllSelectOptions(
  data: TraceFilterOptions | null | undefined,
  translate: Translate,
): Record<MultiFilterDimension, FilterSelectOption[]> {
  const byDimension = filterOptionsByDimension(data);
  return {
    channel: buildSelectOptions("channel", byDimension.channel, translate),
    model: buildSelectOptions("model", byDimension.model, translate),
    provider: buildSelectOptions("provider", byDimension.provider, translate),
    harness: buildSelectOptions("harness", byDimension.harness, translate),
    observation: buildSelectOptions("observation", byDimension.observation, translate),
  };
}
