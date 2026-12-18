/*
 * The inspector lives on the Routing page (Task 3.31). The dry run is the same
 * `/api/router/explain` path the hot path uses; this file is the Routing page's
 * single import point for it.
 */
export { RouteInspectorPanel as RoutingInspector } from "@/routes/RoutingPage";
