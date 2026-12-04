package tlscert

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/kingfs/Trajecta/internal/store"
)

// Options is the deployment wiring for the certificate service.
type Options struct {
	// CertDir is the directory Caddy reads. The service writes active.crt and
	// active.key there.
	CertDir string
	// CaddyAdminURL is Caddy's admin endpoint. Empty disables the reload call;
	// the certificate is still stored and materialised.
	CaddyAdminURL string
	// CaddyfilePath is the configuration document posted back to Caddy on a
	// reload. It is the same file Caddy runs.
	CaddyfilePath string
	// HTTPClient is optional; a bounded default is used otherwise.
	HTTPClient *http.Client
	// Now is optional, for tests.
	Now func() time.Time
}

// Status is the non-secret answer the Monitor renders. It describes whatever
// certificate is in effect, whether the operator imported it or Caddy is still
// serving the image's self-signed default.
type Status struct {
	Configured bool       `json:"configured"`
	Source     string     `json:"source"`
	Info       *Info      `json:"info,omitempty"`
	UploadedAt *time.Time `json:"uploaded_at,omitempty"`

	CertDir       string `json:"cert_dir"`
	CaddyAdminURL string `json:"caddy_admin_url,omitempty"`
	CaddyfilePath string `json:"caddyfile_path,omitempty"`

	LastReloadAt    *time.Time `json:"last_reload_at,omitempty"`
	LastReloadError string     `json:"last_reload_error,omitempty"`
}

// Service owns the certificate lifecycle: one source of truth in the database,
// one materialised pair for Caddy, and one recorded reload result.
type Service struct {
	store *store.Store
	opts  Options

	mu            sync.Mutex
	lastReloadAt  time.Time
	lastReloadErr string

	// writeMu serialises the file+row+reload sequence. Two concurrent uploads
	// could otherwise interleave active.crt from one request with active.key
	// from the other, which is a pair neither request validated.
	writeMu sync.Mutex
}

func NewService(st *store.Store, opts Options) *Service {
	return &Service{store: st, opts: opts}
}

// Options returns the wiring, so the API can report whether a reload is possible.
func (s *Service) Options() Options {
	if s == nil {
		return Options{}
	}
	return s.opts
}

func (s *Service) now() time.Time {
	if s != nil && s.opts.Now != nil {
		return s.opts.Now().UTC()
	}
	return time.Now().UTC()
}

// Status reports the certificate in effect. A stored certificate wins; when
// there is none the materialised default (the one baked into the Caddy image)
// is described instead, so the page can show what the browser is being served.
func (s *Service) Status(ctx context.Context) (Status, error) {
	if s == nil {
		return Status{}, errors.New("certificate service is not configured")
	}
	status := Status{
		CertDir:       s.opts.CertDir,
		CaddyAdminURL: s.opts.CaddyAdminURL,
		CaddyfilePath: s.opts.CaddyfilePath,
	}
	stored, ok, err := s.store.LoadTLSCertificate(ctx)
	if err != nil {
		return status, err
	}
	if ok {
		material, err := Parse([]byte(stored.CertPEM), []byte(stored.KeyPEM), s.now())
		if err != nil {
			return status, fmt.Errorf("stored certificate is unusable: %w", err)
		}
		info := Describe(material)
		uploaded := stored.UploadedAt
		status.Configured = true
		status.Source = "imported"
		status.Info = &info
		status.UploadedAt = &uploaded
	} else {
		material, err := Load(s.opts.CertDir)
		switch {
		case err == nil:
			info := Describe(material)
			status.Configured = true
			status.Source = "default"
			status.Info = &info
		case errors.Is(err, os.ErrNotExist):
			status.Source = "missing"
		default:
			// A default that does not parse is still worth reporting: the page
			// must not claim the Monitor has a working certificate.
			return status, fmt.Errorf("materialised certificate is unusable: %w", err)
		}
	}
	s.mu.Lock()
	if !s.lastReloadAt.IsZero() {
		at := s.lastReloadAt
		status.LastReloadAt = &at
	}
	status.LastReloadError = s.lastReloadErr
	s.mu.Unlock()
	return status, nil
}

// Import validates, materialises, persists and applies a certificate. The
// materialised files are written before the database row so Caddy can read them
// as soon as the reload is requested; a failure after that point leaves the
// previous stored row in place, and the next Sync restores it.
func (s *Service) Import(ctx context.Context, certPEM, keyPEM []byte) (Status, error) {
	if s == nil {
		return Status{}, errors.New("certificate service is not configured")
	}
	material, err := Parse(certPEM, keyPEM, s.now())
	if err != nil {
		return Status{}, err
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	if err := Write(s.opts.CertDir, certPEM, keyPEM); err != nil {
		return Status{}, err
	}
	uploadedAt, err := s.store.SaveTLSCertificate(ctx, string(certPEM), string(keyPEM))
	if err != nil {
		return Status{}, err
	}
	s.reload(ctx)
	info := Describe(material)
	status := Status{
		Configured:    true,
		Source:        "imported",
		Info:          &info,
		UploadedAt:    &uploadedAt,
		CertDir:       s.opts.CertDir,
		CaddyAdminURL: s.opts.CaddyAdminURL,
		CaddyfilePath: s.opts.CaddyfilePath,
	}
	s.mu.Lock()
	if !s.lastReloadAt.IsZero() {
		at := s.lastReloadAt
		status.LastReloadAt = &at
	}
	status.LastReloadError = s.lastReloadErr
	s.mu.Unlock()
	return status, nil
}

// Sync materialises the stored certificate at startup so a restarted Caddy (or
// a fresh certificate volume) serves it without waiting for a new upload. A
// reload failure is recorded, not fatal: the files are already correct for the
// next Caddy start.
func (s *Service) Sync(ctx context.Context) error {
	if s == nil {
		return nil
	}
	stored, ok, err := s.store.LoadTLSCertificate(ctx)
	if err != nil {
		return err
	}
	if !ok {
		return nil
	}
	if _, err := Parse([]byte(stored.CertPEM), []byte(stored.KeyPEM), s.now()); err != nil {
		return fmt.Errorf("stored certificate is unusable: %w", err)
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	if err := Write(s.opts.CertDir, []byte(stored.CertPEM), []byte(stored.KeyPEM)); err != nil {
		return err
	}
	s.reload(ctx)
	return nil
}

// reload applies the materialised files to a running Caddy. It is a no-op when
// no admin URL is configured, and its outcome is kept for the Monitor rather
// than returned: the upload itself succeeded once the bytes are stored and
// written, and a Caddy that is not reachable yet must not turn that into a
// failure.
func (s *Service) reload(ctx context.Context) {
	adminURL := strings.TrimSpace(s.opts.CaddyAdminURL)
	if adminURL == "" {
		return
	}
	reloadCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	err := Reload(reloadCtx, adminURL, s.opts.CaddyfilePath, s.opts.HTTPClient)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.lastReloadAt = s.now()
	if err != nil {
		s.lastReloadErr = err.Error()
		return
	}
	s.lastReloadErr = ""
}

// CaddyfilePathIn returns the Caddyfile path inside dir. The Caddy image seeds
// it next to the certificate so both containers share one writable directory.
func CaddyfilePathIn(dir string) string {
	return filepath.Join(dir, "Caddyfile")
}
