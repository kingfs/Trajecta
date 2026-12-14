import { Navigate } from "react-router-dom";

/* `/about` is a bookmark (Task 3.37): the version facts live in System → Runtime. */
export function AboutRedirect() {
  return <Navigate to="/system?tab=runtime#about" replace />;
}
