import type React from "react";
import { useEffect, useRef } from "react";
import { useSearchParams } from "react-router-dom";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { useI18n } from "@/lib/i18n";
import { PageHeader } from "./page-header";

/*
 * TabStrip is the page-level section switch: one row of underline tabs bound to
 * the `?tab=` query parameter by TabbedPage, so every panel of a page is a
 * linkable URL rather than a piece of component state.
 *
 * It is a thin adapter over the Radix Tabs primitive. The hand-written version
 * had the right ARIA attributes but none of the keyboard behaviour they imply:
 * with only the active tab focusable and no arrow-key handling, every other tab
 * was unreachable from the keyboard. Radix implements the pattern.
 *
 * The controlled `value`/`onValueChange` pair is what keeps the URL the source
 * of truth; `Tabs` holds no state of its own here. Radix activates on pointer
 * down, keyboard and focus, and deliberately does not call `onValueChange`
 * when a trigger is already selected. The click handler stays because
 * re-selecting the active tab is meaningful on the detail pages (it
 * canonicalises legacy `?tab=` addresses and keeps the current sub-view), and
 * because programmatic clicks and assistive technology only dispatch click.
 * Consumers deduplicate the resulting repeated selections so one gesture still
 * writes at most one navigation.
 */
export type TabStripTab = {
  id: string;
  label: React.ReactNode;
  /** An optional count beside the label; `undefined`/`null` draws none. */
  count?: React.ReactNode;
};

export type TabStripProps = {
  tabs: TabStripTab[];
  activeId: string;
  onSelect: (id: string) => void;
  label?: string;
};

export function TabStrip({ tabs, activeId, onSelect, label }: TabStripProps) {
  return (
    <TabsList aria-label={label}>
      {tabs.map((tab) => (
        <TabsTrigger key={tab.id} value={tab.id} active={tab.id === activeId} onClick={() => onSelect(tab.id)}>
          <span>{tab.label}</span>
          {tab.count === undefined || tab.count === null ? null : (
            <span className="rounded-pill bg-accent px-1.5 text-label leading-4 font-medium text-muted-foreground">{tab.count}</span>
          )}
        </TabsTrigger>
      ))}
    </TabsList>
  );
}

// The two detail pages build their own `Tabs` root around a strip and import
// both from the legacy path, so they are re-exported here rather than left to
// reach into the primitive.
export { Tabs, TabsContent };

/**
 * TabbedPage turns several sibling views into one page.
 *
 * The active tab lives in the `?tab=` query parameter rather than in component
 * state: the redesigned console merges pages that used to be separate
 * destinations (traffic, quality, access, system), and a merged page whose
 * panels cannot be linked to would be a regression. Other query parameters are
 * preserved, so a filtered list survives a tab switch.
 *
 * Each tab is `{ id, label, element, actions }`; `actions` renders in the page
 * header and is how a panel exposes its own primary action (a repair button, a
 * create button) without owning the header.
 *
 * Only the active panel is mounted, which is what makes a tab a tab rather than
 * a hidden section: the panel's queries do not run until the reader asks for
 * it. The panel sits in a `page-body` wrapper, the legacy class that gives
 * stacked sections their rhythm, so a panel that has not been migrated keeps
 * the spacing it was written against.
 */
export type TabbedPageTab = TabStripTab & {
  element: React.ReactNode;
  /** Rendered in the page header while this tab is the active one. */
  actions?: React.ReactNode;
};

export type TabbedPageProps = {
  title: string;
  tabs: TabbedPageTab[];
  /** The tab written without `?tab=`; also the fallback for an unknown/missing `?tab=`. */
  defaultTab?: string;
  /**
   * Tab shown for a missing or unrecognised `?tab=` when a deep link or a
   * legacy address owns that URL. It must not depend on the `?tab=` value
   * itself: deriving it from the current tab made clicking the active tab
   * (and Radix's focus activation after mousedown) delete `?tab=` and fall
   * back to the first tab.
   */
  fallbackTab?: string;
  /** Accessible name of the strip; defaults to the dictionary's "page sections". */
  label?: string;
};

export function TabbedPage({ title, tabs, defaultTab, fallbackTab, label }: TabbedPageProps) {
  const { t } = useI18n();
  const [searchParams, setSearchParams] = useSearchParams();
  // An empty string rather than `undefined` so `Tabs` always gets a value; the
  // empty-tabs case returns before it is used.
  const defaultId = defaultTab || tabs[0]?.id || "";
  const fallback = fallbackTab || defaultId;
  const requested = searchParams.get("tab");
  const activeId = requested !== null && tabs.some((tab) => tab.id === requested) ? requested : fallback;
  const active = tabs.find((tab) => tab.id === activeId) ?? tabs[0];
  // Radix calls onValueChange on pointer-down, on focus (automatic activation)
  // and on keyboard activation, so one gesture can dispatch the same selection
  // more than once before the URL re-renders. Remember the URL we already
  // dispatched and skip repeats; otherwise each extra call pushes another
  // history entry and a Browser Back would look like it did nothing.
  const dispatchedSearch = useRef<string | null>(null);
  const currentSearch = searchParams.toString();
  useEffect(() => {
    dispatchedSearch.current = currentSearch;
  }, [currentSearch]);

  const selectTab = (nextId: string) => {
    const base = dispatchedSearch.current ?? currentSearch;
    const next = new URLSearchParams(base);
    if (nextId === defaultId && defaultId === fallback) {
      next.delete("tab");
    } else {
      next.set("tab", nextId);
    }
    const target = next.toString();
    if (target === base) {
      return;
    }
    dispatchedSearch.current = target;
    setSearchParams(next);
  };

  if (!active) {
    return null;
  }

  return (
    <div className="shell shell-list flex w-full flex-col gap-4 px-6 pt-2 pb-12">
      <PageHeader title={title} actions={active.actions} />
      {/* Radix owns the tab semantics end to end now, so the trigger and the
          panel it controls are generated from one value and the aria-controls
          pair is real. The active value still comes from `?tab=`. */}
      <Tabs value={activeId} onValueChange={selectTab}>
        <TabStrip tabs={tabs} activeId={activeId} onSelect={selectTab} label={label ?? t("common.pageSections")} />
        <TabsContent value={active.id} className="page-body flex flex-col gap-4">
          {active.element}
        </TabsContent>
      </Tabs>
    </div>
  );
}
