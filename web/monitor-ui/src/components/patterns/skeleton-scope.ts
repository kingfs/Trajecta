import { useEffect, useSyncExternalStore } from "react";

/*
 * "A skeleton is already telling the reader that this region is loading."
 *
 * The console has one global loading mask (components/common/LoadingOverlay),
 * driven by the query cache, which covers the content column whenever a
 * mounted read has nothing to show. A page that renders its own skeletons
 * inside AsyncBoundary would get both: grey boxes under a scrim with a pill on
 * top. A region that shows a skeleton therefore registers here while it does,
 * and the global mask stands down for as long as any region is registered.
 *
 * This is presence, not state, so it lives outside React for the same reason
 * the realtime registry does: registering must not re-render the app.
 */
let active = 0;
const listeners = new Set<() => void>();

function emit() {
  for (const listener of listeners) {
    listener();
  }
}

function subscribe(listener: () => void) {
  listeners.add(listener);
  return () => {
    listeners.delete(listener);
  };
}

/** Register the calling region for as long as `loading` is true. */
export function useSkeletonScope(loading: boolean) {
  useEffect(() => {
    if (!loading) {
      return undefined;
    }
    active += 1;
    emit();
    return () => {
      active -= 1;
      emit();
    };
  }, [loading]);
}

/** Whether any region is currently showing a skeleton. */
export function useSkeletonScopeActive() {
  return useSyncExternalStore(
    subscribe,
    () => active > 0,
    () => false,
  );
}
