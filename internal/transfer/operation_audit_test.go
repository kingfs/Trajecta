package transfer

import (
	"archive/tar"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/kingfs/Trajecta/internal/store"
)

// operation_audit_logs is the append-only management-operation evidence table.
// These tests pin its inclusion in the transfer bundle: full (unwindowed)
// export without secret handling, and an id-based append-only import where an
// existing target row always wins, even when its contents differ.

func seedOperationAuditLogs(t *testing.T, st *store.Store, records ...store.OperationAuditRecord) {
	t.Helper()
	for _, record := range records {
		if err := st.InsertOperationAudit(context.Background(), record); err != nil {
			t.Fatalf("InsertOperationAudit(%s) error = %v", record.ID, err)
		}
	}
}

func listOperationAuditLogsByID(t *testing.T, st *store.Store) map[string]store.OperationAuditRecord {
	t.Helper()
	page, err := st.ListOperationAudits(context.Background(), store.OperationAuditFilter{Limit: 200})
	if err != nil {
		t.Fatalf("ListOperationAudits() error = %v", err)
	}
	out := make(map[string]store.OperationAuditRecord, len(page.Items))
	for _, item := range page.Items {
		out[item.ID] = item
	}
	return out
}

func assertOperationAuditLog(t *testing.T, label string, got, want store.OperationAuditRecord) {
	t.Helper()
	if got.ID != want.ID || got.Source != want.Source || got.ActorUserID != want.ActorUserID ||
		got.ActorUsername != want.ActorUsername || got.ActorRole != want.ActorRole ||
		got.ActorTokenID != want.ActorTokenID || got.ActorTokenPrefix != want.ActorTokenPrefix ||
		got.Action != want.Action || got.TargetType != want.TargetType || got.TargetID != want.TargetID ||
		got.TargetLabel != want.TargetLabel || got.Outcome != want.Outcome || got.ErrorCode != want.ErrorCode ||
		got.HTTPMethod != want.HTTPMethod || got.RoutePattern != want.RoutePattern ||
		got.RequestID != want.RequestID || got.ClientIP != want.ClientIP ||
		got.UserAgent != want.UserAgent || got.ChangeSummaryJSON != want.ChangeSummaryJSON {
		t.Fatalf("%s fields = %+v, want %+v", label, got, want)
	}
	if !got.OccurredAt.Equal(want.OccurredAt) {
		t.Fatalf("%s occurred_at = %s, want %s", label, got.OccurredAt, want.OccurredAt)
	}
	if !got.CreatedAt.Equal(want.CreatedAt) {
		t.Fatalf("%s created_at = %s, want %s", label, got.CreatedAt, want.CreatedAt)
	}
}

func operationAuditTableReport(t *testing.T, res *ImportResult) TableImportReport {
	t.Helper()
	for _, rep := range res.Tables {
		if rep.Name == "operation_audit_logs" {
			return rep
		}
	}
	t.Fatalf("import report has no operation_audit_logs entry (tables: %+v)", res.Tables)
	return TableImportReport{}
}

func exportPlainOperationAuditBundle(t *testing.T, source *fixture, opts ExportOptions) string {
	t.Helper()
	bundle := filepath.Join(t.TempDir(), "audit.tar")
	opts.Out = bundle
	opts.AllowPlaintext = true
	opts.Compression = compressionNone
	if _, err := Export(context.Background(), source.store, source.dir, opts); err != nil {
		t.Fatalf("Export() error = %v", err)
	}
	return bundle
}

func readPlainBundleEntries(t *testing.T, bundle string) []tarEntry {
	t.Helper()
	file, err := os.Open(bundle)
	if err != nil {
		t.Fatalf("open bundle: %v", err)
	}
	defer file.Close()
	reader := tar.NewReader(file)
	var entries []tarEntry
	for {
		hdr, err := reader.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatalf("read bundle tar: %v", err)
		}
		if hdr.Typeflag != tar.TypeReg {
			continue
		}
		data, err := io.ReadAll(reader)
		if err != nil {
			t.Fatalf("read bundle entry %q: %v", hdr.Name, err)
		}
		entries = append(entries, tarEntry{name: hdr.Name, data: data})
	}
	return entries
}

