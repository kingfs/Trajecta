import React from "react";
import { cn } from "../../lib/utils";
import { DEFAULT_FORMAT_VALUE, type DataTone } from "./chart-tone";

/*
 * A matrix whose cells are shaded by value, on a four-step ramp.
 *
 * The console uses it for "where do the failures cluster": model x hour,
 * channel x status, detector x protocol. Four steps are deliberate - more cannot
 * be told apart reliably on a near-black surface, and the numeric value is in
 * the cell's accessible name for the cases where the shade is not enough.
 *
 * The ramp is an opacity step on one series colour rather than four separate
 * tokens, so a heatmap always reads as one series and never borrows a status
 * hue. Empty cells are a plain surface, not the lightest ramp step: "no data"
 * and "zero" are different facts.
 */
export type HeatmapProps = {
  /** Row labels (the y axis). */
  rows: string[];
  /** Column labels (the x axis). */
  columns: string[];
  /** `values[row][column]`; `null` renders an empty cell. */
  values: ReadonlyArray<ReadonlyArray<number | null>>;
  /** Series colour for the ramp. Defaults to the first data token. */
  tone?: DataTone;
  /** The value a full-intensity cell represents; defaults to the matrix max. */
  max?: number;
  /** Width of the row-label column, in px. */
  labelWidth?: number;
  /** Height of one cell, in px. */
  cellHeight?: number;
  /** Print the value inside the cell. Only useful for large cells. */
  showValues?: boolean;
  formatValue?: (value: number) => string;
  ariaLabel?: string;
  className?: string;
};

const INTENSITY: Record<DataTone, readonly [string, string, string, string]> = {
  "data-1": ["bg-data-1/20", "bg-data-1/40", "bg-data-1/60", "bg-data-1/90"],
  "data-2": ["bg-data-2/20", "bg-data-2/40", "bg-data-2/60", "bg-data-2/90"],
  "data-3": ["bg-data-3/20", "bg-data-3/40", "bg-data-3/60", "bg-data-3/90"],
  "data-4": ["bg-data-4/20", "bg-data-4/40", "bg-data-4/60", "bg-data-4/90"],
};

const EMPTY_CELL = "bg-secondary";

const STEPS = [0.25, 0.5, 0.75] as const;

function stepFor(value: number, denominator: number): 0 | 1 | 2 | 3 {
  if (value <= 0) return 0;
  const ratio = value / denominator;
  if (ratio > STEPS[2]) return 3;
  if (ratio > STEPS[1]) return 2;
  if (ratio > STEPS[0]) return 1;
  return 0;
}

export function Heatmap({
  rows,
  columns,
  values,
  tone = "data-1",
  max,
  labelWidth = 80,
  cellHeight = 20,
  showValues = false,
  formatValue = DEFAULT_FORMAT_VALUE,
  ariaLabel,
  className,
}: HeatmapProps) {
  const largest = Math.max(0, ...values.flatMap((row) => row.map((value) => value ?? 0)));
  const denominator = Math.max(max ?? 0, largest, 1);
  const template = `${labelWidth}px repeat(${columns.length}, minmax(0, 1fr))`;

  return (
    <div
      role="grid"
      aria-label={ariaLabel}
      aria-rowcount={rows.length + 1}
      aria-colcount={columns.length + 1}
      className={cn("flex min-w-0 flex-col gap-1", className)}
    >
      <div role="row" aria-rowindex={1} className="grid items-center gap-1" style={{ gridTemplateColumns: template }}>
        <span role="columnheader" aria-colindex={1} />
        {columns.map((column, columnIndex) => (
          <span
            key={column}
            role="columnheader"
            aria-colindex={columnIndex + 2}
            className="truncate text-center text-[10px] text-faint"
          >
            {column}
          </span>
        ))}
      </div>

      {rows.map((row, rowIndex) => (
        <div
          key={row}
          role="row"
          aria-rowindex={rowIndex + 2}
          className="grid items-center gap-1"
          style={{ gridTemplateColumns: template }}
        >
          <span
            role="rowheader"
            aria-colindex={1}
            className="truncate pr-1 text-xs text-faint"
            style={{ height: cellHeight, lineHeight: `${cellHeight}px` }}
          >
            {row}
          </span>
          {columns.map((column, columnIndex) => {
            const value = values[rowIndex]?.[columnIndex] ?? null;
            const filled = value !== null && value > 0;
            return (
              <span
                key={column}
                role="gridcell"
                aria-colindex={columnIndex + 2}
                aria-label={`${row} · ${column}: ${value === null ? "—" : formatValue(value)}`}
                className={cn(
                  "flex items-center justify-center rounded-xs",
                  filled ? INTENSITY[tone][stepFor(value, denominator)] : EMPTY_CELL,
                )}
                style={{ height: cellHeight }}
              >
                {showValues && value !== null ? (
                  <span className="text-[10px] tabular-nums text-foreground">{formatValue(value)}</span>
                ) : null}
              </span>
            );
          })}
        </div>
      ))}
    </div>
  );
}
