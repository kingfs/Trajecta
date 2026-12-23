package entmigrate

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPostgresOperationAuditLogsMigrationContainsTableAndIndexes(t *testing.T) {
	upMatches, err := filepath.Glob(filepath.Join("..", "postgres-migrations", "*_add_operation_audit_logs.up.sql"))
	if err != nil {
		t.Fatalf("glob up migration: %v", err)
	}
	if len(upMatches) != 1 {
		t.Fatalf("operation_audit_logs up migrations = %v, want exactly one", upMatches)
	}
	downMatches, err := filepath.Glob(filepath.Join("..", "postgres-migrations", "*_add_operation_audit_logs.down.sql"))
	if err != nil {
		t.Fatalf("glob down migration: %v", err)
	}
	if len(downMatches) != 1 {
		t.Fatalf("operation_audit_logs down migrations = %v, want exactly one", downMatches)
	}

	data, err := os.ReadFile(upMatches[0])
	if err != nil {
		t.Fatalf("read up migration: %v", err)
	}
	sql := string(data)
	for _, want := range []string{
		`CREATE TABLE IF NOT EXISTS "operation_audit_logs"`,
		`"id" character varying NOT NULL`,
		`"occurred_at" timestamptz NOT NULL`,
		`"source" character varying NOT NULL DEFAULT ''`,
		`"actor_user_id" bigint NOT NULL DEFAULT 0`,
		`"actor_username" character varying NOT NULL DEFAULT ''`,
		`"actor_role" character varying NOT NULL DEFAULT ''`,
		`"actor_token_id" bigint NOT NULL DEFAULT 0`,
		`"actor_token_prefix" character varying NOT NULL DEFAULT ''`,
		`"action" character varying NOT NULL`,
		`"target_type" character varying NOT NULL DEFAULT ''`,
		`"target_id" character varying NOT NULL DEFAULT ''`,
		`"target_label" character varying NOT NULL DEFAULT ''`,
		`"outcome" character varying NOT NULL`,
		`"error_code" character varying NOT NULL DEFAULT ''`,
		`"http_method" character varying NOT NULL DEFAULT ''`,
		`"route_pattern" character varying NOT NULL DEFAULT ''`,
		`"request_id" character varying NOT NULL DEFAULT ''`,
		`"client_ip" character varying NOT NULL DEFAULT ''`,
		`"user_agent" character varying NOT NULL DEFAULT ''`,
		`"change_summary_json" character varying NOT NULL DEFAULT '{}'`,
		`"created_at" timestamptz NOT NULL`,
		`PRIMARY KEY ("id")`,
		`CREATE INDEX IF NOT EXISTS "operationauditlog_occurred_at_id"`,
		`CREATE INDEX IF NOT EXISTS "operationauditlog_actor_username_occurred_at"`,
		`CREATE INDEX IF NOT EXISTS "operationauditlog_action_occurred_at"`,
		`CREATE INDEX IF NOT EXISTS "operationauditlog_target_type_target_id_occurred_at"`,
		`CREATE INDEX IF NOT EXISTS "operationauditlog_outcome_occurred_at"`,
		`CREATE INDEX IF NOT EXISTS "operationauditlog_source_occurred_at"`,
	} {
		if !strings.Contains(sql, want) {
			t.Fatalf("migration %s missing %q", upMatches[0], want)
		}
	}
	// The table is append-only evidence; the migration must not define an
	// update/delete trigger or any credential-bearing column.
	for _, forbidden := range []string{
		"password", "token_hash", "api_key", "secret", "authorization", "request_body", "response_body",
	} {
		if strings.Contains(strings.ToLower(sql), forbidden) {
			t.Fatalf("migration %s unexpectedly mentions %q", upMatches[0], forbidden)
		}
	}

	down, err := os.ReadFile(downMatches[0])
	if err != nil {
		t.Fatalf("read down migration: %v", err)
	}
	if !strings.Contains(string(down), `DROP TABLE IF EXISTS "operation_audit_logs"`) {
		t.Fatalf("down migration %s does not drop the table", downMatches[0])
	}
}
