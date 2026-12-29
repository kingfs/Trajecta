import { ChevronDown, LoaderCircle, Search } from "lucide-react";
import { useEffect, useId, useMemo, useRef, useState } from "react";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import { Input } from "@/components/ui/input";
import { Popover, PopoverContent, PopoverTrigger } from "@/components/ui/popover";
import { useI18n } from "@/lib/i18n";
import { formatCount } from "@/lib/monitor";
import { cn } from "@/lib/utils";
import {
  filterOptions,
  type MultiSelectProps,
  mergeSelectedOptions,
  sameSelection,
  selectionSummary,
  toggleOption,
} from "./multi-select-model";

export type { MultiSelectOption, MultiSelectProps } from "./multi-select-model";

/*
 * A filter that applies several values at once.
 *
 * The trigger keeps the field name visible at all times and adds the current
 * selection next to it — the first label when one value is selected, the count
 * otherwise — so a filter row reads as "Channel openai" instead of a bare
 * value whose field is only implied by position.
 *
 * The popover is non-modal on purpose: the page stays scrollable and clicking
 * a checkbox toggles that one value without dismissing the panel, because
 * choosing three providers should not mean opening the filter three times.
 * Focus starts in the search field and Radix returns it to the trigger when
 * the popover closes (Esc or a click inside the trigger).
 */
