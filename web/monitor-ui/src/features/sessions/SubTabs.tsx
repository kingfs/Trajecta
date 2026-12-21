import { cn } from "@/lib/utils";

/*
 * The switch between the sub-views of a primary session tab.
 *
 * These are plain toggle buttons (`aria-pressed`) rather than a second Radix
 * TabStrip. The primary strip is the page's tab widget; a nested tablist would
 * be a second composite widget with the same role inside its panel. Toggle
 * buttons still expose the current view to assistive technology, keep keyboard
 * focus and the URL (`?view=`) in step, and stay addressable as buttons the way
 * this page's views always were.
 */
export type SubTab<T extends string> = {
  value: T;
  label: string;
};

export type SubTabsProps<T extends string> = {
  /** Accessible name of the group, e.g. "Session views". */
  label: string;
  value: T;
  tabs: readonly SubTab<T>[];
  onChange: (value: T) => void;
  className?: string;
};

export function SubTabs<T extends string>({ label, value, tabs, onChange, className }: SubTabsProps<T>) {
  return (
    <fieldset
      aria-label={label}
      className={cn(
        "m-0 flex w-full min-w-0 items-end gap-1 overflow-x-auto border-x-0 border-t-0 border-b border-border p-0 scrollbar-none",
        className,
      )}
    >
      {tabs.map((tab) => {
        const active = tab.value === value;
        return (
          <button
            key={tab.value}
            type="button"
            aria-pressed={active}
            className={cn(
              "relative -mb-px inline-flex min-h-10 cursor-pointer items-center gap-2 border-0 border-b-2 bg-transparent px-3 py-2 font-sans text-sm font-medium whitespace-nowrap text-muted-foreground transition-colors outline-none hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring",
              active ? "border-b-brand-solid text-foreground" : "border-b-transparent",
            )}
            onClick={() => onChange(tab.value)}
          >
            {tab.label}
          </button>
        );
      })}
    </fieldset>
  );
}
