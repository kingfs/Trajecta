import * as AvatarPrimitive from "@radix-ui/react-avatar";
import type React from "react";
import { cn } from "@/lib/utils";

/* The account mark in the rail. Radix shows the image when it loads and the
   initials while it does not, without a layout change between the two. */
export const Avatar = AvatarPrimitive.Root;

export function AvatarImage({ className, ...props }: React.ComponentProps<typeof AvatarPrimitive.Image>) {
  return <AvatarPrimitive.Image className={cn("aspect-square size-full rounded-pill object-cover", className)} {...props} />;
}

export function AvatarFallback({ className, ...props }: React.ComponentProps<typeof AvatarPrimitive.Fallback>) {
  return (
    <AvatarPrimitive.Fallback
      className={cn(
        "flex size-full items-center justify-center rounded-pill border border-border-subtle bg-accent font-sans text-xs font-semibold text-muted-foreground",
        className,
      )}
      {...props}
    />
  );
}
