package retention

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/kingfs/Trajecta/internal/store"
	"github.com/kingfs/Trajecta/pkg/recordfile"
)

func retentionTestStore(t *testing.T) *store.Store {
	t.Helper()
	dir := t.TempDir()
	st, err := store.NewWithDatabase(dir, "sqlite", filepath.Join(dir, "trace_index.sqlite3"), 1, 1)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st
}

func writeRetentionCassette(t *testing.T, st *store.Store, dir, name string, at time.Time, exchangeKind, auditID, responseID, parent string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte("cassette:"+name), 0o644); err != nil {
		t.Fatalf("write cassette %s: %v", name, err)
	}
	header := recordfile.RecordHeader{
		Version: "LLM_PROXY_V3",
		Meta: recordfile.MetaData{
			RequestID:        name,
			RequestAuditID:   auditID,
			ResponseID:       responseID,
			ExchangeKind:     exchangeKind,
			ParentExchangeID: parent,
			Time:             at.UTC(),
			Model:            "gpt-4o",
			Provider:         "openai_compatible",
			Endpoint:         "/v1/chat/completions",
			URL:              "/v1/chat/completions",
			Method:           "POST",
			StatusCode:       200,
		},
	}
	if err := st.UpsertLogWithGrouping(path, header, store.GroupingInfo{SessionID: "s-retention"}); err != nil {
		t.Fatalf("upsert log %s: %v", name, err)
	}
	return path
}

func TestSweepDryRunThenApply(t *testing.T) {
	st := retentionTestStore(t)
	dir := t.TempDir()
	base := time.Date(2026, 12, 12, 8, 0, 0, 0, time.UTC)
	oldPath := writeRetentionCassette(t, st, dir, "sweep-old.http", base.Add(-48*time.Hour), "", "", "", "")
	newPath := writeRetentionCassette(t, st, dir, "sweep-new.http", base.Add(-time.Hour), "", "", "", "")
	cutoff := base.Add(-24 * time.Hour)

	dry, err := Sweep(context.Background(), st, dir, Options{Cutoff: cutoff, DryRun: true})
	if err != nil {
		t.Fatalf("Sweep(dry) error = %v", err)
	}
	if !dry.DryRun || dry.Traces != 1 || dry.Cassettes != 1 || dry.Bytes <= 0 {
		t.Fatalf("dry report = %+v", dry)
	}
	if _, err := os.Stat(oldPath); err != nil {
		t.Fatalf("dry run removed the cassette: %v", err)
	}
	if _, err := os.Stat(newPath); err != nil {
		t.Fatalf("dry run removed the new cassette: %v", err)
	}

	applied, err := Sweep(context.Background(), st, dir, Options{Cutoff: cutoff})
	if err != nil {
		t.Fatalf("Sweep() error = %v", err)
	}
	if applied.Traces != 1 || applied.DeletedLogs != 1 || applied.DeletedCassettes != 1 || applied.FreedCassetteBytes <= 0 {
		t.Fatalf("applied report = %+v", applied)
	}
	if _, err := os.Stat(oldPath); !os.IsNotExist(err) {
		t.Fatalf("old cassette still exists: %v", err)
	}
	if _, err := os.Stat(newPath); err != nil {
		t.Fatalf("new cassette was removed: %v", err)
	}
}

func TestSweepIncludesChildCassetteAndRejectsOutsidePath(t *testing.T) {
	st := retentionTestStore(t)
	dir := t.TempDir()
	outsideDir := t.TempDir()
	base := time.Date(2026, 12, 12, 8, 0, 0, 0, time.UTC)
	parentPath := writeRetentionCassette(t, st, dir, "sweep-parent.http", base.Add(-48*time.Hour), "", "audit-1", "resp-1", "")
	childPath := writeRetentionCassette(t, st, dir, "sweep-child.http", base.Add(-time.Hour),
		"model", "audit-1", "resp-1", "entry:resp-1")
	outsidePath := writeRetentionCassette(t, st, outsideDir, "sweep-outside.http", base.Add(-48*time.Hour), "", "", "", "")

	report, err := Sweep(context.Background(), st, dir, Options{Cutoff: base.Add(-24 * time.Hour)})
	if err != nil {
		t.Fatalf("Sweep() error = %v", err)
	}
	if report.Traces != 3 || report.DeletedCassettes != 2 || len(report.SkippedCassettes) != 1 {
		t.Fatalf("report = %+v, want parent, child and one skipped outside path", report)
	}
	for _, path := range []string{parentPath, childPath} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("cassette %s still exists: %v", path, err)
		}
	}
	if _, err := os.Stat(outsidePath); err != nil {
		t.Fatalf("Sweep removed a path outside the output dir: %v", err)
	}
}

func TestStartSchedulerSweepsAtStartup(t *testing.T) {
	st := retentionTestStore(t)
	dir := t.TempDir()
	oldPath := writeRetentionCassette(t, st, dir, "scheduler-old.http", time.Now().UTC().AddDate(0, 0, -2), "", "", "", "")

	ctx, cancel := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	StartScheduler(ctx, st, SchedulerOptions{
		OutputDir:     dir,
		RetentionDays: 1,
		Interval:      time.Hour,
	}, &wg)
	defer func() {
		cancel()
		wg.Wait()
	}()

	deadline := time.Now().Add(5 * time.Second)
	for {
		if _, err := os.Stat(oldPath); os.IsNotExist(err) {
			page, listErr := st.ListSystemEvents(store.SystemEventFilter{Source: "retention", Page: 1, PageSize: 20})
			if listErr == nil && page.Total > 0 {
				return
			}
		}
		if time.Now().After(deadline) {
			t.Fatal("scheduler did not sweep the expired recording and record an event")
		}
		time.Sleep(10 * time.Millisecond)
	}
}
