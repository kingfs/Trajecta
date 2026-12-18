/*
 * The aliases tab on the Models page (Task 3.29). The editor itself still lives
 * in the Routing page module for this release; this file is the Models page's
 * single import point, so the tab does not reach across pages directly and the
 * move can happen without touching the tab list again.
 *
 * One-hop aliases are enforced by `POST /api/model-aliases/validate` before the
 * write: pointing an alias at another alias is refused with a reason.
 */
export { ModelAliasesPanel } from "@/routes/RoutingPage";
