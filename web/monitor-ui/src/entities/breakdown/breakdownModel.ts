/* BreakdownTable's model: one helper per testable rule. */

export type BreakdownRow = {
  key: string;
  label: string;
  value: number;
  detail?: string;
};

export const BREAKDOWN_COLUMNS = ["label", "value", "share"] as const;

/** Share of the largest value, so the widest bar is always 100%. */
export function breakdownShare(value: number, max: number): number {
  if (!Number.isFinite(value) || !Number.isFinite(max) || max <= 0) return 0;
  return Math.max(0, Math.min(1, value / max));
}

export function breakdownMax(rows: readonly BreakdownRow[]): number {
  return rows.reduce((max, row) => (Number.isFinite(row.value) ? Math.max(max, row.value) : max), 0);
}
