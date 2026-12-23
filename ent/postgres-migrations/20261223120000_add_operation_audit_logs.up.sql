-- create "operation_audit_logs" table
CREATE TABLE IF NOT EXISTS "operation_audit_logs" (
	"id" character varying NOT NULL,
	"occurred_at" timestamptz NOT NULL,
	"source" character varying NOT NULL DEFAULT '',
	"actor_user_id" bigint NOT NULL DEFAULT 0,
	"actor_username" character varying NOT NULL DEFAULT '',
	"actor_role" character varying NOT NULL DEFAULT '',
	"actor_token_id" bigint NOT NULL DEFAULT 0,
	"actor_token_prefix" character varying NOT NULL DEFAULT '',
	"action" character varying NOT NULL,
	"target_type" character varying NOT NULL DEFAULT '',
	"target_id" character varying NOT NULL DEFAULT '',
	"target_label" character varying NOT NULL DEFAULT '',
	"outcome" character varying NOT NULL,
	"error_code" character varying NOT NULL DEFAULT '',
	"http_method" character varying NOT NULL DEFAULT '',
	"route_pattern" character varying NOT NULL DEFAULT '',
	"request_id" character varying NOT NULL DEFAULT '',
	"client_ip" character varying NOT NULL DEFAULT '',
	"user_agent" character varying NOT NULL DEFAULT '',
	"change_summary_json" character varying NOT NULL DEFAULT '{}',
	"created_at" timestamptz NOT NULL,
	PRIMARY KEY ("id")
);
-- create index "operationauditlog_occurred_at_id" to table: "operation_audit_logs"
CREATE INDEX IF NOT EXISTS "operationauditlog_occurred_at_id" ON "operation_audit_logs" ("occurred_at", "id");
-- create index "operationauditlog_actor_username_occurred_at" to table: "operation_audit_logs"
CREATE INDEX IF NOT EXISTS "operationauditlog_actor_username_occurred_at" ON "operation_audit_logs" ("actor_username", "occurred_at");
-- create index "operationauditlog_action_occurred_at" to table: "operation_audit_logs"
CREATE INDEX IF NOT EXISTS "operationauditlog_action_occurred_at" ON "operation_audit_logs" ("action", "occurred_at");
-- create index "operationauditlog_target_type_target_id_occurred_at" to table: "operation_audit_logs"
CREATE INDEX IF NOT EXISTS "operationauditlog_target_type_target_id_occurred_at" ON "operation_audit_logs" ("target_type", "target_id", "occurred_at");
-- create index "operationauditlog_outcome_occurred_at" to table: "operation_audit_logs"
CREATE INDEX IF NOT EXISTS "operationauditlog_outcome_occurred_at" ON "operation_audit_logs" ("outcome", "occurred_at");
-- create index "operationauditlog_source_occurred_at" to table: "operation_audit_logs"
CREATE INDEX IF NOT EXISTS "operationauditlog_source_occurred_at" ON "operation_audit_logs" ("source", "occurred_at");
