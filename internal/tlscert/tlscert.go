// Package tlscert parses, materialises and reports the TLS certificate the
// Monitor serves.
//
// The certificate has two consumers with one source of truth. The bytes are the
// operator's upload, persisted in the application database (the private key is
// sealed with the local secret, like every other stored credential) and also
// written to a small shared directory as `active.crt` / `active.key`. Caddy
// reads those files and is told to reload through its admin API, so the Monitor
// can change certificate without restarting either container.
package tlscert

import (
	"bytes"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	// ActiveCertFile and ActiveKeyFile are the names Caddy's configuration
	// references. They are fixed so a reload only has to re-read the same paths.
	ActiveCertFile = "active.crt"
	ActiveKeyFile  = "active.key"

	// maxMaterialBytes bounds one uploaded file. A PEM chain and its key are a
	// few kilobytes; anything near this limit is not a certificate.
	maxMaterialBytes = 1 << 20
)

// Material is one parsed certificate and the private key that matches it.
type Material struct {
	CertPEM []byte
	KeyPEM  []byte
	// Certificate is the pair as crypto/tls would use it.
	Certificate tls.Certificate
	// Leaf is the leaf certificate, parsed once for reporting.
	Leaf *x509.Certificate
}

// Parse validates an uploaded PEM pair. A certificate that has already expired
// is rejected: serving it would replace a working default with a broken one, and
// the operator would see the failure only in the browser. A not-yet-valid
// certificate is rejected for the same reason.
func Parse(certPEM, keyPEM []byte, now time.Time) (Material, error) {
	if len(bytes.TrimSpace(certPEM)) == 0 {
		return Material{}, errors.New("certificate PEM is empty")
	}
	if len(bytes.TrimSpace(keyPEM)) == 0 {
		return Material{}, errors.New("private key PEM is empty")
	}
	if len(certPEM) > maxMaterialBytes || len(keyPEM) > maxMaterialBytes {
		return Material{}, fmt.Errorf("certificate material exceeds %d bytes", maxMaterialBytes)
	}
	pair, err := tls.X509KeyPair(certPEM, keyPEM)
	if err != nil {
		return Material{}, fmt.Errorf("certificate and key do not form a pair: %w", err)
	}
	if len(pair.Certificate) == 0 {
		return Material{}, errors.New("certificate chain is empty")
	}
	leaf, err := x509.ParseCertificate(pair.Certificate[0])
	if err != nil {
		return Material{}, fmt.Errorf("parse certificate: %w", err)
	}
	if now.After(leaf.NotAfter) {
		return Material{}, fmt.Errorf("certificate expired at %s", leaf.NotAfter.UTC().Format(time.RFC3339))
	}
	if now.Before(leaf.NotBefore) {
		return Material{}, fmt.Errorf("certificate is not valid before %s", leaf.NotBefore.UTC().Format(time.RFC3339))
	}
	return Material{CertPEM: certPEM, KeyPEM: keyPEM, Certificate: pair, Leaf: leaf}, nil
}

// Load reads the materialised pair from dir.
func Load(dir string) (Material, error) {
	certPEM, err := os.ReadFile(filepath.Join(dir, ActiveCertFile))
	if err != nil {
		return Material{}, err
	}
	keyPEM, err := os.ReadFile(filepath.Join(dir, ActiveKeyFile))
	if err != nil {
		return Material{}, err
	}
	return Parse(certPEM, keyPEM, time.Now())
}

// Write materialises the pair into dir atomically: both files are written to a
// temporary name and renamed, so Caddy never reads a half-written certificate.
// The certificate is world-readable and the key is private.
func Write(dir string, certPEM, keyPEM []byte) error {
	if strings.TrimSpace(dir) == "" {
		return errors.New("certificate directory is not configured")
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create certificate directory: %w", err)
	}
	if err := writeFileAtomic(filepath.Join(dir, ActiveCertFile), certPEM, 0o644); err != nil {
		return err
	}
	return writeFileAtomic(filepath.Join(dir, ActiveKeyFile), keyPEM, 0o600)
}

func writeFileAtomic(path string, data []byte, mode os.FileMode) error {
	temp, err := os.CreateTemp(filepath.Dir(path), ".tmp-"+filepath.Base(path)+"-*")
	if err != nil {
		return fmt.Errorf("create temporary certificate file: %w", err)
	}
	tempName := temp.Name()
	defer os.Remove(tempName)
	if _, err := temp.Write(data); err != nil {
		temp.Close()
		return fmt.Errorf("write %s: %w", filepath.Base(path), err)
	}
	if err := temp.Chmod(mode); err != nil {
		temp.Close()
		return fmt.Errorf("set permissions on %s: %w", filepath.Base(path), err)
	}
	if err := temp.Close(); err != nil {
		return fmt.Errorf("close %s: %w", filepath.Base(path), err)
	}
	if err := os.Rename(tempName, path); err != nil {
		return fmt.Errorf("replace %s: %w", filepath.Base(path), err)
	}
	return nil
}

// Info is the non-secret description of one certificate, for the Monitor.
type Info struct {
	Subject     string    `json:"subject"`
	Issuer      string    `json:"issuer"`
	DNSNames    []string  `json:"dns_names,omitempty"`
	IPAddresses []string  `json:"ip_addresses,omitempty"`
	NotBefore   time.Time `json:"not_before"`
	NotAfter    time.Time `json:"not_after"`
	Fingerprint string    `json:"fingerprint"`
	SelfSigned  bool      `json:"self_signed"`
}

// Describe reports the leaf of m. The fingerprint is the SHA-256 of the DER
// leaf, the value every browser shows in its certificate viewer.
func Describe(m Material) Info {
	info := Info{
		Subject:     m.Leaf.Subject.String(),
		Issuer:      m.Leaf.Issuer.String(),
		DNSNames:    append([]string(nil), m.Leaf.DNSNames...),
		NotBefore:   m.Leaf.NotBefore.UTC(),
		NotAfter:    m.Leaf.NotAfter.UTC(),
		SelfSigned:  bytes.Equal(m.Leaf.RawIssuer, m.Leaf.RawSubject),
		Fingerprint: fingerprint(m.Leaf),
	}
	for _, ip := range m.Leaf.IPAddresses {
		info.IPAddresses = append(info.IPAddresses, ip.String())
	}
	return info
}

func fingerprint(leaf *x509.Certificate) string {
	sum := sha256.Sum256(leaf.Raw)
	hexed := hex.EncodeToString(sum[:])
	parts := make([]string, 0, len(hexed)/2)
	for i := 0; i < len(hexed); i += 2 {
		parts = append(parts, hexed[i:i+2])
	}
	return strings.ToUpper(strings.Join(parts, ":"))
}

// PEMBlocks reports whether a byte slice looks like a certificate bundle. It is
// used by the API to reject a key pasted into the certificate field before the
// pair check produces a less obvious error.
func PEMBlocks(data []byte, expectedType string) bool {
	block, _ := pem.Decode(data)
	return block != nil && block.Type == expectedType
}
