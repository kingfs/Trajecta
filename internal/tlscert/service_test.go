package tlscert

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kingfs/Trajecta/internal/store"
)

func newCertificateStore(t *testing.T) *store.Store {
	t.Helper()
	dir := t.TempDir()
	st, err := store.NewWithDatabase(dir, "sqlite", filepath.Join(dir, "db.sqlite3"), 4, 4)
	if err != nil {
		t.Fatalf("NewWithDatabase() error = %v", err)
	}
	t.Cleanup(func() { st.Close() })
	return st
}

func TestServiceReportsDefaultImportAndReload(t *testing.T) {
	st := newCertificateStore(t)
	dir := t.TempDir()
	now := time.Now().UTC()

	defaultCert, defaultKey := selfSignedPair(t, now.Add(-time.Hour), now.Add(24*time.Hour))
	if err := Write(dir, defaultCert, defaultKey); err != nil {
		t.Fatalf("Write(default) error = %v", err)
	}
	caddyfile := filepath.Join(dir, "Caddyfile")
	if err := os.WriteFile(caddyfile, []byte(":443 {\n}\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(caddyfile) error = %v", err)
	}

	var mu sync.Mutex
	reloads := 0
	caddy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		reloads++
		mu.Unlock()
		w.WriteHeader(http.StatusOK)
	}))
	defer caddy.Close()

	service := NewService(st, Options{
		CertDir:       dir,
		CaddyAdminURL: caddy.URL,
		CaddyfilePath: caddyfile,
		Now:           func() time.Time { return now },
	})

	status, err := service.Status(context.Background())
	if err != nil {
		t.Fatalf("Status() error = %v", err)
	}
	if !status.Configured || status.Source != "default" {
		t.Fatalf("status = %+v, want the materialised default", status)
	}

	uploadedCert, uploadedKey := selfSignedPair(t, now.Add(-time.Hour), now.Add(48*time.Hour))
	status, err = service.Import(context.Background(), uploadedCert, uploadedKey)
	if err != nil {
		t.Fatalf("Import() error = %v", err)
	}
	if status.Source != "imported" || status.UploadedAt == nil {
		t.Fatalf("status = %+v, want an imported certificate", status)
	}
	if status.LastReloadError != "" {
		t.Fatalf("LastReloadError = %q", status.LastReloadError)
	}
	mu.Lock()
	gotReloads := reloads
	mu.Unlock()
	if gotReloads != 1 {
		t.Fatalf("reloads = %d, want 1", gotReloads)
	}
	loaded, err := Load(dir)
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	want, err := Parse(uploadedCert, uploadedKey, now)
	if err != nil {
		t.Fatalf("Parse(uploaded) error = %v", err)
	}
	if loaded.Leaf.SerialNumber.Cmp(want.Leaf.SerialNumber) != 0 {
		t.Fatal("the materialised certificate is not the imported one")
	}

	// The private key must not be readable in the stored row.
	var record map[string]any
	ok, err := st.LoadAppSettingJSON(context.Background(), "tls.certificate", &record)
	if err != nil || !ok {
		t.Fatalf("LoadAppSettingJSON() = %v, %v", ok, err)
	}
	sealed, _ := record["key_sealed"].(string)
	if sealed == "" || strings.Contains(sealed, "PRIVATE KEY") {
		t.Fatalf("stored key is not sealed: %q", sealed)
	}

	// A restart with an empty volume restores the stored pair.
	if err := os.Remove(filepath.Join(dir, ActiveCertFile)); err != nil {
		t.Fatalf("Remove(cert) error = %v", err)
	}
	if err := os.Remove(filepath.Join(dir, ActiveKeyFile)); err != nil {
		t.Fatalf("Remove(key) error = %v", err)
	}
	restarted := NewService(st, Options{CertDir: dir, Now: func() time.Time { return now }})
	if err := restarted.Sync(context.Background()); err != nil {
		t.Fatalf("Sync() error = %v", err)
	}
	restored, err := Load(dir)
	if err != nil {
		t.Fatalf("Load() after Sync error = %v", err)
	}
	if restored.Leaf.SerialNumber.Cmp(want.Leaf.SerialNumber) != 0 {
		t.Fatal("Sync did not restore the stored certificate")
	}
}

func TestServiceReportsMissingAndRejectsBadInput(t *testing.T) {
	st := newCertificateStore(t)
	service := NewService(st, Options{CertDir: filepath.Join(t.TempDir(), "empty")})
	status, err := service.Status(context.Background())
	if err != nil {
		t.Fatalf("Status() error = %v", err)
	}
	if status.Configured || status.Source != "missing" {
		t.Fatalf("status = %+v, want missing", status)
	}
	if _, err := service.Import(context.Background(), []byte("not a cert"), []byte("not a key")); err == nil {
		t.Fatal("Import() accepted garbage")
	}
}