export function MultiSelect({
  id,
  label,
  options,
  selected,
  onChange,
  loading = false,
  error,
  className,
  disabled = false,
}: MultiSelectProps) {
  const { t } = useI18n();
  const generatedId = useId();
  const searchRef = useRef<HTMLInputElement>(null);
  const [open, setOpen] = useState(false);
  const [query, setQuery] = useState("");
  // The caller usually derives `selected` from the URL, and the router applies
  // that update asynchronously. Keeping the latest selection in a ref lets two
  // fast toggles build on each other instead of both starting from the same
  // stale prop.
  const selectedRef = useRef<readonly string[]>(selected);
  useEffect(() => {
    if (!sameSelection(selectedRef.current, selected)) {
      selectedRef.current = selected;
    }
  }, [selected]);

  const mergedOptions = useMemo(() => mergeSelectedOptions(options, selected), [options, selected]);
  const visibleOptions = useMemo(() => filterOptions(mergedOptions, query), [mergedOptions, query]);
  const summary = useMemo(() => selectionSummary(selected, options), [selected, options]);

  const emitToggle = (value: string) => {
    const next = toggleOption(selectedRef.current, value);
    selectedRef.current = next;
    onChange(next);
  };
  const emitClear = () => {
    selectedRef.current = [];
    onChange([]);
  };

  const triggerId = id ?? `${generatedId}-trigger`;
  const searchId = `${generatedId}-search`;
  const listId = `${generatedId}-options`;
  const summaryText =
    summary.kind === "single" ? summary.label : summary.kind === "multiple" ? t("common.selectedCount", { count: summary.count }) : null;
  // An empty string from a hook's `error` slot means "no error", not "blank
  // alert"; only a real message opens the error state.
  const errorMessage = error?.trim() || undefined;
  const hasQuery = query.trim().length > 0;
  const errorTitle = t("common.optionsLoadError");

  const handleOpenChange = (nextOpen: boolean) => {
    setOpen(nextOpen);
    if (!nextOpen) {
      setQuery("");
    }
  };

  return (
    <Popover open={open} onOpenChange={handleOpenChange}>
      <PopoverTrigger asChild>
        <button
          id={triggerId}
          type="button"
          disabled={disabled}
          data-slot="multi-select-trigger"
          className={cn(
            // The same box as the Input and SelectTrigger primitives: 32px tall,
            // sunken surface, border and focus ring. The content wrapper takes
            // the remaining width so the chevron is pinned to the right edge
            // instead of floating right after a short label (the trigger keeps
            // a 180px floor for filter-bar alignment).
            "inline-flex h-8 min-w-0 max-w-full cursor-pointer items-center justify-between gap-2 rounded-md border border-border bg-secondary px-3 font-sans text-sm leading-[1.4] text-foreground outline-none transition-colors hover:border-border-strong focus-visible:border-[color:var(--accent-solid)] focus-visible:shadow-[0_0_0_3px_var(--accent-soft)] disabled:cursor-not-allowed disabled:opacity-50",
            className,
          )}
        >
          <span className="flex min-w-0 flex-1 items-center gap-1.5">
            <span className="shrink-0 text-muted-foreground">{label}</span>
            {summaryText === null ? null : (
              <>
                {" "}
                <span className={cn("font-medium text-foreground", summary.kind === "single" ? "min-w-0 truncate" : "shrink-0")}>
                  {summaryText}
                </span>
              </>
            )}
          </span>
          <ChevronDown className={cn("size-3.5 shrink-0 text-faint transition-transform", open && "rotate-180")} aria-hidden="true" />
        </button>
      </PopoverTrigger>
      <PopoverContent
        data-slot="multi-select-content"
        align="start"
        side="bottom"
        sideOffset={6}
        collisionPadding={8}
        aria-label={label}
        className="w-72 max-w-[calc(100vw-2rem)] p-0"
        onOpenAutoFocus={(event) => {
          // Radix would focus the first tabbable element; the search field is
          // the one the reader wants, so put them there explicitly.
          event.preventDefault();
          searchRef.current?.focus();
        }}
      >
        <div className="grid gap-2 p-2">
          <div className="relative">
            <Search className="pointer-events-none absolute top-1/2 left-2.5 size-3.5 -translate-y-1/2 text-faint" aria-hidden="true" />
            <Input
              ref={searchRef}
              id={searchId}
              data-slot="multi-select-search"
              type="search"
              value={query}
              onChange={(event) => setQuery(event.target.value)}
              placeholder={t("common.searchOptions")}
              aria-label={t("common.searchOptions")}
              autoComplete="off"
              className="w-full pr-2 pl-8"
            />
          </div>

          {loading ? (
            <div className="flex items-center gap-2 px-1 py-2 text-xs text-muted-foreground" aria-live="polite">
              <LoaderCircle className="size-3.5 animate-spin motion-reduce:animate-none" aria-hidden="true" />
              {t("common.loadingOptions")}
            </div>
          ) : null}

          {errorMessage !== undefined ? (
            <div role="alert" className="rounded-md border border-danger-border bg-danger-soft px-2 py-1.5 text-xs text-danger">
              <p className="font-medium">{errorTitle}</p>
              {errorMessage.length > 0 && errorMessage !== errorTitle ? <p className="mt-0.5 text-faint">{errorMessage}</p> : null}
            </div>
          ) : null}

          {!loading && errorMessage === undefined && visibleOptions.length === 0 ? (
            <div className="grid justify-items-center gap-1 px-3 py-6 text-center">
              <p className="text-sm text-muted-foreground">{t("common.noOptions")}</p>
              {hasQuery ? null : <p className="text-xs text-faint">{t("common.noOptionsDetail")}</p>}
            </div>
          ) : null}

          {visibleOptions.length > 0 ? (
            <div id={listId} data-slot="multi-select-options" className="grid max-h-64 gap-0.5 overflow-y-auto overscroll-contain">
              {visibleOptions.map((option, index) => {
                const checkboxId = `${generatedId}-option-${index}`;
                const checked = selected.includes(option.value);
                return (
                  <label
                    key={option.value}
                    htmlFor={checkboxId}
                    className={cn(
                      "flex cursor-pointer items-center gap-2 rounded-md px-2 py-1.5 font-sans text-sm text-foreground transition-colors hover:bg-accent",
                      disabled && "cursor-not-allowed opacity-50 hover:bg-transparent",
                    )}
                  >
                    <Checkbox
                      id={checkboxId}
                      checked={checked}
                      disabled={disabled}
                      onCheckedChange={() => emitToggle(option.value)}
                      aria-label={option.label || option.value}
                    />
                    <span className="min-w-0 flex-1 truncate">{option.label || option.value}</span>
                    {typeof option.count === "number" ? (
                      <span className="shrink-0 text-xs tabular-nums text-faint">{formatCount(option.count)}</span>
                    ) : null}
                  </label>
                );
              })}
            </div>
          ) : null}

          <div className="flex items-center justify-end border-t border-border-subtle pt-2">
            <Button variant="subtle" size="sm" disabled={disabled || summary.count === 0} onClick={emitClear}>
              {t("common.clearSelection")}
            </Button>
          </div>
        </div>
      </PopoverContent>
    </Popover>
  );
}
