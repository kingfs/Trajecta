/*
 * The chart series palette.
 *
 * A series colour comes from the `--data-1..4` tokens through the Tailwind
 * theme (`--color-data-*` in `styles/tailwind.css`), never from a status hue:
 * the same chart already uses success/warning/danger for thresholds, so a
 * series that borrowed one of them would read as a verdict. The class strings
 * are spelled out because Tailwind's scanner only sees literals.
 */
export type DataTone = "data-1" | "data-2" | "data-3" | "data-4";

export const DATA_TONE_BG: Record<DataTone, string> = {
  "data-1": "bg-data-1",
  "data-2": "bg-data-2",
  "data-3": "bg-data-3",
  "data-4": "bg-data-4",
};

export const DATA_TONE_TEXT: Record<DataTone, string> = {
  "data-1": "text-data-1",
  "data-2": "text-data-2",
  "data-3": "text-data-3",
  "data-4": "text-data-4",
};

export const DEFAULT_FORMAT_VALUE = (value: number): string =>
  Number.isInteger(value) ? String(value) : value.toFixed(1);
