import React from "react";
import { cn } from "../../lib/utils";

/*
 * The Console 2.0 badge.
 *
 * The legacy `InlineTag` is kept for the pages that have not migrated. This one
 * is a utility-only primitive so a new page never has to add a rule to a
 * stylesheet, and its tones are the semantic tokens rather than raw hues.
 */
const TONES = {
  default: "border-border-subtle bg-secondary text-muted-foreground",
  accent: "border-brand-border bg-brand-soft text-brand-strong",
  success: "border-success-border bg-success-soft text-success-strong",
  warning: "border-warning-border bg-warning-soft text-warning-strong",
  danger: "border-danger-border bg-danger-soft text-danger-strong",
  info: "border-info-border bg-info-soft text-info-strong",
  violet: "border-violet-border bg-violet-soft text-violet-strong",
} as const;

export type BadgeTone = keyof typeof TONES;

type BadgeProps = React.ComponentProps<"span"> & {
  tone?: BadgeTone;
  /** A status dot before the label. The dot is decorative; the label carries the meaning. */
  dot?: boolean;
};

export function Badge({ className, tone = "default", dot = false, children, ...props }: BadgeProps) {
  return (
    <span
      className={cn(
        "inline-flex items-center gap-1.5 rounded-pill border px-2 py-0.5 text-label leading-none font-medium whitespace-nowrap",
        TONES[tone],
        className,
      )}
      {...props}
    >
      {dot ? <span aria-hidden="true" className="size-1.5 rounded-pill bg-current" /> : null}
      {children}
    </span>
  );
}
