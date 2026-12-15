package testgolden

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fakeTB records failures instead of aborting the test, so the comparison
// paths can be exercised without a real *testing.T.
type fakeTB struct {
	failed   bool
	failures []string
	logs     []string
}

func (f *fakeTB) Helper() {}

func (f *fakeTB) Fatalf(format string, args ...any) {
	f.failed = true
	f.failures = append(f.failures, fmt.Sprintf(format, args...))
}

func (f *fakeTB) Logf(format string, args ...any) {
	f.logs = append(f.logs, fmt.Sprintf(format, args...))
}

func setUpdate(t *testing.T, on bool) {
	t.Helper()
	previous := *update
	*update = on
	t.Cleanup(func() { *update = previous })
}

func TestMarshalNormalizedIsDeterministic(t *testing.T) {
	payload := map[string]any{
		"zeta":  map[string]any{"b": 2, "a": 1},
		"alpha": "first",
		"count": 3,
	}
	first, err := marshalNormalized(payload, newConfig())
	if err != nil {
		t.Fatalf("marshalNormalized() error = %v", err)
	}
	second, err := marshalNormalized(payload, newConfig())
	if err != nil {
		t.Fatalf("marshalNormalized() second error = %v", err)
	}
	if !bytes.Equal(first, second) {
		t.Fatalf("marshalNormalized() is not deterministic:\n%s\n---\n%s", first, second)
	}
	if !strings.HasSuffix(string(first), "\n") {
		t.Fatalf("marshalNormalized() must end with a newline, got %q", string(first))
	}
	if strings.Index(string(first), `"alpha"`) > strings.Index(string(first), `"zeta"`) {
		t.Fatalf("marshalNormalized() must sort object keys, got:\n%s", first)
	}
}

func TestMarshalNormalizedBlanksVolatileFields(t *testing.T) {
	encoded, err := marshalNormalized(map[string]any{
		"created_at": "2026-12-12T00:00:00Z",
		"ttft_ms":    42,
		"note":       "keep-me",
		"nested": map[string]any{
			"updated_at": "yesterday",
			"model":      "gpt-4o",
		},
		"items": []any{
			map[string]any{"last_probe_at": "never"},
			"plain",
		},
	}, newConfig())
	if err != nil {
		t.Fatalf("marshalNormalized() error = %v", err)
	}
	text := string(encoded)
	for _, volatile := range []string{"2026-12-12", "yesterday", "never", "42"} {
		if strings.Contains(text, volatile) {
			t.Fatalf("volatile value %q leaked into golden:\n%s", volatile, text)
		}
	}
	if count := strings.Count(text, volatilePlaceholder); count != 4 {
		t.Fatalf("volatile placeholders = %d, want 4:\n%s", count, text)
	}
	if !strings.Contains(text, "keep-me") || !strings.Contains(text, "gpt-4o") {
		t.Fatalf("non-volatile values must be preserved:\n%s", text)
	}
}

func TestOptionsExtendDefaultsWithoutMutatingThem(t *testing.T) {
	custom := newConfig(
		WithVolatileKeys("request_id"),
		WithVolatileSuffixes("_id"),
	)
	if !custom.isVolatile("request_id") {
		t.Fatal("WithVolatileKeys did not extend the policy")
	}
	if !custom.isVolatile("trace_id") {
		t.Fatal("WithVolatileSuffixes did not extend the policy")
	}

	fresh := newConfig()
	if fresh.isVolatile("request_id") || fresh.isVolatile("trace_id") {
		t.Fatal("options leaked into the default policy")
	}
	if !fresh.isVolatile("created_at") {
		t.Fatal("default volatile suffixes were lost")
	}
}

func TestUpdatingReflectsTheFlag(t *testing.T) {
	setUpdate(t, true)
	if !Updating() {
		t.Fatal("Updating() = false with -update enabled")
	}
	setUpdate(t, false)
	if Updating() {
		t.Fatal("Updating() = true without -update")
	}
}

func TestGoldenUpdate(t *testing.T) {
	dir := t.TempDir()
	setUpdate(t, true)

	writer := &fakeTB{}
	assertJSONAt(writer, dir, "api/traces", map[string]any{
		"ok":         true,
		"created_at": "whenever",
	}, newConfig())
	if writer.failed {
		t.Fatalf("update mode failed: %v", writer.failures)
	}

	path := filepath.Join(dir, "api", "traces.json")
	written, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("golden was not written to %s: %v", path, err)
	}
	if !strings.Contains(string(written), volatilePlaceholder) {
		t.Fatalf("written golden did not normalize the volatile field:\n%s", written)
	}

	setUpdate(t, false)
	reader := &fakeTB{}
	assertJSONAt(reader, dir, "api/traces", map[string]any{
		"ok":         true,
		"created_at": "a-different-moment",
	}, newConfig())
	if reader.failed {
		t.Fatalf("compare after update failed: %v", reader.failures)
	}
}

func TestMissingGoldenFailsInsteadOfSkipping(t *testing.T) {
	setUpdate(t, false)
	tb := &fakeTB{}
	assertFile(tb, t.TempDir(), "absent.json", []byte("{}\n"))
	if !tb.failed {
		t.Fatal("a missing golden must fail the test")
	}
	if !strings.Contains(tb.failures[0], "-update") {
		t.Fatalf("failure must explain how to create the golden, got: %s", tb.failures[0])
	}
}

func TestMismatchReportsTheFirstDifferingLine(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "sample.txt")
	if err := os.WriteFile(path, []byte("alpha\nbravo\ncharlie\n"), 0o644); err != nil {
		t.Fatalf("write fixture: %v", err)
	}

	setUpdate(t, false)
	tb := &fakeTB{}
	assertFile(tb, dir, "sample.txt", []byte("alpha\nBRAVO\ncharlie\n"))
	if !tb.failed {
		t.Fatal("a differing payload must fail the test")
	}
	message := tb.failures[0]
	if !strings.Contains(message, "line 2") {
		t.Fatalf("failure must name the first differing line, got:\n%s", message)
	}
	if !strings.Contains(message, "bravo") || !strings.Contains(message, "BRAVO") {
		t.Fatalf("failure must show both sides, got:\n%s", message)
	}
}

func TestBytesAreComparedExactly(t *testing.T) {
	dir := t.TempDir()
	setUpdate(t, true)
	writer := &fakeTB{}
	assertFile(writer, dir, "cassette.http", []byte("body\n"))
	if writer.failed {
		t.Fatalf("update mode failed: %v", writer.failures)
	}

	setUpdate(t, false)
	exact := &fakeTB{}
	assertFile(exact, dir, "cassette.http", []byte("body\n"))
	if exact.failed {
		t.Fatalf("identical bytes must pass, got: %v", exact.failures)
	}

	trailing := &fakeTB{}
	assertFile(trailing, dir, "cassette.http", []byte("body"))
	if !trailing.failed {
		t.Fatal("a dropped trailing newline must fail the byte comparison")
	}
}
