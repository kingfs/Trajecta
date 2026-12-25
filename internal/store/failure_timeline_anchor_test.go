package store

import (
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/kingfs/Trajecta/pkg/recordfile"
)

// writeTimelineLog writes one client-visible entry row that the failure
// timelines can select: a status >= 400 for the upstream failure timeline and
// a non-empty routing_failure_reason for the routing failure timeline.
func writeTimelineLog(t *testing.T, st *Store, dir, name string, at time.Time, statusCode int, model, upstreamID, failureReason string) {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte("# anchor\n"), 0o644); err != nil {
		t.Fatalf("WriteFile(%q) error = %v", name, err)
	}
	header := recordfile.RecordHeader{
		Version: "LLM_PROXY_V3",
		Meta: recordfile.MetaData{
			RequestID:            name,
			Time:                 at,
			Model:                model,
			URL:                  "/v1/responses",
			Method:               http.MethodPost,
			StatusCode:           statusCode,
			DurationMs:           100,
			SelectedUpstreamID:   upstreamID,
			RoutingFailureReason: failureReason,
		},
	}
	if err := st.UpsertLogWithGrouping(path, header, GroupingInfo{}); err != nil {
		t.Fatalf("UpsertLogWithGrouping(%q) error = %v", name, err)
	}
}

// timelineTotal and timelineAt help tests assert a failure timeline without
// depending on the bucket count.
func timelineTotal(items []TimeCountItem) int {
	total := 0
	for _, item := range items {
		total += item.Count
	}
	return total
}

func timelineAt(items []TimeCountItem, slot time.Time) (int, bool) {
	for _, item := range items {
		if item.Time.Equal(slot) {
			return item.Count, true
		}
	}
	return 0, false
}

// assertTrailingNowBucket checks the last timeline bucket is the current one in
// loc and empty (the seeded failure is older than the current bucket). It allows
// the call to straddle a bucket boundary.
func assertTrailingNowBucket(t *testing.T, label string, items []TimeCountItem, before, after time.Time, bucketSize time.Duration, loc *time.Location) {
	t.Helper()
	if len(items) == 0 {
		t.Fatalf("%s timeline is empty", label)
	}
	last := items[len(items)-1]
	wantBefore := bucketSlot(before, bucketSize, loc)
	wantAfter := bucketSlot(after, bucketSize, loc)
	if !last.Time.Equal(wantBefore) && !last.Time.Equal(wantAfter) {
		t.Fatalf("%s last bucket = %s, want the current %s bucket (%s or %s)", label, last.Time, bucketSize, wantBefore, wantAfter)
	}
	if last.Count != 0 {
		t.Fatalf("%s last bucket count = %d, want 0 (trailing empty bucket anchored at now)", label, last.Count)
	}
}

// A finite window anchors the upstream failure timeline at the current
// instant: the grid ends at the current bucket even when the latest failure is
// 90 minutes old, so the trailing current bucket is present and empty. An
// unbounded ("all") read keeps anchoring at the latest failure (and ignores
// newer successful rows).
func TestUpstreamDetailFailureTimelineAnchorsAtNow(t *testing.T) {
	dir := t.TempDir()
	st, err := newSQLiteTestStore(dir)
	if err != nil {
		t.Fatalf("newSQLiteTestStore() error = %v", err)
	}
	defer st.Close()

	now := time.Now().UTC()
	failureAt := now.Add(-90 * time.Minute)
	writeTimelineLog(t, st, dir, "upstream-failure.http", failureAt, http.StatusServiceUnavailable, "gpt-anchor", "anchor-up", "")
	writeTimelineLog(t, st, dir, "upstream-success.http", now.Add(-5*time.Minute), http.StatusOK, "gpt-anchor", "anchor-up", "")

	const bucketSize = time.Hour
	finiteBefore := time.Now().UTC()
	finite, err := st.GetUpstreamDetail("anchor-up", finiteBefore.Add(-24*time.Hour), "", 10, bucketSize, 24, time.UTC)
	if err != nil {
		t.Fatalf("GetUpstreamDetail(finite) error = %v", err)
	}
	finiteAfter := time.Now().UTC()
	if len(finite.Timeline) != 24 {
		t.Fatalf("finite timeline buckets = %d, want 24", len(finite.Timeline))
	}
	assertTrailingNowBucket(t, "upstream finite", finite.Timeline, finiteBefore, finiteAfter, bucketSize, time.UTC)
	if got := timelineTotal(finite.Timeline); got != 1 {
		t.Fatalf("finite timeline total = %d, want 1: %+v", got, finite.Timeline)
	}
	failureSlot := bucketSlot(failureAt, bucketSize, time.UTC)
	if got, ok := timelineAt(finite.Timeline, failureSlot); !ok || got != 1 {
		t.Fatalf("finite timeline failure bucket %s = %d (present %v), want 1", failureSlot, got, ok)
	}

	// "all" still anchors at the latest matching failure (now-90m), not at the
	// newer successful row (now-5m).
	all, err := st.GetUpstreamDetail("anchor-up", time.Time{}, "", 10, bucketSize, 4, time.UTC)
	if err != nil {
		t.Fatalf("GetUpstreamDetail(all) error = %v", err)
	}
	if len(all.Timeline) != 4 {
		t.Fatalf("all timeline buckets = %d, want 4", len(all.Timeline))
	}
	if last := all.Timeline[len(all.Timeline)-1]; !last.Time.Equal(failureSlot) || last.Count != 1 {
		t.Fatalf("all timeline last bucket = %+v, want failure bucket %s count 1", last, failureSlot)
	}
	if got := timelineTotal(all.Timeline); got != 1 {
		t.Fatalf("all timeline total = %d, want 1: %+v", got, all.Timeline)
	}

	// The local-day grid must also end at the current local day when the window
	// uses a non-UTC location: the guard must not compare bucketSlot results
	// against a UTC-truncated instant.
	shanghai, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		t.Skipf("Asia/Shanghai is unavailable: %v", err)
	}
	localDir := t.TempDir()
	localStore, err := newSQLiteTestStore(localDir)
	if err != nil {
		t.Fatalf("newSQLiteTestStore(local) error = %v", err)
	}
	defer localStore.Close()
	localNow := time.Now().UTC()
	todayLocalMidnight := bucketSlot(localNow, 24*time.Hour, shanghai)
	previousDayFailure := todayLocalMidnight.Add(-2 * time.Hour)
	writeTimelineLog(t, localStore, localDir, "upstream-local-failure.http", previousDayFailure, http.StatusServiceUnavailable, "gpt-anchor", "anchor-up", "")
	localBefore := time.Now().UTC()
	local, err := localStore.GetUpstreamDetail("anchor-up", localBefore.Add(-48*time.Hour), "", 10, 24*time.Hour, 3, shanghai)
	if err != nil {
		t.Fatalf("GetUpstreamDetail(local) error = %v", err)
	}
	localAfter := time.Now().UTC()
	if len(local.Timeline) != 3 {
		t.Fatalf("local timeline buckets = %d, want 3", len(local.Timeline))
	}
	assertTrailingNowBucket(t, "upstream local", local.Timeline, localBefore, localAfter, 24*time.Hour, shanghai)
	if got := timelineTotal(local.Timeline); got != 1 {
		t.Fatalf("local timeline total = %d, want 1: %+v", got, local.Timeline)
	}
	if got, ok := timelineAt(local.Timeline, bucketSlot(previousDayFailure, 24*time.Hour, shanghai)); !ok || got != 1 {
		t.Fatalf("local timeline previous-day bucket = %d (present %v), want 1: %+v", got, ok, local.Timeline)
	}
}

