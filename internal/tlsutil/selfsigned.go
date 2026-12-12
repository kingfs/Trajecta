package tlsutil

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"fmt"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// EnsureSelfSigned writes a self-signed placeholder pair at certFile/keyFile
// when neither file exists. It is the no-operator-action fallback that keeps a
// fresh deployment on HTTPS; an existing pair is never overwritten, so an
// operator-provided certificate always wins.
//
// It returns true when it generated a pair. Generating into a missing directory
// or over a half-written pair is an error: those are configuration mistakes,
// not a first boot.
func EnsureSelfSigned(certFile, keyFile string) (bool, error) {
	certFile = strings.TrimSpace(certFile)
	keyFile = strings.TrimSpace(keyFile)
	if certFile == "" || keyFile == "" {
		return false, nil
	}
	certExists := fileExists(certFile)
	keyExists := fileExists(keyFile)
	switch {
	case certExists && keyExists:
		return false, nil
	case certExists != keyExists:
		return false, fmt.Errorf("only one of %s and %s exists; provide both or neither", certFile, keyFile)
	}
	if dir := filepath.Dir(certFile); dir != "" {
		if info, err := os.Stat(dir); err != nil || !info.IsDir() {
			return false, fmt.Errorf("certificate directory %s does not exist", dir)
		}
	}
	certPEM, keyPEM, err := SelfSignedPEM()
	if err != nil {
		return false, err
	}
	if err := writeAtomic(certFile, certPEM, 0o644); err != nil {
		return false, err
	}
	if err := writeAtomic(keyFile, keyPEM, 0o600); err != nil {
		return false, err
	}
	return true, nil
}

// SelfSignedPEM builds a 10-year RSA pair for the local host, generated per
// installation rather than shipped inside the image.
func SelfSignedPEM() ([]byte, []byte, error) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		return nil, nil, fmt.Errorf("generate private key: %w", err)
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	if err != nil {
		return nil, nil, fmt.Errorf("generate serial number: %w", err)
	}
	names := []string{"trajecta.local", "localhost"}
	if host, err := os.Hostname(); err == nil && strings.TrimSpace(host) != "" && host != "localhost" {
		names = append(names, host)
	}
	now := time.Now().UTC()
	template := &x509.Certificate{
		SerialNumber: serial,
		Subject:      pkix.Name{CommonName: "trajecta.local"},
		NotBefore:    now.Add(-time.Hour),
		NotAfter:     now.AddDate(10, 0, 0),
		KeyUsage:     x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		DNSNames:     names,
		IPAddresses: []net.IP{
			net.ParseIP("127.0.0.1"),
			net.ParseIP("::1"),
		},
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		return nil, nil, fmt.Errorf("create certificate: %w", err)
	}
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)})
	return certPEM, keyPEM, nil
}

func fileExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}

func writeAtomic(path string, data []byte, mode os.FileMode) error {
	temp, err := os.CreateTemp(filepath.Dir(path), ".tmp-"+filepath.Base(path)+"-*")
	if err != nil {
		return fmt.Errorf("create temporary file for %s: %w", path, err)
	}
	name := temp.Name()
	defer os.Remove(name)
	if _, err := temp.Write(data); err != nil {
		temp.Close()
		return fmt.Errorf("write %s: %w", path, err)
	}
	if err := temp.Chmod(mode); err != nil {
		temp.Close()
		return fmt.Errorf("set permissions on %s: %w", path, err)
	}
	if err := temp.Close(); err != nil {
		return fmt.Errorf("close %s: %w", path, err)
	}
	if err := os.Rename(name, path); err != nil {
		return fmt.Errorf("replace %s: %w", path, err)
	}
	return nil
}
