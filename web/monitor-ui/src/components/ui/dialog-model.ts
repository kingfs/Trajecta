/*
 * Pure Dialog geometry. The sizes are fixed so a page cannot invent a width
 * (08 §4.4 rule 4): sm 480, md 560, lg 720, xl 920, each capped at 92vw.
 */
export type DialogSize = "sm" | "md" | "lg" | "xl";

export const DIALOG_WIDTH_PX: Record<DialogSize, number> = {
  sm: 480,
  md: 560,
  lg: 720,
  xl: 920,
};

export function dialogWidth(size: DialogSize | undefined): string {
  const width = DIALOG_WIDTH_PX[size ?? "md"];
  return `min(${width}px, 92vw)`;
}
