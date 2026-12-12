package tlsutil

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func writeTestPair(t *testing.T, certPath, keyPath string, mod time.Time) {
	t.Helper()
	certPEM, keyPEM, err := SelfSignedPEM()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(certPath, certPEM, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(keyPath, keyPEM, 0o600); err != nil {
		t.Fatal(err)
	}
	// File system timestamp resolution can collapse two rapid writes onto the
	// same modification time; pin it so the reload path is what the test sees.
	if err := os.Chtimes(certPath, mod, mod); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(keyPath, mod, mod); err != nil {
		t.Fatal(err)
	}
}

func TestReloaderPicksUpReplacedPair(t *testing.T) {
	dir := t.TempDir()
	certPath := filepath.Join(dir, "active.crt")
	keyPath := filepath.Join(dir, "active.key")
	writeTestPair(t, certPath, keyPath, time.Unix(1_000, 0))

	reloader, err := NewReloader(" "+certPath+" ", " "+keyPath+" ")
	if err != nil {
		t.Fatal(err)
	}
	first, err := reloader.GetCertificate(nil)
	if err != nil {
		t.Fatal(err)
	}

	writeTestPair(t, certPath, keyPath, time.Unix(2_000, 0))
	second, err := reloader.GetCertificate(nil)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(first.Certificate[0], second.Certificate[0]) {
		t.Fatal("reloader kept the old certificate after the files changed")
	}
}

func TestNewReloaderRejectsMissingPair(t *testing.T) {
	dir := t.TempDir()
	if _, err := NewReloader(filepath.Join(dir, "missing.crt"), filepath.Join(dir, "missing.key")); err == nil {
		t.Fatal("missing pair was accepted")
	}
	if _, err := NewReloader(filepath.Join(dir, "missing.crt"), ""); err == nil {
		t.Fatal("partial configuration was accepted")
	}
}
