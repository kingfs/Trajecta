package transfer

import (
	"archive/tar"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kingfs/Trajecta/internal/store"
	"github.com/kingfs/Trajecta/pkg/recordfile"
)

type credentialSourceFixture struct {
	dir         string
	store       *store.Store
	channelID   string
	recordedAt  time.Time
	extraPath   string
	dupPath     string
	legacyPath  string
	extraTrace  string
	dupTrace    string
	legacyTrace string
}

func newCredentialSourceFixture(t *testing.T) *credentialSourceFixture {
	t.Helper()
	dir := t.TempDir()
	st, err := newTestStore(dir)
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	t.Cleanup(func() { st.Close() })

	f := &credentialSourceFixture{
		dir:        dir,
		store:      st,
		channelID:  "source-channel",
		recordedAt: time.Date(2026, 9, 10, 12, 0, 0, 0, time.UTC),
	}
	if _, err := st.UpsertChannelConfig(store.ChannelConfigRecord{
		ID:               f.channelID,
		Name:             "Source",
		BaseURL:          "https://api.example.com/v1",
		ProviderPreset:   "openai",
		APIKeyCiphertext: []byte("sk-source-primary"),
		HeadersJSON:      `{"X-Test":"1"}`,
		Enabled:          true,
	}); err != nil {
		t.Fatalf("UpsertChannelConfig() error = %v", err)
	}
	if _, err := st.UpsertChannelModel(f.channelID, store.ChannelModelRecord{
		ChannelID:     f.channelID,
		Model:         "gpt-extra",
		DisplayName:   "GPT Extra",
		Source:        "manual",
		Enabled:       true,
		UpstreamModel: "gpt-5",
	}); err != nil {
		t.Fatalf("UpsertChannelModel() error = %v", err)
	}
	for _, credential := range []store.ChannelCredentialRecord{
		{ID: "cred-a", ChannelID: f.channelID, Name: "Extra A", APIKeyCiphertext: []byte("sk-extra-a"), APIKeyHint: "sk-...a", Enabled: true, Position: 0},
		{ID: "cred-b", ChannelID: f.channelID, Name: "Extra B", APIKeyCiphertext: []byte("sk-extra-b"), APIKeyHint: "sk-...b", Enabled: true, Position: 1},
		{ID: "cred-dup", ChannelID: f.channelID, Name: "Extra Dup", APIKeyCiphertext: []byte("sk-target-different"), APIKeyHint: "sk-...dup", Enabled: true, Position: 2},
	} {
		credential.CreatedAt = f.recordedAt
		if _, err := st.CreateChannelCredential(credential); err != nil {
			t.Fatalf("CreateChannelCredential(%s) error = %v", credential.ID, err)
		}
	}

	f.extraPath, f.extraTrace = f.addLog(t, "api.example.com/gpt-extra/2026/09/10/extra.http", "extra",
		"source-channel:cred-a", "cred-a", "source-channel:cred-a", "source-channel:cred-b", f.recordedAt)
	f.dupPath, f.dupTrace = f.addLog(t, "api.example.com/gpt-extra/2026/09/10/dup.http", "dup",
		"source-channel:cred-dup", "cred-dup", "source-channel:cred-dup", "", f.recordedAt.Add(time.Minute))
	f.legacyPath, f.legacyTrace = f.addLog(t, "api.example.com/gpt-extra/2026/09/10/legacy.http", "legacy",
		"source-channel", "default", "source-channel:default", "", f.recordedAt.Add(2*time.Minute))
	f.addExchange(t, "ux-extra", f.extraTrace, f.extraPath, "source-channel:cred-a", "source-channel:cred-a")
	f.addExchange(t, "ux-dup", f.dupTrace, f.dupPath, "source-channel:cred-dup", "source-channel:cred-dup")
	f.addExchange(t, "ux-legacy", f.legacyTrace, f.legacyPath, "source-channel", "source-channel:default")
	return f
}

