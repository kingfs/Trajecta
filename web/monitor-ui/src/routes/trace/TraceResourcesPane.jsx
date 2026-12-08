import React from "react";
import { TraceResources } from "../../components/monitor/TraceResources";

/*
 * The 资源 tab: the local paths and URLs this exchange carried.
 *
 * The refresh action runs a reparse, which is what fills the index for traces
 * recorded before it existed; it is an explicit button rather than a write on
 * page load, because opening a trace should not change the database. The locate
 * action opens the conversation on the step the value was detected in and
 * carries the value in `hl` - a path is not a credential, so it is shareable.
 */
export function TraceResourcesPane({ data, loading, error, refreshing, onRefresh, onLocate }) {
  return (
    <TraceResources
      data={data}
      loading={loading}
      error={error}
      refreshing={refreshing}
      onRefresh={onRefresh}
      onLocate={onLocate}
    />
  );
}
