package transfer

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestImportSanitizesColonCassettePaths pins that a bundle exported from a
// deployment with a "host:port" upstream directory can still be restored. The
// tar entry, logs.path and upstream_exchanges.cassette_path all use the same
// ':' -> '_' rule as new recordings.
func TestImportSanitizesColonCassettePaths(t *testing.T) {
	source := newFixture(t)
	rel := "mock:39099/gpt-office/2026/09/10/colon.http"
	cassette := source.writeCassette(t, rel, "colon")
	traceID := source.indexCassette(t, cassette, "gpt-office", "sess-colon", source.recordedAt)
	if _, err := source.store.TransferExec(context.Background(),
		`INSERT INTO upstream_exchanges (id, trace_id, cassette_path) VALUES (?, ?, ?)`,
		"exchange-colon", traceID, cassette); err != nil {
		t.Fatalf("insert upstream exchange: %v", err)
	}

	bundle := filepath.Join(t.TempDir(), "colon.tar")
	if _, err := Export(context.Background(), source.store, source.dir, ExportOptions{
		All: true, Out: bundle, AllowPlaintext: true, Compression: compressionNone,
	}); err != nil {
		t.Fatalf("Export() error = %v", err)
	}

	target := newTargetStore(t)
	if _, err := Import(context.Background(), target, targetDir(t, target), ImportOptions{
		Bundle: bundle, Apply: true,
	}); err != nil {
		t.Fatalf("Import() error = %v", err)
	}

	wantRel := strings.ReplaceAll(rel, ":", "_")
	wantPath := filepath.Join(targetDir(t, target), filepath.FromSlash(wantRel))
	if _, err := os.Stat(wantPath); err != nil {
		t.Fatalf("sanitized cassette was not written: %v", err)
	}
	if _, err := os.Stat(filepath.Join(targetDir(t, target), filepath.FromSlash(rel))); !os.IsNotExist(err) {
		t.Fatalf("colon-path cassette was written: %v", err)
	}

	var gotLog string
	if err := target.TransferQueryRow(context.Background(),
		`SELECT path FROM logs WHERE trace_id = ?`, traceID).Scan(&gotLog); err != nil {
		t.Fatalf("read imported log: %v", err)
	}
	if gotLog != wantPath {
		t.Fatalf("imported logs.path = %q, want %q", gotLog, wantPath)
	}
	var gotExchange string
	if err := target.TransferQueryRow(context.Background(),
		`SELECT cassette_path FROM upstream_exchanges WHERE id = ?`, "exchange-colon").Scan(&gotExchange); err != nil {
		t.Fatalf("read imported upstream exchange: %v", err)
	}
	if gotExchange != wantPath {
		t.Fatalf("imported upstream_exchanges.cassette_path = %q, want %q", gotExchange, wantPath)
	}
}
