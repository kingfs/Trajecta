import { Navigate } from "react-router-dom";

/*
 * `/live` is a bookmark, not a page (Task 3.21). The dashboard grew a live mode
 * (`/overview?live=1`), so the old URL redirects instead of keeping a second
 * layout with the same numbers.
 */
export function LiveRedirect() {
  return <Navigate to="/overview?live=1" replace />;
}
