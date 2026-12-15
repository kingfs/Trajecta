package transfer

import (
	"context"
	"path/filepath"
	"testing"
)

// TestImportPreservesModelDiscovery pins that restoring a bundle keeps the
// channel's model-discovery mode instead of silently falling back to the
// column default. v3.6.1 imported this field; P-23 accidentally removed it
// from the INSERT at the same time as the retired allow_unknown_models column.
func TestImportPreservesModelDiscovery(t *testing.T) {
	source := newFixture(t)
	if _, err := source.store.TransferExec(context.Background(),
		`UPDATE channel_configs SET model_discovery = ? WHERE id = ?`,
		"static_only", source.channelID); err != nil {
		t.Fatalf("set source model_discovery: %v", err)
	}

	bundle := filepath.Join(t.TempDir(), "model-discovery.tar")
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

	var got string
	if err := target.TransferQueryRow(context.Background(),
		`SELECT model_discovery FROM channel_configs WHERE id = ?`, source.channelID).
		Scan(&got); err != nil {
		t.Fatalf("read imported channel: %v", err)
	}
	if got != "static_only" {
		t.Fatalf("imported model_discovery = %q, want static_only", got)
	}
}
