package recorder

import (
	"bytes"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kingfs/Trajecta/internal/store"
)

// stubFreeBytes replaces the disk measurement with a fixed answer for the
// duration of one test, so the guard does not depend on the real free space of
// the machine running the suite.
func stubFreeBytes(t *testing.T, fn func(string) (int64, error)) {
	t.Helper()
	previous := freeBytesFunc
	freeBytesFunc = fn
	t.Cleanup(func() { freeBytesFunc = previous })
}

func TestGuardStopsInsteadOfTruncating(t *testing.T) {
	dir := t.TempDir()
	st, err := newTestStore(dir)
	if err != nil {
		t.Fatalf("newTestStore() error = %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	t.Run("low disk refuses the recording and writes an event", func(t *testing.T) {
		stubFreeBytes(t, func(string) (int64, error) { return 100, nil })
		SetCapacityLimits(1<<62, 0)
		t.Cleanup(func() { SetCapacityLimits(0, 0) })

		recordDir := t.TempDir()
		recorder := New(recordDir, false, st)
		request, err := http.NewRequest(http.MethodPost, "http://proxy.local/v1/chat/completions",
			bytes.NewReader([]byte(`{"model":"gpt-4o","messages":[]}`)))
		if err != nil {
			t.Fatalf("NewRequest() error = %v", err)
		}
		if _, err := recorder.PrepareLogFileWithOptionsAndBody(request, PrepareOptions{SiteURL: "https://api.openai.com"}, []byte(`{"model":"gpt-4o","messages":[]}`)); err == nil {
			t.Fatal("PrepareLogFile accepted a recording under the free-space budget")
		}
		var cassettes int
		_ = filepath.Walk(recordDir, func(path string, info os.FileInfo, err error) error {
			if err == nil && !info.IsDir() && filepath.Ext(path) == ".http" {
				cassettes++
			}
			return nil
		})
		if cassettes != 0 {
			t.Fatalf("found %d cassettes after a refused recording", cassettes)
		}
		page, err := st.ListSystemEvents(store.SystemEventFilter{Category: "capacity", Page: 1, PageSize: 10})
		if err != nil {
			t.Fatalf("ListSystemEvents() error = %v", err)
		}
		if len(page.Items) == 0 {
			t.Fatal("low-disk refusal did not write a system event")
		}
	})

	t.Run("near the free-space budget warns but keeps recording", func(t *testing.T) {
		// 1000 bytes free against a 950-byte budget: above the hard stop, below
		// the 110% warning threshold, so recording succeeds and warns.
		stubFreeBytes(t, func(string) (int64, error) { return 1000, nil })
		recordDir := t.TempDir()
		SetCapacityLimits(950, 0)
		t.Cleanup(func() { SetCapacityLimits(0, 0) })
		recorder := New(recordDir, false, st)
		request, _ := http.NewRequest(http.MethodPost, "http://proxy.local/v1/chat/completions", bytes.NewReader([]byte(`{"model":"gpt-4o"}`)))
		if _, err := recorder.PrepareLogFileWithOptionsAndBody(request, PrepareOptions{SiteURL: "https://api.openai.com"}, []byte(`{"model":"gpt-4o"}`)); err != nil {
			t.Fatalf("PrepareLogFile refused a recording above the budget: %v", err)
		}
		page, err := st.ListSystemEvents(store.SystemEventFilter{Category: "capacity", Page: 1, PageSize: 20})
		if err != nil {
			t.Fatalf("ListSystemEvents: %v", err)
		}
		found := false
		for _, event := range page.Items {
			if event.Severity == "warning" && strings.Contains(event.Title, "close to min_free_bytes") {
				found = true
			}
		}
		if !found {
			t.Fatalf("no near-threshold warning event: %+v", page.Items)
		}
	})

	t.Run("unreadable free space refuses instead of disabling the guard", func(t *testing.T) {
		stubFreeBytes(t, func(string) (int64, error) { return 0, os.ErrPermission })
		SetCapacityLimits(1, 0)
		t.Cleanup(func() { SetCapacityLimits(0, 0) })

		recordDir := t.TempDir()
		recorder := New(recordDir, false, st)
		request, _ := http.NewRequest(http.MethodPost, "http://proxy.local/v1/chat/completions", bytes.NewReader([]byte(`{"model":"gpt-4o"}`)))
		if _, err := recorder.PrepareLogFileWithOptionsAndBody(request, PrepareOptions{SiteURL: "https://api.openai.com"}, []byte(`{"model":"gpt-4o"}`)); err == nil {
			t.Fatal("PrepareLogFile accepted a recording when free space could not be measured")
		}
	})

	t.Run("response over the byte budget is removed, not truncated", func(t *testing.T) {
		SetCapacityLimits(0, 10)
		t.Cleanup(func() { SetCapacityLimits(0, 0) })

		recordDir := t.TempDir()
		path := filepath.Join(recordDir, "trace.http")
		if err := os.WriteFile(path, []byte("payload"), 0o600); err != nil {
			t.Fatalf("stage record: %v", err)
		}
		file, err := os.OpenFile(path, os.O_RDWR, 0o600)
		if err != nil {
			t.Fatalf("open staged record: %v", err)
		}
		recorder := New(recordDir, false, st)
		err = recorder.UpdateLogFile(&LogInfo{
			File: file,
			Path: path,
			Header: RecordHeader{
				Version: "LLM_PROXY_V3",
				Meta:    MetaData{RequestID: "req-guard", Time: time.Now().UTC(), Method: http.MethodPost},
				Layout:  LayoutInfo{ResBodyLen: 100},
			},
		})
		if err == nil {
			t.Fatal("UpdateLogFile accepted a response over the byte budget")
		}
		if _, statErr := os.Stat(path); !os.IsNotExist(statErr) {
			t.Fatalf("over-limit recording was not removed (stat err = %v)", statErr)
		}
		page, err := st.ListSystemEvents(store.SystemEventFilter{Category: "capacity", Page: 1, PageSize: 20})
		if err != nil {
			t.Fatalf("ListSystemEvents() error = %v", err)
		}
		found := false
		for _, event := range page.Items {
			if event.Title == "Recording stopped: response_body_too_large" {
				found = true
			}
		}
		if !found {
			t.Fatalf("over-limit refusal event missing: %+v", page.Items)
		}
	})

	t.Run("a failed removal is reported instead of silently leaving the recording", func(t *testing.T) {
		SetCapacityLimits(0, 10)
		t.Cleanup(func() { SetCapacityLimits(0, 0) })

		recordDir := t.TempDir()
		// os.Remove refuses a non-empty directory, so this is a portable way to
		// exercise the cleanup failure path.
		path := filepath.Join(recordDir, "cannot-remove.http")
		if err := os.Mkdir(path, 0o700); err != nil {
			t.Fatalf("mkdir: %v", err)
		}
		if err := os.WriteFile(filepath.Join(path, "child"), []byte("x"), 0o600); err != nil {
			t.Fatalf("write child: %v", err)
		}
		file, err := os.OpenFile(filepath.Join(recordDir, "handle"), os.O_RDWR|os.O_CREATE, 0o600)
		if err != nil {
			t.Fatalf("open handle: %v", err)
		}
		recorder := New(recordDir, false, st)
		err = recorder.UpdateLogFile(&LogInfo{
			File: file,
			Path: path,
			Header: RecordHeader{
				Version: "LLM_PROXY_V3",
				Meta:    MetaData{RequestID: "req-guard-remove", Time: time.Now().UTC(), Method: http.MethodPost},
				Layout:  LayoutInfo{ResBodyLen: 100},
			},
		})
		if err == nil || !strings.Contains(err.Error(), "remove") {
			t.Fatalf("UpdateLogFile() error = %v, want the failed removal in the error", err)
		}
		if _, writeErr := file.Write([]byte("x")); writeErr == nil {
			t.Fatal("recording file was still open after the capacity refusal")
		}
	})
}
