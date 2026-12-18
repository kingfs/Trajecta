package query

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kingfs/Trajecta/internal/store"
)

func TestListReadServiceResolvesDisplayLocationPerCall(t *testing.T) {
	shanghai, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		t.Skipf("Asia/Shanghai is unavailable: %v", err)
	}

	current := time.UTC
	service := NewListReadService(ListReadOptions{
		Location: func() *time.Location { return current },
	})
	if got := service.displayLocation(); got != time.UTC {
		t.Fatalf("displayLocation() = %v, want UTC", got)
	}

	current = shanghai
	if got := service.displayLocation(); got != shanghai {
		t.Fatalf("displayLocation() after provider change = %v, want %v", got, shanghai)
	}

	nilProvider := NewListReadService(ListReadOptions{})
	if got := nilProvider.displayLocation(); got != time.UTC {
		t.Fatalf("displayLocation() with nil provider = %v, want UTC", got)
	}
	withNilResult := NewListReadService(ListReadOptions{
		Location: func() *time.Location { return nil },
	})
	if got := withNilResult.displayLocation(); got != time.UTC {
		t.Fatalf("displayLocation() with nil result = %v, want UTC", got)
	}
}

func TestListReadLegacyErrorsKeepMonitorPrefixes(t *testing.T) {
	dir := t.TempDir()
	st, err := store.NewWithDatabase(dir, "sqlite", filepath.Join(dir, "trace_index.sqlite3"), 4, 4)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	if err := st.Close(); err != nil {
		t.Fatalf("close store: %v", err)
	}

	if _, err := LoadTraceListLegacy(context.Background(), st, 1, 10, store.ListFilter{}, ""); err == nil || !strings.HasPrefix(err.Error(), "query error: ") {
		t.Fatalf("trace list error = %v, want query error prefix", err)
	}
	if _, err := LoadSessionListLegacy(context.Background(), st, 1, 10, store.ListFilter{}); err == nil || !strings.HasPrefix(err.Error(), "query error: ") {
		t.Fatalf("session list error = %v, want query error prefix", err)
	}
}
