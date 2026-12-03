package monitor

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"math/big"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kingfs/Trajecta/internal/auth"
	"github.com/kingfs/Trajecta/internal/store"
	"github.com/kingfs/Trajecta/internal/tlscert"
)

func testCertificatePEM(t *testing.T, notAfter time.Time) (string, string) {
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
		DNSNames:     []string{"monitor.test"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     notAfter,
		KeyUsage:     x509.KeyUsageDigitalSignature,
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
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})),
		string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER}))
}

func newTLSAPIHandler(t *testing.T) (http.HandlerFunc, *store.Store) {
	t.Helper()
	dir := t.TempDir()
	st, err := store.NewWithDatabase(dir, "sqlite", filepath.Join(dir, "db.sqlite3"), 4, 4)
	if err != nil {
		t.Fatalf("NewWithDatabase() error = %v", err)
	}
	t.Cleanup(func() { st.Close() })
	service := tlscert.NewService(st, tlscert.Options{CertDir: filepath.Join(dir, "certs")})
	return tlsCertificateAPIHandler(service), st
}

func TestTLSCertificateAPIReportsAndReplaces(t *testing.T) {
	handler, _ := newTLSAPIHandler(t)

	rr := httptest.NewRecorder()
	handler(rr, httptest.NewRequest(http.MethodGet, "/api/tls/certificate", nil))
	if rr.Code != http.StatusOK {
		t.Fatalf("GET status = %d body=%s", rr.Code, rr.Body.String())
	}
	var initial tlscert.Status
	if err := json.Unmarshal(rr.Body.Bytes(), &initial); err != nil {
		t.Fatalf("decode GET: %v", err)
	}
	if initial.Configured || initial.Source != "missing" {
		t.Fatalf("initial status = %+v, want missing", initial)
	}

	certPEM, keyPEM := testCertificatePEM(t, time.Now().Add(48*time.Hour))
	body, err := json.Marshal(tlsCertificateRequest{CertPEM: certPEM, KeyPEM: keyPEM})
	if err != nil {
		t.Fatalf("marshal request: %v", err)
	}

	// A signed-in non-admin must not replace the certificate.
	rr = httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPut, "/api/tls/certificate", strings.NewReader(string(body)))
	request = request.WithContext(auth.WithPrincipal(request.Context(), auth.Principal{UserID: 2, Username: "viewer", Role: "viewer"}))
	handler(rr, request)
	if rr.Code != http.StatusForbidden {
		t.Fatalf("viewer PUT status = %d body=%s", rr.Code, rr.Body.String())
	}

	rr = httptest.NewRecorder()
	request = httptest.NewRequest(http.MethodPut, "/api/tls/certificate", strings.NewReader(string(body)))
	request = request.WithContext(auth.WithPrincipal(request.Context(), auth.Principal{UserID: 1, Username: "admin", Role: "admin"}))
	handler(rr, request)
	if rr.Code != http.StatusOK {
		t.Fatalf("admin PUT status = %d body=%s", rr.Code, rr.Body.String())
	}
	var imported tlscert.Status
	if err := json.Unmarshal(rr.Body.Bytes(), &imported); err != nil {
		t.Fatalf("decode PUT: %v", err)
	}
	if !imported.Configured || imported.Source != "imported" || imported.Info == nil {
		t.Fatalf("PUT status = %+v", imported)
	}
	if imported.Info.Subject == "" || imported.Info.NotAfter.IsZero() {
		t.Fatalf("PUT info = %+v", imported.Info)
	}

	// The new pair is what the next GET reports.
	rr = httptest.NewRecorder()
	handler(rr, httptest.NewRequest(http.MethodGet, "/api/tls/certificate", nil))
	if err := json.Unmarshal(rr.Body.Bytes(), &initial); err != nil {
		t.Fatalf("decode second GET: %v", err)
	}
	if initial.Source != "imported" || initial.Info == nil {
		t.Fatalf("second GET = %+v", initial)
	}
}

func TestTLSCertificateAPIRejectsInvalidPayloads(t *testing.T) {
	handler, _ := newTLSAPIHandler(t)
	admin := func(request *http.Request) *http.Request {
		return request.WithContext(auth.WithPrincipal(request.Context(), auth.Principal{UserID: 1, Username: "admin", Role: "admin"}))
	}

	cases := []struct {
		name string
		body string
	}{
		{"no body", `{}`},
		{"certificate only", `{"cert_pem":"-----BEGIN CERTIFICATE-----"}`},
		{"garbage", `{"cert_pem":"nope","key_pem":"nope"}`},
		{"expired", ``},
	}
	expiredCert, expiredKey := testCertificatePEM(t, time.Now().Add(-time.Hour))
	expiredBody, _ := json.Marshal(tlsCertificateRequest{CertPEM: expiredCert, KeyPEM: expiredKey})
	cases[len(cases)-1].body = string(expiredBody)

	for _, tc := range cases {
		rr := httptest.NewRecorder()
		request := admin(httptest.NewRequest(http.MethodPut, "/api/tls/certificate", strings.NewReader(tc.body)))
		handler(rr, request)
		if rr.Code != http.StatusBadRequest {
			t.Fatalf("%s: status = %d body=%s, want 400", tc.name, rr.Code, rr.Body.String())
		}
	}

	rr := httptest.NewRecorder()
	handler(rr, httptest.NewRequest(http.MethodPost, "/api/tls/certificate", nil))
	if rr.Code != http.StatusNotFound {
		t.Fatalf("POST status = %d, want 404", rr.Code)
	}
}
