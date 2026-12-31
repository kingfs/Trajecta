-- The durable pending ledger for credential mask audit rows.
--
-- Recording finalisation writes the trace index and the "this trace masked
-- these values" marker in the same transaction. The final
-- credential_mask_audits row is written later by the mask-audit worker (or the
-- mask.audit event consumer) and this pending row is deleted in that same
-- final transaction. A lost, expired or redelivered mask.audit event therefore
-- cannot leave the audit permanently missing: the worker keeps scanning this
-- table until every row has moved to the final table.
--
-- Values are sealed exactly like credential_mask_audits (per-row storage_mode);
-- metadata stays readable so the worker can schedule retries. A failed batch
-- increments attempts and pushes next_attempt_at out with capped exponential
-- backoff; rows are never dropped by the worker.
CREATE TABLE IF NOT EXISTS "credential_mask_audit_pending" (
  "trace_id" character varying NOT NULL DEFAULT '',
  "event_index" bigint NOT NULL DEFAULT 0,
  "rule" character varying NOT NULL DEFAULT '',
  "vendor" character varying NOT NULL DEFAULT '',
  "kind" character varying NOT NULL DEFAULT '',
  "confidence" character varying NOT NULL DEFAULT '',
  "score" bigint NOT NULL DEFAULT 0,
  "reasons" character varying NOT NULL DEFAULT '',
  "start_offset" bigint NOT NULL DEFAULT 0,
  "end_offset" bigint NOT NULL DEFAULT 0,
  "value_length" bigint NOT NULL DEFAULT 0,
  "original_value" character varying NOT NULL DEFAULT '',
  "stand_in_value" character varying NOT NULL DEFAULT '',
  "storage_mode" character varying NOT NULL DEFAULT '',
  "detected_at" timestamptz NOT NULL,
  "created_at" timestamptz NOT NULL,
  "attempts" bigint NOT NULL DEFAULT 0,
  "next_attempt_at" timestamptz NULL,
  "last_error" character varying NOT NULL DEFAULT '',
  PRIMARY KEY ("trace_id", "event_index")
);

CREATE INDEX IF NOT EXISTS "credentialmaskauditpending_created_at" ON "credential_mask_audit_pending" ("created_at", "trace_id", "event_index");
