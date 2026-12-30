package store

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestChannelCredentialsEncryptAndRoundTrip(t *testing.T) {
	dir := t.TempDir()
	st, err := newSQLiteTestStore(dir)
	if err != nil {
		t.Fatalf("newSQLiteTestStore() error = %v", err)
	}
	defer st.Close()
	if _, err := st.UpsertChannelConfig(ChannelConfigRecord{
		ID: "chan", Name: "Channel", BaseURL: "https://example.invalid/v1", ProviderPreset: "openai", Enabled: true,
		APIKeyCiphertext: []byte("sk-primary"), HeadersJSON: "{}",
	}); err != nil {
		t.Fatalf("UpsertChannelConfig() error = %v", err)
	}

	created, err := st.CreateChannelCredential(ChannelCredentialRecord{
		ChannelID:        "chan",
		ID:               "second",
		Name:             "Backup",
		APIKeyCiphertext: []byte("sk-secondary-secret"),
		APIKeyHint:       "sk-...cret",
		Enabled:          true,
		Position:         -1,
	})
	if err != nil {
		t.Fatalf("CreateChannelCredential() error = %v", err)
	}
	if created.Position != 0 {
		t.Fatalf("appended position = %d, want 0", created.Position)
	}
	var stored []byte
	if err := st.db.QueryRow(`SELECT api_key_ciphertext FROM channel_credentials WHERE channel_id = ? AND id = ?`, "chan", "second").Scan(&stored); err != nil {
		t.Fatalf("read stored ciphertext: %v", err)
	}
	if bytes.Contains(stored, []byte("sk-secondary-secret")) {
		t.Fatalf("stored ciphertext exposes the plaintext key: %q", stored)
	}

	records, err := st.ListChannelCredentials("chan")
	if err != nil {
		t.Fatalf("ListChannelCredentials() error = %v", err)
	}
	if len(records) != 1 || string(records[0].APIKeyCiphertext) != "sk-secondary-secret" || records[0].Name != "Backup" {
		t.Fatalf("listed credentials = %+v", records)
	}

	// Append a third key and reorder the extras.
	if _, err := st.CreateChannelCredential(ChannelCredentialRecord{
		ChannelID: "chan", ID: "third", Name: "Third", APIKeyCiphertext: []byte("sk-third"), APIKeyHint: "sk-...hird", Enabled: true, Position: -1,
	}); err != nil {
		t.Fatalf("CreateChannelCredential(third) error = %v", err)
	}
	if err := st.UpdateChannelCredentialPositions("chan", []string{"third", "second"}); err != nil {
		t.Fatalf("UpdateChannelCredentialPositions() error = %v", err)
	}
	records, err = st.ListChannelCredentials("chan")
	if err != nil {
		t.Fatalf("ListChannelCredentials() after reorder error = %v", err)
	}
	if len(records) != 2 || records[0].ID != "third" || records[1].ID != "second" {
		t.Fatalf("reordered credentials = %+v, want third, second", records)
	}
	if err := st.UpdateChannelCredentialPositions("chan", []string{"third"}); err == nil {
		t.Fatal("UpdateChannelCredentialPositions accepted a partial order")
	}

	disabled := false
	renamed, err := st.UpdateChannelCredentialProfile("chan", "third", strPtr("Paused"), &disabled, nil)
	if err != nil || renamed.Enabled || renamed.Name != "Paused" {
		t.Fatalf("UpdateChannelCredentialProfile() = %+v, err=%v", renamed, err)
	}
	replaced, err := st.ReplaceChannelCredentialKey("chan", "second", "sk-rotated", "sk-...ated")
	if err != nil || string(replaced.APIKeyCiphertext) != "sk-rotated" || replaced.APIKeyHint != "sk-...ated" {
		t.Fatalf("ReplaceChannelCredentialKey() = %+v, err=%v", replaced, err)
	}

	if err := st.DeleteChannelCredential("chan", "third"); err != nil {
		t.Fatalf("DeleteChannelCredential() error = %v", err)
	}
	if err := st.DeleteChannelCredential("chan", "third"); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("second DeleteChannelCredential() error = %v, want no rows", err)
	}

	// Deleting the channel removes its extra keys as well.
	if err := st.DeleteChannelConfig("chan"); err != nil {
		t.Fatalf("DeleteChannelConfig() error = %v", err)
	}
	remaining, err := st.ListChannelCredentials("chan")
	if err != nil {
		t.Fatalf("ListChannelCredentials() after channel delete error = %v", err)
	}
	if len(remaining) != 0 {
		t.Fatalf("credentials after channel delete = %+v, want none", remaining)
	}
}

// --- helpers -----------------------------------------------------------------

// The prefix makes the value look encrypted to the local secret box, but the
// envelope is unsupported, so any decrypt path fails while metadata reads work.
const brokenCredentialCiphertext = "tlsec:not-a-supported-envelope"

