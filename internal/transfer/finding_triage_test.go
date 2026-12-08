package transfer

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/kingfs/Trajecta/internal/store"
)

func findingTriageTableReport(t *testing.T, res *ImportResult) TableImportReport {
	t.Helper()
	for _, rep := range res.Tables {
		if rep.Name == "finding_triage" {
			return rep
		}
	}
	t.Fatalf("import report has no entry for finding_triage (tables: %+v)", res.Tables)
	return TableImportReport{}
}

// The bundle carries operator triage, because the target rebuilds trace_findings
// from the cassettes and could not re-derive a decision. The merge is the same
// incremental, nothing-deleted semantics as the rest of the bundle.
func TestImportMergesFindingTriage(t *testing.T) {
	source := newFixture(t)
	note := "verified, key rotated"
	if _, err := source.store.SaveFindingTriage([]string{"fp-source"}, store.FindingTriageRead, &note, "alice"); err != nil {
		t.Fatalf("SaveFindingTriage() error = %v", err)
	}
	if _, err := source.store.SaveFindingTriage([]string{"fp-new"}, store.FindingTriageSuppressed, nil, "alice"); err != nil {
		t.Fatalf("SaveFindingTriage() error = %v", err)
	}
	bundle := filepath.Join(t.TempDir(), "triage.tar.gz")
	if _, err := Export(context.Background(), source.store, source.dir, ExportOptions{
		Since:    ptrTime(source.recordedAt.Add(-time.Hour)),
		Until:    ptrTime(source.recordedAt.Add(time.Hour)),
		Out:      bundle,
		Password: "pw",
	}); err != nil {
		t.Fatalf("Export() error = %v", err)
	}

	target := newTargetStore(t)
	// A decision that exists only on the target is not in the bundle and must
	// survive the merge: an import never deletes.
	if _, err := target.SaveFindingTriage([]string{"fp-target-only"}, store.FindingTriageIgnored, nil, "bob"); err != nil {
		t.Fatalf("SaveFindingTriage(target) error = %v", err)
	}
	// A conflicting decision follows the documented merge rule: the bundle's
	// version wins, because the import is an incremental forward merge.
	stale := "target note"
	if _, err := target.SaveFindingTriage([]string{"fp-source"}, store.FindingTriageIgnored, &stale, "bob"); err != nil {
		t.Fatalf("SaveFindingTriage(target conflict) error = %v", err)
	}

	res, err := Import(context.Background(), target, targetDir(t, target), ImportOptions{
		Bundle: bundle, Password: "pw", Apply: true,
	})
	if err != nil {
		t.Fatalf("Import() error = %v", err)
	}
	if rep := findingTriageTableReport(t, res); rep.Inserted != 1 || rep.Updated != 1 || rep.SkippedUnchanged != 0 {
		t.Fatalf("finding_triage report = %+v, want one insert and one update", rep)
	}
	states, err := target.ListFindingTriage([]string{"fp-source", "fp-new", "fp-target-only"})
	if err != nil {
		t.Fatalf("ListFindingTriage(target) error = %v", err)
	}
	imported, ok := states["fp-source"]
	if !ok {
		t.Fatal("the imported triage row is missing")
	}
	if imported.Status != store.FindingTriageRead || imported.Note != note || imported.Actor != "alice" {
		t.Fatalf("imported triage = %+v", imported)
	}
	if inserted, ok := states["fp-new"]; !ok || inserted.Status != store.FindingTriageSuppressed {
		t.Fatalf("inserted triage = %+v (present=%v)", inserted, ok)
	}
	if _, ok := states["fp-target-only"]; !ok {
		t.Fatal("the import deleted a target-only decision")
	}

	// Re-importing the same bundle is a no-op for this table.
	again, err := Import(context.Background(), target, targetDir(t, target), ImportOptions{
		Bundle: bundle, Password: "pw", Apply: true,
	})
	if err != nil {
		t.Fatalf("second Import() error = %v", err)
	}
	if rep := findingTriageTableReport(t, again); rep.Inserted != 0 || rep.Updated != 0 || rep.SkippedUnchanged != 2 {
		t.Fatalf("second finding_triage report = %+v, want two unchanged skips", rep)
	}
}
