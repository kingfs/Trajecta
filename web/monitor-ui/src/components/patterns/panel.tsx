import type React from "react";
import { cn } from "@/lib/utils";
import { panelActionsClass, panelBodyClass, panelHeadClass, panelShellClass, panelTitleClass } from "./panel-classes";

/**
 * A framed region with an optional header. This is the single Panel entry
 * point: the header geometry, the body rhythm and the token padding live here
 * rather than in twenty page-local constants.
 */
export function Panel({
  title,
  actions,
  bodyClassName,
  dense = false,
  flush = false,
  className,
  children,
  ...props
}: Omit<React.ComponentProps<"section">, "title"> & {
  title?: React.ReactNode;
  actions?: React.ReactNode;
  bodyClassName?: string;
  /** Compact spacing for panels that contain a list of small rows. */
  dense?: boolean;
  /** Drop the body padding for panels that own their internal layout. */
  flush?: boolean;
}) {
  return (
    <section data-slot="panel" className={cn(panelShellClass, "flex min-h-0 flex-col", className)} {...props}>
      {title || actions ? <PanelHead title={title} actions={actions} /> : null}
      <div data-slot="panel-body" className={cn("min-h-0 flex-1", flush ? bodyClassName : panelBodyClass(dense, bodyClassName))}>
        {children}
      </div>
    </section>
  );
}

/** The header on its own, for panels that must own the outer element. */
export function PanelHead({ title, actions, className }: { title?: React.ReactNode; actions?: React.ReactNode; className?: string }) {
  return (
    <header data-slot="panel-head" className={cn(panelHeadClass, className)}>
      <div className={cn(panelTitleClass, "min-w-0")}>{title}</div>
      {actions ? <div className={panelActionsClass}>{actions}</div> : null}
    </header>
  );
}