// A finite window anchors the routing failure timeline at the current instant,
// leaving a trailing empty bucket for a failure 90 minutes old; "all" keeps
// anchoring at the latest routing failure and ignores newer non-failure rows.
func TestRoutingFailureTimelineAnchorsAtNow(t *testing.T) {
	dir := t.TempDir()
	st, err := newSQLiteTestStore(dir)
	if err != nil {
		t.Fatalf("newSQLiteTestStore() error = %v", err)
	}
	defer st.Close()

	now := time.Now().UTC()
	failureAt := now.Add(-90 * time.Minute)
	writeTimelineLog(t, st, dir, "routing-failure.http", failureAt, http.StatusBadGateway, "gpt-anchor", "anchor-up", "no_supporting_target")
	writeTimelineLog(t, st, dir, "routing-success.http", now.Add(-5*time.Minute), http.StatusOK, "gpt-anchor", "anchor-up", "")

	const bucketSize = time.Hour
	finiteBefore := time.Now().UTC()
	finite, err := st.GetRoutingFailureAnalytics(finiteBefore.Add(-24*time.Hour), "", 5, 5, bucketSize, 24, time.UTC)
	if err != nil {
		t.Fatalf("GetRoutingFailureAnalytics(finite) error = %v", err)
	}
	finiteAfter := time.Now().UTC()
	if finite.Total != 1 {
		t.Fatalf("finite routing total = %d, want 1", finite.Total)
	}
	if len(finite.Timeline) != 24 {
		t.Fatalf("finite routing timeline buckets = %d, want 24", len(finite.Timeline))
	}
	assertTrailingNowBucket(t, "routing finite", finite.Timeline, finiteBefore, finiteAfter, bucketSize, time.UTC)
	if got := timelineTotal(finite.Timeline); got != 1 {
		t.Fatalf("finite routing timeline total = %d, want 1: %+v", got, finite.Timeline)
	}
	failureSlot := bucketSlot(failureAt, bucketSize, time.UTC)
	if got, ok := timelineAt(finite.Timeline, failureSlot); !ok || got != 1 {
		t.Fatalf("finite routing timeline failure bucket %s = %d (present %v), want 1", failureSlot, got, ok)
	}

	all, err := st.GetRoutingFailureAnalytics(time.Time{}, "", 5, 5, bucketSize, 4, time.UTC)
	if err != nil {
		t.Fatalf("GetRoutingFailureAnalytics(all) error = %v", err)
	}
	if len(all.Timeline) != 4 {
		t.Fatalf("all routing timeline buckets = %d, want 4", len(all.Timeline))
	}
	if last := all.Timeline[len(all.Timeline)-1]; !last.Time.Equal(failureSlot) || last.Count != 1 {
		t.Fatalf("all routing timeline last bucket = %+v, want failure bucket %s count 1", last, failureSlot)
	}
	if got := timelineTotal(all.Timeline); got != 1 {
		t.Fatalf("all routing timeline total = %d, want 1: %+v", got, all.Timeline)
	}
}
