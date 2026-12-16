package legacymigrate

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/kingfs/Trajecta/pkg/recordfile"
)

func TestRepairCassettePathsMovesFilesAndRepointsIndex(t *testing.T) {
	root := t.TempDir()
	source := writeLayoutCassette(t, root, "mock:39099/gpt-5.5/2026/01/02/a.http", recordfile.FileMagic, "gpt-5.5")
	index := newFakePathIndex()
	index.seed("/vault/mock:39099/gpt-5.5/2026/01/02/a.http", PathRefs{Logs: 1, Exchanges: 1})
	withFakeIndex(t, index)

	report, err := RepairCassettePaths(context.Background(), PathRepairOptions{
		Root:            root,
		DBPrefix:        "/vault",
		PostgresDSN:     "postgres://test",
		RequireDatabase: true,
		Workers:         1,
	})
	if err != nil {
		t.Fatalf("RepairCassettePaths() error = %v", err)
	}
	if report.Failed() || report.Apply == nil || report.Apply.Moved != 1 {
		t.Fatalf("report = %+v, want one successful move", report)
	}
	if report.DatabasePathsWithColon != 1 || report.DatabasePathsUnderPrefix != 1 {
		t.Fatalf("database path counts = %+v, want one colon path under the prefix", report)
	}
	if _, err := os.Stat(source); !os.IsNotExist(err) {
		t.Fatalf("source still exists: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "mock_39099", "gpt-5.5", "2026", "01", "02", "a.http")); err != nil {
		t.Fatalf("sanitized target missing: %v", err)
	}
	if _, ok := index.rows["/vault/mock_39099/gpt-5.5/2026/01/02/a.http"]; !ok {
		t.Fatalf("index was not repointed: %+v", index.rows)
	}
	if _, err := os.Stat(filepath.Join(root, "mock:39099")); !os.IsNotExist(err) {
		t.Fatalf("empty legacy colon directory still exists: %v", err)
	}
	if report.EmptyDirsRemoved == 0 {
		t.Fatal("EmptyDirsRemoved = 0, want the emptied legacy directory reported")
	}
}

func TestRepairCassettePathsDryRunTouchesNothing(t *testing.T) {
	root := t.TempDir()
	source := writeLayoutCassette(t, root, "mock:39099/gpt-5.5/2026/01/02/a.http", recordfile.FileMagic, "gpt-5.5")
	index := newFakePathIndex()
	index.seed("/vault/mock:39099/gpt-5.5/2026/01/02/a.http", PathRefs{Logs: 1})
	withFakeIndex(t, index)

	report, err := RepairCassettePaths(context.Background(), PathRepairOptions{
		Root:            root,
		DBPrefix:        "/vault",
		PostgresDSN:     "postgres://test",
		RequireDatabase: true,
		DryRun:          true,
		Workers:         1,
	})
	if err != nil {
		t.Fatalf("RepairCassettePaths() error = %v", err)
	}
	if report.Apply == nil || !report.Apply.DryRun || report.Apply.Moved != 1 {
		t.Fatalf("dry run report = %+v, want one move reported as a dry run", report.Apply)
	}
	if _, err := os.Stat(source); err != nil {
		t.Fatalf("dry run removed the source: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "mock_39099")); !os.IsNotExist(err) {
		t.Fatalf("dry run created the target: %v", err)
	}
	if len(index.moves) != 0 {
		t.Fatalf("dry run changed the index: %v", index.moves)
	}
}

func TestRepairCassettePathsFinishesIndexAfterFileAlreadyMoved(t *testing.T) {
	root := t.TempDir()
	writeLayoutCassette(t, root, "mock_39099/gpt-5.5/2026/01/02/a.http", recordfile.FileMagic, "gpt-5.5")
	index := newFakePathIndex()
	index.seed("/vault/mock:39099/gpt-5.5/2026/01/02/a.http", PathRefs{Logs: 1})
	withFakeIndex(t, index)

	report, err := RepairCassettePaths(context.Background(), PathRepairOptions{
		Root:            root,
		DBPrefix:        "/vault",
		PostgresDSN:     "postgres://test",
		RequireDatabase: true,
		Workers:         1,
	})
	if err != nil {
		t.Fatalf("RepairCassettePaths() error = %v", err)
	}
	if report.Apply == nil || report.Apply.Resumed != 1 {
		t.Fatalf("report = %+v, want the index repaired for the already-moved file", report)
	}
	if _, ok := index.rows["/vault/mock_39099/gpt-5.5/2026/01/02/a.http"]; !ok {
		t.Fatalf("index was not repaired: %+v", index.rows)
	}
}

func TestRepairCassettePathsRefusesToOverwrite(t *testing.T) {
	root := t.TempDir()
	oldPath := writeLayoutCassette(t, root, "mock:39099/gpt-5.5/2026/01/02/a.http", recordfile.FileMagic, "gpt-5.5")
	newPath := writeLayoutCassette(t, root, "mock_39099/gpt-5.5/2026/01/02/a.http", recordfile.FileMagic, "gpt-5.5")
	index := newFakePathIndex()
	index.seed("/vault/mock:39099/gpt-5.5/2026/01/02/a.http", PathRefs{Logs: 1})
	withFakeIndex(t, index)

	report, err := RepairCassettePaths(context.Background(), PathRepairOptions{
		Root:            root,
		DBPrefix:        "/vault",
		PostgresDSN:     "postgres://test",
		RequireDatabase: true,
		Workers:         1,
	})
	if err != nil {
		t.Fatalf("RepairCassettePaths() error = %v", err)
	}
	if !report.Failed() || report.Apply.TargetExists != 1 {
		t.Fatalf("report = %+v, want a target-exists failure", report)
	}
	for _, path := range []string{oldPath, newPath} {
		if _, err := os.Stat(path); err != nil {
			t.Fatalf("conflict changed %s: %v", path, err)
		}
	}
	if _, ok := index.rows["/vault/mock:39099/gpt-5.5/2026/01/02/a.http"]; !ok {
		t.Fatalf("conflict changed the index: %+v", index.rows)
	}
}

func TestRepairCassettePathsRefusesMismatchedDBPrefix(t *testing.T) {
	root := t.TempDir()
	writeLayoutCassette(t, root, "mock:39099/gpt-5.5/2026/01/02/a.http", recordfile.FileMagic, "gpt-5.5")
	index := newFakePathIndex()
	index.seed("/app/data/traces/mock:39099/gpt-5.5/2026/01/02/a.http", PathRefs{Logs: 1})
	withFakeIndex(t, index)

	if _, err := RepairCassettePaths(context.Background(), PathRepairOptions{
		Root:            root,
		DBPrefix:        "/vault",
		PostgresDSN:     "postgres://test",
		RequireDatabase: true,
		Workers:         1,
	}); err == nil {
		t.Fatal("RepairCassettePaths accepted a database prefix that matches none of the colon paths")
	}
	if len(index.moves) != 0 {
		t.Fatalf("refused repair changed the index: %v", index.moves)
	}
}
