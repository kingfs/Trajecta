import React from "react";
import { SessionStepsPanel } from "../../components/monitor/SessionStepsPanel";

/*
 * The 轨迹 tab: the session read as an event ledger with a timeline.
 *
 * The panel is session-scoped, not trace-scoped - one HTTP exchange is a step,
 * not a story - so it takes the session id and the trace being read, and a
 * click on another step navigates rather than switching panels. The component
 * owns its own window and paging; the page only supplies the identity.
 */
export function TraceTrajectoryPane({ traceID, sessionID, activeTraceID, onOpenTrace }) {
  return (
    <SessionStepsPanel
      mode="trajectory"
      traceID={traceID}
      sessionID={sessionID}
      activeTraceID={activeTraceID}
      onOpenTrace={onOpenTrace}
    />
  );
}
