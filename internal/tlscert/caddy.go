package tlscert

import (
	"bytes"
	"context"
	"fmt"
	"github.com/kingfs/Trajecta/internal/platform/httpx"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

const (
	// maxCaddyfileBytes bounds the configuration document Caddy is asked to
	// reload. The file is a few hundred bytes; this only stops a misconfigured
	// path from pushing an arbitrary file into the admin API.
	maxCaddyfileBytes = 1 << 20
	// maxCaddyErrorBytes bounds the error body copied into an operator message.
	maxCaddyErrorBytes = 4 << 10
)

// Reload asks a running Caddy to load the Caddyfile again.
//
// Replacing the certificate files does not change the configuration text, and
// Caddy's /load endpoint skips a reload when the new config equals the current
// one. `Cache-Control: must-revalidate` is what forces the re-read; without it
// the monitor would keep serving the previous certificate until a restart.
func Reload(ctx context.Context, adminURL, caddyfilePath string, client *http.Client) error {
	adminURL = strings.TrimSpace(adminURL)
	if adminURL == "" {
		return fmt.Errorf("caddy admin URL is not configured")
	}
	caddyfilePath = strings.TrimSpace(caddyfilePath)
	if caddyfilePath == "" {
		return fmt.Errorf("caddyfile path is not configured")
	}
	body, err := os.ReadFile(caddyfilePath)
	if err != nil {
		return fmt.Errorf("read caddyfile: %w", err)
	}
	if len(body) == 0 {
		return fmt.Errorf("caddyfile %s is empty", caddyfilePath)
	}
	if len(body) > maxCaddyfileBytes {
		return fmt.Errorf("caddyfile exceeds %d bytes", maxCaddyfileBytes)
	}
	endpoint := strings.TrimRight(adminURL, "/") + "/load"
	parsed, err := url.Parse(endpoint)
	if err != nil || parsed.Host == "" {
		return fmt.Errorf("invalid caddy admin URL %q", adminURL)
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return err
	}
	request.Header.Set("Content-Type", "text/caddyfile")
	request.Header.Set("Cache-Control", "must-revalidate")
	// The admin endpoint is configured with enforce_origin, so the request must
	// name an allowed origin. Its own address is the one origin the compose
	// network can vouch for.
	request.Header.Set("Origin", parsed.Scheme+"://"+parsed.Host)

	if client == nil {
		client = httpx.NewClient(httpx.ClientOptions{Timeout: 10 * time.Second, UserAgent: "trajecta-tls"}).HTTP()
	}
	response, err := client.Do(request)
	if err != nil {
		return fmt.Errorf("call caddy admin API: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode == http.StatusOK {
		return nil
	}
	detail, _ := io.ReadAll(io.LimitReader(response.Body, maxCaddyErrorBytes))
	message := strings.TrimSpace(string(detail))
	if message == "" {
		message = http.StatusText(response.StatusCode)
	}
	return fmt.Errorf("caddy rejected the configuration (%d): %s", response.StatusCode, message)
}
