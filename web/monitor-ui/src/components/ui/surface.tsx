import type React from "react";
import { cn } from "@/lib/utils";

/*
 * The live console's surface.
 *
 * `Card` is the legacy primitive: a bordered box with uniform padding. A live
 * page is a stack of regions, not a stack of boxes, so these regions use
 * `Surface` (a flat region separated by a hairline); the region with an
 * optional header row is `Panel` in `components/patterns/panel`. Neither draws
 * a shadow: on a near-black canvas a shadow is invisible, and the border is the
 * separation.
 */
export function Surface({ className, as, ...props }: React.ComponentProps<"div"> & { as?: React.ElementType }) {
  const Tag: React.ElementType = as || "div";
  return <Tag data-slot="surface" className={cn("rounded-lg border border-border-subtle bg-card", className)} {...props} />;
}

/**
 * A one-line label above a value, used inside dense regions where a full panel
 * header would cost a whole row.
 */
export function FieldLabel({ className, ...props }: React.ComponentProps<"div">) {
  return <div className={cn("text-label font-semibold tracking-[0.08em] text-faint uppercase", className)} {...props} />;
}
