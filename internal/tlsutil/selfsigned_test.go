package tlsutil

import (
	"crypto/x509"
	"encoding/pem"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestEnsureSelfSignedCreatesOnce(t *testing.T) {
	dir := t.TempDir()
	certPath := filepath.Join(dir, "active.crt")
	keyPath := filepath.Join(dir, "active.key")

	created, err := EnsureSelfSigned(certPath, keyPath)
	if err != nil || !created {
		t.Fatalf("EnsureSelfSigned() = %v, %v", created, err)
	}
	keyInfo, err := os.Stat(keyPath)
	if err != nil {
		t.Fatal(err)
	}
	if mode := keyInfo.Mode().Perm(); mode != 0o600 {
		t.Fatalf("private key mode = %o, want 600", mode)
	}
	certPEM, err := os.ReadFile(certPath)
	if err != nil {
		t.Fatal(err)
	}
	block, _ := pem.Decode(certPEM)
	if block == nil {
		t.Fatal("certificate is not PEM")
	}
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"trajecta.local", "localhost"} {
		if !slices.Contains(cert.DNSNames, name) {
			t.Fatalf("SANs = %v, missing %q", cert.DNSNames, name)
		}
	}

	created, err = EnsureSelfSigned(certPath, keyPath)
	if err != nil || created {
		t.Fatalf("second EnsureSelfSigned() = %v, %v", created, err)
	}
	after, err := os.ReadFile(certPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(after) != string(certPEM) {
		t.Fatal("an existing pair was overwritten")
	}
}

func TestEnsureSelfSignedRejectsPartialPair(t *testing.T) {
	dir := t.TempDir()
	certPath := filepath.Join(dir, "active.crt")
	keyPath := filepath.Join(dir, "active.key")
	if err := os.WriteFile(certPath, []byte("not a certificate"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := EnsureSelfSigned(certPath, keyPath); err == nil {
		t.Fatal("a half-written pair was accepted")
	}
}

func TestEnsureSelfSignedRejectsMissingDirectory(t *testing.T) {
	dir := t.TempDir()
	missing := filepath.Join(dir, "certs", "active.crt")
	if _, err := EnsureSelfSigned(missing, filepath.Join(dir, "certs", "active.key")); err == nil {
		t.Fatal("a missing certificate directory was accepted")
	}
}

func TestEnsureSelfSignedDisabledWithoutPaths(t *testing.T) {
	created, err := EnsureSelfSigned("", "")
	if err != nil || created {
		t.Fatalf("EnsureSelfSigned(\"\", \"\") = %v, %v", created, err)
	}
}
