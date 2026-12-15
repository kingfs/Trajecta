// Package testgolden provides golden-file assertions for contract tests.
//
// It deliberately does three things and nothing more:
//
//   - compare a payload with the committed golden file,
//   - rewrite that file when the test binary runs with -update,
//   - blank the fields whose value is expected to change between runs before
//     comparing (timestamps, durations), so a clock cannot fail a contract.
//
// A missing golden file fails the test instead of skipping it: a contract that
// silently stops being asserted is worse than no contract at all. Create or
// refresh a golden deliberately with:
//
//	go test ./<pkg> -run <Test> -update
//
// The package is test-only infrastructure and must never be imported by
// production code.
package testgolden

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// goldenDir is where goldens live, relative to the calling package directory.
const goldenDir = "testdata/golden"

// volatilePlaceholder replaces a value that is not part of the contract.
const volatilePlaceholder = "<volatile>"

// update rewrites golden files instead of comparing against them. The flag is
// registered once per test binary, so every package importing testgolden
// shares it.
var update = flag.Bool("update", false, "rewrite golden files with the current output")

// defaultVolatileKeys are exact JSON object keys whose value changes between
// runs.
var defaultVolatileKeys = []string{
	"time",
	"now",
	"timestamp",
	"duration",
	"elapsed",
}

// defaultVolatileSuffixes cover the timestamp and duration spellings the
// Monitor and proxy payloads use (created_at, latency_ms, ...).
var defaultVolatileSuffixes = []string{
	"_at",
	"_ms",
	"_ns",
	"_us",
}

// helper is the subset of *testing.T the assertions need. It exists so the
// comparison logic can be tested without a real testing.T.
type helper interface {
	Helper()
	Fatalf(format string, args ...any)
	Logf(format string, args ...any)
}

// config is the normalization policy for one assertion.
type config struct {
	volatileKeys     map[string]struct{}
	volatileSuffixes []string
}

// Option customizes one assertion. Options only extend the default policy;
// they never remove a default volatile key or suffix.
type Option func(*config)

// WithVolatileKeys marks extra exact JSON object keys as volatile.
func WithVolatileKeys(keys ...string) Option {
	return func(c *config) {
		for _, key := range keys {
			if key != "" {
				c.volatileKeys[key] = struct{}{}
			}
		}
	}
}

// WithVolatileSuffixes marks extra key suffixes as volatile.
func WithVolatileSuffixes(suffixes ...string) Option {
	return func(c *config) {
		for _, suffix := range suffixes {
			if suffix != "" {
				c.volatileSuffixes = append(c.volatileSuffixes, suffix)
			}
		}
	}
}

func newConfig(opts ...Option) config {
	cfg := config{
		volatileKeys:     make(map[string]struct{}, len(defaultVolatileKeys)),
		volatileSuffixes: append([]string(nil), defaultVolatileSuffixes...),
	}
	for _, key := range defaultVolatileKeys {
		cfg.volatileKeys[key] = struct{}{}
	}
	for _, opt := range opts {
		opt(&cfg)
	}
	return cfg
}

func (c config) isVolatile(key string) bool {
	if _, ok := c.volatileKeys[key]; ok {
		return true
	}
	for _, suffix := range c.volatileSuffixes {
		if strings.HasSuffix(key, suffix) {
			return true
		}
	}
	return false
}

// AssertJSON compares payload with testdata/golden/<name>.json inside the
// calling package. Formatting is canonical (sorted keys, two-space indent,
// trailing newline); volatile keys are blanked before the comparison.
func AssertJSON(t *testing.T, name string, payload any, opts ...Option) {
	t.Helper()
	assertJSONAt(t, goldenDir, name, payload, newConfig(opts...))
}

// AssertBytes compares data with testdata/golden/<name> byte for byte. The
// name is used as-is, so the caller controls the extension.
func AssertBytes(t *testing.T, name string, data []byte) {
	t.Helper()
	assertFile(t, goldenDir, name, data)
}

