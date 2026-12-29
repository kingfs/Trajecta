/*
 * Pure helpers behind the multi-select filter control.
 *
 * Kept in a `.ts` module so the unit tests can import the selection rules
 * without a JSX transform, and so the React component only renders what these
 * functions decide.
 */

export type MultiSelectOption = {
  value: string;
  label: string;
  count?: number;
};

export type MultiSelectProps = {
  id?: string;
  /** Visible field name in the trigger and the accessible label of the popover. */
  label: string;
  options: readonly MultiSelectOption[];
  selected: readonly string[];
  onChange: (next: string[]) => void;
  loading?: boolean;
  error?: string;
  className?: string;
  disabled?: boolean;
};

export type SelectionSummary =
  | { kind: "none"; count: 0; label: null }
  | { kind: "single"; count: 1; label: string }
  | { kind: "multiple"; count: number; label: null };

function displayLabel(option: MultiSelectOption | undefined, fallback: string): string {
  if (!option) {
    return fallback;
  }
  return option.label.trim().length > 0 ? option.label : fallback;
}

/**
 * The list the popover renders: the options in their given order, plus any
 * selected value the caller's options no longer contain (for example after a
 * window switch), prepended with the value as its label so it can still be
 * unchecked. Option order is never rewritten by selection, so a click does not
 * move the row under the pointer.
 */
export function mergeSelectedOptions(options: readonly MultiSelectOption[], selected: readonly string[]): MultiSelectOption[] {
  const known = new Set(options.map((option) => option.value));
  const merged: MultiSelectOption[] = [];
  const seen = new Set<string>();
  for (const value of selected) {
    if (known.has(value) || seen.has(value)) {
      continue;
    }
    seen.add(value);
    merged.push({ value, label: value });
  }
  for (const option of options) {
    if (seen.has(option.value)) {
      continue;
    }
    seen.add(option.value);
    merged.push(option);
  }
  return merged;
}

/** Adds a value when it is absent, removes it when present, and never mutates. */
export function toggleOption(selected: readonly string[], value: string): string[] {
  if (selected.includes(value)) {
    return selected.filter((item) => item !== value);
  }
  return [...selected, value];
}

/** Content equality for two selection lists, independent of array identity. */
export function sameSelection(left: readonly string[], right: readonly string[]): boolean {
  return left.length === right.length && left.every((value, index) => value === right[index]);
}

/** Case-insensitive substring match against either the label or the value. */
export function filterOptions(options: readonly MultiSelectOption[], query: string): MultiSelectOption[] {
  const needle = query.trim().toLowerCase();
  if (needle.length === 0) {
    return [...options];
  }
  return options.filter((option) => option.label.toLowerCase().includes(needle) || option.value.toLowerCase().includes(needle));
}

/**
 * What the closed trigger shows next to the field label: nothing when the
 * filter is unset, the first label for one value, or the count for several.
 * The count is translated by the component via `common.selectedCount`.
 */
export function selectionSummary(selected: readonly string[], options: readonly MultiSelectOption[]): SelectionSummary {
  const unique: string[] = [];
  for (const value of selected) {
    if (!unique.includes(value)) {
      unique.push(value);
    }
  }
  if (unique.length === 0) {
    return { kind: "none", count: 0, label: null };
  }
  if (unique.length === 1) {
    const value = unique[0] ?? "";
    const match = options.find((option) => option.value === value);
    return { kind: "single", count: 1, label: displayLabel(match, value) };
  }
  return { kind: "multiple", count: unique.length, label: null };
}
