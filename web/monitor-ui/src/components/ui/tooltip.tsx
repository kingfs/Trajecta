import * as TooltipPrimitive from "@radix-ui/react-tooltip";
import type React from "react";
import { cn } from "@/lib/utils";

/*
 * A hover/focus hint for a control whose label is not visible - the icon
 * buttons in a toolbar, the compact metric chips whose `title` attributes the
 * console has used until now. A native `title` is not reachable by keyboard and
 * does not appear on touch; this is.
 *
 * `TooltipProvider` goes once around the app (AppShell), not once per tooltip.
 */
export function TooltipProvider({ delayDuration = 250, ...props }: React.ComponentProps<typeof TooltipPrimitive.Provider>) {
  return <TooltipPrimitive.Provider delayDuration={delayDuration} {...props} />;
}

export const Tooltip = TooltipPrimitive.Root;
export const TooltipTrigger = TooltipPrimitive.Trigger;

export function TooltipContent({ className, sideOffset = 6, children, ...props }: React.ComponentProps<typeof TooltipPrimitive.Content>) {
  return (
    <TooltipPrimitive.Portal>
      <TooltipPrimitive.Content
        sideOffset={sideOffset}
        className={cn(
          "z-300 max-w-80 rounded-md border border-border bg-popover px-2 py-1 font-sans text-xs text-popover-foreground shadow-[var(--shadow-md)]",
          "data-[state=delayed-open]:animate-trajecta-content-in data-[state=closed]:animate-trajecta-content-out motion-reduce:animate-none",
          className,
        )}
        {...props}
      >
        {children}
      </TooltipPrimitive.Content>
    </TooltipPrimitive.Portal>
  );
}
