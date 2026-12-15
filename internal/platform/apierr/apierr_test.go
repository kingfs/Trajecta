package apierr

import (
	"errors"
	"fmt"
	"net/http"
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

func TestCodeTable(t *testing.T) {
	all := All()
	if len(all) == 0 {
		t.Fatal("empty registry")
	}
	for code, status := range all {
		err := New(code)
		if err.Code != code || err.Status != status || err.Message == "" {
			t.Fatalf("New(%q) = %+v", code, err)
		}
		if status < 400 || status > 599 {
			t.Fatalf("%s has non-error status %d", code, status)
		}
	}
}

// TestCodeTableCoversTheDocumentedProxyContract pins the registry against the
// table the proxy's own contract test already checks. P-07b will replace the
// proxy's hand-written envelopes with this package, so a code the proxy can
// emit today and the registry omits would either disappear or be demoted to
// `internal` at that point.
func TestCodeTableCoversTheDocumentedProxyContract(t *testing.T) {
	document, err := os.ReadFile("../../../docs/PROXY_USAGE_EXAMPLES.md")
	if err != nil {
		t.Fatalf("read documented error-code table: %v", err)
	}
	table := string(document)
	start := strings.Index(table, "<!-- trajecta:client-error-codes:start -->")
	end := strings.Index(table, "<!-- trajecta:client-error-codes:end -->")
	if start < 0 || end < start {
		t.Fatal("docs/PROXY_USAGE_EXAMPLES.md has no client error-code table markers")
	}
	table = table[start:end]

	row := regexp.MustCompile("(?m)^\\| `([a-z_]+)` \\| ([^|]+) \\|")
	statusNumber := regexp.MustCompile(`\b\d{3}\b`)
	all := All()
	documented := 0
	for _, match := range row.FindAllStringSubmatch(table, -1) {
		documented++
		code := Code(match[1])
		status, ok := all[code]
		if !ok {
			t.Errorf("registry is missing documented proxy error code %q", code)
			continue
		}
		var statuses []int
		for _, raw := range statusNumber.FindAllString(match[2], -1) {
			value, err := strconv.Atoi(raw)
			if err == nil {
				statuses = append(statuses, value)
			}
		}
		if len(statuses) == 0 {
			continue
		}
		found := false
		for _, want := range statuses {
			if status == want {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("registry status for %q is %d; documented statuses are %v", code, status, statuses)
		}
	}
	if documented == 0 {
		t.Fatal("no documented proxy error codes were parsed; the table format changed")
	}
}

func TestUnknownCodeFallsBackToInternal(t *testing.T) {
	err := New("mystery")
	if err.Code != CodeInternal || err.Status != http.StatusInternalServerError {
		t.Fatalf("New(unknown) = %+v", err)
	}
}

func TestFromWrapsUnknownErrors(t *testing.T) {
	cause := errors.New("boom")
	got := From(cause)
	if got.Code != CodeInternal || !errors.Is(got, cause) {
		t.Fatalf("From() = %+v, want internal wrapping the cause", got)
	}
	if From(nil) != nil {
		t.Fatal("From(nil) != nil")
	}
}

func TestFromKeepsAnAPIErrorCodeThroughWrapping(t *testing.T) {
	got := From(fmt.Errorf("forwarding failed: %w", New(CodeRateLimited)))
	if got.Code != CodeRateLimited || got.Status != http.StatusTooManyRequests {
		t.Fatalf("From(wrapped rate limit) = %+v", got)
	}
}

func TestWithStatusOverridesOnlyValidErrorStatuses(t *testing.T) {
	err := New(CodeRateLimited).WithStatus(http.StatusServiceUnavailable)
	if err.Status != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503", err.Status)
	}
	err.WithStatus(http.StatusOK)
	if err.Status != http.StatusServiceUnavailable {
		t.Fatalf("a non-error status changed the code status to %d", err.Status)
	}
}
