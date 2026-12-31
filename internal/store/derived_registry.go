package store

// DerivedTable registers a table that is rebuilt from the cassette and the
// logs index. The cleanup path used to hold a hardcoded slice; the registry is
// what a test can check against the live schema, so a new trace_* or session_*
// table cannot be forgotten.
type DerivedTable struct {
	Table string
	// TraceColumn is the column that references a trace; empty for a table
	// keyed by session only.
	TraceColumn string
	// Rebuildable records whether deleting the cassette and re-parsing restores
	// the rows. All current entries are rebuildable; the field exists so a
	// future operator-owned table is not silently swept.
	Rebuildable bool
	Reason      string
}

var derivedTables = []DerivedTable{
	{Table: "trace_observations", TraceColumn: "trace_id", Rebuildable: true, Reason: "parse output; rebuilt by the parse worker"},
	{Table: "trace_findings", TraceColumn: "trace_id", Rebuildable: true, Reason: "detector output; rebuilt by reanalysis"},
	{Table: "trace_resources", TraceColumn: "trace_id", Rebuildable: true, Reason: "resource index; rebuilt from tool calls"},
	{Table: "trace_projects", TraceColumn: "trace_id", Rebuildable: true, Reason: "project attribution; rebuilt from prompt"},
	{Table: "credential_mask_audits", TraceColumn: "trace_id", Rebuildable: true, Reason: "mask audit rows; rebuilt during reparse"},
	{Table: "credential_mask_audit_pending", TraceColumn: "trace_id", Rebuildable: true, Reason: "durable mask audit pending rows; written with the trace index"},
	{Table: "credential_mask_event_states", TraceColumn: "trace_id", Rebuildable: true, Reason: "mask event state; rebuilt during reparse"},
	{Table: "analysis_runs", TraceColumn: "trace_id", Rebuildable: true, Reason: "analysis run log; rebuilt by reanalysis"},
	{Table: "parse_jobs", TraceColumn: "trace_id", Rebuildable: true, Reason: "parse queue; re-enqueued from the cassette"},
	{Table: "session_projects", TraceColumn: "", Rebuildable: true, Reason: "session rollup; rebuilt from trace_projects"},
	{Table: "session_summaries", TraceColumn: "", Rebuildable: true, Reason: "session read model; rebuilt by the summary rebuild"},
}

// DerivedTables returns a copy for tests and tools.
func DerivedTables() []DerivedTable {
	out := make([]DerivedTable, len(derivedTables))
	copy(out, derivedTables)
	return out
}
