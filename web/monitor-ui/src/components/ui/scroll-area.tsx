import * as ScrollAreaPrimitive from "@radix-ui/react-scroll-area";
import type React from "react";
import { cn } from "@/lib/utils";

/*
 * A scroll container with a styled, keyboard-reachable scrollbar. The native
 * scrollbar is fine on desktop; this is for the places that need the track to
 * match the surface (a side rail, a list inside a sheet) and for a viewport
 * that has to keep its scroll position while its content is replaced.
 */
export const ScrollBar = ScrollAreaPrimitive.ScrollAreaScrollbar;

export function ScrollArea({ className, children, ...props }: React.ComponentProps<typeof ScrollAreaPrimitive.Root>) {
  return (
    <ScrollAreaPrimitive.Root className={cn("relative overflow-hidden", className)} {...props}>
      <ScrollAreaPrimitive.Viewport className="size-full rounded-[inherit] outline-none">{children}</ScrollAreaPrimitive.Viewport>
      <ScrollBar orientation="vertical" className="flex w-2.5 touch-none p-px transition-colors select-none">
        <ScrollAreaPrimitive.ScrollAreaThumb className="relative flex-1 rounded-pill bg-border-strong" />
      </ScrollBar>
      <ScrollAreaPrimitive.Corner />
    </ScrollAreaPrimitive.Root>
  );
}
