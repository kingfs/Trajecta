import { X } from "lucide-react";
import { type ReactNode, useId } from "react";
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
export function FilterBar({ children, actions, className }: { children: ReactNode; actions?: ReactNode; className?: string }) {
  return (
    <div className={cn("flex flex-wrap items-center gap-2", className)}>
      {children}
      {actions ? <div className="ml-auto flex flex-wrap items-center gap-2">{actions}</div> : null}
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
