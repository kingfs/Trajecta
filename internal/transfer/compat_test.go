package transfer

import (
	"archive/tar"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kingfs/Trajecta/internal/store"
)

type tarEntry struct {
	name string
	data []byte
}

// rewriteOldBundle takes a fresh plain bundle and turns it into what an older
// build wrote: the channel row carries the retired allow_unknown_models flag,
// channel_credentials did not exist yet, and the manifest still lists
// semantic_nodes (a table the current schema dropped).
func rewriteOldBundle(t *testing.T, in, out string) {
	t.Helper()
	file, err := os.Open(in)
	if err != nil {
		t.Fatalf("open bundle: %v", err)
	}
	defer file.Close()
	reader := tar.NewReader(file)
	var entries []tarEntry
	for {
		header, err := reader.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatalf("read tar: %v", err)
		}
		if header.Typeflag != tar.TypeReg {
			continue
		}
		data, err := io.ReadAll(reader)
		if err != nil {
			t.Fatalf("read entry %s: %v", header.Name, err)
		}
		if header.Name == tableEntryName("channel_credentials") {
			continue
		}
		entries = append(entries, tarEntry{name: header.Name, data: data})
	}

	manifestIndex := -1
	for index, entry := range entries {
		if entry.name == entryManifest {
			manifestIndex = index
		}
		if entry.name == tableEntryName("channel_configs") {
			lines := strings.Split(strings.TrimSpace(string(entry.data)), "\n")
			for lineIndex, line := range lines {
				if strings.TrimSpace(line) == "" {
					continue
				}
				var row map[string]any
				if err := json.Unmarshal([]byte(line), &row); err != nil {
					t.Fatalf("decode channel row: %v", err)
				}
				row["allow_unknown_models"] = true
				encoded, err := json.Marshal(row)
				if err != nil {
					t.Fatalf("encode channel row: %v", err)
				}
				lines[lineIndex] = string(encoded)
			}
			entries[index].data = []byte(strings.Join(lines, "\n") + "\n")
		}
	}
	if manifestIndex < 0 {
		t.Fatal("bundle has no manifest")
	}
	if strings.Contains(string(entries[manifestIndex].data), `"semantic_nodes"`) {
		t.Fatal("fresh bundle unexpectedly lists semantic_nodes")
	}
	var manifest Manifest
	if err := json.Unmarshal(entries[manifestIndex].data, &manifest); err != nil {
		t.Fatalf("decode manifest: %v", err)
	}
	filteredTables := make([]TableCount, 0, len(manifest.Tables))
	for _, table := range manifest.Tables {
		if table.Name == "channel_credentials" {
			continue
		}
		filteredTables = append(filteredTables, table)
	}
	manifest.Tables = filteredTables
	manifest.Tables = append(manifest.Tables, TableCount{Name: "semantic_nodes", Rows: 2})
	manifestData, err := json.Marshal(manifest)
	if err != nil {
		t.Fatalf("encode manifest: %v", err)
	}
	entries[manifestIndex].data = manifestData

	semantic := []byte(`{"id":1,"trace_id":"trace-a","kind":"message"}` + "\n" + `{"id":2,"trace_id":"trace-a","kind":"tool"}` + "\n")
	outFile, err := os.Create(out)
	if err != nil {
		t.Fatalf("create old bundle: %v", err)
	}
	defer outFile.Close()
	writer := tar.NewWriter(outFile)
	defer writer.Close()
	write := func(entry tarEntry) {
		if err := writer.WriteHeader(&tar.Header{Name: entry.name, Mode: 0o600, Size: int64(len(entry.data)), Typeflag: tar.TypeReg}); err != nil {
			t.Fatalf("write header %s: %v", entry.name, err)
		}
		if _, err := writer.Write(entry.data); err != nil {
			t.Fatalf("write entry %s: %v", entry.name, err)
		}
	}
	write(entries[manifestIndex])
	write(tarEntry{name: tableEntryName("semantic_nodes"), data: semantic})
	for index, entry := range entries {
		if index == manifestIndex {
			continue
		}
		write(entry)
	}
}

func importOnce(t *testing.T, st *store.Store, bundle string) *ImportResult {
	t.Helper()
	result, err := Import(context.Background(), st, targetDir(t, st), ImportOptions{Bundle: bundle, Apply: true})
	if err != nil {
		t.Fatalf("Import() error = %v", err)
	}
	return result
}

func TestBundleCompat(t *testing.T) {
	source := newFixture(t)
	fresh := filepath.Join(t.TempDir(), "fresh.tar")
	if _, err := Export(context.Background(), source.store, source.dir, ExportOptions{
		All: true, Out: fresh, AllowPlaintext: true, Compression: compressionNone,
	}); err != nil {
		t.Fatalf("Export() error = %v", err)
	}
	old := filepath.Join(t.TempDir(), "old.tar")
	rewriteOldBundle(t, fresh, old)

	target := newTargetStore(t)
	result := importOnce(t, target, old)

	if !strings.Contains(strings.Join(result.Warnings, "\n"), "retired model-discovery flag ignored") {
		t.Fatalf("import warnings = %+v, want the retired allow_unknown_models flag reported", result.Warnings)
	}
	var importedChannels int
	if err := target.TransferQueryRow(context.Background(),
		`SELECT COUNT(*) FROM channel_configs WHERE id = ?`, source.channelID).Scan(&importedChannels); err != nil {
		t.Fatalf("query imported channel: %v", err)
	}
	if importedChannels != 1 {
		t.Fatalf("imported channel rows = %d, want 1", importedChannels)
	}
	var retiredColumnCount int
	if err := target.TransferQueryRow(context.Background(),
		`SELECT COUNT(*) FROM pragma_table_info('channel_configs') WHERE name = 'allow_unknown_models'`).Scan(&retiredColumnCount); err != nil {
		t.Fatalf("query channel_configs columns: %v", err)
	}
	if retiredColumnCount != 0 {
		t.Fatal("retired allow_unknown_models column is still present in channel_configs")
	}
	report := legacyTableReport(t, result, "semantic_nodes")
	if report.Processed != 2 || report.SkippedLegacy != 2 || report.Inserted != 0 {
		t.Fatalf("semantic_nodes report = %+v, want 2 read / 2 skipped / 0 inserted", report)
	}
}

func TestBundleIdempotent(t *testing.T) {
	source := newFixture(t)
	fresh := filepath.Join(t.TempDir(), "fresh.tar")
	if _, err := Export(context.Background(), source.store, source.dir, ExportOptions{
		All: true, Out: fresh, AllowPlaintext: true, Compression: compressionNone,
	}); err != nil {
		t.Fatalf("Export() error = %v", err)
	}
	old := filepath.Join(t.TempDir(), "old.tar")
	rewriteOldBundle(t, fresh, old)

	target := newTargetStore(t)
	importOnce(t, target, old)
	second := importOnce(t, target, old)

	if !strings.Contains(strings.Join(second.Warnings, "\n"), "retired model-discovery flag ignored") {
		t.Fatalf("second import warnings = %+v, want the retired allow_unknown_models flag reported for a merged channel", second.Warnings)
	}
	var inserted, updated int64
	for _, table := range second.Tables {
		inserted += table.Inserted
		updated += table.Updated
	}
	if inserted != 0 || updated != 0 {
		t.Fatalf("second import wrote rows: inserted=%d updated=%d (%+v)", inserted, updated, second.Tables)
	}
}
