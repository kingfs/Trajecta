import { Navigate, useLocation } from "react-router-dom";

/*
 * `/live` is a bookmark, not a page (Task 3.21). The dashboard grew a live mode
 * (`/overview?live=1`), so the old URL redirects instead of keeping a second
 * layout with the same numbers. The caller's window and filters are carried
 * over: a bookmarked `/live?window=7d` must land on the same range.
 */
export function LiveRedirect() {
  const location = useLocation();
  const params = new URLSearchParams(location.search);
  params.set("live", "1");
  const target = `/overview?${params.toString()}`;
  return <Navigate to={target} replace />;
}
