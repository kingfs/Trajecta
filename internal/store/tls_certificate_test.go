package store

import (
	"context"
	"strings"
	"testing"
)

// The imported Monitor certificate is one app_settings row; the private key is
// sealed with the local secret like every other stored credential.
func TestTLSCertificateRoundTripAndRotation(t *testing.T) {
	st, err := newSQLiteTestStore(t.TempDir())
	if err != nil {
		t.Fatalf("newSQLiteTestStore() error = %v", err)
	}
	defer st.Close()

	const certPEM = "-----BEGIN CERTIFICATE-----\nMIIB\n-----END CERTIFICATE-----\n"
	const keyPEM = "-----BEGIN PRIVATE KEY-----\nMIIB\n-----END PRIVATE KEY-----\n"
	if _, err := st.SaveTLSCertificate(context.Background(), certPEM, keyPEM); err != nil {
		t.Fatalf("SaveTLSCertificate() error = %v", err)
	}

	loaded, ok, err := st.LoadTLSCertificate(context.Background())
	if err != nil || !ok {
		t.Fatalf("LoadTLSCertificate() = %v, %v", ok, err)
	}
	if loaded.CertPEM != certPEM || loaded.KeyPEM != keyPEM {
		t.Fatal("the stored pair did not round-trip")
	}
	if loaded.UploadedAt.IsZero() {
		t.Fatal("the upload time was not recorded")
	}

	// The row itself must not carry the plaintext key.
	var record map[string]any
	if ok, err := st.LoadAppSettingJSON(context.Background(), "tls.certificate", &record); err != nil || !ok {
		t.Fatalf("LoadAppSettingJSON() = %v, %v", ok, err)
	}
	if sealed, _ := record["key_sealed"].(string); sealed == "" || strings.Contains(sealed, "PRIVATE KEY") {
		t.Fatalf("stored key is not sealed: %q", sealed)
	}

	// A local-key rotation must re-seal the pair: the next load has to keep
	// working instead of silently losing the monitor certificate.
	if _, err := st.RotateLocalSecretKey(); err != nil {
		t.Fatalf("RotateLocalSecretKey() error = %v", err)
	}
	after, ok, err := st.LoadTLSCertificate(context.Background())
	if err != nil || !ok {
		t.Fatalf("LoadTLSCertificate() after rotation = %v, %v", ok, err)
	}
	if after.KeyPEM != keyPEM {
		t.Fatal("the certificate key did not survive the rotation")
	}

	if deleted, err := st.DeleteTLSCertificate(context.Background()); err != nil || !deleted {
		t.Fatalf("DeleteTLSCertificate() = %v, %v", deleted, err)
	}
	if _, ok, err := st.LoadTLSCertificate(context.Background()); err != nil || ok {
		t.Fatalf("LoadTLSCertificate() after delete = %v, %v", ok, err)
	}
}
