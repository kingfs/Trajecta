import React from "react";
import * as SwitchPrimitive from "@radix-ui/react-switch";
import { cn } from "../../lib/utils";

/*
 * The same 36x20 pill `.switch-control` draws, with the behaviour the
 * hand-written <button role="switch"> had to add by hand: Space and Enter both
 * toggle it, and it is a real form control.
 */
export function Switch({ className, ...props }: React.ComponentProps<typeof SwitchPrimitive.Root>) {
  return (
    <SwitchPrimitive.Root
      className={cn(
        // The checked track is the *solid* brand, not the brand tone: in the
        // dark theme the tone is light indigo, on which the white thumb
        // would vanish. `#4f46e5` in both themes keeps the thumb legible.
        "inline-flex h-5 w-9 shrink-0 cursor-pointer items-center rounded-pill border border-border bg-accent p-[2px] shadow-[inset_0_1px_2px_color-mix(in_srgb,var(--bg-canvas)_40%,transparent)] transition-colors outline-none focus-visible:ring-2 focus-visible:ring-ring disabled:cursor-not-allowed disabled:opacity-50 data-[state=checked]:border-brand-solid data-[state=checked]:bg-brand-solid",
        className,
      )}
      {...props}
    >
      <SwitchPrimitive.Thumb className="pointer-events-none block size-3.5 rounded-pill bg-faint transition-transform data-[state=checked]:translate-x-4 data-[state=checked]:bg-primary-foreground" />
    </SwitchPrimitive.Root>
  );
}