func newCredentialTestStore(t *testing.T) *Store {
	t.Helper()
	st, err := newSQLiteTestStore(t.TempDir())
	if err != nil {
		t.Fatalf("newSQLiteTestStore() error = %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st
}

func createTestChannel(t *testing.T, st *Store, id string) {
	t.Helper()
	if _, err := st.UpsertChannelConfig(ChannelConfigRecord{
		ID: id, Name: "Channel " + id, BaseURL: "https://example.invalid/" + id,
		ProviderPreset: "openai", Enabled: true,
		APIKeyCiphertext: []byte("sk-primary-" + id), HeadersJSON: "{}",
	}); err != nil {
		t.Fatalf("UpsertChannelConfig(%q) error = %v", id, err)
	}
}

func seedChannelWithModelAndCredential(t *testing.T, st *Store, id string) {
	t.Helper()
	createTestChannel(t, st, id)
	if _, err := st.UpsertChannelModel(id, ChannelModelRecord{Model: "model-" + id, Enabled: true, Source: "manual"}); err != nil {
		t.Fatalf("UpsertChannelModel(%q) error = %v", id, err)
	}
	if _, err := st.CreateChannelCredential(ChannelCredentialRecord{
		ChannelID: id, ID: "cred-" + id, Name: "Extra " + id,
		APIKeyCiphertext: []byte("sk-extra-" + id), APIKeyHint: "sk-...xtra",
		Enabled: true, Position: 0,
	}); err != nil {
		t.Fatalf("CreateChannelCredential(%q) error = %v", id, err)
	}
}

func rawInsertChannelCredential(t *testing.T, st *Store, id, channelID, name string, ciphertext []byte, hint string, enabled bool, position int, createdAt time.Time) {
	t.Helper()
	ts := createdAt.UTC().Format(timeLayout)
	if _, err := st.db.Exec(`INSERT INTO channel_credentials
		(id, channel_id, name, api_key_ciphertext, api_key_hint, enabled, position, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		id, channelID, name, ciphertext, hint, enabled, position, ts, ts); err != nil {
		t.Fatalf("insert raw channel credential %q error = %v", id, err)
	}
}

func channelCredentialMetadataIDs(records []ChannelCredentialMetadata) []string {
	ids := make([]string, len(records))
	for i, record := range records {
		ids[i] = record.ID
	}
	return ids
}

func assertCredentialMetadataPositions(t *testing.T, st *Store, channelID string, wantIDs []string, wantPositions []int) {
	t.Helper()
	records, err := st.ListChannelCredentialMetadata(channelID)
	if err != nil {
		t.Fatalf("ListChannelCredentialMetadata(%q) error = %v", channelID, err)
	}
	if got := channelCredentialMetadataIDs(records); !slices.Equal(got, wantIDs) {
		t.Fatalf("metadata ids = %v, want %v (records=%+v)", got, wantIDs, records)
	}
	for i, record := range records {
		if record.Position != wantPositions[i] {
			t.Fatalf("metadata position for %s = %d, want %d", record.ID, record.Position, wantPositions[i])
		}
	}
}

// --- metadata reads decoupled from key decryption ----------------------------

func TestChannelCredentialMetadataDecouplesFromKeyDecryption(t *testing.T) {
	st := newCredentialTestStore(t)
	createTestChannel(t, st, "chan")
	t0 := time.Date(2026, 2, 3, 4, 5, 6, 0, time.UTC)
	t1 := t0.Add(time.Minute)
	t2 := t1.Add(time.Minute)

	mustCreateCredential := func(record ChannelCredentialRecord) ChannelCredentialRecord {
		t.Helper()
		created, err := st.CreateChannelCredential(record)
		if err != nil {
			t.Fatalf("CreateChannelCredential(%q) error = %v", record.ID, err)
		}
		return created
	}
	mustCreateCredential(ChannelCredentialRecord{
		ChannelID: "chan", ID: "a", Name: "First", APIKeyCiphertext: []byte("sk-a"),
		APIKeyHint: "sk-...a", Enabled: true, Position: 0, CreatedAt: t0,
	})
	rawInsertChannelCredential(t, st, "broken", "chan", "Broken", []byte(brokenCredentialCiphertext), "sk-...oken", false, 1, t1)
	mustCreateCredential(ChannelCredentialRecord{
		ChannelID: "chan", ID: "c", Name: "Third", APIKeyCiphertext: []byte("sk-c"),
		APIKeyHint: "sk-...c", Enabled: true, Position: 2, CreatedAt: t2,
	})

	metadata, err := st.ListChannelCredentialMetadata("chan")
	if err != nil {
		t.Fatalf("ListChannelCredentialMetadata() error = %v, want success without decrypting", err)
	}
	if got := channelCredentialMetadataIDs(metadata); !slices.Equal(got, []string{"a", "broken", "c"}) {
		t.Fatalf("metadata ids = %v, want [a broken c]", got)
	}
	broken := metadata[1]
	if broken.ChannelID != "chan" || broken.Name != "Broken" || broken.APIKeyHint != "sk-...oken" ||
		broken.Enabled || broken.Position != 1 || !broken.CreatedAt.Equal(t1) || !broken.UpdatedAt.Equal(t1) {
		t.Fatalf("broken metadata = %+v, want name/hint/enabled/position/timestamps preserved", broken)
	}

	gotBroken, err := st.GetChannelCredentialMetadata("chan", "broken")
	if err != nil {
		t.Fatalf("GetChannelCredentialMetadata(broken) error = %v, want success", err)
	}
	if gotBroken.ID != "broken" || gotBroken.Name != "Broken" || gotBroken.APIKeyHint != "sk-...oken" || gotBroken.Position != 1 {
		t.Fatalf("GetChannelCredentialMetadata(broken) = %+v", gotBroken)
	}

	if _, err := st.GetChannelCredentialMetadata("chan", "missing"); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("GetChannelCredentialMetadata(missing) error = %v, want sql.ErrNoRows", err)
	}
	if _, err := st.GetChannelCredentialMetadata("other", "broken"); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("GetChannelCredentialMetadata(other channel) error = %v, want sql.ErrNoRows", err)
	}

	// The decrypting reads still fail for the channel because of the broken row.
	if _, err := st.ListChannelCredentials("chan"); err == nil {
		t.Fatal("ListChannelCredentials() succeeded with an undecryptable row")
	} else if IsChannelCredentialValidationError(err) {
		t.Fatalf("ListChannelCredentials() decrypt error was wrapped as validation: %v", err)
	}
	if _, err := st.GetChannelCredential("chan", "broken"); err == nil {
		t.Fatal("GetChannelCredential(broken) succeeded")
	} else if IsChannelCredentialValidationError(err) {
		t.Fatalf("GetChannelCredential(broken) decrypt error was wrapped as validation: %v", err)
	}
	// A healthy row is still readable on its own while a sibling is unreadable.
	healthy, err := st.GetChannelCredential("chan", "a")
	if err != nil || string(healthy.APIKeyCiphertext) != "sk-a" {
		t.Fatalf("GetChannelCredential(a) = %+v, err=%v", healthy, err)
	}
}

func TestChannelCredentialMetadataOrderMatchesListOrder(t *testing.T) {
	st := newCredentialTestStore(t)
	createTestChannel(t, st, "order")
	t0 := time.Date(2026, 2, 3, 4, 5, 6, 0, time.UTC)
	t1 := t0.Add(time.Minute)

	create := func(id string, position int, createdAt time.Time) {
		t.Helper()
		if _, err := st.CreateChannelCredential(ChannelCredentialRecord{
			ChannelID: "order", ID: id, Name: id, APIKeyCiphertext: []byte("sk-" + id),
			APIKeyHint: "sk-..." + id, Enabled: true, Position: position, CreatedAt: createdAt,
		}); err != nil {
			t.Fatalf("CreateChannelCredential(%q) error = %v", id, err)
		}
	}
	create("z", 0, t1)
	create("a", 0, t1)
	create("m", 0, t0) // same position as a/z but earlier created_at
	create("p", 2, t0) // larger position

	wantIDs := []string{"m", "a", "z", "p"}
	metadata, err := st.ListChannelCredentialMetadata("order")
	if err != nil {
		t.Fatalf("ListChannelCredentialMetadata() error = %v", err)
	}
	if got := channelCredentialMetadataIDs(metadata); !slices.Equal(got, wantIDs) {
		t.Fatalf("metadata order = %v, want %v", got, wantIDs)
	}
	records, err := st.ListChannelCredentials("order")
	if err != nil {
		t.Fatalf("ListChannelCredentials() error = %v", err)
	}
	var decryptedIDs []string
	for _, record := range records {
		decryptedIDs = append(decryptedIDs, record.ID)
		if string(record.APIKeyCiphertext) != "sk-"+record.ID {
			t.Fatalf("credential %s key = %q", record.ID, record.APIKeyCiphertext)
		}
	}
	if !slices.Equal(decryptedIDs, wantIDs) {
		t.Fatalf("decrypted order = %v, want %v", decryptedIDs, wantIDs)
	}
}

// --- writes work even when a sibling row cannot be decrypted -----------------

func TestChannelCredentialWritesWorkWithUndecryptableRow(t *testing.T) {
	st := newCredentialTestStore(t)
	createTestChannel(t, st, "chan")
	t0 := time.Date(2026, 2, 3, 4, 5, 6, 0, time.UTC)
	create := func(id string, position int, createdAt time.Time) {
		t.Helper()
		if _, err := st.CreateChannelCredential(ChannelCredentialRecord{
			ChannelID: "chan", ID: id, Name: "Name " + id, APIKeyCiphertext: []byte("sk-" + id),
			APIKeyHint: "sk-..." + id, Enabled: true, Position: position, CreatedAt: createdAt,
		}); err != nil {
			t.Fatalf("CreateChannelCredential(%q) error = %v", id, err)
		}
	}
	create("a", 0, t0)
	rawInsertChannelCredential(t, st, "broken", "chan", "Broken", []byte(brokenCredentialCiphertext), "sk-...oken", true, 1, t0.Add(time.Minute))
	create("c", 2, t0.Add(2*time.Minute))
	create("d", 3, t0.Add(3*time.Minute))

	// Profile update uses metadata, never decrypts the old key.
	newName := "Broken Renamed"
	disabled := false
	samePosition := 1
	updated, err := st.UpdateChannelCredentialProfile("chan", "broken", &newName, &disabled, &samePosition)
	if err != nil {
		t.Fatalf("UpdateChannelCredentialProfile(broken) error = %v", err)
	}
	if updated.ID != "broken" || updated.ChannelID != "chan" || updated.Name != newName ||
		updated.Enabled || updated.Position != 1 || updated.APIKeyHint != "sk-...oken" ||
		!updated.CreatedAt.Equal(t0.Add(time.Minute)) || len(updated.APIKeyCiphertext) != 0 {
		t.Fatalf("updated profile = %+v, want metadata with empty decrypted key", updated)
	}

	// Reorder uses metadata only.
	if err := st.UpdateChannelCredentialPositions("chan", []string{"d", "c", "broken", "a"}); err != nil {
		t.Fatalf("UpdateChannelCredentialPositions() with undecryptable row error = %v", err)
	}
	assertCredentialMetadataPositions(t, st, "chan", []string{"d", "c", "broken", "a"}, []int{0, 1, 2, 3})

	// Delete uses metadata only and compacts the remaining positions.
	if err := st.DeleteChannelCredential("chan", "c"); err != nil {
		t.Fatalf("DeleteChannelCredential(c) with undecryptable row error = %v", err)
	}
	assertCredentialMetadataPositions(t, st, "chan", []string{"d", "broken", "a"}, []int{0, 1, 2})
	if err := st.DeleteChannelCredential("chan", "c"); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("second DeleteChannelCredential(c) error = %v, want sql.ErrNoRows", err)
	}

	// Key replacement never decrypts the old value, and it can also repair a
	// row whose previous ciphertext was unreadable.
	replaced, err := st.ReplaceChannelCredentialKey("chan", "a", "sk-rotated-a", "sk-...ed-a")
	if err != nil {
		t.Fatalf("ReplaceChannelCredentialKey(a) with undecryptable sibling error = %v", err)
	}
	if string(replaced.APIKeyCiphertext) != "sk-rotated-a" || replaced.APIKeyHint != "sk-...ed-a" ||
		replaced.Name != "Name a" || replaced.Position != 2 || replaced.Enabled != true {
		t.Fatalf("ReplaceChannelCredentialKey(a) = %+v", replaced)
	}
	repaired, err := st.ReplaceChannelCredentialKey("chan", "broken", "sk-repaired", "sk-...ired")
	if err != nil {
		t.Fatalf("ReplaceChannelCredentialKey(broken) error = %v", err)
	}
	if string(repaired.APIKeyCiphertext) != "sk-repaired" || repaired.APIKeyHint != "sk-...ired" ||
		repaired.Name != newName || repaired.Position != 1 || repaired.Enabled {
		t.Fatalf("ReplaceChannelCredentialKey(broken) = %+v", repaired)
	}

	// The repaired row is decryptable now, so both list variants agree.
	records, err := st.ListChannelCredentials("chan")
	if err != nil {
		t.Fatalf("ListChannelCredentials() after repair error = %v", err)
	}
	if len(records) != 3 || records[0].ID != "d" || records[1].ID != "broken" || records[2].ID != "a" {
		t.Fatalf("credentials after repair = %+v, want d, broken, a", records)
	}
	if string(records[1].APIKeyCiphertext) != "sk-repaired" || string(records[2].APIKeyCiphertext) != "sk-rotated-a" {
		t.Fatalf("repaired/rotated keys = %q / %q", records[1].APIKeyCiphertext, records[2].APIKeyCiphertext)
	}
}

// --- create semantics --------------------------------------------------------

func TestCreateChannelCredentialDefaultsAndExplicitPositions(t *testing.T) {
	st := newCredentialTestStore(t)
	createTestChannel(t, st, "chan")

	create := func(record ChannelCredentialRecord) ChannelCredentialRecord {
		t.Helper()
		created, err := st.CreateChannelCredential(record)
		if err != nil {
			t.Fatalf("CreateChannelCredential(%q) error = %v", record.ID, err)
		}
		return created
	}
	first := create(ChannelCredentialRecord{ChannelID: "chan", ID: "first", APIKeyCiphertext: []byte("sk-first"), Enabled: true, Position: -1})
	second := create(ChannelCredentialRecord{ChannelID: "chan", ID: "second", APIKeyCiphertext: []byte("sk-second"), Enabled: true, Position: -1})
	third := create(ChannelCredentialRecord{ChannelID: "chan", ID: "third", APIKeyCiphertext: []byte("sk-third"), Enabled: true, Position: -1})
	if first.Position != 0 || second.Position != 1 || third.Position != 2 {
		t.Fatalf("appended positions = %d,%d,%d, want 0,1,2", first.Position, second.Position, third.Position)
	}
	generated := create(ChannelCredentialRecord{ChannelID: "chan", ID: "   ", APIKeyCiphertext: []byte("sk-generated"), Enabled: true, Position: -1})
	if strings.TrimSpace(generated.ID) == "" || generated.ID == "default" || generated.ID == "order" {
		t.Fatalf("generated credential id = %q", generated.ID)
	}
	if generated.Position != 3 {
		t.Fatalf("generated row position = %d, want 3", generated.Position)
	}
	// Explicit positions are accepted and never reorder existing rows.
	explicit := create(ChannelCredentialRecord{ChannelID: "chan", ID: "explicit", APIKeyCiphertext: []byte("sk-explicit"), Enabled: true, Position: 0})
	if explicit.Position != 0 {
		t.Fatalf("explicit position = %d, want 0", explicit.Position)
	}
	next := create(ChannelCredentialRecord{ChannelID: "chan", ID: "next", APIKeyCiphertext: []byte("sk-next"), Enabled: true, Position: -1})
	if next.Position != 4 {
		t.Fatalf("append after explicit insert position = %d, want 4", next.Position)
	}
	metadata, err := st.ListChannelCredentialMetadata("chan")
	if err != nil {
		t.Fatalf("ListChannelCredentialMetadata() error = %v", err)
	}
	positions := map[string]int{}
	for _, record := range metadata {
		positions[record.ID] = record.Position
	}
	for id, want := range map[string]int{"first": 0, "second": 1, "third": 2, generated.ID: 3, "explicit": 0, "next": 4} {
		if positions[id] != want {
			t.Fatalf("position of %s = %d, want %d (all=%v)", id, positions[id], want, positions)
		}
	}
}

func TestUpsertImportedChannelCredentialRoundTrip(t *testing.T) {
	st := newCredentialTestStore(t)
	createTestChannel(t, st, "chan")
	t0 := time.Date(2026, 2, 3, 4, 5, 6, 0, time.UTC)
	t1 := t0.Add(time.Minute)
	t2 := t1.Add(time.Minute)

	if err := st.UpsertImportedChannelCredential(ChannelCredentialRecord{
		ID: "imp-1", ChannelID: "chan", Name: "Imported", APIKeyCiphertext: []byte("sk-imported"),
		APIKeyHint: "sk-...rted", Enabled: false, Position: 2, CreatedAt: t0, UpdatedAt: t1,
	}); err != nil {
		t.Fatalf("UpsertImportedChannelCredential() error = %v", err)
	}
	metadata, err := st.GetChannelCredentialMetadata("chan", "imp-1")
	if err != nil {
		t.Fatalf("GetChannelCredentialMetadata() error = %v", err)
	}
	if metadata.Name != "Imported" || metadata.APIKeyHint != "sk-...rted" || metadata.Enabled ||
		metadata.Position != 2 || !metadata.CreatedAt.Equal(t0) || !metadata.UpdatedAt.Equal(t1) {
		t.Fatalf("imported metadata = %+v", metadata)
	}
	record, err := st.GetChannelCredential("chan", "imp-1")
	if err != nil || string(record.APIKeyCiphertext) != "sk-imported" {
		t.Fatalf("GetChannelCredential(imp-1) = %+v, err=%v", record, err)
	}

	// A second import of the same (channel_id, id) updates the key and profile
	// while keeping the original creation time, as ON CONFLICT ... DO UPDATE did.
	if err := st.UpsertImportedChannelCredential(ChannelCredentialRecord{
		ID: "imp-1", ChannelID: "chan", Name: "Imported v2", APIKeyCiphertext: []byte("sk-imported-v2"),
		APIKeyHint: "sk-...d-v2", Enabled: true, Position: 3, CreatedAt: t0, UpdatedAt: t2,
	}); err != nil {
		t.Fatalf("second UpsertImportedChannelCredential() error = %v", err)
	}
	metadata, err = st.GetChannelCredentialMetadata("chan", "imp-1")
	if err != nil {
		t.Fatalf("GetChannelCredentialMetadata() after update error = %v", err)
	}
	if metadata.Name != "Imported v2" || metadata.APIKeyHint != "sk-...d-v2" || !metadata.Enabled ||
		metadata.Position != 3 || !metadata.CreatedAt.Equal(t0) || !metadata.UpdatedAt.Equal(t2) {
		t.Fatalf("updated imported metadata = %+v", metadata)
	}
	record, err = st.GetChannelCredential("chan", "imp-1")
	if err != nil || string(record.APIKeyCiphertext) != "sk-imported-v2" {
		t.Fatalf("GetChannelCredential(imp-1) after update = %+v, err=%v", record, err)
	}
}

// --- delete compaction -------------------------------------------------------

func TestDeleteChannelCredentialCompactsPositions(t *testing.T) {
	st := newCredentialTestStore(t)
	createTestChannel(t, st, "chan")
	createTestChannel(t, st, "other")
	t0 := time.Date(2026, 2, 3, 4, 5, 6, 0, time.UTC)
	create := func(channelID, id string, position int, createdAt time.Time) {
		t.Helper()
		if _, err := st.CreateChannelCredential(ChannelCredentialRecord{
			ChannelID: channelID, ID: id, Name: id, APIKeyCiphertext: []byte("sk-" + id),
			APIKeyHint: "sk-..." + id, Enabled: true, Position: position, CreatedAt: createdAt,
		}); err != nil {
			t.Fatalf("CreateChannelCredential(%q) error = %v", id, err)
		}
	}
	create("chan", "a", 0, t0)
	create("chan", "b", 5, t0.Add(2*time.Minute))
	create("chan", "c", 5, t0.Add(time.Minute)) // same position as b, earlier created_at
	create("chan", "d", 9, t0)
	create("other", "o", 4, t0)

	// a is deleted; remaining are ordered by (position, created_at, id):
	// c (pos 5, t1), b (pos 5, t2), d (pos 9).
	if err := st.DeleteChannelCredential("chan", "a"); err != nil {
		t.Fatalf("DeleteChannelCredential(a) error = %v", err)
	}
	assertCredentialMetadataPositions(t, st, "chan", []string{"c", "b", "d"}, []int{0, 1, 2})
	assertCredentialMetadataPositions(t, st, "other", []string{"o"}, []int{4})

	// Deleting the current first row compacts again.
	if err := st.DeleteChannelCredential("chan", "c"); err != nil {
		t.Fatalf("DeleteChannelCredential(c) error = %v", err)
	}
	assertCredentialMetadataPositions(t, st, "chan", []string{"b", "d"}, []int{0, 1})
	if err := st.DeleteChannelCredential("chan", "c"); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("second DeleteChannelCredential(c) error = %v, want sql.ErrNoRows", err)
	}
	assertCredentialMetadataPositions(t, st, "chan", []string{"b", "d"}, []int{0, 1})

	if err := st.DeleteChannelCredential("chan", "b"); err != nil {
		t.Fatalf("DeleteChannelCredential(b) error = %v", err)
	}
	assertCredentialMetadataPositions(t, st, "chan", []string{"d"}, []int{0})
	if err := st.DeleteChannelCredential("chan", "d"); err != nil {
		t.Fatalf("DeleteChannelCredential(d) error = %v", err)
	}
	assertCredentialMetadataPositions(t, st, "chan", []string{}, []int{})
	if err := st.DeleteChannelCredential("chan", "missing"); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("DeleteChannelCredential(missing) error = %v, want sql.ErrNoRows", err)
	}
}

// --- validation errors -------------------------------------------------------

func assertChannelCredentialValidationError(t *testing.T, err error, secret string) {
	t.Helper()
	if err == nil {
		t.Fatal("expected a validation error, got nil")
	}
	if !IsChannelCredentialValidationError(err) {
		t.Fatalf("error %v is not a ChannelCredentialValidationError", err)
	}
	if secret != "" && strings.Contains(err.Error(), secret) {
		t.Fatalf("validation error leaks the API key plaintext: %v", err)
	}
}

func TestChannelCredentialValidationErrors(t *testing.T) {
	st := newCredentialTestStore(t)
	createTestChannel(t, st, "chan")
	const secret = "sk-super-secret-value"

	// Direct ID validation rejects every documented shape and returns the
	// typed error.
	if err := ValidateChannelCredentialID("valid-cred-1"); err != nil {
		t.Fatalf("ValidateChannelCredentialID(valid) error = %v", err)
	}
	for _, id := range []string{"", "   ", "default", "order", "DEFAULT", "bad id", "bad/id", `bad\id`, "bad:id", " pad ", "line\nbreak", "tab\tid", ".", ".."} {
		assertChannelCredentialValidationError(t, ValidateChannelCredentialID(id), "")
	}

	// Create validation: required fields, invalid/reserved ids, invalid position.
	invalidCreates := []struct {
		name   string
		record ChannelCredentialRecord
	}{
		{name: "missing channel", record: ChannelCredentialRecord{ID: "cred", APIKeyCiphertext: []byte(secret)}},
		{name: "missing api key", record: ChannelCredentialRecord{ChannelID: "chan", ID: "cred"}},
		{name: "invalid position", record: ChannelCredentialRecord{ChannelID: "chan", ID: "cred", APIKeyCiphertext: []byte(secret), Position: -2}},
		{name: "reserved id default", record: ChannelCredentialRecord{ChannelID: "chan", ID: "default", APIKeyCiphertext: []byte(secret)}},
		{name: "reserved id order", record: ChannelCredentialRecord{ChannelID: "chan", ID: "order", APIKeyCiphertext: []byte(secret)}},
		{name: "whitespace in id", record: ChannelCredentialRecord{ChannelID: "chan", ID: "bad id", APIKeyCiphertext: []byte(secret)}},
		{name: "padded id", record: ChannelCredentialRecord{ChannelID: "chan", ID: " cred ", APIKeyCiphertext: []byte(secret)}},
		{name: "slash in id", record: ChannelCredentialRecord{ChannelID: "chan", ID: "bad/id", APIKeyCiphertext: []byte(secret)}},
		{name: "colon in id", record: ChannelCredentialRecord{ChannelID: "chan", ID: "bad:id", APIKeyCiphertext: []byte(secret)}},
		{name: "control in id", record: ChannelCredentialRecord{ChannelID: "chan", ID: "bad\nid", APIKeyCiphertext: []byte(secret)}},
	}
	for _, tc := range invalidCreates {
		t.Run("create "+tc.name, func(t *testing.T) {
			_, err := st.CreateChannelCredential(tc.record)
			assertChannelCredentialValidationError(t, err, secret)
		})
	}
	records, err := st.ListChannelCredentialMetadata("chan")
	if err != nil {
		t.Fatalf("ListChannelCredentialMetadata() error = %v", err)
	}
	if len(records) != 0 {
		t.Fatalf("invalid creates stored rows: %+v", records)
	}

	// Create accepts a clean record; a duplicate id is a storage error, not a
	// validation error, and is returned unwrapped.
	if _, err := st.CreateChannelCredential(ChannelCredentialRecord{
		ChannelID: "chan", ID: "dup", APIKeyCiphertext: []byte(secret), Enabled: true,
	}); err != nil {
		t.Fatalf("CreateChannelCredential(dup) error = %v", err)
	}
	if _, err := st.CreateChannelCredential(ChannelCredentialRecord{
		ChannelID: "chan", ID: "dup", APIKeyCiphertext: []byte("sk-other-secret"),
	}); err == nil {
		t.Fatal("duplicate CreateChannelCredential succeeded")
	} else if IsChannelCredentialValidationError(err) {
		t.Fatalf("duplicate id storage error was wrapped as validation: %v", err)
	}

	// Upsert validation: non-empty valid id, required key/channel, valid position.
	invalidUpserts := []struct {
		name   string
		record ChannelCredentialRecord
	}{
		{name: "missing channel", record: ChannelCredentialRecord{ID: "imp", APIKeyCiphertext: []byte(secret)}},
		{name: "missing id", record: ChannelCredentialRecord{ChannelID: "chan", APIKeyCiphertext: []byte(secret)}},
		{name: "missing api key", record: ChannelCredentialRecord{ChannelID: "chan", ID: "imp"}},
		{name: "invalid position", record: ChannelCredentialRecord{ChannelID: "chan", ID: "imp", APIKeyCiphertext: []byte(secret), Position: -2}},
		{name: "reserved id", record: ChannelCredentialRecord{ChannelID: "chan", ID: "default", APIKeyCiphertext: []byte(secret)}},
		{name: "reserved order id", record: ChannelCredentialRecord{ChannelID: "chan", ID: "order", APIKeyCiphertext: []byte(secret)}},
		{name: "invalid id characters", record: ChannelCredentialRecord{ChannelID: "chan", ID: "bad:id", APIKeyCiphertext: []byte(secret)}},
		{name: "padded id", record: ChannelCredentialRecord{ChannelID: "chan", ID: " imp ", APIKeyCiphertext: []byte(secret)}},
	}
	for _, tc := range invalidUpserts {
		t.Run("upsert "+tc.name, func(t *testing.T) {
			err := st.UpsertImportedChannelCredential(tc.record)
			assertChannelCredentialValidationError(t, err, secret)
		})
	}

	// Profile/replacement/order validation.
	badPosition := -2
	if _, err := st.UpdateChannelCredentialProfile("chan", "dup", nil, nil, &badPosition); err == nil {
		t.Fatal("UpdateChannelCredentialProfile accepted position -2")
	} else {
		assertChannelCredentialValidationError(t, err, secret)
	}
	if _, err := st.ReplaceChannelCredentialKey("chan", "dup", "   ", "sk-..."); err == nil {
		t.Fatal("ReplaceChannelCredentialKey accepted an empty api key")
	} else {
		assertChannelCredentialValidationError(t, err, secret)
	}
	if _, err := st.CreateChannelCredential(ChannelCredentialRecord{
		ChannelID: "chan", ID: "second", APIKeyCiphertext: []byte("sk-second"), Enabled: true, Position: 1,
	}); err != nil {
		t.Fatalf("CreateChannelCredential(second) error = %v", err)
	}
	for _, ordered := range [][]string{
		{},                      // count mismatch
		{"dup"},                 // count mismatch
		{"dup", "dup"},          // duplicate
		{"dup", "missing"},      // unknown
		{"bad/id", "missing"},   // unknown invalid id
		{"dup", "dup", "extra"}, // count mismatch
	} {
		err := st.UpdateChannelCredentialPositions("chan", ordered)
		assertChannelCredentialValidationError(t, err, secret)
	}

	// Required/missing list inputs are validation errors; missing rows stay
	// sql.ErrNoRows.
	if _, err := st.ListChannelCredentials("  "); err == nil {
		t.Fatal("ListChannelCredentials accepted an empty channel id")
	} else {
		assertChannelCredentialValidationError(t, err, "")
	}
	if _, err := st.ListChannelCredentialMetadata("  "); err == nil {
		t.Fatal("ListChannelCredentialMetadata accepted an empty channel id")
	} else {
		assertChannelCredentialValidationError(t, err, "")
	}
	if _, err := st.GetChannelCredentialMetadata("chan", "missing"); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("GetChannelCredentialMetadata(missing) error = %v, want sql.ErrNoRows", err)
	}
}

// --- DeleteChannelConfig atomicity ------------------------------------------

func TestDeleteChannelConfigRemovesOwnedRows(t *testing.T) {
	st := newCredentialTestStore(t)
	seedChannelWithModelAndCredential(t, st, "chan")
	seedChannelWithModelAndCredential(t, st, "keep")

	if err := st.DeleteChannelConfig("chan"); err != nil {
		t.Fatalf("DeleteChannelConfig(chan) error = %v", err)
	}
	if _, err := st.GetChannelConfig("chan"); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("GetChannelConfig(chan) error = %v, want sql.ErrNoRows", err)
	}
	models, err := st.ListChannelModels("chan", false)
	if err != nil {
		t.Fatalf("ListChannelModels(chan) error = %v", err)
	}
	if len(models) != 0 {
		t.Fatalf("channel models after delete = %+v, want none", models)
	}
	credentials, err := st.ListChannelCredentialMetadata("chan")
	if err != nil {
		t.Fatalf("ListChannelCredentialMetadata(chan) error = %v", err)
	}
	if len(credentials) != 0 {
		t.Fatalf("channel credentials after delete = %+v, want none", credentials)
	}
	// Another channel is untouched.
	if _, err := st.GetChannelConfig("keep"); err != nil {
		t.Fatalf("GetChannelConfig(keep) error = %v", err)
	}
	keepModels, err := st.ListChannelModels("keep", false)
	if err != nil || len(keepModels) != 1 {
		t.Fatalf("keep models = %+v, err=%v", keepModels, err)
	}
	keepCredentials, err := st.ListChannelCredentialMetadata("keep")
	if err != nil || len(keepCredentials) != 1 {
		t.Fatalf("keep credentials = %+v, err=%v", keepCredentials, err)
	}
	if err := st.DeleteChannelConfig("chan"); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("second DeleteChannelConfig(chan) error = %v, want sql.ErrNoRows", err)
	}
}

func TestDeleteChannelConfigMissingChannelRollsBackModelDelete(t *testing.T) {
	st := newCredentialTestStore(t)
	// Rows can exist without a channel row (no FK); a missing channel must not
	// delete them or leave the model delete committed.
	if _, err := st.UpsertChannelModel("ghost", ChannelModelRecord{Model: "ghost-model", Enabled: true, Source: "manual"}); err != nil {
		t.Fatalf("UpsertChannelModel(ghost) error = %v", err)
	}
	rawInsertChannelCredential(t, st, "ghost-cred", "ghost", "Ghost", []byte(brokenCredentialCiphertext), "sk-...host", true, 0, time.Now().UTC())

	if err := st.DeleteChannelConfig("ghost"); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("DeleteChannelConfig(ghost) error = %v, want sql.ErrNoRows", err)
	}
	models, err := st.ListChannelModels("ghost", false)
	if err != nil || len(models) != 1 {
		t.Fatalf("ghost models after failed delete = %+v, err=%v, want the row kept by rollback", models, err)
	}
	credentials, err := st.ListChannelCredentialMetadata("ghost")
	if err != nil || len(credentials) != 1 {
		t.Fatalf("ghost credentials after failed delete = %+v, err=%v, want the row kept", credentials, err)
	}
}

func TestDeleteChannelConfigCredentialDeleteFailureRollsBackAll(t *testing.T) {
	st := newCredentialTestStore(t)
	seedChannelWithModelAndCredential(t, st, "chan")

	if _, err := st.db.Exec(`CREATE TRIGGER fail_channel_credentials_delete
		BEFORE DELETE ON channel_credentials
		BEGIN SELECT RAISE(ABORT, 'injected credential delete failure'); END`); err != nil {
		t.Fatalf("create failure trigger error = %v", err)
	}
	err := st.DeleteChannelConfig("chan")
	if err == nil {
		t.Fatal("DeleteChannelConfig succeeded while the credential delete was failing")
	}

	// The model and channel deletes run before the credential delete; both must
	// be rolled back with it.
	if _, err := st.GetChannelConfig("chan"); err != nil {
		t.Fatalf("GetChannelConfig(chan) after failed delete error = %v, want the channel restored", err)
	}
	models, err := st.ListChannelModels("chan", false)
	if err != nil || len(models) != 1 {
		t.Fatalf("channel models after failed delete = %+v, err=%v, want the model restored", models, err)
	}
	credentials, err := st.ListChannelCredentialMetadata("chan")
	if err != nil || len(credentials) != 1 {
		t.Fatalf("channel credentials after failed delete = %+v, err=%v, want the credential restored", credentials, err)
	}
	if _, err := st.db.Exec(`DROP TRIGGER fail_channel_credentials_delete`); err != nil {
		t.Fatalf("drop failure trigger error = %v", err)
	}
	if err := st.DeleteChannelConfig("chan"); err != nil {
		t.Fatalf("DeleteChannelConfig(chan) after removing trigger error = %v", err)
	}
}

func TestDeleteChannelConfigInsideConfigurationTransaction(t *testing.T) {
	st := newCredentialTestStore(t)
	ctx := context.Background()

	seedChannelWithModelAndCredential(t, st, "committed")
	if err := st.ConfigurationTransaction(ctx, func(tx *Store, commit func() error) error {
		if !tx.TransactionScoped() {
			t.Error("configuration view is not transaction scoped")
		}
		if err := tx.DeleteChannelConfig("committed"); err != nil {
			return err
		}
		return commit()
	}); err != nil {
		t.Fatalf("ConfigurationTransaction(delete committed) error = %v", err)
	}
	if _, err := st.GetChannelConfig("committed"); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("GetChannelConfig(committed) error = %v, want sql.ErrNoRows", err)
	}

	seedChannelWithModelAndCredential(t, st, "rolledback")
	if err := st.ConfigurationTransaction(ctx, func(tx *Store, commit func() error) error {
		if err := tx.DeleteChannelConfig("rolledback"); err != nil {
			return err
		}
		return errors.New("abort after delete")
	}); err == nil {
		t.Fatal("ConfigurationTransaction did not propagate the callback error")
	}
	if _, err := st.GetChannelConfig("rolledback"); err != nil {
		t.Fatalf("GetChannelConfig(rolledback) after outer rollback error = %v", err)
	}
	models, err := st.ListChannelModels("rolledback", false)
	if err != nil || len(models) != 1 {
		t.Fatalf("rolledback models = %+v, err=%v", models, err)
	}
	credentials, err := st.ListChannelCredentialMetadata("rolledback")
	if err != nil || len(credentials) != 1 {
		t.Fatalf("rolledback credentials = %+v, err=%v", credentials, err)
	}
}

func strPtr(value string) *string { return &value }
