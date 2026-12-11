import { useEffect, useState } from "react";

/**
 * Hold a value back until it has stopped changing for `delayMs`.
 *
 * The filter inputs that apply as the reader types write their value into the
 * URL and therefore into a query key. Without a pause every keystroke is a
 * request, and a reader who types "claude" makes six of them; with one, the
 * input stays responsive and the list follows once they stop.
 */
export function useDebouncedValue<T>(value: T, delayMs = 300): T {
  const [debounced, setDebounced] = useState(value);

  useEffect(() => {
    const timer = window.setTimeout(() => setDebounced(value), delayMs);
    return () => window.clearTimeout(timer);
  }, [value, delayMs]);

  return debounced;
}
