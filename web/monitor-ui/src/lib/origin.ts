/*
 * Where a detail page goes back to.
 *
 * A detail page's back control has no memory of its own. The list it came from
 * carries its filters, its page and its time window in its URL, and a back
 * control that hardcodes "/traces" drops all three, so the reader applies again
 * what they had already applied - and a trace opened from the review queue or
 * from a channel lands on a traffic list that has nothing to do with where
 * they were. The shell records the last list URL per section as the router
 * moves, and a detail page reads it back.
 *
 * sessionStorage rather than memory: a detail page is often the tab a reader
 * refreshes, and the list they came from should still be there afterwards.
 */
const PREFIX = "trajecta.monitor.list.";

/** The section a path belongs to: its first segment (`/traces/abc` -> `traces`). */
export function listSection(pathname: string): string {
  return pathname.split("/").filter(Boolean)[0] || "overview";
}

export function rememberList(url: string): void {
  try {
    window.sessionStorage.setItem(`${PREFIX}${listSection(url)}`, url);
  } catch {
    // Private mode or a full quota: a back control falls back to its default.
  }
}

export function recallList(section: string): string | null {
  try {
    return window.sessionStorage.getItem(`${PREFIX}${section}`);
  } catch {
    return null;
  }
}
