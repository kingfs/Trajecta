import React from "react";
import * as SheetPrimitive from "@radix-ui/react-dialog";
import { X } from "lucide-react";
import { cn } from "../../lib/utils";

/*
 * The inspector drawer.
 *
 * A list page in Console 2.0 does not navigate on row click: it opens this
 * drawer beside the list so the reader keeps their place, their filters and
 * their scroll. Radix owns the focus trap, Escape, the scroll lock and the
 * return of focus to the trigger, which is exactly what a hand-rolled drawer
 * gets wrong.
 */
export const Sheet = SheetPrimitive.Root;
export const SheetTrigger = SheetPrimitive.Trigger;
export const SheetClose = SheetPrimitive.Close;

type SheetContentProps = React.ComponentProps<typeof SheetPrimitive.Content> & {
  /** The accessible name. Rendered as the visible header unless `hideTitle`. */
  title?: React.ReactNode;
  hideTitle?: boolean;
  closeLabel?: string;
};

export function SheetContent({ className, children, title, hideTitle = false, closeLabel = "Close", ...props }: SheetContentProps) {
  return (
    <SheetPrimitive.Portal>
      <SheetPrimitive.Overlay className="fixed inset-0 z-[200] bg-[var(--scrim)]" />
      <SheetPrimitive.Content
        className={cn(
          "fixed top-0 right-0 bottom-0 z-[201] flex w-[480px] max-w-[94vw] flex-col border-l border-border-subtle bg-card outline-none",
          className,
        )}
        {...props}
      >
        {title ? (
          hideTitle ? (
            <SheetPrimitive.Title className="sr-only">{title}</SheetPrimitive.Title>
          ) : (
            <header className="flex shrink-0 items-center justify-between gap-3 border-b border-border-subtle px-4 py-3">
              <SheetPrimitive.Title className="min-w-0 truncate text-sm font-semibold text-foreground">{title}</SheetPrimitive.Title>
              <SheetPrimitive.Close
                aria-label={closeLabel}
                className="cursor-pointer rounded-md p-1 text-faint transition-colors hover:bg-accent hover:text-foreground"
              >
                <X size={15} aria-hidden="true" />
              </SheetPrimitive.Close>
            </header>
          )
        ) : null}
        <div className="min-h-0 flex-1 overflow-auto">{children}</div>
      </SheetPrimitive.Content>
    </SheetPrimitive.Portal>
  );
}

export function SheetSection({ className, ...props }: React.ComponentProps<"section">) {
  return <section className={cn("border-b border-border-subtle px-4 py-3 last:border-b-0", className)} {...props} />;
}

export function SheetSectionTitle({ className, ...props }: React.ComponentProps<"h3">) {
  return <h3 className={cn("mb-2 text-label font-semibold tracking-[0.08em] text-faint uppercase", className)} {...props} />;
}
