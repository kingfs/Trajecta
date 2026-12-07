import type React from "react";
import { cn } from "@/lib/utils";

/* The multi-line twin of `Input`: same box, same focus ring, vertical resize. */
export function Textarea({ className, ...props }: React.ComponentProps<"textarea">) {
  return (
    <textarea
      className={cn(
        "min-h-20 w-full rounded-md border border-border bg-secondary px-3 py-2 font-sans text-sm leading-[1.5] text-foreground outline-none transition-colors placeholder:text-faint hover:border-border-strong focus:border-[color:var(--accent-solid)] focus:shadow-[0_0_0_3px_var(--accent-soft)] disabled:cursor-not-allowed disabled:opacity-50",
        className,
      )}
      {...props}
    />
  );
}
