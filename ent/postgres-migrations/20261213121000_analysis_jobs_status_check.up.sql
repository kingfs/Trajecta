-- Task 1.26: analysis_jobs.status uses a closed vocabulary for new rows.
-- Historical rows are left exactly as they are: the constraint is NOT VALID, so
-- an upgrade cannot rewrite or reject statuses that already exist.
ALTER TABLE "analysis_jobs"
	ADD CONSTRAINT "analysis_jobs_status_check"
	CHECK ("status" IN ('queued', 'running', 'completed', 'failed', 'canceled'))
	NOT VALID;
