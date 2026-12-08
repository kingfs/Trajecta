import React, { useEffect } from "react";
import { useI18n } from "../../lib/i18n";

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
 * The header is chrome: it sticks under the 56px topbar and bleeds to the page
 * gutter, so the hairline under it runs the full width of the column while the
 * title still lines up with the content. `--page-pad-x` is the gutter the page
 * shell sets, which is why it is read here instead of guessed.
 */
export function PageHeader({ title, actions }) {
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
    <header
      data-page-header=""
      className="sticky top-14 z-20 -mx-[var(--page-pad-x,1rem)] mb-4 flex flex-wrap items-center justify-between gap-4 border-b border-border-subtle bg-[var(--chrome-bg)] px-[var(--page-pad-x,1rem)] py-3 backdrop-blur-md"
    >
      <h1 className="m-0 text-xl leading-tight font-semibold tracking-[-0.02em] text-foreground">{title}</h1>
      {actions ? <div className="flex flex-wrap items-center gap-2">{actions}</div> : null}
    </header>
  );
}
