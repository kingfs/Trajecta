-- Task 1.25: execution_events.status gets a closed event-status vocabulary for
-- rows written from now on, without rewriting historical rows.
--
-- Historical statuses are evidence: older versions wrote action names
-- (model_call_started, auto_triggered), and even earlier rows may carry values
-- outside today's vocabulary. The constraint therefore:
--   * is added NOT VALID, so existing rows are never revalidated or changed;
--   * keeps the known historical action values in the vocabulary so an old
--     export/import keeps its original status;
--   * grandfathers rows whose occurred_at predates tag v3.6.1
--     (2026-12-12T05:24:20Z), so an old bundle carrying an arbitrary historical
--     status still imports verbatim. New events after v3.6.1 must use the
--     current vocabulary.
ALTER TABLE "execution_events"
	ADD CONSTRAINT "execution_events_status_check"
	CHECK (
		"occurred_at" < '2026-12-12T05:24:20Z'::timestamptz
		OR "status" IN (
			'accepted', 'started', 'in_progress', 'completed', 'failed',
			'cancelled', 'skipped', 'fallback', 'requested', 'submitted',
			'model_call_started', 'auto_triggered'
		)
	) NOT VALID;
