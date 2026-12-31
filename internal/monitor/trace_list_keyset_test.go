package monitor

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/kingfs/Trajecta/internal/store"
	"github.com/kingfs/Trajecta/pkg/recordfile"
)

func seedKeysetListTrace(t *testing.T, st *store.Store, dir, name string, recorded time.Time) string {
	t.Helper()
	path := filepath.Join(dir, name+".http")
	if err := os.WriteFile(path, []byte("# trajecta/v3\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(%s) error = %v", name, err)
	}
	header := recordfile.RecordHeader{Version: "LLM_PROXY_V3"}
	header.Meta.RequestID = "req_" + name
	header.Meta.Time = recorded
	header.Meta.Method = "POST"
	header.Meta.URL = "http://proxy.local/v1/chat/completions"
	header.Meta.Provider = "openai"
	header.Meta.Model = "gpt-4o"
	header.Meta.StatusCode = 200
	header.Meta.DurationMs = 10
	traceID, err := st.UpsertLogWithGroupingAndTraceID(path, header, store.GroupingInfo{})
	if err != nil {
		t.Fatalf("UpsertLogWithGroupingAndTraceID(%s) error = %v", name, err)
	}
	return traceID
}

func getTraceList(t *testing.T, st *store.Store, query string) (listResponse, int) {
	t.Helper()
	rr := httptest.NewRecorder()
	traceListReadHandler(st).ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/api/traces?"+query, nil))
	var payload listResponse
	if rr.Code == http.StatusOK {
		if err := json.Unmarshal(rr.Body.Bytes(), &payload); err != nil {
			t.Fatalf("json.Unmarshal() error = %v; body=%s", err, rr.Body.String())
		}
	}
	return payload, rr.Code
}

func TestTraceListCursorWalksKeysetPages(t *testing.T) {
	outputDir := t.TempDir()
	st, err := newTestStore(outputDir)
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	base := time.Date(2026, 12, 12, 8, 0, 0, 0, time.UTC)
	seeded := make(map[string]bool, 5)
	for index := 0; index < 5; index++ {
		seeded[seedKeysetListTrace(t, st, outputDir, fmt.Sprintf("keyset-%d", index), base.Add(time.Duration(index)*time.Minute))] = true
	}

	seen := make(map[string]bool, len(seeded))
	cursor := ""
	for attempt := 0; attempt < len(seeded)+1; attempt++ {
		query := "page_size=2"
		if cursor != "" {
			query += "&cursor=" + url.QueryEscape(cursor)
		}
		payload, status := getTraceList(t, st, query)
		if status != http.StatusOK {
			t.Fatalf("GET /api/traces?%s status = %d", query, status)
		}
		if payload.Page != 1 || payload.PageSize != 2 || payload.Total != len(seeded) || payload.TotalPages != 3 {
			t.Fatalf("page metadata = %+v, want page 1, size 2, total %d, 3 pages", payload, len(seeded))
		}
		for _, item := range payload.Items {
			if seen[item.ID] {
				t.Fatalf("duplicate trace %s across cursor pages", item.ID)
			}
			if !seeded[item.ID] {
				t.Fatalf("cursor page returned unknown trace %s", item.ID)
			}
			seen[item.ID] = true
		}
		if payload.NextCursor == "" {
			break
		}
		if len(payload.Items) != 2 {
			t.Fatalf("next_cursor present on a page with %d items", len(payload.Items))
		}
		last := payload.Items[len(payload.Items)-1]
		decoded, err := store.DecodeCursor(payload.NextCursor)
		if err != nil {
			t.Fatalf("DecodeCursor(next_cursor) error = %v", err)
		}
		if decoded.TraceID != last.ID || !decoded.RecordedAt.Equal(last.RecordedAt) {
			t.Fatalf("next_cursor = %+v, want last item %s at %v", decoded, last.ID, last.RecordedAt)
		}
		cursor = payload.NextCursor
	}
	if len(seen) != len(seeded) {
		t.Fatalf("cursor walk saw %d traces, want %d", len(seen), len(seeded))
	}
}