func (f *credentialSourceFixture) addLog(t *testing.T, rel, marker, selected, credential, routeTarget, stickyPrevious string, at time.Time) (path, traceID string) {
	t.Helper()
	path = filepath.Join(f.dir, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("MkdirAll() error = %v", err)
	}
	body := "# trajecta/v3\n# meta: {\"request_id\":\"" + marker + "\"}\nPOST /v1/chat/completions HTTP/1.1\n\n{}\nHTTP/1.1 200 OK\n\n{}"
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatalf("WriteFile(%q) error = %v", path, err)
	}
	mt := f.recordedAt
	if err := os.Chtimes(path, mt, mt); err != nil {
		t.Fatalf("Chtimes() error = %v", err)
	}
	header := recordfile.RecordHeader{Version: "LLM_PROXY_V3"}
	header.Meta.RequestID = "req-" + marker
	header.Meta.Time = at
	header.Meta.URL = "https://api.example.com/v1/chat/completions"
	header.Meta.Method = http.MethodPost
	header.Meta.StatusCode = http.StatusOK
	header.Meta.Model = "gpt-extra"
	header.Meta.Provider = "openai"
	header.Meta.Operation = "chat"
	header.Meta.Endpoint = "/v1/chat/completions"
	header.Meta.ChannelID = f.channelID
	header.Meta.CredentialID = credential
	header.Meta.RouteTargetID = routeTarget
	header.Meta.SelectedUpstreamID = selected
	header.Meta.StickyPreviousUpstreamID = stickyPrevious
	header.Layout.IsStream = false
	header.Usage.TotalTokens = 7
	traceID, err := f.store.UpsertLogWithGroupingAndTraceID(path, header, store.GroupingInfo{SessionID: "sess-extra", SessionSource: "header"})
	if err != nil {
		t.Fatalf("UpsertLogWithGroupingAndTraceID() error = %v", err)
	}
	return path, traceID
}

