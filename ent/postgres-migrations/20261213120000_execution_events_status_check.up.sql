-- Task 1.25: execution_events.status moves to the closed lifecycle vocabulary.
-- Clean first: the two action-shaped values the runtime used to write keep
-- their meaning as "started"; anything else outside the vocabulary is a failed
-- lifecycle and is preserved as failed rather than dropped.
UPDATE "execution_events" SET "status" = 'started' WHERE "status" IN ('model_call_started', 'auto_triggered');
UPDATE "execution_events" SET "status" = 'failed' WHERE "status" NOT IN ('started', 'in_progress', 'completed', 'failed', 'skipped');

ALTER TABLE "execution_events"
	ADD CONSTRAINT "execution_events_status_check"
	CHECK ("status" IN ('started', 'in_progress', 'completed', 'failed', 'skipped'));
