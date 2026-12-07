import type React from "react";
import { ErrorState } from "./error-state";
import { SkeletonCard } from "./skeleton";
import { useSkeletonScope } from "./skeleton-scope";

/*
 * The four states of a read, in one place.
 *
 * Every panel used to assemble them by hand, and they did not agree: some
 * showed the error and the stale data, some showed the error instead of the
 * data, some showed a loading sentence as the whole panel, and a panel that
 * forgot the loading branch simply stayed blank. This component is the order
 * the console uses everywhere:
 *
 *   1. failed with nothing on screen  -> ErrorState with a retry
 *   2. loading with nothing on screen -> skeleton (and the global mask stands down)
 *   3. idle (no request yet)         -> nothing
 *   4. loaded                         -> an inline ErrorState above the content
 *                                        when a later refetch failed, then the
 *                                        empty state or the content
 *
 * "Loading" here is `useJSON`'s `loading`, which is true only while there is
 * nothing to show for the current key. A realtime push that refetches a query
 * with data on screen is not loading, which is what keeps a page from flashing
 * while the proxy records unrelated traffic.
 */
export type AsyncBoundaryProps<T> = {
  loading: boolean;
  error?: string | null;
  data: T | null | undefined;
  /** Shown while there is nothing on screen yet. Defaults to a card skeleton. */
  skeleton?: React.ReactNode;
  /** Whether the loaded data is "nothing to show"; `empty` is rendered then. */
  isEmpty?: (data: T) => boolean;
  empty?: React.ReactNode;
  /** Re-runs the read (usually `refetch` from the query, or an invalidation). */
  onRetry?: () => void;
  errorTitle?: string;
  children: (data: T) => React.ReactNode;
};

export function AsyncBoundary<T>({ loading, error, data, skeleton, isEmpty, empty, onRetry, errorTitle, children }: AsyncBoundaryProps<T>) {
  const showSkeleton = loading && data == null;
  useSkeletonScope(showSkeleton);

  if (error && data == null) {
    return <ErrorState title={errorTitle} message={error} onRetry={onRetry} />;
  }
  if (showSkeleton) {
    return <>{skeleton ?? <SkeletonCard />}</>;
  }
  if (data == null) {
    return null;
  }
  const content = isEmpty?.(data) ? empty : children(data);
  return (
    <>
      {error ? <ErrorState title={errorTitle} message={error} onRetry={onRetry} className="mb-3" /> : null}
      {content}
    </>
  );
}
