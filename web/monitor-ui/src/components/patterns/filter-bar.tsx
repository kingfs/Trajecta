import { X } from "lucide-react";
import { type ReactNode, useId, useState } from "react";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { useI18n } from "@/lib/i18n";
import { cn } from "@/lib/utils";

/*
 * The row a page puts its filters in, and the two pieces that make a filter
 * bar readable rather than a row of unlabelled boxes: a label tied to its
 * control, and a summary of what is currently applied.
 *
 * The filter bars name their inputs by placeholder, which disappears the moment
 * something is typed and is not a label for a screen reader. `FilterField`
 * renders the label visually hidden by default - the bars stay as compact as
 * they are - and visible where a form has the room for it.
 */
export function FilterBar({
  children,
  actions,
  activeCount = 0,
  collapsible = false,
  className,
}: {
  children: ReactNode;
  actions?: ReactNode;
  /** Number of applied filters, shown on the collapsed toggle. */
  activeCount?: number;
  /**
   * Below 900px the fields fold behind one button; desktop keeps the single
   * row. Off by default so migrating this component changes no existing page.
   */
  collapsible?: boolean;
  className?: string;
}) {
  const { t } = useI18n();
  const [expanded, setExpanded] = useState(false);
  if (!collapsible) {
    return (
      <div className={cn("flex flex-wrap items-center gap-2", className)}>
        {children}
        {actions ? <div className="ml-auto flex flex-wrap items-center gap-2">{actions}</div> : null}
      </div>
    );
  }
  return (
    <div data-slot="filter-bar" className={cn("grid gap-2", className)}>
      <div className="flex items-center gap-2 min-[901px]:hidden">
        <Button type="button" variant="subtle" size="sm" aria-expanded={expanded} onClick={() => setExpanded((current) => !current)}>
          {t("common.filtersCount", { count: activeCount })}
        </Button>
        {actions ? <div className="ml-auto flex items-center gap-2">{actions}</div> : null}
      </div>
      <div
        data-slot="filter-bar-fields"
        className={cn("flex flex-wrap items-center gap-2", collapsible && !expanded && "max-[900px]:hidden")}
      >
        {children}
        {actions ? <div className="ml-auto hidden flex-wrap items-center gap-2 min-[901px]:flex">{actions}</div> : null}
      </div>
    </div>
  );
}

export type FilterFieldProps = {
  label: string;
  /** Render the label above the control instead of hiding it. */
  visible?: boolean;
  /** The control, or a function that receives the id to put on it. */
  children: ReactNode | ((props: { id: string }) => ReactNode);
  className?: string;
};

export function FilterField({ label, visible = false, children, className }: FilterFieldProps) {
  const id = useId();
  return (
    <div className={cn(visible ? "grid gap-1" : "contents", className)}>
      <label htmlFor={id} className={cn(visible ? "font-sans text-label font-medium text-muted-foreground" : "sr-only")}>
        {label}
      </label>
      {typeof children === "function" ? children({ id }) : children}
    </div>
  );
}

export type ActiveFilter = {
  key: string;
  label: ReactNode;
  onRemove: () => void;
};

export function ActiveFilters({ items, onClear, className }: { items: ActiveFilter[]; onClear: () => void; className?: string }) {
  const { t } = useI18n();
  if (items.length === 0) {
    return null;
  }
  return (
    <div className={cn("flex flex-wrap items-center gap-1.5", className)}>
      {items.map((item) => (
        <Badge key={item.key} variant="brand" className="h-6 pr-1">
          {item.label}
          <button
            type="button"
            onClick={item.onRemove}
            aria-label={`${typeof item.label === "string" ? item.label : item.key} · ${t("common.close")}`}
            className="inline-grid size-4 cursor-pointer place-items-center rounded-sm outline-none hover:bg-brand-soft focus-visible:ring-2 focus-visible:ring-ring"
          >
            <X className="size-3" aria-hidden="true" />
          </button>
        </Badge>
      ))}
      <Button variant="subtle" size="sm" onClick={onClear}>
        {t("common.clearFilters")}
      </Button>
    </div>
  );
}
