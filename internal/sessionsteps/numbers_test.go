package sessionsteps

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kingfs/Trajecta/internal/store"
	"github.com/kingfs/Trajecta/pkg/observe"
)

type stepViewCacheProbe struct {
	loads  int
	stores int
}

func (c *stepViewCacheProbe) Load(string) ([]byte, bool) {
	c.loads++
	return nil, false
}

func (c *stepViewCacheProbe) Store(string, []byte) error {
	c.stores++
	return nil
}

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

	var reads atomic.Int32
	readFactsFn = func(context.Context, *observe.Registry, store.LogEntry) facts {
		reads.Add(1)
		return facts{}
	}
	t.Cleanup(func() { readFactsFn = readFacts })

	cache := &stepViewCacheProbe{}
	view, err := Build(context.Background(), "sess-numbers", []store.LogEntry{entry}, Options{
		SkipContent: true,
		Cache:       cache,
		Now:         fixedClock(base),
	})
	if err != nil {
		t.Fatalf("Build() error = %v", err)
	}
	if got := reads.Load(); got != 0 {
		t.Fatalf("numbers-only build read %d cassettes; it must not enter the cassette path", got)
	}
	if cache.loads != 0 || cache.stores != 0 {
		t.Fatalf("numbers-only build touched the window cache: loads=%d stores=%d", cache.loads, cache.stores)
	}
	if !view.Window.ContentDeferred {
		t.Fatal("numbers-only view did not mark content as deferred")
	}
	if view.Window.ContentPending != view.Window.Returned {
		t.Fatalf("ContentPending = %d, want %d (every returned step's content is deferred)", view.Window.ContentPending, view.Window.Returned)
	}
	if len(view.Turns) != 0 {
		t.Fatalf("numbers-only view returned %d turns; it must not read cassettes", len(view.Turns))
	}
	if view.Totals.Turns != nil {
		t.Fatalf("totals.turns = %d, want unknown without the cassette pass", *view.Totals.Turns)
	}
	if view.Totals.Steps != 1 || view.Totals.Input != 10 {
		t.Fatalf("totals = %+v, want steps=1 input=10 from the index rows", view.Totals)
	}
	var warned bool
	for _, warning := range view.Warnings {
		if warning.Code == WarningContentPending {
			warned = true
		}
	}
	if !warned {
		t.Fatalf("warnings = %+v, want the content-pending warning", view.Warnings)
	}
}

func TestBuildContentIncludesTurnsAndIsNotDeferred(t *testing.T) {
	dir := t.TempDir()
	base := time.Date(2026, 4, 20, 9, 0, 0, 0, time.UTC)
	entry := writeCassette(t, dir, cassetteSpec{
		id: "t1", time: base, duration: time.Second, ttft: 100 * time.Millisecond,
		prompt: 10, completion: 5,
		reqBody: chatRequest(userHello),
		resBody: finalResponse("ok", 10, 5, 0),
	})

	view, err := Build(context.Background(), "sess-content", []store.LogEntry{entry}, Options{
		Now: fixedClock(base),
	})
	if err != nil {
		t.Fatalf("Build() error = %v", err)
	}
	if view.Window.ContentDeferred {
		t.Fatal("content build marked the response as deferred")
	}
	if view.Window.ContentPending != 0 {
		t.Fatalf("ContentPending = %d, want 0 for a readable cassette", view.Window.ContentPending)
	}
	if len(view.Turns) != 1 || len(view.Turns[0].Steps) != 1 {
		t.Fatalf("turns = %+v, want one turn with one step", view.Turns)
	}
	step := view.Turns[0].Steps[0]
	if step.Content == nil {
		t.Fatal("content step has no parsed content")
	}
	if view.Totals.Turns == nil || *view.Totals.Turns != 1 {
		t.Fatalf("totals.turns = %v, want 1 for a fully covered session", view.Totals.Turns)
	}
}
