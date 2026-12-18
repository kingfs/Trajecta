/* CredentialMaskTable's model: masking is the default; reveal is injected. */

export type MaskRow = {
  key: string;
  rule: string;
  masked: string;
  count?: number;
  last_seen?: string;
  reveal?: string;
};

export const MASK_COLUMNS = ["rule", "value", "count", "last_seen"] as const;

/** What a row shows when reveal has not been requested. */
export function displayValue(row: MaskRow, revealed: boolean): string {
  if (revealed && row.reveal) return row.reveal;
  return row.masked;
}
