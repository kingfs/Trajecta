package sessionsteps

import (
	"context"
	"testing"
	"time"

	"github.com/kingfs/Trajecta/internal/store"
)

func TestBuildNumbersOnlyDoesNotTouchCassettes(t *testing.T) {
	dir := t.TempDir()
	base := time.Date(2026, 4, 20, 9, 0, 0, 0, time.UTC)
	entry := writeCassette(t, dir, cassetteSpec{
		id: "t1", time: base, duration: time.Second, ttft: 100 * time.Millisecond,
		prompt: 10, completion: 5,
		reqBody:    chatRequest(userHello),
		resBody:    finalResponse("ok", 10, 5, 0),
		brokenPath: true,
	})

	view, err := Build(context.Background(), "sess-numbers", []store.LogEntry{entry}, Options{
		SkipContent: true,
		Now:         fixedClock(base),
	})
	if err != nil {
		t.Fatalf("Build() error = %v", err)
	}
	if !view.Window.ContentDeferred {
		t.Fatal("numbers-only view did not mark content as deferred")
	}
	if view.Window.ContentPending != 1 {
		t.Fatalf("ContentPending = %d, want 1 (the step's content is deferred)", view.Window.ContentPending)
	}
	if len(view.Turns) != 0 {
		t.Fatalf("numbers-only view returned %d turns; it must not read cassettes", len(view.Turns))
	}
	if view.Totals.Steps != 1 || view.Totals.Input != 10 {
		t.Fatalf("totals = %+v, want steps=1 input=10 from the index rows", view.Totals)
	}
}
