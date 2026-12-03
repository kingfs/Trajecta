package tlscert

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// selfSignedPair mints a throwaway certificate so the tests exercise the real
// parse path instead of a fixture.
func selfSignedPair(t *testing.T, notBefore, notAfter time.Time) ([]byte, []byte) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("GenerateKey() error = %v", err)
	}
	serial, err := rand.Int(rand.Reader, big.NewInt(1<<62))
	if err != nil {
		t.Fatalf("serial error = %v", err)
	}
	template := &x509.Certificate{
		SerialNumber: serial,
		Subject:      pkix.Name{CommonName: "monitor.test"},
		DNSNames:     []string{"monitor.test", "localhost"},
		NotBefore:    notBefore,
		NotAfter:     notAfter,
		KeyUsage:     x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatalf("CreateCertificate() error = %v", err)
	}
	keyDER, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatalf("MarshalPKCS8PrivateKey() error = %v", err)
	}
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER})
	return certPEM, keyPEM
}

func TestParseValidatesThePairAndItsValidityWindow(t *testing.T) {
	now := time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)
	certPEM, keyPEM := selfSignedPair(t, now.Add(-time.Hour), now.Add(24*time.Hour))

	material, err := Parse(certPEM, keyPEM, now)
	if err != nil {
		t.Fatalf("Parse() error = %v", err)
	}
	info := Describe(material)
	if info.Subject == "" || info.NotAfter.IsZero() {
		t.Fatalf("Describe() = %+v", info)
	}
	if !info.SelfSigned {
		t.Fatalf("self-signed certificate reported as issued by someone else: %+v", info)
	}
	if len(info.DNSNames) != 2 || !strings.Contains(info.Fingerprint, ":") {
		t.Fatalf("Describe() = %+v", info)
	}

	expiredCert, expiredKey := selfSignedPair(t, now.Add(-48*time.Hour), now.Add(-time.Hour))
	if _, err := Parse(expiredCert, expiredKey, now); err == nil {
		t.Fatal("Parse() accepted an expired certificate")
	}
	futureCert, futureKey := selfSignedPair(t, now.Add(time.Hour), now.Add(2*time.Hour))
	if _, err := Parse(futureCert, futureKey, now); err == nil {
		t.Fatal("Parse() accepted a not-yet-valid certificate")
	}
	if _, err := Parse(certPEM, expiredKey, now); err == nil {
		t.Fatal("Parse() accepted a certificate and key that do not pair")
	}
}

func TestWriteAndLoadRoundTrip(t *testing.T) {
	dir := t.TempDir()
	now := time.Now().UTC()
	certPEM, keyPEM := selfSignedPair(t, now.Add(-time.Hour), now.Add(time.Hour))
	if err := Write(dir, certPEM, keyPEM); err != nil {
		t.Fatalf("Write() error = %v", err)
	}
	keyInfo, err := os.Stat(filepath.Join(dir, ActiveKeyFile))
	if err != nil {
		t.Fatalf("Stat(key) error = %v", err)
	}
	if mode := keyInfo.Mode().Perm(); mode != 0o600 {
		t.Fatalf("key mode = %o, want 600", mode)
	}
	material, err := Load(dir)
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if len(material.Certificate.Certificate) == 0 {
		t.Fatal("Load() returned no certificate")
	}
}

func TestReloadPostsTheCaddyfileToTheAdminAPI(t *testing.T) {
	var got struct {
		method, path, contentType, cacheControl, origin, body string
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		got.method = r.Method
		got.path = r.URL.Path
		got.contentType = r.Header.Get("Content-Type")
		got.cacheControl = r.Header.Get("Cache-Control")
		got.origin = r.Header.Get("Origin")
		got.body = string(body)
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	dir := t.TempDir()
	caddyfile := filepath.Join(dir, "Caddyfile")
	if err := os.WriteFile(caddyfile, []byte(":443 {\n}\n"), 0o600); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
	if err := Reload(context.Background(), server.URL, caddyfile, server.Client()); err != nil {
		t.Fatalf("Reload() error = %v", err)
	}
	if got.method != http.MethodPost || got.path != "/load" {
		t.Fatalf("request = %+v, want POST /load", got)
	}
	if got.contentType != "text/caddyfile" {
		t.Fatalf("content-type = %q, want text/caddyfile", got.contentType)
	}
	// Without this header Caddy sees the same configuration text and skips the
	// reload, leaving the previous certificate in place.
	if got.cacheControl != "must-revalidate" {
		t.Fatalf("cache-control = %q, want must-revalidate", got.cacheControl)
	}
	if !strings.HasPrefix(got.origin, "http://") {
		t.Fatalf("origin = %q, want the admin URL's own origin", got.origin)
	}
	if !strings.Contains(got.body, ":443") {
		t.Fatalf("body = %q, want the caddyfile", got.body)
	}

	failing := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, `{"error":"loading config: boom"}`, http.StatusBadRequest)
	}))
	defer failing.Close()
	if err := Reload(context.Background(), failing.URL, caddyfile, failing.Client()); err == nil || !strings.Contains(err.Error(), "boom") {
		t.Fatalf("Reload(failing) error = %v, want the admin API message", err)
	}
}
