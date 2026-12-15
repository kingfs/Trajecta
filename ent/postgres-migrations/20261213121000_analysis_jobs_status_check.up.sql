-- Task 1.26: analysis_jobs.status uses a closed vocabulary. Clean first, then
-- constrain; an unknown historical value is preserved as failed.
UPDATE "analysis_jobs" SET "status" = 'failed' WHERE "status" NOT IN ('queued', 'running', 'completed', 'failed', 'canceled');

ALTER TABLE "analysis_jobs"
	ADD CONSTRAINT "analysis_jobs_status_check"
	CHECK ("status" IN ('queued', 'running', 'completed', 'failed', 'canceled'));
