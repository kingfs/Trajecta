package store

import (
	"os"
	"strings"
	"testing"

	"github.com/kingfs/Trajecta/internal/appdbmigrate"
)

// TestEnsureChannelCredentialsSchemaCreatesTableAndIndex exercises the fallback
// DDL on SQLite's permissive type parser: the statements must run and produce
// the table and index the queries rely on. The Postgres semantics are pinned by
// TestPostgresChannelCredentialMigrationGuardAndEnsure when a Postgres DSN is
// available.
func TestEnsureChannelCredentialsSchemaCreatesTableAndIndex(t *testing.T) {
	st := newCredentialTestStore(t)
	if _, err := st.db.Exec(`DROP TABLE channel_credentials`); err != nil {
		t.Fatalf("drop channel_credentials error = %v", err)
	}
	if err := st.ensureChannelCredentialsSchema(); err != nil {
		t.Fatalf("ensureChannelCredentialsSchema() error = %v", err)
	}
	var tableExists, indexExists bool
	if err := st.db.QueryRow(`SELECT EXISTS (
		SELECT 1 FROM sqlite_master WHERE type = 'table' AND name = 'channel_credentials'
	)`).Scan(&tableExists); err != nil {
		t.Fatalf("check channel_credentials table error = %v", err)
	}
	if !tableExists {
		t.Fatal("ensureChannelCredentialsSchema() did not create channel_credentials")
	}
	if err := st.db.QueryRow(`SELECT EXISTS (
		SELECT 1 FROM sqlite_master WHERE type = 'index' AND name = 'channelcredential_channel_position'
	)`).Scan(&indexExists); err != nil {
		t.Fatalf("check channelcredential_channel_position index error = %v", err)
	}
	if !indexExists {
		t.Fatal("ensureChannelCredentialsSchema() did not create channelcredential_channel_position")
	}

	// The fallback schema must remain usable by the credential store.
	createTestChannel(t, st, "chan")
	if _, err := st.CreateChannelCredential(ChannelCredentialRecord{
		ChannelID: "chan", ID: "after-ensure", APIKeyCiphertext: []byte("sk-after-ensure"),
		APIKeyHint: "sk-...sure", Enabled: true, Position: -1,
	}); err != nil {
		t.Fatalf("CreateChannelCredential() on ensured schema error = %v", err)
	}
	metadata, err := st.ListChannelCredentialMetadata("chan")
	if err != nil || len(metadata) != 1 || metadata[0].ID != "after-ensure" || metadata[0].Position != 0 {
		t.Fatalf("metadata on ensured schema = %+v, err=%v", metadata, err)
	}
}

func TestPostgresChannelCredentialMigrationGuardAndEnsure(t *testing.T) {
	dsn := strings.TrimSpace(os.Getenv("TRAJECTA_TEST_POSTGRES_DSN"))
	if dsn == "" {
		t.Skip("set TRAJECTA_TEST_POSTGRES_DSN to a disposable Postgres test database DSN")
	}
	if err := appdbmigrate.MigrateUp("postgres", dsn, 0); err != nil {
		t.Fatalf("MigrateUp(postgres) error = %v", err)
	}
	st, err := NewWithDatabaseOptions(t.TempDir(), "postgres", dsn, 2, 2, DatabaseOptions{AutoMigrate: false})
	if err != nil {
		t.Fatalf("NewWithDatabaseOptions(postgres, auto_migrate=false) error = %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	// Restore the table even if the test fails after dropping it, before the
	// store closes (cleanups run in LIFO order).
	t.Cleanup(func() {
		if err := st.ensureChannelCredentialsSchema(); err != nil {
			t.Logf("restore channel_credentials schema error = %v", err)
		}
	})

	if _, err := st.db.Exec(`DROP TABLE IF EXISTS "channel_credentials"`); err != nil {
		t.Fatalf("drop channel_credentials error = %v", err)
	}
	err = st.requirePostgresApplicationMigrations()
	if err == nil {
		t.Fatal("requirePostgresApplicationMigrations() accepted a database missing channel_credentials")
	}
	if !strings.Contains(err.Error(), "channel_credentials") || !strings.Contains(err.Error(), "server db migrate up") {
		t.Fatalf("missing-table error = %v, want the migration hint naming channel_credentials", err)
	}

	if err := st.ensureChannelCredentialsSchema(); err != nil {
		t.Fatalf("ensureChannelCredentialsSchema() error = %v", err)
	}
	if err := st.requirePostgresApplicationMigrations(); err != nil {
		t.Fatalf("requirePostgresApplicationMigrations() after ensure error = %v", err)
	}
	var indexExists bool
	if err := st.db.QueryRow(`SELECT EXISTS (
		SELECT 1 FROM pg_indexes
		WHERE schemaname = current_schema() AND indexname = 'channelcredential_channel_position'
	)`).Scan(&indexExists); err != nil {
		t.Fatalf("check channelcredential_channel_position index error = %v", err)
	}
	if !indexExists {
		t.Fatal("ensureChannelCredentialsSchema() did not create channelcredential_channel_position")
	}
	var columnCount int
	if err := st.db.QueryRow(`SELECT COUNT(*) FROM information_schema.columns
		WHERE table_schema = current_schema() AND table_name = 'channel_credentials'`).Scan(&columnCount); err != nil {
		t.Fatalf("count channel_credentials columns error = %v", err)
	}
	if columnCount != 9 {
		t.Fatalf("channel_credentials column count = %d, want 9", columnCount)
	}
}
