package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kingfs/Trajecta/internal/appdbmigrate"
	"github.com/kingfs/Trajecta/pkg/recordfile"
)

// TestPostgresDerivedRefreshMarksRoundTrip pins the derived refresh mark upsert
// on Postgres. markDerivedPendingTx writes the mark with
// INSERT ... ON CONFLICT DO UPDATE; the existing row's revision must be
// table-qualified in that statement because Postgres has both the target table
// and the excluded row in scope (SQLite accepts the unqualified form). The mark
// shares the log transaction, so an ambiguous reference rolls back the trace
// index row of every normal request that carries a session id - the cassette is
// written but the traffic and statistics pages never see it. The test is skipped
// unless TRAJECTA_TEST_POSTGRES_DSN points at a disposable database.
func TestPostgresDerivedRefreshMarksRoundTrip(t *testing.T) {
	dsn := strings.TrimSpace(os.Getenv("TRAJECTA_TEST_POSTGRES_DSN"))
	if dsn == "" {
		t.Skip("set TRAJECTA_TEST_POSTGRES_DSN to a disposable Postgres test database DSN")
	}
	if err := appdbmigrate.MigrateUp("postgres", dsn, 0); err != nil {
		t.Fatalf("MigrateUp(postgres) error = %v", err)
	}

	dir := t.TempDir()
	st, err := NewWithDatabaseOptions(dir, "postgres", dsn, 4, 4, DatabaseOptions{AutoMigrate: false})
	if err != nil {
		t.Fatalf("NewWithDatabaseOptions(postgres) error = %v", err)
	}
	t.Cleanup(func() {
		if err := st.Close(); err != nil {
			t.Logf("Close(postgres store) error = %v", err)
		}
	})

	suffix := fmt.Sprintf("%d", time.Now().UTC().UnixNano())
	sessionID := "pg-derived-" + suffix
	pendingRevision := func(kind string) (int64, bool) {
		t.Helper()
		var revision int64
		err := st.db.QueryRow(
			`SELECT revision FROM derived_refresh_pending WHERE kind = ? AND target_key = ?`,
			kind, sessionID,
		).Scan(&revision)
		if errors.Is(err, sql.ErrNoRows) {
			return 0, false
		}
		if err != nil {
			t.Fatalf("query pending revision: %v", err)
		}
		return revision, true
	}
	write := func(name string, at time.Time) string {
		t.Helper()
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte("test"), 0o644); err != nil {
			t.Fatalf("WriteFile(%q) error = %v", path, err)
		}
		header := recordfile.RecordHeader{
			Version: "LLM_PROXY_V3",
			Meta: recordfile.MetaData{
				RequestID:     name,
				Time:          at,
				Model:         "gpt-postgres-derived",
				Provider:      "openai_compatible",
				Operation:     "responses",
				Endpoint:      "/v1/responses",
				URL:           "/v1/responses",
				Method:        http.MethodPost,
				StatusCode:    http.StatusOK,
				DurationMs:    100,
				TTFTMs:        20,
				ClientIP:      "127.0.0.1",
				ContentLength: 4,
			},
			Usage: recordfile.UsageInfo{TotalTokens: 10},
		}
		traceID, err := st.UpsertLogWithGroupingAndTraceID(path, header, GroupingInfo{SessionID: sessionID, SessionSource: "test"})
		if err != nil {
			t.Fatalf("UpsertLogWithGroupingAndTraceID(%q) error = %v", name, err)
		}
		return traceID
	}

	base := time.Now().UTC().Add(-time.Hour)
	firstTraceID := write("pg-derived-a.http", base)
	write("pg-derived-b.http", base.Add(time.Minute))
	if revision, ok := pendingRevision(derivedKindSessionSummaries); !ok || revision != 2 {
		t.Fatalf("pending revision after two traces = %d (exists=%v), want 2", revision, ok)
	}

	if err := st.UpdateLogUsage(firstTraceID, recordfile.UsageInfo{TotalTokens: 42}); err != nil {
		t.Fatalf("UpdateLogUsage(postgres) error = %v", err)
	}
	if revision, ok := pendingRevision(derivedKindSessionSummaries); !ok || revision != 3 {
		t.Fatalf("pending revision after usage update = %d (exists=%v), want 3", revision, ok)
	}

	st.FlushDerivedRefresh()
	if revision, ok := pendingRevision(derivedKindSessionSummaries); ok {
		t.Fatalf("pending revision after flush = %d, want mark cleared", revision)
	}
	var requests, tokens int
	if err := st.db.QueryRow(`SELECT request_count, total_tokens FROM session_summaries WHERE session_id = ?`, sessionID).Scan(&requests, &tokens); err != nil {
		t.Fatalf("query rebuilt session summary: %v", err)
	}
	if requests != 2 || tokens != 52 {
		t.Fatalf("rebuilt summary = requests:%d tokens:%d, want 2/52", requests, tokens)
	}

	// The same pending-mark upsert backs the session project rollup written by
	// the parse path; drain it too so both derived kinds introduced by the
	// durable ledger are covered on Postgres.
	if err := st.SaveObservationAndDerived(
		context.Background(),
		txTestObservation(firstTraceID),
		nil,
		sessionID,
		projectTestDeclaration("/repo/pg-derived", "dsh_runtime_context"),
	); err != nil {
		t.Fatalf("SaveObservationAndDerived(postgres) error = %v", err)
	}
	if revision, ok := pendingRevision(derivedKindSessionProjects); !ok || revision != 1 {
		t.Fatalf("pending project revision = %d (exists=%v), want 1", revision, ok)
	}
	st.FlushDerivedRefresh()
	if revision, ok := pendingRevision(derivedKindSessionProjects); ok {
		t.Fatalf("pending project revision after flush = %d, want mark cleared", revision)
	}
	rollup, ok, err := st.GetSessionProject(sessionID)
	if err != nil || !ok {
		t.Fatalf("GetSessionProject(postgres) ok=%v err=%v, want recovered rollup", ok, err)
	}
	if rollup.Root != "/repo/pg-derived" {
		t.Fatalf("session project root = %q, want /repo/pg-derived", rollup.Root)
	}
}