func writePlainBundleEntries(t *testing.T, bundle string, entries []tarEntry) {
	t.Helper()
	file, err := os.Create(bundle)
	if err != nil {
		t.Fatalf("create bundle: %v", err)
	}
	writer := tar.NewWriter(file)
	for _, entry := range entries {
		if err := writer.WriteHeader(&tar.Header{
			Name: entry.name, Mode: 0o600, Size: int64(len(entry.data)),
			Typeflag: tar.TypeReg, ModTime: time.Now().UTC(),
		}); err != nil {
			t.Fatalf("write header %q: %v", entry.name, err)
		}
		if _, err := writer.Write(entry.data); err != nil {
			t.Fatalf("write entry %q: %v", entry.name, err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("close tar: %v", err)
	}
	if err := file.Close(); err != nil {
		t.Fatalf("close bundle: %v", err)
	}
}

func rewriteBundleManifest(t *testing.T, entries []tarEntry, mutate func(*Manifest)) {
	t.Helper()
	for i := range entries {
		if entries[i].name != entryManifest {
			continue
		}
		var manifest Manifest
		if err := json.Unmarshal(entries[i].data, &manifest); err != nil {
			t.Fatalf("decode manifest: %v", err)
		}
		mutate(&manifest)
		data, err := json.Marshal(manifest)
		if err != nil {
			t.Fatalf("encode manifest: %v", err)
		}
		entries[i].data = data
		return
	}
	t.Fatal("bundle has no manifest entry")
}

func manifestTableRows(t *testing.T, manifest *Manifest, table string) (int64, bool) {
	t.Helper()
	for _, tc := range manifest.Tables {
		if tc.Name == table {
			return tc.Rows, true
		}
	}
	return 0, false
}

func TestOperationAuditLogsRoundTripAndIdempotentImport(t *testing.T) {
	source := newFixture(t)
	occurred := time.Date(2026, 9, 10, 13, 22, 33, 123456789, time.UTC)
	seedOperationAuditLogs(t, source.store,
		store.OperationAuditRecord{
			ID: "audit-monitor", OccurredAt: occurred, Source: "monitor",
			ActorUserID: 7, ActorUsername: "carol", ActorRole: "admin",
			Action: "channel.update", TargetType: "channel", TargetID: source.channelID,
			TargetLabel: "Office", Outcome: "success",
			HTTPMethod: "PATCH", RoutePattern: "/api/channels/{channel_id}",
			RequestID: "req-audit-1", ClientIP: "192.0.2.10", UserAgent: "test-agent/1.0",
			ChangeSummaryJSON: `{"enabled":true,"credential_rotated":false}`,
			CreatedAt:         occurred.Add(1500 * time.Microsecond),
		},
		store.OperationAuditRecord{
			ID: "audit-cli", OccurredAt: time.Date(2026, 7, 27, 8, 9, 10, 987654321, time.UTC),
			Source: "cli", ActorUsername: "alice",
			Action: "auth.token.create", TargetType: "api_token", TargetID: "12",
			TargetLabel: "ci", Outcome: "failure", ErrorCode: "validation_failed",
			HTTPMethod: "POST", RoutePattern: "/api/tokens",
			RequestID: "req-audit-0", ClientIP: "198.51.100.7", UserAgent: "trajecta-cli/3.7",
			ChangeSummaryJSON: `{"prefix":"abcd1234","scope":"all"}`,
			CreatedAt:         time.Date(2026, 7, 27, 8, 9, 10, 987654321, time.UTC),
		},
	)
	want := listOperationAuditLogsByID(t, source.store)
	if len(want) != 2 {
		t.Fatalf("source operation audit rows = %d, want 2", len(want))
	}

	bundle := exportPlainOperationAuditBundle(t, source, ExportOptions{
		Since: ptrTime(source.recordedAt.Add(-time.Hour)),
		Until: ptrTime(source.recordedAt.Add(time.Hour)),
	})
	exp, err := openBundle(bundle, "")
	if err != nil {
		t.Fatalf("openBundle() error = %v", err)
	}
	manifest, err := exp.readManifest()
	if err != nil {
		t.Fatalf("readManifest() error = %v", err)
	}
	// audit-cli occurred months before the logs window and still travels:
	// only logs (and the cassettes they reference) are windowed.
	if rows, ok := manifestTableRows(t, manifest, "operation_audit_logs"); !ok || rows != 2 {
		t.Fatalf("manifest operation_audit_logs = %d (present=%v), want 2", rows, ok)
	}
	if rows, ok := manifestTableRows(t, manifest, "logs"); !ok || rows != 2 {
		t.Fatalf("manifest logs = %d (present=%v), want 2", rows, ok)
	}
	exp.Close()

	target := newTargetStore(t)
	dry, err := Import(context.Background(), target, targetDir(t, target), ImportOptions{
		Bundle: bundle, Apply: false,
	})
	if err != nil {
		t.Fatalf("dry-run Import() error = %v", err)
	}
	if !dry.DryRun {
		t.Fatal("dry-run import DryRun = false")
	}
	if dryRep := operationAuditTableReport(t, dry); dryRep.Processed != 2 || dryRep.Inserted != 2 || dryRep.Updated != 0 || dryRep.SkippedUnchanged != 0 {
		t.Fatalf("dry-run operation_audit_logs report = %+v, want 2 processed / 2 to insert", dryRep)
	}
	if rows := listOperationAuditLogsByID(t, target); len(rows) != 0 {
		t.Fatalf("dry-run import wrote %d audit rows", len(rows))
	}

	res, err := Import(context.Background(), target, targetDir(t, target), ImportOptions{
		Bundle: bundle, Apply: true,
	})
	if err != nil {
		t.Fatalf("Import() error = %v", err)
	}
	rep := operationAuditTableReport(t, res)
	if rep.Processed != 2 || rep.Inserted != 2 || rep.Updated != 0 || rep.SkippedUnchanged != 0 {
		t.Fatalf("first import operation_audit_logs report = %+v, want processed/inserted/updated/skipped = 2/2/0/0", rep)
	}
	got := listOperationAuditLogsByID(t, target)
	if len(got) != 2 {
		t.Fatalf("target operation audit rows = %d, want 2", len(got))
	}
	for id, wantRecord := range want {
		assertOperationAuditLog(t, "imported "+id, got[id], wantRecord)
	}

	// A second import of the same bundle is a zero-write append-only merge.
	again, err := Import(context.Background(), target, targetDir(t, target), ImportOptions{
		Bundle: bundle, Apply: true,
	})
	if err != nil {
		t.Fatalf("second Import() error = %v", err)
	}
	againRep := operationAuditTableReport(t, again)
	if againRep.Processed != 2 || againRep.Inserted != 0 || againRep.Updated != 0 || againRep.SkippedUnchanged != 2 {
		t.Fatalf("second import operation_audit_logs report = %+v, want 2 processed / 0 inserted / 0 updated / 2 skipped", againRep)
	}
	gotAgain := listOperationAuditLogsByID(t, target)
	if len(gotAgain) != 2 {
		t.Fatalf("target operation audit rows after second import = %d, want 2", len(gotAgain))
	}
	for id, wantRecord := range want {
		assertOperationAuditLog(t, "re-imported "+id, gotAgain[id], wantRecord)
	}
}

func TestImportOperationAuditLogsKeepsExistingRowByID(t *testing.T) {
	source := newFixture(t)
	sourceTime := time.Date(2026, 9, 10, 13, 0, 0, 0, time.UTC)
	seedOperationAuditLogs(t, source.store,
		store.OperationAuditRecord{
			ID: "audit-shared", OccurredAt: sourceTime, Source: "monitor",
			ActorUserID: 7, ActorUsername: "carol", ActorRole: "admin",
			Action: "channel.update", TargetType: "channel", TargetID: "office-channel",
			TargetLabel: "Office", Outcome: "success", HTTPMethod: "PATCH",
			RoutePattern: "/api/channels/{channel_id}", RequestID: "req-shared",
			ClientIP: "192.0.2.10", UserAgent: "source-agent",
			ChangeSummaryJSON: `{"enabled":true}`, CreatedAt: sourceTime,
		},
		store.OperationAuditRecord{
			ID: "audit-new", OccurredAt: sourceTime.Add(time.Minute), Source: "monitor",
			ActorUserID: 7, ActorUsername: "carol", ActorRole: "admin",
			Action: "settings.update", TargetType: "settings", TargetID: "routing",
			Outcome: "failure", ErrorCode: "validation_failed", HTTPMethod: "PATCH",
			RoutePattern: "/api/settings/routing", RequestID: "req-new",
			ChangeSummaryJSON: `{"changed":["sticky_ttl"]}`, CreatedAt: sourceTime.Add(time.Minute),
		},
	)
	want := listOperationAuditLogsByID(t, source.store)

	bundle := exportPlainOperationAuditBundle(t, source, ExportOptions{All: true})

	target := newTargetStore(t)
	targetTime := time.Date(2026, 9, 11, 9, 0, 0, 0, time.UTC)
	seedOperationAuditLogs(t, target,
		store.OperationAuditRecord{
			ID: "audit-shared", OccurredAt: targetTime, Source: "cli",
			ActorUsername: "local-operator", Action: "channel.delete",
			TargetType: "channel", TargetID: "office-channel", TargetLabel: "local-evidence",
			Outcome: "denied", ErrorCode: "forbidden", HTTPMethod: "DELETE",
			RoutePattern: "/api/channels/{channel_id}", RequestID: "req-local-shared",
			ClientIP: "203.0.113.5", UserAgent: "local-agent",
			ChangeSummaryJSON: `{"local":true}`, CreatedAt: targetTime,
		},
		store.OperationAuditRecord{
			ID: "audit-local-only", OccurredAt: targetTime.Add(time.Minute), Source: "monitor",
			ActorUsername: "local-operator", Action: "plugin.toggle",
			TargetType: "plugin", TargetID: "detector.secretmask", Outcome: "success",
			HTTPMethod: "PATCH", RoutePattern: "/api/detector-plugins/{id}",
			RequestID: "req-local-only", ChangeSummaryJSON: `{"enabled":true}`,
			CreatedAt: targetTime.Add(time.Minute),
		},
	)
	before := listOperationAuditLogsByID(t, target)
	if len(before) != 2 {
		t.Fatalf("target seeded rows = %d, want 2", len(before))
	}

	res, err := Import(context.Background(), target, targetDir(t, target), ImportOptions{
		Bundle: bundle, Apply: true,
	})
	if err != nil {
		t.Fatalf("Import() error = %v", err)
	}
	rep := operationAuditTableReport(t, res)
	if rep.Processed != 2 || rep.Inserted != 1 || rep.Updated != 0 || rep.SkippedUnchanged != 1 {
		t.Fatalf("import report = %+v, want processed=2 inserted=1 updated=0 skipped_unchanged=1", rep)
	}

	got := listOperationAuditLogsByID(t, target)
	if len(got) != 3 {
		t.Fatalf("target rows after import = %d, want 3 (existing shared + local-only + new)", len(got))
	}
	// The existing target row wins: same id, different contents, never updated.
	assertOperationAuditLog(t, "existing shared row", got["audit-shared"], before["audit-shared"])
	assertOperationAuditLog(t, "target-only row", got["audit-local-only"], before["audit-local-only"])
	assertOperationAuditLog(t, "inserted new row", got["audit-new"], want["audit-new"])

	// Re-importing the bundle again still changes nothing.
	again, err := Import(context.Background(), target, targetDir(t, target), ImportOptions{
		Bundle: bundle, Apply: true,
	})
	if err != nil {
		t.Fatalf("second Import() error = %v", err)
	}
	againRep := operationAuditTableReport(t, again)
	if againRep.Processed != 2 || againRep.Inserted != 0 || againRep.Updated != 0 || againRep.SkippedUnchanged != 2 {
		t.Fatalf("second import report = %+v, want processed=2 inserted=0 updated=0 skipped_unchanged=2", againRep)
	}
	gotAgain := listOperationAuditLogsByID(t, target)
	assertOperationAuditLog(t, "existing shared row after re-import", gotAgain["audit-shared"], before["audit-shared"])
	assertOperationAuditLog(t, "inserted new row after re-import", gotAgain["audit-new"], want["audit-new"])
}

func TestOperationAuditLogsExportIsNotWindowed(t *testing.T) {
	source := newFixture(t)
	oldTime := time.Date(2026, 1, 2, 3, 4, 5, 6, time.UTC)
	newTime := time.Date(2027, 2, 3, 4, 5, 6, 7, time.UTC)
	seedOperationAuditLogs(t, source.store,
		store.OperationAuditRecord{
			ID: "audit-old", OccurredAt: oldTime, Source: "cli",
			ActorUsername: "alice", Action: "auth.user.create", TargetType: "user",
			TargetID: "5", Outcome: "success", HTTPMethod: "POST",
			RoutePattern: "/api/users", RequestID: "req-old",
			ChangeSummaryJSON: `{"role":"viewer"}`, CreatedAt: oldTime,
		},
		store.OperationAuditRecord{
			ID: "audit-new", OccurredAt: newTime, Source: "monitor",
			ActorUsername: "carol", Action: "settings.update", TargetType: "settings",
			TargetID: "network.proxy", Outcome: "success", HTTPMethod: "PATCH",
			RoutePattern: "/api/settings/network-proxy", RequestID: "req-new",
			ChangeSummaryJSON: `{"configured":true}`, CreatedAt: newTime,
		},
	)
	want := listOperationAuditLogsByID(t, source.store)

	// A narrow window around the two log rows: logs are windowed down to one,
	// but both audit rows (one months earlier, one months later) are exported.
	bundle := exportPlainOperationAuditBundle(t, source, ExportOptions{
		Since: ptrTime(source.recordedAt.Add(-time.Minute)),
		Until: ptrTime(source.recordedAt.Add(30 * time.Second)),
	})
	cur, err := openBundle(bundle, "")
	if err != nil {
		t.Fatalf("openBundle() error = %v", err)
	}
	manifest, err := cur.readManifest()
	if err != nil {
		t.Fatalf("readManifest() error = %v", err)
	}
	if rows, ok := manifestTableRows(t, manifest, "logs"); !ok || rows != 1 {
		t.Fatalf("windowed manifest logs = %d (present=%v), want 1", rows, ok)
	}
	if rows, ok := manifestTableRows(t, manifest, "operation_audit_logs"); !ok || rows != 2 {
		t.Fatalf("windowed manifest operation_audit_logs = %d (present=%v), want 2", rows, ok)
	}
	cur.Close()

	target := newTargetStore(t)
	res, err := Import(context.Background(), target, targetDir(t, target), ImportOptions{
		Bundle: bundle, Apply: true,
	})
	if err != nil {
		t.Fatalf("Import(windowed) error = %v", err)
	}
	if rep := operationAuditTableReport(t, res); rep.Processed != 2 || rep.Inserted != 2 {
		t.Fatalf("windowed import operation_audit_logs report = %+v, want 2 processed / 2 inserted", rep)
	}
	got := listOperationAuditLogsByID(t, target)
	if len(got) != 2 {
		t.Fatalf("windowed target audit rows = %d, want 2", len(got))
	}
	for id, wantRecord := range want {
		assertOperationAuditLog(t, "windowed import "+id, got[id], wantRecord)
	}

	// The unwindowed export carries the same full audit table.
	allBundle := exportPlainOperationAuditBundle(t, source, ExportOptions{All: true})
	allCur, err := openBundle(allBundle, "")
	if err != nil {
		t.Fatalf("openBundle(all) error = %v", err)
	}
	allManifest, err := allCur.readManifest()
	if err != nil {
		t.Fatalf("readManifest(all) error = %v", err)
	}
	if rows, ok := manifestTableRows(t, allManifest, "operation_audit_logs"); !ok || rows != 2 {
		t.Fatalf("all manifest operation_audit_logs = %d (present=%v), want 2", rows, ok)
	}
	if rows, ok := manifestTableRows(t, allManifest, "logs"); !ok || rows != 2 {
		t.Fatalf("all manifest logs = %d (present=%v), want 2", rows, ok)
	}
	allCur.Close()
}

func TestImportPhase1BundleWithoutOperationAuditLogs(t *testing.T) {
	source := newFixture(t)
	seedOperationAuditLogs(t, source.store, store.OperationAuditRecord{
		ID: "audit-source", OccurredAt: time.Date(2026, 9, 10, 13, 0, 0, 0, time.UTC),
		Source: "monitor", ActorUsername: "carol", Action: "channel.update",
		TargetType: "channel", TargetID: source.channelID, Outcome: "success",
		HTTPMethod: "PATCH", RoutePattern: "/api/channels/{channel_id}",
		RequestID: "req-source", ChangeSummaryJSON: `{"enabled":true}`,
		CreatedAt: time.Date(2026, 9, 10, 13, 0, 0, 0, time.UTC),
	})
	fresh := exportPlainOperationAuditBundle(t, source, ExportOptions{All: true})

	// Simulate a phase-1 bundle: no db/operation_audit_logs.jsonl entry and no
	// manifest count for it.
	entries := readPlainBundleEntries(t, fresh)
	phase1 := make([]tarEntry, 0, len(entries))
	for _, entry := range entries {
		if entry.name == tableEntryName("operation_audit_logs") {
			continue
		}
		phase1 = append(phase1, entry)
	}
	rewriteBundleManifest(t, phase1, func(manifest *Manifest) {
		filtered := make([]TableCount, 0, len(manifest.Tables))
		for _, tc := range manifest.Tables {
			if tc.Name == "operation_audit_logs" {
				continue
			}
			filtered = append(filtered, tc)
		}
		manifest.Tables = filtered
	})
	oldBundle := filepath.Join(t.TempDir(), "phase1.tar")
	writePlainBundleEntries(t, oldBundle, phase1)

	target := newTargetStore(t)
	localTime := time.Date(2026, 9, 12, 8, 0, 0, 0, time.UTC)
	seedOperationAuditLogs(t, target, store.OperationAuditRecord{
		ID: "audit-local", OccurredAt: localTime, Source: "monitor",
		ActorUsername: "local-operator", Action: "plugin.toggle",
		TargetType: "plugin", TargetID: "detector.secretmask", Outcome: "success",
		HTTPMethod: "PATCH", RoutePattern: "/api/detector-plugins/{id}",
		RequestID: "req-local", ChangeSummaryJSON: `{"enabled":true}`, CreatedAt: localTime,
	})
	before := listOperationAuditLogsByID(t, target)

	res, err := Import(context.Background(), target, targetDir(t, target), ImportOptions{
		Bundle: oldBundle, Apply: true,
	})
	if err != nil {
		t.Fatalf("Import(phase-1 bundle) error = %v", err)
	}
	for _, rep := range res.Tables {
		if rep.Name == "operation_audit_logs" {
			t.Fatalf("phase-1 bundle produced an operation_audit_logs report: %+v", rep)
		}
	}
	got := listOperationAuditLogsByID(t, target)
	if len(got) != 1 {
		t.Fatalf("target audit rows after phase-1 import = %d, want the single local row", len(got))
	}
	assertOperationAuditLog(t, "local audit row after phase-1 import", got["audit-local"], before["audit-local"])

	// The rest of the bundle still merged (two logs from the fixture).
	var logs int64
	if err := target.TransferQueryRow(context.Background(), `SELECT COUNT(*) FROM logs`).Scan(&logs); err != nil {
		t.Fatalf("count imported logs: %v", err)
	}
	if logs != 2 {
		t.Fatalf("phase-1 import logs = %d, want 2", logs)
	}

	again, err := Import(context.Background(), target, targetDir(t, target), ImportOptions{
		Bundle: oldBundle, Apply: true,
	})
	if err != nil {
		t.Fatalf("second Import(phase-1 bundle) error = %v", err)
	}
	for _, rep := range again.Tables {
		if rep.Inserted != 0 || rep.Updated != 0 {
			t.Fatalf("second phase-1 import wrote table %s: %+v", rep.Name, rep)
		}
	}
}

func TestImportOperationAuditLogsManifestCountMismatchFails(t *testing.T) {
	for _, declared := range []int64{1, 3} {
		source := newFixture(t)
		seedOperationAuditLogs(t, source.store,
			store.OperationAuditRecord{
				ID: "audit-1", OccurredAt: time.Date(2026, 9, 10, 13, 0, 0, 0, time.UTC),
				Source: "monitor", ActorUsername: "carol", Action: "channel.update",
				TargetType: "channel", TargetID: source.channelID, Outcome: "success",
				HTTPMethod: "PATCH", RoutePattern: "/api/channels/{channel_id}",
				ChangeSummaryJSON: `{"enabled":true}`,
				CreatedAt:         time.Date(2026, 9, 10, 13, 0, 0, 0, time.UTC),
			},
			store.OperationAuditRecord{
				ID: "audit-2", OccurredAt: time.Date(2026, 9, 10, 13, 1, 0, 0, time.UTC),
				Source: "cli", ActorUsername: "alice", Action: "auth.token.create",
				TargetType: "api_token", TargetID: "12", Outcome: "failure",
				ErrorCode: "validation_failed", HTTPMethod: "POST",
				RoutePattern: "/api/tokens", ChangeSummaryJSON: `{"prefix":"abcd1234"}`,
				CreatedAt: time.Date(2026, 9, 10, 13, 1, 0, 0, time.UTC),
			},
		)
		fresh := exportPlainOperationAuditBundle(t, source, ExportOptions{All: true})

		entries := readPlainBundleEntries(t, fresh)
		rewriteBundleManifest(t, entries, func(manifest *Manifest) {
			for i := range manifest.Tables {
				if manifest.Tables[i].Name == "operation_audit_logs" {
					manifest.Tables[i].Rows = declared
				}
			}
		})
		corrupt := filepath.Join(t.TempDir(), "mismatch.tar")
		writePlainBundleEntries(t, corrupt, entries)

		target := newTargetStore(t)
		_, err := Import(context.Background(), target, targetDir(t, target), ImportOptions{
			Bundle: corrupt, Apply: true,
		})
		if err == nil {
			t.Fatalf("Import(manifest declares %d audit rows) succeeded, want truncation error", declared)
		}
		wantMsg := "bundle table operation_audit_logs has 2 rows but the manifest declares"
		if !strings.Contains(err.Error(), wantMsg) {
			t.Fatalf("Import(manifest declares %d audit rows) error = %v, want %q", declared, err, wantMsg)
		}
		// Manifest verification runs before commit, so the whole transaction
		// (including the other tables) rolls back.
		for _, table := range []string{"operation_audit_logs", "logs", "channel_configs"} {
			var count int64
			if err := target.TransferQueryRow(context.Background(), `SELECT COUNT(*) FROM `+table).Scan(&count); err != nil {
				t.Fatalf("count %s after failed import: %v", table, err)
			}
			if count != 0 {
				t.Fatalf("%s rows after failed import = %d, want 0 (rolled back)", table, count)
			}
		}
	}
}

func TestOperationAuditLogBundleHasClosedFieldSet(t *testing.T) {
	source := newFixture(t)
	occurred := time.Date(2026, 9, 10, 13, 22, 33, 123456789, time.UTC)
	summary := `{"enabled":true,"credential_rotated":false}`
	seedOperationAuditLogs(t, source.store, store.OperationAuditRecord{
		ID: "audit-fields", OccurredAt: occurred, Source: "monitor",
		ActorUserID: 7, ActorUsername: "carol", ActorRole: "admin",
		ActorTokenID: 0, ActorTokenPrefix: "",
		Action: "channel.update", TargetType: "channel", TargetID: source.channelID,
		TargetLabel: "Office", Outcome: "success", ErrorCode: "",
		HTTPMethod: "PATCH", RoutePattern: "/api/channels/{channel_id}",
		RequestID: "req-fields", ClientIP: "192.0.2.10", UserAgent: "test-agent/1.0",
		ChangeSummaryJSON: summary, CreatedAt: occurred.Add(time.Second),
	})

	bundle := exportPlainOperationAuditBundle(t, source, ExportOptions{All: true})
	entries := readPlainBundleEntries(t, bundle)
	var tableData []byte
	for _, entry := range entries {
		if entry.name == tableEntryName("operation_audit_logs") {
			tableData = entry.data
		}
	}
	if tableData == nil {
		t.Fatal("bundle has no db/operation_audit_logs.jsonl entry")
	}
	if strings.Contains(string(tableData), "sk-office-secret") {
		t.Fatal("operation audit entry carries the channel API key")
	}

	lines := strings.Split(strings.TrimSpace(string(tableData)), "\n")
	if len(lines) != 1 {
		t.Fatalf("operation_audit_logs entry lines = %d, want 1", len(lines))
	}
	var row map[string]any
	if err := json.Unmarshal([]byte(lines[0]), &row); err != nil {
		t.Fatalf("decode exported audit row: %v", err)
	}
	wantKeys := []string{
		"action", "actor_role", "actor_token_id", "actor_token_prefix",
		"actor_user_id", "actor_username", "change_summary_json", "client_ip",
		"created_at", "error_code", "http_method", "id", "occurred_at",
		"outcome", "request_id", "route_pattern", "source", "target_id",
		"target_label", "target_type", "user_agent",
	}
	gotKeys := make([]string, 0, len(row))
	for key := range row {
		gotKeys = append(gotKeys, key)
	}
	sort.Strings(gotKeys)
	if strings.Join(gotKeys, ",") != strings.Join(wantKeys, ",") {
		t.Fatalf("exported audit row fields = %v, want exact column set %v", gotKeys, wantKeys)
	}
	for _, banned := range []string{"password", "api_key", "secret", "credential", "authorization", "cookie", "body"} {
		for key := range row {
			if strings.Contains(strings.ToLower(key), banned) {
				t.Fatalf("exported audit row introduced secret-shaped field %q", key)
			}
		}
	}
	// change_summary_json crosses the wire verbatim as a string without
	// decryption or reshaping.
	if got, _ := row["change_summary_json"].(string); got != summary {
		t.Fatalf("change_summary_json = %q, want %q", got, summary)
	}
	if got, _ := row["created_at"].(string); got != occurred.Add(time.Second).Format(time.RFC3339Nano) {
		t.Fatalf("created_at = %q, want RFC3339Nano %q", got, occurred.Add(time.Second).Format(time.RFC3339Nano))
	}
}
