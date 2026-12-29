-- The project detection report groups rejected declarations by reason, and
-- the queue panel counts declared projects. Both filter `trace_projects` by
-- `status`; without this index a `status = 'rejected'` report (a small fraction
-- of rows) scans the whole table, and the declared count cannot be answered by
-- an index-only scan.
CREATE INDEX IF NOT EXISTS "traceproject_status_trace" ON "trace_projects" ("status", "trace_id");