func TestTraceListCursorStopsAtExactPageBoundary(t *testing.T) {
	outputDir := t.TempDir()
	st, err := newTestStore(outputDir)
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	base := time.Date(2026, 12, 12, 8, 0, 0, 0, time.UTC)
	seeded := make(map[string]bool, 4)
	for index := 0; index < 4; index++ {
		seeded[seedKeysetListTrace(t, st, outputDir, fmt.Sprintf("boundary-%d", index), base.Add(time.Duration(index)*time.Minute))] = true
	}

	seen := make(map[string]bool, len(seeded))
	cursor := ""
	for attempt := 0; attempt < 3; attempt++ {
		query := "page_size=2"
		if cursor != "" {
			query += "&cursor=" + url.QueryEscape(cursor)
		}
		payload, status := getTraceList(t, st, query)
		if status != http.StatusOK {
			t.Fatalf("GET /api/traces?%s status = %d", query, status)
		}
		for _, item := range payload.Items {
			if seen[item.ID] {
				t.Fatalf("duplicate trace %s across cursor pages", item.ID)
			}
			seen[item.ID] = true
		}
		if len(seen) == len(seeded) {
			if len(payload.Items) != 2 {
				t.Fatalf("final page items = %d, want 2", len(payload.Items))
			}
			if payload.NextCursor != "" {
				t.Fatalf("next_cursor = %q on the last full page", payload.NextCursor)
			}
			break
		}
		if payload.NextCursor == "" {
			t.Fatalf("next_cursor is empty after page with %d of %d items", len(seen), len(seeded))
		}
		cursor = payload.NextCursor
	}
	if len(seen) != len(seeded) {
		t.Fatalf("cursor walk saw %d traces, want %d", len(seen), len(seeded))
	}
}

func TestTraceListPagePathStaysCompatible(t *testing.T) {
	outputDir := t.TempDir()
	st, err := newTestStore(outputDir)
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	base := time.Date(2026, 12, 12, 8, 0, 0, 0, time.UTC)
	for index := 0; index < 5; index++ {
		seedKeysetListTrace(t, st, outputDir, fmt.Sprintf("offset-%d", index), base.Add(time.Duration(index)*time.Minute))
	}

	payload, status := getTraceList(t, st, "page=2&page_size=2")
	if status != http.StatusOK {
		t.Fatalf("GET /api/traces?page=2 status = %d", status)
	}
	if payload.Page != 2 || payload.PageSize != 2 || payload.Total != 5 || payload.TotalPages != 3 {
		t.Fatalf("page metadata = %+v, want page 2, size 2, total 5, 3 pages", payload)
	}
	if len(payload.Items) != 2 {
		t.Fatalf("page 2 items = %d, want 2", len(payload.Items))
	}
	if payload.NextCursor == "" {
		t.Fatal("page 2 next_cursor is empty, want a position for page 3")
	}
	if payload.Stats.TotalRequest != 5 {
		t.Fatalf("stats.total_request = %d, want 5", payload.Stats.TotalRequest)
	}
}

func TestTraceListCursorRejectsInvalidAndOffset(t *testing.T) {
	outputDir := t.TempDir()
	st, err := newTestStore(outputDir)
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	seedKeysetListTrace(t, st, outputDir, "reject", time.Date(2026, 12, 12, 8, 0, 0, 0, time.UTC))

	if _, status := getTraceList(t, st, "cursor=not-a-cursor"); status != http.StatusBadRequest {
		t.Fatalf("invalid cursor status = %d, want 400", status)
	}
	cursor := store.EncodeCursor(store.TraceCursor{
		RecordedAt: time.Date(2026, 12, 12, 8, 0, 0, 0, time.UTC),
		TraceID:    "x",
	})
	if _, status := getTraceList(t, st, "page=2&cursor="+url.QueryEscape(cursor)); status != http.StatusBadRequest {
		t.Fatalf("cursor with page>1 status = %d, want 400", status)
	}
}
