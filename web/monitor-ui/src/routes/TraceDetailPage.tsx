/*
 * Route shell for the trace detail page (Task 3.1).
 *
 * The implementation lives in `features/traces` now: the page reads the UI
 * variant flag itself and renders the four-tab shell for `?ui=next` or the
 * legacy page otherwise. The route table keeps importing this module, so App
 * does not branch for the migration and a bookmark is unaffected.
 */
export { TraceDetailPage } from "@/features/traces/TraceDetailPage";
