// Package tlsutil owns the two primitives the listeners need to terminate TLS
// in-process: a certificate pair that is re-read when its files change, and the
// self-signed fallback written when a configured pair does not exist yet.
package tlsutil

import (
	"crypto/tls"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"sync"
	"time"
)

// Reloader serves one certificate pair and re-reads it when either file's
// modification time changes, so an operator can replace a certificate without
// restarting the process. The pair is loaded once at construction, which is
// what makes a missing or mismatched pair a startup error instead of a
// handshake error.
type Reloader struct {
	certFile string
	keyFile  string

	mu      sync.Mutex
	cert    *tls.Certificate
	certMod time.Time
	keyMod  time.Time
}

// NewReloader validates certFile/keyFile by loading them immediately.
func NewReloader(certFile, keyFile string) (*Reloader, error) {
	reloader := &Reloader{
		certFile: strings.TrimSpace(certFile),
		keyFile:  strings.TrimSpace(keyFile),
	}
	if reloader.certFile == "" || reloader.keyFile == "" {
		return nil, errors.New("both a certificate and a private key are required")
	}
	if _, err := reloader.load(); err != nil {
		return nil, err
	}
	return reloader, nil
}

// load returns the current pair, reloading it when either modification time
// changed. The caller holds r.mu.
func (r *Reloader) load() (*tls.Certificate, error) {
	certInfo, err := os.Stat(r.certFile)
	if err != nil {
		return nil, fmt.Errorf("stat certificate %s: %w", r.certFile, err)
	}
	keyInfo, err := os.Stat(r.keyFile)
	if err != nil {
		return nil, fmt.Errorf("stat private key %s: %w", r.keyFile, err)
	}
	if r.cert != nil && certInfo.ModTime().Equal(r.certMod) && keyInfo.ModTime().Equal(r.keyMod) {
		return r.cert, nil
	}
	pair, err := tls.LoadX509KeyPair(r.certFile, r.keyFile)
	if err != nil {
		return nil, fmt.Errorf("load certificate pair: %w", err)
	}
	r.cert = &pair
	r.certMod = certInfo.ModTime()
	r.keyMod = keyInfo.ModTime()
	return r.cert, nil
}

// GetCertificate implements tls.Config.GetCertificate. A reload failure after a
// successful start keeps the previous pair in service and is logged, so a
// half-written file cannot take the listener down.
func (r *Reloader) GetCertificate(*tls.ClientHelloInfo) (*tls.Certificate, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	cert, err := r.load()
	if err != nil {
		if r.cert != nil {
			slog.Warn("Listener certificate reload failed; keeping the previous pair", "cert", r.certFile, "error", err)
			return r.cert, nil
		}
		return nil, err
	}
	return cert, nil
}
