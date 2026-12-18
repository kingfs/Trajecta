/*
 * The InlineTag tone -> Badge variant mapping, kept in a `.ts` module so the
 * unit test can import it without a JSX transform.
 */

export type InlineTagTone =
  | "default"
  | "green"
  | "danger"
  | "gold"
  | "accent"
  | "blue"
  | "user"
  | "reasoning"
  | "tool"
  | "assistant"
  | "mask"
  | "live";

export const INLINE_TAG_VARIANT: Record<InlineTagTone, string> = {
  default: "default",
  green: "success",
  danger: "danger",
  gold: "warning",
  accent: "brand",
  blue: "brand",
  user: "agent-user",
  reasoning: "agent-reasoning",
  tool: "agent-tool",
  assistant: "agent-assistant",
  mask: "agent-mask",
  live: "live",
};

export function inlineTagVariant(tone: InlineTagTone): string {
  return INLINE_TAG_VARIANT[tone];
}
