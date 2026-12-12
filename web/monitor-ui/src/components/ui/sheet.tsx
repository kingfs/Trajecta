import * as SheetPrimitive from "@radix-ui/react-dialog";
import { cva, type VariantProps } from "class-variance-authority";
import { X } from "lucide-react";
import type React from "react";
import { useI18n } from "@/lib/i18n";
import { cn } from "@/lib/utils";
import { Button } from "./button";

/*
 * A panel that slides in from the edge of the viewport and leaves the page
 * readable behind it: the detail of a row, the settings of a plugin, the
 * inspector of a step. It is a Radix Dialog (focus trap, Escape, focus return,
 * scroll lock) with a different box, so it is modal - a reader who wants to
 * keep clicking the page behind it wants a side panel, not a sheet.
 *
 * The console already had two hand-written drawers (`PluginDetailDrawer`,
 * `DetectorPluginDrawer`); this is the primitive they become.
 */
export const Sheet = SheetPrimitive.Root;
export const SheetTrigger = SheetPrimitive.Trigger;
export const SheetClose = SheetPrimitive.Close;

const sheetVariants = cva(
  "fixed flex flex-col gap-4 border-border bg-card p-5 font-sans text-foreground shadow-[var(--shadow-lg)] outline-none data-[state=open]:animate-trajecta-content-in data-[state=closed]:animate-trajecta-content-out motion-reduce:animate-none",
  {
    variants: {
      side: {
        right: "inset-y-0 right-0 h-full w-full max-w-md border-l",
        left: "inset-y-0 left-0 h-full w-full max-w-md border-r",
        top: "inset-x-0 top-0 w-full border-b",
        bottom: "inset-x-0 bottom-0 w-full border-t",
      },
    },
    defaultVariants: { side: "right" },
  },
);

export function SheetContent({
  className,
  children,
  side = "right",
  ...props
}: React.ComponentProps<typeof SheetPrimitive.Content> & VariantProps<typeof sheetVariants>) {
  const { t } = useI18n();
  return (
    <SheetPrimitive.Portal>
      <SheetPrimitive.Overlay
        style={{ zIndex: "var(--z-overlay)" }}
        className="fixed inset-0 bg-[color:var(--scrim)] backdrop-blur-[3px] data-[state=open]:animate-trajecta-overlay-in data-[state=closed]:animate-trajecta-overlay-out motion-reduce:animate-none"
      />
      <SheetPrimitive.Content
        style={{ zIndex: "var(--z-modal)", maxWidth: side === "left" || side === "right" ? "var(--sheet-width)" : undefined }}
        className={cn(sheetVariants({ side }), className)}
        {...props}
      >
        {children}
        <SheetPrimitive.Close asChild>
          <Button variant="default" size="icon" aria-label={t("common.close")} className="absolute top-4 right-4">
            <X size={14} aria-hidden="true" />
          </Button>
        </SheetPrimitive.Close>
      </SheetPrimitive.Content>
    </SheetPrimitive.Portal>
  );
}

export function SheetHeader({ className, ...props }: React.ComponentProps<"div">) {
  return <div className={cn("flex flex-col gap-1.5 pr-8", className)} {...props} />;
}

export function SheetFooter({ className, ...props }: React.ComponentProps<"div">) {
  return <div className={cn("mt-auto flex flex-wrap justify-end gap-2", className)} {...props} />;
}

export function SheetTitle({ className, ...props }: React.ComponentProps<typeof SheetPrimitive.Title>) {
  return <SheetPrimitive.Title className={cn("font-sans text-lg font-semibold text-foreground", className)} {...props} />;
}

export function SheetDescription({ className, ...props }: React.ComponentProps<typeof SheetPrimitive.Description>) {
  return <SheetPrimitive.Description className={cn("font-sans text-sm text-muted-foreground", className)} {...props} />;
}
