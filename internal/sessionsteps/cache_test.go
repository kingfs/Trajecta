package sessionsteps

import (
	"context"
	"testing"
	"time"

	"github.com/kingfs/Trajecta/internal/app/query"
	"github.com/kingfs/Trajecta/internal/store"
)

// TestSecondStepsRequestDoesNotParse pins the decision-gate SKIP branch: with
// no session_timeline table, the second request for the same window is served
// from the 30s process cache and adds no cassette parse.
func TestSecondStepsRequestDoesNotParse(t *testing.T) {
	dir := t.TempDir()
	base := time.Date(2026, 12, 12, 8, 0, 0, 0, time.UTC)
	entry := writeCassette(t, dir, cassetteSpec{
		id: "cache-1", time: base, duration: time.Second, ttft: 100 * time.Millisecond,
		prompt: 10, completion: 5,
		reqBody: chatRequest(userHello),
		resBody: finalResponse("ok", 10, 5, 0),
	})
	entries := []store.LogEntry{entry}
	options := Options{
		Cache: query.NewProcessCache(time.Minute),
		Now:   fixedClock(base),
	}

	before := ParsedCassetteCount()
	first, err := Build(context.Background(), "sess-cache", entries, options)
	if err != nil {
		t.Fatalf("first Build() error = %v", err)
	}
	afterFirst := ParsedCassetteCount()
	if afterFirst <= before {
		t.Fatalf("first Build parsed %d cassettes, want at least one", afterFirst-before)
	}

	second, err := Build(context.Background(), "sess-cache", entries, options)
	if err != nil {
		t.Fatalf("second Build() error = %v", err)
	}
	afterSecond := ParsedCassetteCount()
	if afterSecond != afterFirst {
		t.Fatalf("second Build parsed %d more cassettes; want 0 (cache hit)", afterSecond-afterFirst)
	}
	if first.BuilderVersion != second.BuilderVersion || len(first.Turns) != len(second.Turns) {
		t.Fatalf("cached view differs: %d/%d turns vs %d/%d", len(first.Turns), first.BuilderVersion, len(second.Turns), second.BuilderVersion)
	}
}
