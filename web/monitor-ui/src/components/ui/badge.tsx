import { cva, type VariantProps } from "class-variance-authority";
import type React from "react";
import { cn } from "@/lib/utils";

/*
 * The small label chip: a state, a count, a category. It replaces the `.tag`
 * family and the `InlineTag` in components/patterns/badges.tsx.
 *
 * The tinted variants follow the recipe tokens.css documents: the tint is the
 * hue's `-soft` step and the label is its `-strong` step, which is the pair the
 * token tests assert at 4.5:1 in both themes. Using the hue itself as the label
 * (what the legacy tags do) is a little lighter and fails AA on the light
 * theme's warning tint.
 */
const badgeVariants = cva(
  "inline-flex w-fit shrink-0 items-center gap-1 whitespace-nowrap rounded-md border px-1.5 font-sans font-medium leading-none",
  {
    variants: {
      variant: {
        default: "h-5 border-border bg-secondary text-muted-foreground",
        outline: "h-5 border-border bg-transparent text-foreground",
        brand: "h-5 border-transparent bg-brand-soft text-brand-strong",
        success: "h-5 border-transparent bg-success-soft text-success-strong",
        warning: "h-5 border-transparent bg-warning-soft text-warning-strong",
        danger: "h-5 border-transparent bg-danger-soft text-danger-strong",
        info: "h-5 border-transparent bg-info-soft text-info-strong",
        // Agent roles are authors, not health states: a user turn, a reasoning
        // step, a tool call and a masked value each own a hue so a transcript
        // can be read by colour without borrowing a status verdict.
        "agent-user": "h-5 border-transparent bg-agent-user-soft text-agent-user-strong",
        "agent-reasoning": "h-5 border-transparent bg-agent-reasoning-soft text-agent-reasoning-strong",
        "agent-tool": "h-5 border-transparent bg-agent-tool-soft text-agent-tool-strong",
        "agent-assistant": "h-5 border-transparent bg-agent-assistant-soft text-agent-assistant-strong",
        "agent-mask": "h-5 border-transparent bg-agent-mask-soft text-agent-mask-strong",
        live: "h-5 border-transparent bg-live-soft text-live-strong",
      },
    },
    defaultVariants: { variant: "default" },
  },
);

export function Badge({ className, variant, style, ...props }: React.ComponentProps<"span"> & VariantProps<typeof badgeVariants>) {
  return (
    <span
      data-slot="badge"
      style={{ fontSize: "var(--text-caption)", ...style }}
      className={cn(badgeVariants({ variant }), className)}
      {...props}
    />
  );
}

export { badgeVariants };