func (f *credentialSourceFixture) addExchange(t *testing.T, id, traceID, path, upstreamID, routeTarget string) {
	t.Helper()
	if _, err := f.store.TransferExec(context.Background(), `
		INSERT INTO upstream_exchanges (id, trace_id, cassette_path, upstream_id, route_target, model, endpoint, status_code, started_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		id, traceID, path, upstreamID, routeTarget, "gpt-extra", "/v1/chat/completions", 200, f.recordedAt.Format(time.RFC3339Nano)); err != nil {
		t.Fatalf("insert upstream_exchange %s error = %v", id, err)
	}
}

func readBundleEntry(t *testing.T, bundle, name string) []byte {
	t.Helper()
	file, err := os.Open(bundle)
	if err != nil {
		t.Fatalf("open bundle: %v", err)
	}
	defer file.Close()
	reader := tar.NewReader(file)
	for {
		header, err := reader.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatalf("read tar: %v", err)
		}
		if header.Name == name {
			data, err := io.ReadAll(reader)
			if err != nil {
				t.Fatalf("read bundle entry %s: %v", name, err)
			}
			return data
		}
	}
	t.Fatalf("bundle %s has no entry %s", bundle, name)
	return nil
}

func exportedTableCount(t *testing.T, tables []TableCount, name string) int64 {
	t.Helper()
	for _, table := range tables {
		if table.Name == name {
			return table.Rows
		}
	}
	t.Fatalf("export tables have no %s entry: %+v", name, tables)
	return 0
}

func importedTableReport(t *testing.T, result *ImportResult, name string) TableImportReport {
	t.Helper()
	for _, table := range result.Tables {
		if table.Name == name {
			return table
		}
	}
	t.Fatalf("import reports have no %s entry: %+v", name, result.Tables)
	return TableImportReport{}
}

func credentialByKey(t *testing.T, st *store.Store, channelID, key string) store.ChannelCredentialRecord {
	t.Helper()
	recs, err := st.ListChannelCredentials(channelID)
	if err != nil {
		t.Fatalf("ListChannelCredentials() error = %v", err)
	}
	for _, rec := range recs {
		if string(rec.APIKeyCiphertext) == key {
			return rec
		}
	}
	t.Fatalf("channel %s has no credential with key %q (records=%+v)", channelID, key, recs)
	return store.ChannelCredentialRecord{}
}

func readLogRouting(t *testing.T, st *store.Store, traceID string) (channelID, credentialID, routeTarget, selectedUpstream, stickyPrevious string) {
	t.Helper()
	row := st.TransferQueryRow(context.Background(), `
		SELECT channel_id, credential_id, route_target_id, selected_upstream_id, sticky_previous_upstream_id
		FROM logs WHERE trace_id = ?`, traceID)
	if err := row.Scan(&channelID, &credentialID, &routeTarget, &selectedUpstream, &stickyPrevious); err != nil {
		t.Fatalf("read logs routing for trace %s: %v", traceID, err)
	}
	return channelID, credentialID, routeTarget, selectedUpstream, stickyPrevious
}

func readExchangeRouting(t *testing.T, st *store.Store, id string) (upstreamID, routeTarget, cassettePath string) {
	t.Helper()
	var up, rt, cp any
	row := st.TransferQueryRow(context.Background(), `SELECT upstream_id, route_target, cassette_path FROM upstream_exchanges WHERE id = ?`, id)
	if err := row.Scan(&up, &rt, &cp); err != nil {
		t.Fatalf("read upstream_exchange %s: %v", id, err)
	}
	return anyString(up), anyString(rt), anyString(cp)
}

func rawCredentialCiphertext(t *testing.T, st *store.Store, channelID, credentialID string) []byte {
	t.Helper()
	var cipher []byte
	if err := st.TransferQueryRow(context.Background(),
		`SELECT api_key_ciphertext FROM channel_credentials WHERE channel_id = ? AND id = ?`, channelID, credentialID).Scan(&cipher); err != nil {
		t.Fatalf("read raw channel credential %s/%s: %v", channelID, credentialID, err)
	}
	return cipher
}

func TestExportImportChannelCredentialsMergeAndRemap(t *testing.T) {
	source := newCredentialSourceFixture(t)
	bundle := filepath.Join(t.TempDir(), "credentials.tar")
	exp, err := Export(context.Background(), source.store, source.dir, ExportOptions{
		All: true, Out: bundle, AllowPlaintext: true, Compression: compressionNone,
	})
	if err != nil {
		t.Fatalf("Export() error = %v", err)
	}
	if got := exportedTableCount(t, exp.Tables, "channel_credentials"); got != 3 {
		t.Fatalf("manifest channel_credentials rows = %d, want 3", got)
	}

	// The bundle carries the table as JSONL with one row per extra key, fields
	// aligned with the table columns and the key decrypted for transport.
	entry := readBundleEntry(t, bundle, tableEntryName("channel_credentials"))
	lines := strings.Split(strings.TrimSpace(string(entry)), "\n")
	if len(lines) != 3 {
		t.Fatalf("channel_credentials jsonl lines = %d, want 3: %q", len(lines), string(entry))
	}
	var first map[string]any
	if err := json.Unmarshal([]byte(lines[0]), &first); err != nil {
		t.Fatalf("decode exported channel credential: %v", err)
	}
	wantKeys := []string{"id", "channel_id", "name", "api_key_ciphertext", "api_key_hint", "enabled", "position", "created_at", "updated_at"}
	if len(first) != len(wantKeys) {
		t.Fatalf("exported credential fields = %v, want exactly %v", first, wantKeys)
	}
	for _, key := range wantKeys {
		if _, ok := first[key]; !ok {
			t.Fatalf("exported credential is missing %q: %v", key, first)
		}
	}
	if first["id"] != "cred-a" || first["api_key_ciphertext"] != "sk-extra-a" || first["channel_id"] != "source-channel" {
		t.Fatalf("exported first credential = %v, want decrypted source credential", first)
	}

	target := newTargetStore(t)
	if _, err := target.UpsertChannelConfig(store.ChannelConfigRecord{
		ID:               "target-channel",
		Name:             "Target",
		BaseURL:          "https://api.example.com/v1/",
		ProviderPreset:   "openai",
		APIKeyCiphertext: []byte("sk-source-primary"),
		Enabled:          true,
	}); err != nil {
		t.Fatalf("target UpsertChannelConfig() error = %v", err)
	}
	for _, record := range []store.ChannelCredentialRecord{
		{ID: "cred-a", ChannelID: "target-channel", Name: "Target A", APIKeyCiphertext: []byte("sk-target-different"), APIKeyHint: "target-a", Enabled: true, Position: 1},
		{ID: "cred-b", ChannelID: "target-channel", Name: "Target B", APIKeyCiphertext: []byte("sk-extra-b"), APIKeyHint: "target-b", Enabled: false, Position: 3},
	} {
		if _, err := target.CreateChannelCredential(record); err != nil {
			t.Fatalf("target CreateChannelCredential(%s) error = %v", record.ID, err)
		}
	}
	beforeA := rawCredentialCiphertext(t, target, "target-channel", "cred-a")
	beforeB := rawCredentialCiphertext(t, target, "target-channel", "cred-b")

	res, err := Import(context.Background(), target, targetDir(t, target), ImportOptions{Bundle: bundle, Apply: true})
	if err != nil {
		t.Fatalf("Import() error = %v", err)
	}
	credReport := importedTableReport(t, res, "channel_credentials")
	if credReport.Processed != 3 || credReport.Inserted != 1 || credReport.SkippedUnchanged != 1 || credReport.Deduped != 1 {
		t.Fatalf("channel_credentials report = %+v, want processed=3 inserted=1 skipped_unchanged=1 deduped=1", credReport)
	}

	// Target rows are preserved verbatim: same ciphertext, name, enabled, position.
	if got := rawCredentialCiphertext(t, target, "target-channel", "cred-a"); !bytes.Equal(got, beforeA) {
		t.Fatal("target credential cred-a ciphertext was overwritten")
	}
	if got := rawCredentialCiphertext(t, target, "target-channel", "cred-b"); !bytes.Equal(got, beforeB) {
		t.Fatal("target credential cred-b ciphertext was overwritten")
	}
	preservedA, err := target.GetChannelCredential("target-channel", "cred-a")
	if err != nil {
		t.Fatalf("GetChannelCredential(cred-a) error = %v", err)
	}
	if string(preservedA.APIKeyCiphertext) != "sk-target-different" || preservedA.Name != "Target A" || preservedA.Position != 1 || !preservedA.Enabled {
		t.Fatalf("preserved cred-a = %+v, want target row untouched", preservedA)
	}
	preservedB, err := target.GetChannelCredential("target-channel", "cred-b")
	if err != nil {
		t.Fatalf("GetChannelCredential(cred-b) error = %v", err)
	}
	if string(preservedB.APIKeyCiphertext) != "sk-extra-b" || preservedB.Name != "Target B" || preservedB.Position != 3 || preservedB.Enabled {
		t.Fatalf("preserved cred-b = %+v, want target row untouched", preservedB)
	}

	// The colliding source id was not reused and the new key was appended after
	// the target's existing extras (max position 3 -> 4).
	inserted := credentialByKey(t, target, "target-channel", "sk-extra-a")
	if inserted.ID == "cred-a" || inserted.ID == "" {
		t.Fatalf("inserted credential id = %q, want a fresh UUID", inserted.ID)
	}
	if inserted.Position != 4 || inserted.Name != "Extra A" || !inserted.Enabled {
		t.Fatalf("inserted credential = %+v, want appended at position 4 with source metadata", inserted)
	}
	sourceCredentialA, err := source.store.GetChannelCredential(source.channelID, "cred-a")
	if err != nil {
		t.Fatalf("GetChannelCredential(source cred-a) error = %v", err)
	}
	if !inserted.CreatedAt.Equal(sourceCredentialA.CreatedAt) || !inserted.UpdatedAt.Equal(sourceCredentialA.UpdatedAt) {
		t.Fatalf("inserted timestamps = created %s updated %s, want source created %s updated %s",
			inserted.CreatedAt, inserted.UpdatedAt, sourceCredentialA.CreatedAt, sourceCredentialA.UpdatedAt)
	}
	if raw := rawCredentialCiphertext(t, target, "target-channel", inserted.ID); string(raw) == "sk-extra-a" {
		t.Fatal("imported credential key was stored as plaintext")
	}
	all, err := target.ListChannelCredentials("target-channel")
	if err != nil {
		t.Fatalf("ListChannelCredentials() error = %v", err)
	}
	if len(all) != 3 {
		t.Fatalf("target credentials = %+v, want 3 rows", all)
	}

	// Logs and exchange references follow both the channel and credential maps.
	channelID, credentialID, routeTarget, selected, sticky := readLogRouting(t, target, source.extraTrace)
	if channelID != "target-channel" || credentialID != inserted.ID || routeTarget != "target-channel:"+inserted.ID ||
		selected != "target-channel:"+inserted.ID || sticky != "target-channel:cred-b" {
		t.Fatalf("extra log routing = %q/%q/%q/%q/%q, want target channel and remapped credential", channelID, credentialID, routeTarget, selected, sticky)
	}
	channelID, credentialID, routeTarget, selected, sticky = readLogRouting(t, target, source.dupTrace)
	if channelID != "target-channel" || credentialID != "cred-a" || routeTarget != "target-channel:cred-a" ||
		selected != "target-channel:cred-a" || sticky != "" {
		t.Fatalf("deduped log routing = %q/%q/%q/%q/%q, want mapped onto target cred-a", channelID, credentialID, routeTarget, selected, sticky)
	}
	channelID, credentialID, routeTarget, selected, sticky = readLogRouting(t, target, source.legacyTrace)
	if channelID != "target-channel" || credentialID != "default" || routeTarget != "target-channel:default" ||
		selected != "target-channel:default" || sticky != "" {
		t.Fatalf("legacy log routing = %q/%q/%q/%q/%q, want target-channel:default target id", channelID, credentialID, routeTarget, selected, sticky)
	}
	if upstream, route, path := readExchangeRouting(t, target, "ux-extra"); upstream != "target-channel:"+inserted.ID || route != "target-channel:"+inserted.ID || !strings.HasPrefix(path, target.OutputDir()) {
		t.Fatalf("ux-extra routing = %q/%q/%q, want remapped credential and target cassette path", upstream, route, path)
	}
	if upstream, route, _ := readExchangeRouting(t, target, "ux-dup"); upstream != "target-channel:cred-a" || route != "target-channel:cred-a" {
		t.Fatalf("ux-dup routing = %q/%q, want target cred-a", upstream, route)
	}
	if upstream, route, _ := readExchangeRouting(t, target, "ux-legacy"); upstream != "target-channel:default" || route != "target-channel:default" {
		t.Fatalf("ux-legacy routing = %q/%q, want target-channel:default for the target id and route target", upstream, route)
	}

	// Re-importing the same bundle must be a no-op.
	second, err := Import(context.Background(), target, targetDir(t, target), ImportOptions{Bundle: bundle, Apply: true})
	if err != nil {
		t.Fatalf("second Import() error = %v", err)
	}
	for _, table := range second.Tables {
		if table.Inserted != 0 || table.Updated != 0 {
			t.Fatalf("second import wrote table %s: inserted=%d updated=%d", table.Name, table.Inserted, table.Updated)
		}
	}
	secondCredReport := importedTableReport(t, second, "channel_credentials")
	if secondCredReport.Processed != 3 || secondCredReport.Inserted != 0 || secondCredReport.Updated != 0 || secondCredReport.Deduped != 2 {
		t.Fatalf("second channel_credentials report = %+v, want 0 writes and 2 deduped", secondCredReport)
	}
	after, err := target.ListChannelCredentials("target-channel")
	if err != nil {
		t.Fatalf("ListChannelCredentials() after reimport error = %v", err)
	}
	if len(after) != 3 {
		t.Fatalf("credentials after reimport = %d, want 3", len(after))
	}
	if raw := rawCredentialCiphertext(t, target, "target-channel", inserted.ID); string(raw) == "sk-extra-a" {
		t.Fatal("reimport stored credential key as plaintext")
	}
	_, credentialID, _, selected, _ = readLogRouting(t, target, source.extraTrace)
	if credentialID != inserted.ID || selected != "target-channel:"+inserted.ID {
		t.Fatalf("routing after reimport = credential %q selected %q, want %q", credentialID, selected, inserted.ID)
	}
}

func TestImportChannelCredentialsIntoCreatedChannelPreservesSourceOrder(t *testing.T) {
	source := newCredentialSourceFixture(t)
	bundle := filepath.Join(t.TempDir(), "created-channel.tar")
	if _, err := Export(context.Background(), source.store, source.dir, ExportOptions{
		All: true, Out: bundle, AllowPlaintext: true, Compression: compressionNone,
	}); err != nil {
		t.Fatalf("Export() error = %v", err)
	}

	target := newTargetStore(t)
	if _, err := Import(context.Background(), target, targetDir(t, target), ImportOptions{Bundle: bundle, Apply: true}); err != nil {
		t.Fatalf("Import() error = %v", err)
	}

	// No target collision: the channel and every extra key keep their source ids,
	// positions and order.
	recs, err := target.ListChannelCredentials(source.channelID)
	if err != nil {
		t.Fatalf("ListChannelCredentials() error = %v", err)
	}
	if len(recs) != 3 {
		t.Fatalf("created channel credentials = %+v, want 3", recs)
	}
	wantIDs := []string{"cred-a", "cred-b", "cred-dup"}
	wantPositions := []int{0, 1, 2}
	wantKeys := []string{"sk-extra-a", "sk-extra-b", "sk-target-different"}
	for i, rec := range recs {
		if rec.ID != wantIDs[i] || rec.Position != wantPositions[i] || string(rec.APIKeyCiphertext) != wantKeys[i] {
			t.Fatalf("credential[%d] = %+v, want id=%s position=%d key=%s", i, rec, wantIDs[i], wantPositions[i], wantKeys[i])
		}
	}
	channelID, credentialID, routeTarget, selected, sticky := readLogRouting(t, target, source.extraTrace)
	if channelID != source.channelID || credentialID != "cred-a" || routeTarget != "source-channel:cred-a" ||
		selected != "source-channel:cred-a" || sticky != "source-channel:cred-b" {
		t.Fatalf("created-channel log routing = %q/%q/%q/%q/%q, want unchanged source ids", channelID, credentialID, routeTarget, selected, sticky)
	}
	channelID, credentialID, routeTarget, selected, _ = readLogRouting(t, target, source.legacyTrace)
	if channelID != source.channelID || credentialID != "default" || routeTarget != "source-channel:default" || selected != "source-channel:default" {
		t.Fatalf("created-channel legacy routing = %q/%q/%q/%q, want unchanged source ids with the pool default target id", channelID, credentialID, routeTarget, selected)
	}
}

func TestImportChannelCredentialsFollowCreatedChannelID(t *testing.T) {
	source := newCredentialSourceFixture(t)
	bundle := filepath.Join(t.TempDir(), "colliding-channel.tar")
	if _, err := Export(context.Background(), source.store, source.dir, ExportOptions{
		All: true, Out: bundle, AllowPlaintext: true, Compression: compressionNone,
	}); err != nil {
		t.Fatalf("Export() error = %v", err)
	}

	target := newTargetStore(t)
	// Same channel id, different credential: the resolver must create a new
	// target channel id and the extra keys must follow it.
	if _, err := target.UpsertChannelConfig(store.ChannelConfigRecord{
		ID:               "source-channel",
		Name:             "Colliding Channel",
		BaseURL:          "https://api.example.com/v1",
		ProviderPreset:   "openai",
		APIKeyCiphertext: []byte("sk-other-primary"),
		Enabled:          true,
	}); err != nil {
		t.Fatalf("target UpsertChannelConfig() error = %v", err)
	}

	res, err := Import(context.Background(), target, targetDir(t, target), ImportOptions{Bundle: bundle, Apply: true})
	if err != nil {
		t.Fatalf("Import() error = %v", err)
	}
	if len(res.ChannelsCreated) != 1 {
		t.Fatalf("channels created = %v, want exactly one", res.ChannelsCreated)
	}
	newID := res.ChannelsCreated[0]
	if newID == "source-channel" {
		t.Fatalf("created channel id = %q, want a fresh id for the collision", newID)
	}
	recs, err := target.ListChannelCredentials(newID)
	if err != nil {
		t.Fatalf("ListChannelCredentials(new channel) error = %v", err)
	}
	if len(recs) != 3 {
		t.Fatalf("new channel credentials = %+v, want 3", recs)
	}
	wantIDs := []string{"cred-a", "cred-b", "cred-dup"}
	wantPositions := []int{0, 1, 2}
	for i, rec := range recs {
		if rec.ID != wantIDs[i] || rec.Position != wantPositions[i] {
			t.Fatalf("new channel credential[%d] = %+v, want id=%s position=%d", i, rec, wantIDs[i], wantPositions[i])
		}
	}
	oldRecs, err := target.ListChannelCredentials("source-channel")
	if err != nil {
		t.Fatalf("ListChannelCredentials(old channel) error = %v", err)
	}
	if len(oldRecs) != 0 {
		t.Fatalf("old colliding channel gained credentials: %+v", oldRecs)
	}

	channelID, credentialID, routeTarget, selected, sticky := readLogRouting(t, target, source.extraTrace)
	if channelID != newID || credentialID != "cred-a" || routeTarget != newID+":cred-a" ||
		selected != newID+":cred-a" || sticky != newID+":cred-b" {
		t.Fatalf("collision log routing = %q/%q/%q/%q/%q, want new channel id", channelID, credentialID, routeTarget, selected, sticky)
	}
	channelID, credentialID, routeTarget, selected, _ = readLogRouting(t, target, source.legacyTrace)
	if channelID != newID || credentialID != "default" || routeTarget != newID+":default" || selected != newID+":default" {
		t.Fatalf("collision legacy routing = %q/%q/%q/%q, want new channel pool default target id", channelID, credentialID, routeTarget, selected)
	}
	if upstream, route, _ := readExchangeRouting(t, target, "ux-extra"); upstream != newID+":cred-a" || route != newID+":cred-a" {
		t.Fatalf("collision ux-extra routing = %q/%q, want new channel id", upstream, route)
	}
	if upstream, route, _ := readExchangeRouting(t, target, "ux-legacy"); upstream != newID+":default" || route != newID+":default" {
		t.Fatalf("collision ux-legacy routing = %q/%q, want new channel pool default target id", upstream, route)
	}
}

func TestImportOldBundleWithoutChannelCredentials(t *testing.T) {
	source := newCredentialSourceFixture(t)
	fresh := filepath.Join(t.TempDir(), "fresh.tar")
	if _, err := Export(context.Background(), source.store, source.dir, ExportOptions{
		All: true, Out: fresh, AllowPlaintext: true, Compression: compressionNone,
	}); err != nil {
		t.Fatalf("Export() error = %v", err)
	}
	old := filepath.Join(t.TempDir(), "old.tar")
	rewriteOldBundle(t, fresh, old)

	target := newTargetStore(t)
	result, err := Import(context.Background(), target, targetDir(t, target), ImportOptions{Bundle: old, Apply: true})
	if err != nil {
		t.Fatalf("Import(old bundle) error = %v", err)
	}
	for _, table := range result.Tables {
		if table.Name == "channel_credentials" {
			t.Fatalf("old bundle import produced a channel_credentials report: %+v", table)
		}
	}
	var channelCount int64
	if err := target.TransferQueryRow(context.Background(), `SELECT COUNT(*) FROM channel_configs WHERE id = ?`, source.channelID).Scan(&channelCount); err != nil {
		t.Fatalf("count imported channel: %v", err)
	}
	if channelCount != 1 {
		t.Fatalf("imported channels = %d, want 1", channelCount)
	}
	var credentialCount int64
	if err := target.TransferQueryRow(context.Background(), `SELECT COUNT(*) FROM channel_credentials`).Scan(&credentialCount); err != nil {
		t.Fatalf("count imported credentials: %v", err)
	}
	if credentialCount != 0 {
		t.Fatalf("old bundle imported %d channel credentials, want 0", credentialCount)
	}
}
