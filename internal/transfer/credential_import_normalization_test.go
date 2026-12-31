package transfer

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/kingfs/Trajecta/internal/store"
	"github.com/kingfs/Trajecta/pkg/recordfile"
)

// normFixtureSeedChannel inserts one source or target channel with a plaintext key.
func normFixtureSeedChannel(t *testing.T, st *store.Store, id, baseURL, primaryKey string, at time.Time) {
	t.Helper()
	if _, err := st.UpsertChannelConfig(store.ChannelConfigRecord{
		ID:               id,
		Name:             "Channel " + id,
		BaseURL:          baseURL,
		ProviderPreset:   "openai",
		APIKeyCiphertext: []byte(primaryKey),
		Enabled:          true,
		CreatedAt:        at,
		UpdatedAt:        at,
	}); err != nil {
		t.Fatalf("UpsertChannelConfig(%q) error = %v", id, err)
	}
}

// normFixtureSeedCredential writes one source extra key with an explicit (possibly
// invalid or legacy) id, position and hint. It bypasses the credential store
// on purpose: the bundle fixtures model deployments that already carry such
// rows.
func normFixtureSeedCredential(t *testing.T, st *store.Store, channelID, id, name, key, hint string, position int, at time.Time) {
	t.Helper()
	cipher, err := st.TransferEncryptSecretString(key)
	if err != nil {
		t.Fatalf("TransferEncryptSecretString() error = %v", err)
	}
	stamp := at.UTC().Format(time.RFC3339Nano)
	if _, err := st.TransferExec(context.Background(), `
		INSERT INTO channel_credentials (id, channel_id, name, api_key_ciphertext, api_key_hint, enabled, position, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		id, channelID, name, []byte(cipher), hint, true, position, stamp, stamp); err != nil {
		t.Fatalf("insert source channel credential %s/%s error = %v", channelID, id, err)
	}
}

// normFixtureSeedLog writes one cassette plus its indexed logs row with the given
// routing references.
func normFixtureSeedLog(t *testing.T, st *store.Store, dir, channelID, rel, marker, selected, credential, routeTarget, stickyPrevious string, at time.Time) (path, traceID string) {
	t.Helper()
	path = filepath.Join(dir, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("MkdirAll() error = %v", err)
	}
	body := "# trajecta/v3\n# meta: {\"request_id\":\"" + marker + "\"}\nPOST /v1/chat/completions HTTP/1.1\n\n{}\nHTTP/1.1 200 OK\n\n{}"
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatalf("WriteFile(%q) error = %v", path, err)
	}
	mt := at.Add(-time.Hour)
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
	header.Meta.ChannelID = channelID
	header.Meta.CredentialID = credential
	header.Meta.RouteTargetID = routeTarget
	header.Meta.SelectedUpstreamID = selected
	header.Meta.StickyPreviousUpstreamID = stickyPrevious
	header.Layout.IsStream = false
	header.Usage.TotalTokens = 7
	var err error
	traceID, err = st.UpsertLogWithGroupingAndTraceID(path, header, store.GroupingInfo{SessionID: "sess-" + marker, SessionSource: "header"})
	if err != nil {
		t.Fatalf("UpsertLogWithGroupingAndTraceID() error = %v", err)
	}
	return path, traceID
}

func normFixtureSeedExchange(t *testing.T, st *store.Store, id, traceID, path, upstreamID, routeTarget string, at time.Time) {
	t.Helper()
	if _, err := st.TransferExec(context.Background(), `
		INSERT INTO upstream_exchanges (id, trace_id, cassette_path, upstream_id, route_target, model, endpoint, status_code, started_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		id, traceID, path, upstreamID, routeTarget, "gpt-extra", "/v1/chat/completions", 200, at.Format(time.RFC3339Nano)); err != nil {
		t.Fatalf("insert source upstream_exchange %s error = %v", id, err)
	}
}

func normFixtureSeedSystemEvent(t *testing.T, st *store.Store, id, fingerprint, traceID, upstreamID string, at time.Time) {
	t.Helper()
	stamp := at.Format(time.RFC3339Nano)
	if _, err := st.TransferExec(context.Background(), `
		INSERT INTO system_events (id, fingerprint, source, category, severity, status, title, message, details_json, trace_id, upstream_id, model, occurrence_count, first_seen_at, last_seen_at, created_at, updated_at)
		VALUES (?, ?, 'proxy', 'request', 'warning', 'open', 'event', 'message', '{}', ?, ?, 'gpt-extra', 1, ?, ?, ?, ?)`,
		id, fingerprint, traceID, upstreamID, stamp, stamp, stamp, stamp); err != nil {
		t.Fatalf("insert source system_event %s error = %v", id, err)
	}
}

func normFixtureExportAll(t *testing.T, st *store.Store, dir, name string) string {
	t.Helper()
	bundle := filepath.Join(t.TempDir(), name)
	if _, err := Export(context.Background(), st, dir, ExportOptions{
		All: true, Out: bundle, AllowPlaintext: true, Compression: compressionNone,
	}); err != nil {
		t.Fatalf("Export() error = %v", err)
	}
	return bundle
}

func normFixtureReadSystemEventUpstream(t *testing.T, st *store.Store, id string) string {
	t.Helper()
	var upstream any
	if err := st.TransferQueryRow(context.Background(), `SELECT upstream_id FROM system_events WHERE id = ?`, id).Scan(&upstream); err != nil {
		t.Fatalf("read system_event %s: %v", id, err)
	}
	return anyString(upstream)
}

func TestImportRemapsRouteTargetsForColonChannelID(t *testing.T) {
	source := newTargetStore(t)
	sourceDir := targetDir(t, source)
	at := time.Date(2026, 9, 10, 12, 0, 0, 0, time.UTC)
	const sourceChannelID = "team:prod"

	normFixtureSeedChannel(t, source, sourceChannelID, "https://api.example.com/v1", "sk-colon-primary", at)
	normFixtureSeedCredential(t, source, sourceChannelID, "cred-a", "Key A", "sk-colon-a", "sk-...a", 0, at)
	normFixtureSeedCredential(t, source, sourceChannelID, "cred-b", "Key B", "sk-colon-b", "sk-...b", 1, at.Add(time.Second))

	multiPath, multiTrace := normFixtureSeedLog(t, source, sourceDir, sourceChannelID,
		"colon/2026/09/10/multi.http", "colon-multi",
		"team:prod:cred-a", "cred-a", "team:prod:cred-a", "team:prod:cred-b", at)
	legacyPath, legacyTrace := normFixtureSeedLog(t, source, sourceDir, sourceChannelID,
		"colon/2026/09/10/legacy.http", "colon-legacy",
		"team:prod", "default", "team:prod:default", "", at.Add(time.Minute))
	primaryPath, primaryTrace := normFixtureSeedLog(t, source, sourceDir, sourceChannelID,
		"colon/2026/09/10/primary.http", "colon-primary",
		sourceChannelID, "default", sourceChannelID+":default", "", at.Add(2*time.Minute))

	normFixtureSeedExchange(t, source, "ux-colon-multi", multiTrace, multiPath, "team:prod:cred-a", "team:prod:cred-a", at)
	normFixtureSeedExchange(t, source, "ux-colon-legacy", legacyTrace, legacyPath, "team:prod", "team:prod:default", at)
	normFixtureSeedExchange(t, source, "ux-colon-primary", primaryTrace, primaryPath, sourceChannelID, sourceChannelID+":default", at)
	normFixtureSeedSystemEvent(t, source, "ev-colon-multi", "fp-colon-multi", multiTrace, "team:prod:cred-a", at)
	normFixtureSeedSystemEvent(t, source, "ev-colon-legacy", "fp-colon-legacy", legacyTrace, "team:prod", at)

	bundle := normFixtureExportAll(t, source, sourceDir, "colon-channel.tar")

	target := newTargetStore(t)
	// Same endpoint and primary key under a different id: the natural identity
	// merge changes the source channel id from team:prod to target-team.
	normFixtureSeedChannel(t, target, "target-team", "https://api.example.com/v1/", "sk-colon-primary", at)

	res, err := Import(context.Background(), target, targetDir(t, target), ImportOptions{Bundle: bundle, Apply: true})
	if err != nil {
		t.Fatalf("Import() error = %v", err)
	}
	if len(res.ChannelsCreated) != 0 || len(res.ChannelReuses) != 1 || res.ChannelReuses[0].TargetID != "target-team" {
		t.Fatalf("channel resolution = created %v reused %+v, want natural merge onto target-team", res.ChannelsCreated, res.ChannelReuses)
	}

	channelID, credentialID, routeTarget, selected, sticky := readLogRouting(t, target, multiTrace)
	if channelID != "target-team" || credentialID != "cred-a" || routeTarget != "target-team:cred-a" ||
		selected != "target-team:cred-a" || sticky != "target-team:cred-b" {
		t.Fatalf("multi-key colon log routing = %q/%q/%q/%q/%q, want remapped target-team route targets", channelID, credentialID, routeTarget, selected, sticky)
	}
	channelID, credentialID, routeTarget, selected, sticky = readLogRouting(t, target, legacyTrace)
	if channelID != "target-team" || credentialID != "default" || routeTarget != "target-team:default" ||
		selected != "target-team:default" || sticky != "" {
		t.Fatalf("legacy colon log routing = %q/%q/%q/%q/%q, want target-team:default target id", channelID, credentialID, routeTarget, selected, sticky)
	}
	channelID, credentialID, routeTarget, selected, sticky = readLogRouting(t, target, primaryTrace)
	if channelID != "target-team" || credentialID != "default" || routeTarget != "target-team:default" ||
		selected != "target-team:default" || sticky != "" {
		t.Fatalf("primary colon log routing = %q/%q/%q/%q/%q, want target-team:default target id", channelID, credentialID, routeTarget, selected, sticky)
	}

	if upstream, route, _ := readExchangeRouting(t, target, "ux-colon-multi"); upstream != "target-team:cred-a" || route != "target-team:cred-a" {
		t.Fatalf("ux-colon-multi routing = %q/%q, want target-team:cred-a", upstream, route)
	}
	if upstream, route, _ := readExchangeRouting(t, target, "ux-colon-legacy"); upstream != "target-team:default" || route != "target-team:default" {
		t.Fatalf("ux-colon-legacy routing = %q/%q, want target-team:default", upstream, route)
	}
	if upstream, route, _ := readExchangeRouting(t, target, "ux-colon-primary"); upstream != "target-team:default" || route != "target-team:default" {
		t.Fatalf("ux-colon-primary routing = %q/%q, want target-team:default", upstream, route)
	}
	if got := normFixtureReadSystemEventUpstream(t, target, "ev-colon-multi"); got != "target-team:cred-a" {
		t.Fatalf("ev-colon-multi upstream_id = %q, want target-team:cred-a", got)
	}
	if got := normFixtureReadSystemEventUpstream(t, target, "ev-colon-legacy"); got != "target-team:default" {
		t.Fatalf("ev-colon-legacy upstream_id = %q, want target-team:default", got)
	}
}

func TestImportRemapsInvalidCredentialIDsAndReferences(t *testing.T) {
	source := newTargetStore(t)
	sourceDir := targetDir(t, source)
	at := time.Date(2026, 9, 10, 12, 0, 0, 0, time.UTC)
	const sourceChannelID = "legacy-channel"

	normFixtureSeedChannel(t, source, sourceChannelID, "https://legacy.example.com/v1", "sk-legacy-primary", at)
	invalid := []struct {
		id      string
		key     string
		pos     int
		created time.Time
	}{
		{id: "default", key: "sk-invalid-default", pos: 0, created: at},
		{id: "order", key: "sk-invalid-order", pos: 1, created: at.Add(time.Minute)},
		{id: "a/b", key: "sk-invalid-slash", pos: 2, created: at.Add(2 * time.Minute)},
	}
	for _, cred := range invalid {
		normFixtureSeedCredential(t, source, sourceChannelID, cred.id, "Extra "+cred.id, cred.key, cred.key, cred.pos, cred.created)
	}
	normFixtureSeedCredential(t, source, sourceChannelID, "cred-good", "Good", "sk-good-key", "sk-good-key", 3, at.Add(3*time.Minute))

	traces := map[string]string{}
	for i, cred := range invalid {
		rel := "legacy/2026/09/10/" + []string{"default", "order", "slash"}[i] + ".http"
		_, traceID := normFixtureSeedLog(t, source, sourceDir, sourceChannelID, rel, "invalid-"+[]string{"default", "order", "slash"}[i],
			sourceChannelID+":"+cred.id, cred.id, sourceChannelID+":"+cred.id, "", at.Add(time.Duration(i)*time.Minute))
		traces[cred.id] = traceID
	}
	_, goodTrace := normFixtureSeedLog(t, source, sourceDir, sourceChannelID,
		"legacy/2026/09/10/good.http", "invalid-good",
		sourceChannelID+":cred-good", "cred-good", sourceChannelID+":cred-good", "", at.Add(4*time.Minute))
	_, primaryTrace := normFixtureSeedLog(t, source, sourceDir, sourceChannelID,
		"legacy/2026/09/10/primary.http", "invalid-primary",
		sourceChannelID, "default", sourceChannelID+":default", "", at.Add(5*time.Minute))

	bundle := normFixtureExportAll(t, source, sourceDir, "invalid-credentials.tar")

	target := newTargetStore(t)
	res, err := Import(context.Background(), target, targetDir(t, target), ImportOptions{Bundle: bundle, Apply: true})
	if err != nil {
		t.Fatalf("Import() error = %v", err)
	}
	if len(res.ChannelsCreated) != 1 || res.ChannelsCreated[0] != sourceChannelID {
		t.Fatalf("channels created = %v, want %s", res.ChannelsCreated, sourceChannelID)
	}

	generated := map[string]string{}
	for i, cred := range invalid {
		rec := credentialByKey(t, target, sourceChannelID, cred.key)
		if rec.ID == cred.id {
			t.Fatalf("credential with source id %q kept its invalid id", cred.id)
		}
		if _, err := uuid.Parse(rec.ID); err != nil {
			t.Fatalf("credential for source id %q got non-UUID id %q: %v", cred.id, rec.ID, err)
		}
		if err := store.ValidateChannelCredentialID(rec.ID); err != nil {
			t.Fatalf("generated credential id %q is not valid: %v", rec.ID, err)
		}
		if rec.Position != i {
			t.Fatalf("credential %q position = %d, want %d (import order)", rec.ID, rec.Position, i)
		}
		generated[cred.id] = rec.ID

		channelID, credentialID, routeTarget, selected, sticky := readLogRouting(t, target, traces[cred.id])
		if cred.id == "default" {
			// "default" is the reserved primary credential id; a malformed extra
			// row must not redirect primary history to its fresh UUID.
			wantDefault := sourceChannelID + ":default"
			if channelID != sourceChannelID || credentialID != "default" || routeTarget != wantDefault ||
				selected != wantDefault || sticky != "" {
				t.Fatalf("log for reserved default credential routing = %q/%q/%q/%q/%q, want primary default target",
					channelID, credentialID, routeTarget, selected, sticky)
			}
			continue
		}
		wantTarget := sourceChannelID + ":" + rec.ID
		if channelID != sourceChannelID || credentialID != rec.ID || routeTarget != wantTarget ||
			selected != wantTarget || sticky != "" {
			t.Fatalf("log for source credential %q routing = %q/%q/%q/%q/%q, want credential %q",
				cred.id, channelID, credentialID, routeTarget, selected, sticky, rec.ID)
		}
	}
	good := credentialByKey(t, target, sourceChannelID, "sk-good-key")
	if good.ID != "cred-good" || good.Position != 3 {
		t.Fatalf("valid credential = id %q position %d, want cred-good at position 3", good.ID, good.Position)
	}
	channelID, credentialID, routeTarget, selected, _ := readLogRouting(t, target, goodTrace)
	if channelID != sourceChannelID || credentialID != "cred-good" || routeTarget != sourceChannelID+":cred-good" || selected != sourceChannelID+":cred-good" {
		t.Fatalf("valid credential log routing = %q/%q/%q/%q, want unchanged cred-good", channelID, credentialID, routeTarget, selected)
	}
	// Primary-key history must remain attached to the default credential even
	// though the bundle also carried a malformed extra row with id "default".
	primaryChannel, primaryCredential, primaryRoute, primarySelected, primarySticky := readLogRouting(t, target, primaryTrace)
	if primaryChannel != sourceChannelID || primaryCredential != "default" || primaryRoute != sourceChannelID+":default" ||
		primarySelected != sourceChannelID+":default" || primarySticky != "" {
		t.Fatalf("primary default log routing = %q/%q/%q/%q/%q, want primary default target",
			primaryChannel, primaryCredential, primaryRoute, primarySelected, primarySticky)
	}

	before, err := target.ListChannelCredentials(sourceChannelID)
	if err != nil {
		t.Fatalf("ListChannelCredentials() error = %v", err)
	}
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
	if secondCredReport.Processed != 4 || secondCredReport.Inserted != 0 || secondCredReport.Deduped != 3 || secondCredReport.SkippedUnchanged != 1 {
		t.Fatalf("second channel_credentials report = %+v, want processed=4 inserted=0 deduped=3 skipped_unchanged=1", secondCredReport)
	}
	after, err := target.ListChannelCredentials(sourceChannelID)
	if err != nil {
		t.Fatalf("ListChannelCredentials() after reimport error = %v", err)
	}
	if len(after) != len(before) {
		t.Fatalf("credential count after reimport = %d, want %d", len(after), len(before))
	}
	for _, cred := range invalid {
		if got := credentialByKey(t, target, sourceChannelID, cred.key).ID; got != generated[cred.id] {
			t.Fatalf("credential %q id after reimport = %q, want %q", cred.key, got, generated[cred.id])
		}
	}
}

func TestImportNormalizesCredentialPositionsAndRecomputesHints(t *testing.T) {
	source := newTargetStore(t)
	sourceDir := targetDir(t, source)
	at := time.Date(2026, 9, 10, 12, 0, 0, 0, time.UTC)
	const sourceChannelID = "position-channel"

	normFixtureSeedChannel(t, source, sourceChannelID, "https://pos.example.com/v1", "sk-pos-primary", at)
	// Export order is (position, created_at, id): cred-early, cred-mid, cred-late.
	normFixtureSeedCredential(t, source, sourceChannelID, "cred-early", "Early", "sk-long-secret-abcd", "sk-long-secret-abcd", -3, at)
	normFixtureSeedCredential(t, source, sourceChannelID, "cred-mid", "Mid", "sk-third-key-1234", "sk-third-key-1234", 2, at.Add(time.Minute))
	normFixtureSeedCredential(t, source, sourceChannelID, "cred-late", "Late", "shortkey1234", "shortkey1234", 7, at.Add(2*time.Minute))

	bundle := normFixtureExportAll(t, source, sourceDir, "positions-hints.tar")
	target := newTargetStore(t)
	if _, err := Import(context.Background(), target, targetDir(t, target), ImportOptions{Bundle: bundle, Apply: true}); err != nil {
		t.Fatalf("Import() error = %v", err)
	}

	recs, err := target.ListChannelCredentials(sourceChannelID)
	if err != nil {
		t.Fatalf("ListChannelCredentials() error = %v", err)
	}
	if len(recs) != 3 {
		t.Fatalf("credentials = %+v, want 3", recs)
	}
	want := []struct {
		id, key, hint string
		position      int
	}{
		{id: "cred-early", key: "sk-long-secret-abcd", hint: "sk-...abcd", position: 0},
		{id: "cred-mid", key: "sk-third-key-1234", hint: "sk-...1234", position: 1},
		{id: "cred-late", key: "shortkey1234", hint: "************", position: 2},
	}
	for i, w := range want {
		rec := recs[i]
		if rec.ID != w.id || string(rec.APIKeyCiphertext) != w.key || rec.Position != w.position || rec.APIKeyHint != w.hint {
			t.Fatalf("credential[%d] = id=%q key=%q position=%d hint=%q, want id=%q key=%q position=%d hint=%q",
				i, rec.ID, string(rec.APIKeyCiphertext), rec.Position, rec.APIKeyHint, w.id, w.key, w.position, w.hint)
		}
	}

	// Re-import must not overwrite the recomputed hints with the source's
	// leaked ones and must keep the assigned positions.
	if _, err := Import(context.Background(), target, targetDir(t, target), ImportOptions{Bundle: bundle, Apply: true}); err != nil {
		t.Fatalf("second Import() error = %v", err)
	}
	again, err := target.ListChannelCredentials(sourceChannelID)
	if err != nil {
		t.Fatalf("ListChannelCredentials() after reimport error = %v", err)
	}
	for i, w := range want {
		rec := again[i]
		if rec.ID != w.id || rec.Position != w.position || rec.APIKeyHint != w.hint {
			t.Fatalf("credential[%d] after reimport = id=%q position=%d hint=%q, want id=%q position=%d hint=%q",
				i, rec.ID, rec.Position, rec.APIKeyHint, w.id, w.position, w.hint)
		}
	}
}

func TestImportMergedChannelAppendsPositionsAndMapsDuplicateKey(t *testing.T) {
	source := newTargetStore(t)
	sourceDir := targetDir(t, source)
	at := time.Date(2026, 9, 10, 12, 0, 0, 0, time.UTC)
	const sourceChannelID = "merge-source"

	normFixtureSeedChannel(t, source, sourceChannelID, "https://merge.example.com/v1", "sk-merge-primary", at)
	normFixtureSeedCredential(t, source, sourceChannelID, "src-new-1", "New One", "sk-src-new-one", "sk-src-new-one", -5, at)
	normFixtureSeedCredential(t, source, sourceChannelID, "src-dup", "Dup", "sk-target-seed-3", "sk-target-seed-3", 0, at.Add(time.Minute))
	normFixtureSeedCredential(t, source, sourceChannelID, "src-new-2", "New Two", "sk-src-new-two", "sk-src-new-two", 99, at.Add(2*time.Minute))
	_, dupTrace := normFixtureSeedLog(t, source, sourceDir, sourceChannelID,
		"merge/2026/09/10/dup.http", "merge-dup",
		"merge-source:src-dup", "src-dup", "merge-source:src-dup", "", at)

	bundle := normFixtureExportAll(t, source, sourceDir, "merge-positions.tar")

	target := newTargetStore(t)
	normFixtureSeedChannel(t, target, "merge-target", "https://merge.example.com/v1", "sk-merge-primary", at)
	for _, rec := range []store.ChannelCredentialRecord{
		{ID: "target-seed-1", ChannelID: "merge-target", Name: "Seed 1", APIKeyCiphertext: []byte("sk-target-seed-1"), APIKeyHint: "seed-1", Enabled: true, Position: 1, CreatedAt: at},
		{ID: "target-seed-3", ChannelID: "merge-target", Name: "Seed 3", APIKeyCiphertext: []byte("sk-target-seed-3"), APIKeyHint: "seed-3", Enabled: true, Position: 3, CreatedAt: at},
	} {
		if _, err := target.CreateChannelCredential(rec); err != nil {
			t.Fatalf("target CreateChannelCredential(%s) error = %v", rec.ID, err)
		}
	}

	res, err := Import(context.Background(), target, targetDir(t, target), ImportOptions{Bundle: bundle, Apply: true})
	if err != nil {
		t.Fatalf("Import() error = %v", err)
	}
	if len(res.ChannelsCreated) != 0 || len(res.ChannelReuses) != 1 || res.ChannelReuses[0].TargetID != "merge-target" {
		t.Fatalf("channel resolution = created %v reused %+v, want merge onto merge-target", res.ChannelsCreated, res.ChannelReuses)
	}

	// The target's existing gaps (1 and 3) stay untouched; new keys append
	// after the maximum (3 -> 4, 5) in export order.
	one := credentialByKey(t, target, "merge-target", "sk-target-seed-1")
	if one.ID != "target-seed-1" || one.Position != 1 {
		t.Fatalf("target seed 1 = id %q position %d, want target-seed-1 at 1", one.ID, one.Position)
	}
	three := credentialByKey(t, target, "merge-target", "sk-target-seed-3")
	if three.ID != "target-seed-3" || three.Position != 3 {
		t.Fatalf("target seed 3 = id %q position %d, want target-seed-3 at 3", three.ID, three.Position)
	}
	newOne := credentialByKey(t, target, "merge-target", "sk-src-new-one")
	if newOne.ID != "src-new-1" || newOne.Position != 4 || newOne.APIKeyHint != "sk-...-one" {
		t.Fatalf("src-new-1 = id %q position %d hint %q, want src-new-1 at 4 with recomputed hint", newOne.ID, newOne.Position, newOne.APIKeyHint)
	}
	newTwo := credentialByKey(t, target, "merge-target", "sk-src-new-two")
	if newTwo.ID != "src-new-2" || newTwo.Position != 5 || newTwo.APIKeyHint != "sk-...-two" {
		t.Fatalf("src-new-2 = id %q position %d hint %q, want src-new-2 at 5 with recomputed hint", newTwo.ID, newTwo.Position, newTwo.APIKeyHint)
	}
	recs, err := target.ListChannelCredentials("merge-target")
	if err != nil {
		t.Fatalf("ListChannelCredentials() error = %v", err)
	}
	if len(recs) != 4 {
		t.Fatalf("merged credentials = %+v, want 4 rows (2 seeds + 2 new)", recs)
	}
	credReport := importedTableReport(t, res, "channel_credentials")
	if credReport.Inserted != 2 || credReport.Deduped != 1 {
		t.Fatalf("channel_credentials report = %+v, want inserted=2 deduped=1", credReport)
	}

	channelID, credentialID, routeTarget, selected, sticky := readLogRouting(t, target, dupTrace)
	if channelID != "merge-target" || credentialID != "target-seed-3" || routeTarget != "merge-target:target-seed-3" ||
		selected != "merge-target:target-seed-3" || sticky != "" {
		t.Fatalf("deduped log routing = %q/%q/%q/%q/%q, want mapped onto target-seed-3", channelID, credentialID, routeTarget, selected, sticky)
	}
}

func TestImportDedupeKeyMatchingPrimaryMapsToDefault(t *testing.T) {
	source := newTargetStore(t)
	sourceDir := targetDir(t, source)
	at := time.Date(2026, 9, 10, 12, 0, 0, 0, time.UTC)
	const sourceChannelID = "dup-primary-source"

	normFixtureSeedChannel(t, source, sourceChannelID, "https://dup.example.com/v1", "sk-shared-primary", at)
	normFixtureSeedCredential(t, source, sourceChannelID, "cred-primary-copy", "Primary Copy", "sk-shared-primary", "sk-shared-primary", 0, at)
	path, traceID := normFixtureSeedLog(t, source, sourceDir, sourceChannelID,
		"dup/2026/09/10/primary-copy.http", "dup-primary-copy",
		"dup-primary-source:cred-primary-copy", "cred-primary-copy", "dup-primary-source:cred-primary-copy", "", at)
	normFixtureSeedExchange(t, source, "ux-dup-primary", traceID, path, "dup-primary-source:cred-primary-copy", "dup-primary-source:cred-primary-copy", at)

	bundle := normFixtureExportAll(t, source, sourceDir, "dup-primary.tar")
	target := newTargetStore(t)
	res, err := Import(context.Background(), target, targetDir(t, target), ImportOptions{Bundle: bundle, Apply: true})
	if err != nil {
		t.Fatalf("Import() error = %v", err)
	}
	credReport := importedTableReport(t, res, "channel_credentials")
	if credReport.Inserted != 0 || credReport.Deduped != 1 {
		t.Fatalf("channel_credentials report = %+v, want inserted=0 deduped=1", credReport)
	}
	recs, err := target.ListChannelCredentials(sourceChannelID)
	if err != nil {
		t.Fatalf("ListChannelCredentials() error = %v", err)
	}
	if len(recs) != 0 {
		t.Fatalf("credentials = %+v, want none: the extra key duplicates the primary key", recs)
	}
	channelID, credentialID, routeTarget, selected, sticky := readLogRouting(t, target, traceID)
	if channelID != sourceChannelID || credentialID != "default" || routeTarget != sourceChannelID+":default" ||
		selected != sourceChannelID || sticky != "" {
		t.Fatalf("duplicate-primary log routing = %q/%q/%q/%q/%q, want default credential", channelID, credentialID, routeTarget, selected, sticky)
	}
	if upstream, route, _ := readExchangeRouting(t, target, "ux-dup-primary"); upstream != sourceChannelID || route != sourceChannelID+":default" {
		t.Fatalf("ux-dup-primary routing = %q/%q, want single-key target id and default route target", upstream, route)
	}
}
