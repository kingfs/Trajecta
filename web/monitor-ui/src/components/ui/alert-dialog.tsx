import * as AlertDialogPrimitive from "@radix-ui/react-alert-dialog";
import type React from "react";
import { cn } from "@/lib/utils";
import { buttonVariants } from "./button";
import { dialogWidth } from "./dialog-model";

/*
 * The confirmation for an action that cannot be undone: delete a channel,
 * revoke a token, drop a masking mapping. It replaces the nine
 * native `window.confirm` calls, which had no styling, no keyboard hint and no way
 * to say what exactly is about to be removed.
 *
 * AlertDialog rather than Dialog: it has no close button and Escape does not
 * dismiss it, because a destructive action should be dismissed by choosing
 * "cancel", not by losing the dialog.
 */
export const AlertDialog = AlertDialogPrimitive.Root;
export const AlertDialogTrigger = AlertDialogPrimitive.Trigger;
export const AlertDialogPortal = AlertDialogPrimitive.Portal;

export function AlertDialogOverlay({ className, ...props }: React.ComponentProps<typeof AlertDialogPrimitive.Overlay>) {
  return (
    <AlertDialogPrimitive.Overlay
      style={{ zIndex: "var(--z-overlay)" }}
      className={cn(
        "fixed inset-0 bg-[color:var(--scrim)] backdrop-blur-[3px] data-[state=open]:animate-trajecta-overlay-in data-[state=closed]:animate-trajecta-overlay-out motion-reduce:animate-none",
        className,
      )}
      {...props}
    />
  );
}

export function AlertDialogContent({ className, ...props }: React.ComponentProps<typeof AlertDialogPrimitive.Content>) {
  return (
    <AlertDialogPrimitive.Portal>
      <AlertDialogOverlay />
      <AlertDialogPrimitive.Content
        style={{ zIndex: "var(--z-modal)", width: dialogWidth("sm") }}
        className={cn(
          "fixed top-1/2 left-1/2 -translate-x-1/2 -translate-y-1/2 rounded-xl border border-border bg-card p-5 font-sans text-foreground shadow-[var(--shadow-lg)] outline-none",
          "data-[state=open]:animate-trajecta-content-in data-[state=closed]:animate-trajecta-content-out motion-reduce:animate-none",
          className,
        )}
        {...props}
      />
    </AlertDialogPrimitive.Portal>
  );
}

export function AlertDialogHeader({ className, ...props }: React.ComponentProps<"div">) {
  return <div className={cn("flex flex-col gap-1.5", className)} {...props} />;
}

export function AlertDialogFooter({ className, ...props }: React.ComponentProps<"div">) {
  return <div className={cn("mt-5 flex flex-wrap justify-end gap-2", className)} {...props} />;
}

export function AlertDialogTitle({ className, ...props }: React.ComponentProps<typeof AlertDialogPrimitive.Title>) {
  return <AlertDialogPrimitive.Title className={cn("font-sans text-lg font-semibold text-foreground", className)} {...props} />;
}

export function AlertDialogDescription({ className, ...props }: React.ComponentProps<typeof AlertDialogPrimitive.Description>) {
  return (
    <AlertDialogPrimitive.Description className={cn("font-sans text-sm leading-relaxed text-muted-foreground", className)} {...props} />
  );
}

export function AlertDialogAction({
  className,
  variant = "primary",
  ...props
}: React.ComponentProps<typeof AlertDialogPrimitive.Action> & { variant?: "primary" | "danger" }) {
  return <AlertDialogPrimitive.Action className={cn(buttonVariants({ variant }), className)} {...props} />;
}

export function AlertDialogCancel({ className, ...props }: React.ComponentProps<typeof AlertDialogPrimitive.Cancel>) {
  return <AlertDialogPrimitive.Cancel className={cn(buttonVariants({ variant: "ghost" }), className)} {...props} />;
}
