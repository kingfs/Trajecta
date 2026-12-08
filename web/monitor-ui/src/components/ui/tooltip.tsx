import React from "react";
import * as TooltipPrimitive from "@radix-ui/react-tooltip";
import { cn } from "../../lib/utils";

/*
 * The console tooltip.
 *
 * `title=` is not a design: it never appears on keyboard focus, its delay is
 * the OS's, and it cannot carry a value with its own emphasis. This wraps the
 * Radix primitive instead, which opens on hover and on focus, wires
 * `aria-describedby` to the trigger, and closes on Escape.
 *
 * The provider sits inside `Tooltip` rather than at the app root. A tooltip is
 * the only thing that needs it, and a kit primitive that throws when a page
 * forgot an invisible wrapper is worse than losing the shared "skip the delay
 * between adjacent tooltips" behaviour. Pages that want grouped delay can still
 * pass `delayDuration`.
 *
 * `children` must be a single element: Radix clones it as the trigger, so a
 * fragment or text has nothing to attach the ARIA attributes and events to.
 */
export type TooltipProps = {
  /** The tooltip body. Empty content renders the trigger alone. */
  content: React.ReactNode;
  children: React.ReactElement;
  side?: "top" | "right" | "bottom" | "left";
  align?: "start" | "center" | "end";
  /** Hover delay in ms; the default leaves immediate feedback on focus. */
  delayDuration?: number;
  className?: string;
  /** Suppress the tooltip while keeping the trigger untouched. */
  disabled?: boolean;
};

export function Tooltip({
  content,
  children,
  side = "top",
  align = "center",
  delayDuration = 200,
  className,
  disabled = false,
}: TooltipProps) {
  if (disabled || content === null || content === undefined || content === "") return children;
  return (
    <TooltipPrimitive.Provider delayDuration={delayDuration}>
      <TooltipPrimitive.Root>
        <TooltipPrimitive.Trigger asChild>{children}</TooltipPrimitive.Trigger>
        <TooltipPrimitive.Portal>
          <TooltipPrimitive.Content
            side={side}
            align={align}
            sideOffset={6}
            collisionPadding={8}
            className={cn(
              "z-300 max-w-64 rounded-md border border-border bg-card px-2 py-1 font-sans text-xs leading-snug text-foreground shadow-[var(--shadow-lg)] outline-none",
              className,
            )}
          >
            {content}
            <TooltipPrimitive.Arrow className="fill-card" width={10} height={5} />
          </TooltipPrimitive.Content>
        </TooltipPrimitive.Portal>
      </TooltipPrimitive.Root>
    </TooltipPrimitive.Provider>
  );
}