// Updating reports whether the test binary runs with -update. Tests that own
// their fixtures (rather than only their expected JSON) use it to decide
// between writing and comparing.
func Updating() bool {
	return update != nil && *update
}

func assertJSONAt(tb helper, root, name string, payload any, cfg config) {
	tb.Helper()
	encoded, err := marshalNormalized(payload, cfg)
	if err != nil {
		tb.Fatalf("testgolden: %v", err)
		return
	}
	assertFile(tb, root, name+".json", encoded)
}

func assertFile(tb helper, root, name string, got []byte) {
	tb.Helper()
	path := filepath.Join(root, name)

	if update != nil && *update {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			tb.Fatalf("testgolden: create golden directory %s: %v", filepath.Dir(path), err)
			return
		}
		if err := os.WriteFile(path, got, 0o644); err != nil {
			tb.Fatalf("testgolden: write golden %s: %v", path, err)
			return
		}
		tb.Logf("testgolden: updated %s", path)
		return
	}

	want, err := os.ReadFile(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		tb.Fatalf("testgolden: golden %s is missing.\nRun `go test ./<pkg> -run <Test> -update` to create it, then review the diff before committing.", path)
		return
	case err != nil:
		tb.Fatalf("testgolden: read golden %s: %v", path, err)
		return
	}

	if !bytes.Equal(want, got) {
		tb.Fatalf("testgolden: golden %s does not match:\n%s", path, firstDifference(want, got))
	}
}

// marshalNormalized renders payload as canonical JSON with volatile values
// blanked. It round-trips through encoding/json so custom MarshalJSON methods
// and number formatting are preserved before normalization.
func marshalNormalized(payload any, cfg config) ([]byte, error) {
	raw, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("marshal payload: %w", err)
	}
	decoder := json.NewDecoder(bytes.NewReader(raw)) // httpx-allowlist: input is bounded before this decode (see scripts/check-json-decoders.sh)
	decoder.UseNumber()
	var value any
	if err := decoder.Decode(&value); err != nil {
		return nil, fmt.Errorf("decode payload: %w", err)
	}
	// Disable HTML escaping: goldens are committed and reviewed, so
	// "<volatile>" must stay readable instead of becoming \u003cvolatile\u003e.
	var encoded bytes.Buffer
	encoder := json.NewEncoder(&encoded)
	encoder.SetEscapeHTML(false)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(normalizeValue(value, cfg)); err != nil {
		return nil, fmt.Errorf("encode golden: %w", err)
	}
	return encoded.Bytes(), nil
}

func normalizeValue(value any, cfg config) any {
	switch typed := value.(type) {
	case map[string]any:
		out := make(map[string]any, len(typed))
		for key, item := range typed {
			if cfg.isVolatile(key) {
				out[key] = volatilePlaceholder
				continue
			}
			out[key] = normalizeValue(item, cfg)
		}
		return out
	case []any:
		out := make([]any, len(typed))
		for index, item := range typed {
			out[index] = normalizeValue(item, cfg)
		}
		return out
	default:
		return value
	}
}

// firstDifference reports the first differing line so a failing contract test
// points at the field instead of dumping two whole documents.
func firstDifference(want, got []byte) string {
	wantLines := strings.Split(string(want), "\n")
	gotLines := strings.Split(string(got), "\n")
	limit := len(wantLines)
	if len(gotLines) < limit {
		limit = len(gotLines)
	}
	for index := 0; index < limit; index++ {
		if wantLines[index] != gotLines[index] {
			return fmt.Sprintf("first difference at line %d:\n  want: %s\n  got:  %s\n(run with -update to accept the new output)",
				index+1, truncate(wantLines[index]), truncate(gotLines[index]))
		}
	}
	return fmt.Sprintf("line count differs: want %d lines, got %d lines\n(run with -update to accept the new output)",
		len(wantLines), len(gotLines))
}

func truncate(line string) string {
	const maxLength = 240
	if len(line) <= maxLength {
		return line
	}
	return line[:maxLength] + "…"
}
