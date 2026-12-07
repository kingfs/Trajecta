import { useCallback, useSyncExternalStore } from "react";

/**
 * Whether a CSS media query matches right now, re-rendering when it stops or
 * starts matching.
 *
 * The shell needs this for the one decision a stylesheet cannot make: whether
 * the rail exists at all (a phone gets a drawer instead), and whether the rail
 * that does exist has room for its labels. Both are read during render, so the
 * first paint is already the right layout.
 */
export function useMediaQuery(query: string) {
  const subscribe = useCallback(
    (onChange: () => void) => {
      const media = window.matchMedia(query);
      media.addEventListener("change", onChange);
      return () => media.removeEventListener("change", onChange);
    },
    [query],
  );
  const getSnapshot = useCallback(() => window.matchMedia(query).matches, [query]);
  return useSyncExternalStore(subscribe, getSnapshot, getSnapshot);
}
