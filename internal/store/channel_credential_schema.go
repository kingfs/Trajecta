package store

import "fmt"

// ensureChannelCredentialsSchema creates the additional-API-key table on
// Postgres. SQLite gets the same shape from sqliteSchemaStatements; the DDL
// here mirrors migration 20261230090000_add_channel_credentials (columns,
// nullability, defaults, composite primary key and index name).
func (s *Store) ensureChannelCredentialsSchema() error {
	if s == nil || s.db == nil {
		return nil
	}
	for _, stmt := range []string{
		`CREATE TABLE IF NOT EXISTS "channel_credentials" (
			"id" character varying NOT NULL,
			"channel_id" character varying NOT NULL,
			"name" character varying NOT NULL DEFAULT '',
			"api_key_ciphertext" bytea NULL,
			"api_key_hint" character varying NOT NULL DEFAULT '',
			"enabled" boolean NOT NULL DEFAULT true,
			"position" bigint NOT NULL DEFAULT 0,
			"created_at" timestamptz NOT NULL,
			"updated_at" timestamptz NOT NULL,
			PRIMARY KEY ("channel_id", "id")
		);`,
		`CREATE INDEX IF NOT EXISTS "channelcredential_channel_position" ON "channel_credentials" ("channel_id", "position");`,
	} {
		if _, err := s.db.Exec(stmt); err != nil {
			return fmt.Errorf("ensure channel credentials schema: %w", err)
		}
	}
	return nil
}
