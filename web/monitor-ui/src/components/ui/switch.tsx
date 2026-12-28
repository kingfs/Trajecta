import * as SwitchPrimitive from "@radix-ui/react-switch";
import type React from "react";
import { cn } from "../../lib/utils";

/*
 * A 48x28 pill switch, sized to the design token's minimum control height
 * (`--control-sm: 28px`): the previous 36x20 track was below the WCAG 2.2
 * 24px minimum target size. It carries the behaviour the hand-written
 * <button role="switch"> had to add by hand: Space and Enter both toggle it,
 * and it is a real form control.
 */
export function Switch({ className, ...props }: React.ComponentProps<typeof SwitchPrimitive.Root>) {
  return (
    <SwitchPrimitive.Root
      className={cn(
        "inline-flex h-7 w-12 shrink-0 cursor-pointer items-center rounded-pill border border-border bg-accent p-[3px] transition-colors outline-none focus-visible:ring-2 focus-visible:ring-ring disabled:cursor-not-allowed disabled:opacity-50 data-[state=checked]:border-brand data-[state=checked]:bg-brand",
        className,
      )}
      {...props}
    >
      <SwitchPrimitive.Thumb className="pointer-events-none block size-5 rounded-pill bg-faint transition-transform data-[state=checked]:translate-x-5 data-[state=checked]:bg-primary-foreground" />
    </SwitchPrimitive.Root>
  );
}
