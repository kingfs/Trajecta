import type React from "react";
import { useEffect } from "react";

/*
 * The one header every page renders: the page title, and on the right the
 * controls that act on the whole page - the time range first among them.
 *
 * The title is also the document title. A console is opened in several tabs and
 * every one of them used to be called "trajecta monitor".
 *
 * It replaced a literal "CONTROL PLANE" painted by a CSS `::before` and, for one
 * round, a rail-group label above the title. Both are gone: the rail already
 * says which group the reader is in and marks the entry they are on, so a second
 * name for the same thing above every page title was one more line to read
 * before the thing they came for.
 *
 * Two class names survive the move to utilities. `page-header` is what AppShell
 * measures (`querySelector(".page-header, .topbar")`) to write the
 * `--sticky-chrome-h` that keeps a focus jump or an anchor from parking its
 * target underneath the chrome, and `page-header-actions` is the wrapper the
 * pages still address. The rest is Tailwind, reproducing the legacy rule: the
 * header is sticky at the top of the content column, bleeds into the page
 * gutter with a negative margin of the same width it pads, and is translucent
 * over the content that scrolls under it.
 *
 * The translucency is behind `@supports`: without `backdrop-filter` there is
 * nothing to separate the header from the content behind it, and the legacy
 * sheet fell back to an opaque fill for exactly that reason.
 */
export type PageHeaderProps = {
  title: string;
  actions?: React.ReactNode;
};

export function PageHeader({ title, actions }: PageHeaderProps) {
  useEffect(() => {
    if (!title) {
      return;
    }
    const previous = document.title;
    document.title = `${title} · Trajecta`;
    return () => {
      document.title = previous;
    };
  }, [title]);

  return (
    <header className="page-header sticky top-[var(--sticky-top,0px)] z-20 mx-[calc(-1*var(--page-pad-x))] mb-5 flex flex-wrap items-center justify-between gap-4 border-b border-border-subtle bg-background px-[var(--page-pad-x)] py-3 supports-[backdrop-filter]:bg-background/80 supports-[backdrop-filter]:backdrop-blur-[14px] supports-[backdrop-filter]:backdrop-saturate-[130%]">
      <h1 className="text-xl font-semibold leading-[1.25] tracking-[-0.02em] text-foreground">{title}</h1>
      {actions ? <div className="page-header-actions flex flex-wrap items-center gap-2">{actions}</div> : null}
    </header>
  );
}
